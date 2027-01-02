// Runs: the queue of agents' work. An agent's inbox item that asks it to
// work (a waking item) is for one person and ends up attached to exactly
// one run row: the run that carried it to the agent's program, or a row
// that says why nothing started. An item for a person with no run yet is
// pending; the pending items are the queue, and nothing else is kept of
// it. A conversation (one agent on one task) has at most one open run; a
// computer of the run's person claims it, starts the program and reports.
//
// The parts, by what each knows:
//
//	runs.go         how a run moves (move, openRun), the conversation, the
//	                pending items and whether one still asks anything
//	                (stillAsking), and the end of a run, which starts the
//	                next one (end, startNext)
//	runs_wake.go    the wake rule: what an item starts, said once (decide)
//	runs_claim.go   a computer claims a run: what it carries, its token
//	runs_offer.go   whether a requested run may start now, where, or why it
//	                waits: the one rule (starts.of), for the grant and the reads
//	runs_outlook.go what addressing an agent would do now
//	runs_report.go  what a computer reports of the run it holds
//	runs_clock.go   the server's clock: lapsed claims, stale runs, people
//	                gone, a computer removed
//	ch_runs.go      run.stop
//
// Every move of a run is one conditional write whose condition is the
// state it expects; one that finds another state writes nothing and is
// answered as not the caller's. Nothing here keeps state in memory: several
// servers may share one database.

package engine

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

const (
	// A claim lapses (design note v3.2, 3.1) when it is not preparing
	// grantWithin after the grant, not launched prepareWithin after its
	// preparation began, or its program has not taken the prompt
	// acceptWithin after the launch.
	grantWithin   = time.Minute
	prepareWithin = 15 * time.Minute
	acceptWithin  = 10 * time.Minute
	// stopWithin is how long after a person asked a running run to stop its
	// agents have to say it stopped, before the clock ends it stopped;
	// forceWithin, after a person asked it killed at once.
	stopWithin  = 2 * time.Minute
	forceWithin = 30 * time.Second
	// attemptsMost is how many claims a run gets before it failed to start.
	attemptsMost = 3
	// A usage limit holds the account until it resets (at most
	// holdResetMost ahead), or when the program did not say, firstHold,
	// doubling with each limit in a row, up to longestHold.
	firstHold     = 30 * time.Minute
	longestHold   = 4 * time.Hour
	holdResetMost = 8 * 24 * time.Hour
	// summaryMost is how many characters of a run's last message its row
	// keeps as its summary.
	summaryMost = 500
)

// reportedAhead is how far past the server's now a time a computer reports
// (a transcript item's) may be.
const reportedAhead = time.Hour

// finalMost is the most of a program's last message a run's end carries,
// in bytes; more is cut.
const finalMost = 64 << 10

// claimLost is the answer to a report on a run that is no longer the
// reporting claim's: it ended, was stopped, its claim lapsed or went to
// another claim. The agents drop the run then.
func claimLost() *Error {
	return &Error{Code: CodeConflict, Reason: ReasonClaimLost,
		Message: "this run is no longer this claim's: it ended, was stopped, or its claim lapsed; drop it"}
}

// ClaimHolds says whether run's claim still holds at now: the run is
// claimed or running and not reaped, its claim has not lapsed (lapsed), a
// stop asked of it is not older than stopWithin, nor a force older than
// forceWithin. It is the one place that says so: a report (held) and the
// run's token (RunReach) ask it alike, so that neither waits for the
// clock.
func ClaimHolds(run core.Run, now int64) bool {
	switch {
	case run.State != core.RunClaimed && run.State != core.RunRunning || run.ClaimID == "" || run.ReapedAt != 0:
	case lapsed(run, now):
	case run.StopRequestedAt != 0 && run.StopRequestedAt+stopWithin.Milliseconds() < now:
	case run.ForcedAt != 0 && run.ForcedAt+forceWithin.Milliseconds() < now:
	default:
		return true
	}
	return false
}

// lapsed says whether a claimed run's claim lapsed at now (design note
// v3.2, 3.1): not preparing grantWithin after the grant, not launched
// prepareWithin after its preparation began, or not accepted acceptWithin
// after the launch. A claim of an earlier fence lapses too, which the
// holder's scan says (store.Lapse).
func lapsed(run core.Run, now int64) bool {
	if run.State != core.RunClaimed {
		return false
	}
	switch {
	case run.LaunchedAt != 0:
		return run.LaunchedAt+acceptWithin.Milliseconds() < now
	case run.PreparingAt != 0:
		return run.PreparingAt+prepareWithin.Milliseconds() < now
	}
	return run.ClaimedAt+grantWithin.Milliseconds() < now
}

// stopRequested is the answer to an end that says done on a run a person
// asked to stop: the computer ends it stopped (or failed, with its
// reason).
func stopRequested() *Error {
	return &Error{Code: CodeConflict, Reason: ReasonStopRequested,
		Message: "this run was asked to stop: stop the program and end the run stopped"}
}

// runPlace is where a run's events belong: its task or its chat, as it
// is now.
func (c *cx) runPlace(run core.Run) (place, error) {
	w, err := c.work(run.ThreadID)
	return w.place(), err
}

// move writes p to the run while it is in one of the states from, tells
// the feed, and reads the run back into run. When the run is in another
// state nothing is written and moved is false.
func (c *cx) move(run *core.Run, from []string, p *patch) (moved bool, err error) {
	// The event's position is the next one, taken only once the write
	// found the run where it was expected: a move that finds nothing
	// leaves no hole in the feed.
	next := c.tx.Seq() + 1
	p.set["updated_seq"] = next
	n, err := c.tx.Update(c.ctx, "runs", p.set, store.Eq("id", run.ID), store.In("state", from))
	if err != nil || n == 0 {
		return false, err
	}
	seq := c.tx.NextSeq()
	where, err := c.runPlace(*run)
	if err != nil {
		return false, err
	}
	data := core.EventData{ID: run.ID, Changes: p.changes}
	if err := c.asEngine(func() error {
		return c.emit(event{seq: seq, typ: "run.updated", entity: "run", entityID: run.ID, place: where, data: data})
	}); err != nil {
		return false, err
	}
	return true, c.tx.Get(c.ctx, run, store.Eq("id", run.ID))
}

// asEngine runs fn with the actor's own limits set aside: what follows
// from a change (a run made, moved or ended) is the engine's doing, not a
// write of the actor's to the task.
func (c *cx) asEngine(fn func() error) error {
	was := c.system
	c.system = true
	err := fn()
	c.system = was
	return err
}

// aside runs fn as the engine's own doing (asEngine) in the middle of a
// change, whose answer stays its own.
func (c *cx) aside(fn func() error) error {
	ref, key := c.ref, c.key
	err := c.asEngine(fn)
	c.ref, c.key = ref, key
	return err
}

// openRun writes a new run (requested, or not_started with its reason)
// and tells the feed.
func (c *cx) openRun(run core.Run) error {
	if err := c.chatsOwnAgent(run.AgentID, run.ThreadID); err != nil {
		return err
	}
	if err := ClaimID(c.ctx, c.tx, c.ws, "run", run.ID); err != nil {
		return err
	}
	seq := c.tx.NextSeq()
	run.UpdatedSeq = seq
	if err := c.tx.Insert(c.ctx, run); err != nil {
		return err
	}
	where, err := c.runPlace(run)
	if err != nil {
		return err
	}
	err = c.asEngine(func() error {
		if err := c.emit(event{seq: seq, typ: "run.created", entity: "run", entityID: run.ID, place: where, data: core.EventData{Row: run}}); err != nil || !run.Open() {
			return err
		}
		if err := c.waitsNoMore(run.ThreadID, run.AgentID); err != nil {
			return err
		}
		return c.letGo(store.Eq("session_id", run.SessionID), store.Eq("root", rootOf(run)), store.Eq("asked_by", run.AskedBy))
	})
	if err != nil || run.Reason != core.RunCircles {
		return err
	}
	return c.asEngine(func() error { return c.tellCircles(run) })
}

// newRun is a run of a session, in project projectID (its work's, now),
// for askedBy, caused by an item of type causeType at causeSeq, as the
// wake rule's verdict v says: requested, or not_started with its reason
// (ended as it is made). Its thread and agent are the session's, for good.
// It is of the line of root, or begins its own ("").
func (c *cx) newRun(conv core.AgentSession, projectID, askedBy, root string, byAgent bool, causeSeq int64, causeType string, v verdict) core.Run {
	run := core.Run{ID: id.New(), WorkspaceID: c.ws, SessionID: conv.ID, ThreadID: conv.ThreadID, AgentID: conv.AgentID, ProjectID: projectID,
		State: core.RunRequested, CauseSeq: causeSeq, CauseType: causeType, ByAgent: byAgent, AskedBy: askedBy, Attempt: 1, RequestedAt: c.at}
	run.Line, run.Root, run.ReviewID = run.ID, cmp.Or(root, run.ID), conv.ReviewID
	if v.reason != "" {
		run.State, run.Reason, run.EndedAt = core.RunNotStarted, v.reason, c.at
	}
	return run
}

// session is the agent's session in the thread of w, made when it has
// none. Its runs are made in w's project as it is then.
func (c *cx) session(agentID string, w Work) (core.AgentSession, error) {
	var conv core.AgentSession
	if err := c.chatsOwnAgent(agentID, w.ThreadID); err != nil {
		return conv, err
	}
	there, err := store.Find(c.ctx, c.tx, &conv, store.Eq("thread_id", w.ThreadID), store.Eq("agent_id", agentID), store.Null("review_id"))
	if err != nil || there {
		return conv, err
	}
	conv = core.AgentSession{ID: id.New(), WorkspaceID: c.ws, ThreadID: w.ThreadID, AgentID: agentID,
		SessionState: core.SessionNone, CreatedAt: c.at, UpdatedSeq: c.tx.Seq()}
	return conv, c.tx.Insert(c.ctx, conv)
}

// chatsOwnAgent refuses an agent a new session or run in a chat another
// one answers in now. Any other thread is anyone's.
func (c *cx) chatsOwnAgent(agentID string, th core.ThreadID) error {
	var ch core.Chat
	there, err := store.Find(c.ctx, c.tx, &ch, store.Eq("thread_id", th))
	if err != nil || !there || ch.AgentID == agentID {
		return err
	}
	return forbidden("another agent answers in %s", ch.Key())
}

// runReads is what the queue's reads need, inside a change or outside
// one (a page's read of why a run waits): they write nothing.
type runReads struct {
	ctx context.Context
	db  store.DB
	at  int64 // now, in ms
}

// reads gives the change's transaction to the queue's reads.
func (c *cx) reads() runReads { return runReads{ctx: c.ctx, db: c.tx, at: c.at} }

// hasOpenRun says whether the conversation has an open run.
func (r runReads) hasOpenRun(convID string) (bool, error) {
	var run core.Run
	return store.Find(r.ctx, r.db, &run, store.Eq("session_id", convID), store.In("state", core.OpenRunStates))
}

// pending is the conversation's pending items, oldest first, of askedBy
// alone when it is given. A review has none: what is written to its agent
// on the task is for the agent's own conversation there.
func (r runReads) pending(conv core.AgentSession, askedBy string) ([]core.Notification, error) {
	if conv.ReviewID != "" {
		return nil, nil
	}
	conds := []store.Cond{store.Eq("user_id", conv.AgentID), store.Eq("thread_id", conv.ThreadID), store.Null("run_id"), store.NotNull("asked_by")}
	if askedBy != "" {
		conds = append(conds, store.Eq("asked_by", askedBy))
	}
	var items []core.Notification
	err := r.db.List(r.ctx, &items, store.Q{Where: conds, Order: "seq"})
	return items, err
}

// queued is, of the comments on task t where selects, the agents (user
// ids, oldest item first) each waits for, by comment id (waiting).
func (r runReads) queued(t Work, where ...store.Cond) (map[string][]string, error) {
	items, err := r.waiting(t, where...)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, n := range items {
		if !slices.Contains(out[n.EntityID], n.UserID) {
			out[n.EntityID] = append(out[n.EntityID], n.UserID)
		}
	}
	return out, nil
}

// waiting are the comments on task t where selects as items that wait for
// an agent: that no computer was handed yet (pending, or carried by a run
// not claimed yet) and that still ask (stillAsking). A run's claim hands
// one out as the comment is then, so an edit until then is what the agent
// reads; deleted, it asks nothing.
func (r runReads) waiting(t Work, where ...store.Cond) ([]core.Notification, error) {
	var items []core.Notification
	if err := r.db.List(r.ctx, &items, store.Q{Where: append([]store.Cond{store.NotNull("asked_by"), store.Eq("entity_type", "message")}, where...),
		Order: "seq"}); err != nil {
		return nil, err
	}
	var runIDs []string
	for _, n := range items {
		if n.RunID != "" {
			runIDs = append(runIDs, n.RunID)
		}
	}
	waiting := map[string]bool{}
	runs, err := store.ListIn[core.RunHead](r.ctx, r.db, "id", runIDs, store.Eq("state", core.RunRequested))
	if err != nil {
		return nil, err
	}
	for _, run := range runs {
		waiting[run.ID] = true
	}
	items = slices.DeleteFunc(items, func(n core.Notification) bool { return n.RunID != "" && !waiting[n.RunID] })
	return r.stillAsking(items, t, t.ProjectID)
}

// lineItems is the items of the runs of each line given (core.LineOf),
// by line: what the line was asked, in two reads however long it grew.
func (r runReads) lineItems(lines []string) (map[string][]core.Notification, error) {
	heads, err := store.ListIn[core.RunHead](r.ctx, r.db, "line", lines)
	if err != nil {
		return nil, err
	}
	lineOfRun := map[string]string{}
	for _, l := range lines {
		lineOfRun[l] = l // a line's first run, made before lines were kept, has none
	}
	for _, h := range heads {
		lineOfRun[h.ID] = h.Line
	}
	items, err := store.ListIn[core.Notification](r.ctx, r.db, "run_id", slices.Collect(maps.Keys(lineOfRun)))
	if err != nil {
		return nil, err
	}
	out := map[string][]core.Notification{}
	for _, n := range items {
		out[lineOfRun[n.RunID]] = append(out[lineOfRun[n.RunID]], n)
	}
	for _, list := range out {
		slices.SortFunc(list, func(a, b core.Notification) int { return cmp.Compare(a.Seq, b.Seq) })
	}
	return out, nil
}

// carry attaches items to a run, those not attached already.
func (c *cx) carry(items []core.Notification, runID string) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]string, len(items))
	for i, n := range items {
		ids[i] = n.ID
	}
	_, err := store.UpdateIn(c.ctx, c.tx, "notifications", map[string]any{"run_id": runID}, "id", ids, store.Null("run_id"))
	return err
}

// stillAsking keeps, of an agent's items on task t, those that still ask
// something of it for a run in project projectID, read as stored now: each
// item asks (askFacts.asks), its person is still a current member, and
// the task is open (asking). It is used at a claim, at a run's end and in
// the reads.
func (r runReads) stillAsking(items []core.Notification, t Work, projectID string) ([]core.Notification, error) {
	if len(items) == 0 || t.DeletedAt != 0 || t.ProjectID != projectID {
		return nil, nil
	}
	f, err := r.readAskFacts(items, []Work{t})
	if err != nil {
		return nil, err
	}
	return f.asking(items, t, projectID), nil
}

// askFacts is what deciding whether items ask reads besides the items, for
// any number of items and tasks at once: which statuses are open, which
// askers are current members, which comments are not in the trash, which
// questions are open and whom each asks, and which still stand (not in
// the trash, not closed as no longer needed).
type askFacts struct {
	openStatus map[string]bool
	current    map[string]bool
	live       map[string]bool
	open       map[string]string // open decision → whom it asks
	stands     map[string]bool
	mentions   map[string]bool // comment id|member id: the comment mentions them now
}

// readAskFacts reads the askFacts of items on tasks, in a few reads.
func (r runReads) readAskFacts(items []core.Notification, tasks []Work) (askFacts, error) {
	f := askFacts{openStatus: map[string]bool{}, live: map[string]bool{}, open: map[string]string{}, stands: map[string]bool{}, mentions: map[string]bool{}}
	var statusIDs, comments, mentioning, decisions, askers []string
	for _, t := range tasks {
		if t.StatusID != "" {
			statusIDs = append(statusIDs, t.StatusID)
		}
	}
	for _, n := range items {
		if n.EntityType == "message" {
			comments = append(comments, n.EntityID)
			if n.Type == core.NoteMentioned {
				mentioning = append(mentioning, n.EntityID)
			}
		}
		if n.EntityType == "decision" {
			decisions = append(decisions, n.EntityID)
		}
		askers = append(askers, n.AskedBy)
	}
	statuses, err := store.ListIn[core.Status](r.ctx, r.db, "id", statusIDs)
	if err != nil {
		return f, err
	}
	for _, st := range statuses {
		f.openStatus[st.ID] = core.OpenCategory(st.Category)
	}
	if f.current, err = r.currentMembers(askers); err != nil {
		return f, err
	}
	cms, err := store.ListIn[core.Message](r.ctx, r.db, "id", comments, store.Live)
	if err != nil {
		return f, err
	}
	for _, cm := range cms {
		f.live[cm.ID] = true
	}
	refs, err := store.ListIn[core.Ref](r.ctx, r.db, "from_id", mentioning, store.Eq("to_type", "member"))
	if err != nil {
		return f, err
	}
	for _, ref := range refs {
		f.mentions[ref.FromID+"|"+ref.ToID] = true
	}
	ds, err := store.ListIn[core.Decision](r.ctx, r.db, "id", decisions, store.Live)
	if err != nil {
		return f, err
	}
	for _, d := range ds {
		if d.State == core.StateOpen {
			f.open[d.ID] = d.AskedID
		}
		f.stands[d.ID] = d.State != core.StateNotNeeded
	}
	return f, nil
}

// ownTypes are the items that ask an agent though it caused them itself: a
// chat's news, what a review found, and what its chat sent back to it
// (chatSendsBack: no other comment of its own reaches it).
var ownTypes = []string{core.NoteHandoff, core.NoteReview, core.NoteComment}

// asks is the one place that says whether item n, in the inbox of agent
// agentID, still asks it to work on task t, by its kind, read as f says:
// the wake rule as an item is written (waking), the clock, a claim and
// what a claim hands out all ask it. The item is about t; it is not
// archived and not the agent's own doing; it is of a type that may ask and
// was for the agent itself, not heard as a follower (Addressed); in a chat,
// it came after the context was reset; and what
// it is about still stands: an assignment is still the agent's, given by
// the same person (one given again after it was taken away asks for the
// one who gave it last), a hand-off still waits on it (a resource's turn
// asks nothing of the task), a question, or an answer of its found
// unclear, is still open and asks it, an answer it was sent back is to a
// question neither in the trash nor closed as no longer needed, a comment
// is not in the trash (a task's first message aside: the assignment or the
// hand-off it came with asks without it), and one that mentioned the agent
// still does (an
// edit that takes the mention out takes the ask with it; but what is
// written in a chat asks its agent, named or not). Whether the task is open is asked of the
// run, not of the item (asking): a task closed and opened again asks again.
func (f askFacts) asks(n core.Notification, agentID string, t Work) bool {
	switch {
	case n.ThreadID != t.ThreadID || n.ArchivedAt != 0 || n.ActorID == agentID && !selfAssigned(n) && !slices.Contains(ownTypes, n.Type):
	case !slices.Contains(wakingTypes, n.Type) || !n.Addressed:
	case t.IsChat() && n.Seq != 0 && n.Seq <= t.Chat.ContextFromSeq:
	case n.Type == core.NoteAssigned && (t.AssigneeID != agentID || t.AskedBy != n.AskedBy):
	case (n.Type == core.NoteAsked || n.Type == core.NoteUnclear) && f.open[n.EntityID] != agentID:
	case n.Type == core.NotePicked && !f.stands[n.EntityID]:
	case n.Type == core.NoteWaitingOn && (n.EntityType == "resource" || t.WaitingOnID != agentID):
	case n.EntityType == "message" && !f.live[n.EntityID] && n.Type != core.NoteAssigned && n.Type != core.NoteWaitingOn:
	case n.Type == core.NoteMentioned && n.EntityType == "message" && !t.IsChat() && !f.mentions[n.EntityID+"|"+agentID]:
	default:
		return true
	}
	return false
}

// asking keeps, of items on task t, those that still ask something of the
// agent for a run in project projectID (stillAsking), by f: the task is in
// that project, open and not in the trash, each item asks (asks) and its
// person is still a current member.
func (f askFacts) asking(items []core.Notification, t Work, projectID string) []core.Notification {
	if t.DeletedAt != 0 || t.ProjectID != projectID || !f.isOpen(t) {
		return nil
	}
	var out []core.Notification
	for _, n := range items {
		if f.current[n.AskedBy] && f.asks(n, n.UserID, t) {
			out = append(out, n)
		}
	}
	return out
}

// isOpen says whether task t is open, by f: a task by its status's
// category; a chat, which has none, always.
func (f askFacts) isOpen(t Work) bool { return t.IsChat() || f.openStatus[t.StatusID] }

// currentMembers says which of the users are current members now: not
// removed, not suspended, their account neither disabled nor gone. It is
// the test every run's person is held to (runReach).
func (r runReads) currentMembers(userIDs []string) (map[string]bool, error) {
	current := map[string]bool{}
	members, err := store.ListIn[core.Member](r.ctx, r.db, "user_id", userIDs, store.Null("removed_at"), store.Null("suspended_at"))
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, m := range members {
		ids = append(ids, m.UserID)
	}
	users, err := store.ListIn[core.User](r.ctx, r.db, "id", ids, store.Null("disabled_at"), store.Live)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		current[u.ID] = true
	}
	return current, nil
}

// goOn says whether run may still go on now, read as stored: its
// workspace is not deleted, its project not in the trash, its task neither
// and in that project, its agent a present member with a program who may
// reach the project, and its person a present member who may write there.
// It is the one place that says so: a claim takes no run that may not go
// on, a report of one but its end is refused as a lost claim, its end posts
// no reply and starts nothing after it, and the clock ends it, interrupted.
func (r runReads) goOn(run core.Run) (bool, error) {
	st, err := r.readStanding([]core.Run{run})
	return st.goOn(run), err
}

// standing is what goOn reads, for any number of runs of one workspace at
// once: whether the workspace is live, which projects and tasks are not in
// the trash, and the present members among the runs' agents and people;
// and, read only where a run's wait is decided (readBlocks), the task that
// keeps each task waiting, by task (nil when not read).
type standing struct {
	wsLive   bool
	projects map[string]bool
	tasks    map[core.ThreadID]Work // by thread
	current  map[string]bool
	members  map[string]core.Member
	blocks   map[string]blocker
	// goals are the epics whose goal nobody agreed to yet (readGoals).
	goals map[string]bool
}

// readStanding reads the standing of runs, in a few reads.
func (r runReads) readStanding(runs []core.Run) (standing, error) {
	st := standing{projects: map[string]bool{}, tasks: map[core.ThreadID]Work{}, current: map[string]bool{}, members: map[string]core.Member{}}
	if len(runs) == 0 {
		return st, nil
	}
	var projects, people []string
	var threads []core.ThreadID
	for _, run := range runs {
		projects, threads = append(projects, run.ProjectID), append(threads, run.ThreadID)
		people = append(people, run.AgentID)
		if run.AskedBy != "" {
			people = append(people, run.AskedBy)
		}
	}
	var ws core.Workspace
	var err error
	if st.wsLive, err = store.Find(r.ctx, r.db, &ws, store.Eq("id", runs[0].WorkspaceID), store.Live); err != nil || !st.wsLive {
		return st, err
	}
	ps, err := store.ListIn[core.Project](r.ctx, r.db, "id", projects, store.Live)
	if err != nil {
		return st, err
	}
	for _, p := range ps {
		st.projects[p.ID] = true
	}
	if st.tasks, err = WorksOf(r.ctx, r.db, threads); err != nil {
		return st, err
	}
	maps.DeleteFunc(st.tasks, func(_ core.ThreadID, w Work) bool { return w.DeletedAt != 0 })
	members, err := store.ListIn[core.Member](r.ctx, r.db, "user_id", people, store.Null("removed_at"))
	if err != nil {
		return st, err
	}
	var standingIDs []string
	for _, m := range members {
		st.members[m.UserID] = m
		if m.SuspendedAt == 0 {
			standingIDs = append(standingIDs, m.UserID)
		}
	}
	users, err := store.ListIn[core.User](r.ctx, r.db, "id", standingIDs, store.Null("disabled_at"), store.Live)
	if err != nil {
		return st, err
	}
	for _, u := range users {
		st.current[u.ID] = true
	}
	return st, nil
}

// why is what keeps every computer from taking run, by st: "" when it may
// go on (goOn) and no task blocks its task; blocked when one does;
// agent_off when its agent is suspended or gone, no_program when it has
// none, else no_longer_asked: its task, project or person no longer
// stands, and the clock ends it.
func (st standing) why(run core.Run) string {
	switch {
	case st.goOn(run):
		if _, blocked := st.blocks[st.tasks[run.ThreadID].ID]; blocked {
			return core.WaitsBlocked
		}
		if t := st.tasks[run.ThreadID].Task; t != nil && st.goals[t.EpicID] && run.ReviewID == "" {
			return core.WaitsGoal
		}
		return ""
	case !st.wsLive:
		return core.WaitsNoLongerAsked
	case !st.current[run.AgentID]:
		return core.WaitsAgentOff
	case st.members[run.AgentID].Program == "":
		return core.WaitsNoProgram
	}
	return core.WaitsNoLongerAsked
}

// goOn says whether run may go on, by st (runReads.goOn).
func (st standing) goOn(run core.Run) bool {
	t, live := st.tasks[run.ThreadID]
	if !st.wsLive || !live || t.ProjectID != run.ProjectID || !st.current[run.AgentID] || !st.current[run.AskedBy] {
		return false
	}
	if run.ProjectID != "" && !st.projects[run.ProjectID] {
		return false
	}
	if run.ProjectID == "" && !t.IsChat() {
		return false
	}
	agent, asker := st.members[run.AgentID], st.members[run.AskedBy]
	if agent.Kind != core.KindAgent || agent.Program == "" {
		return false
	}
	if run.ProjectID == "" {
		return t.Chat != nil && t.Chat.PersonID == run.AskedBy && mayWorkIn(asker, "")
	}
	return agent.Scope.MayRead(run.ProjectID) && mayWorkIn(asker, run.ProjectID)
}

// ending is how a run ends: its state and reason, its summary, when a
// usage limit resets, and who stopped it (forced: asked it killed at once);
// what its computer said of it (model, usage, the files that changed), and
// whether the computer reported the end itself (confirmed), which a run
// that ends stopped keeps.
type ending struct {
	state, reason string
	summary       string
	resetsAt      int64
	stoppedBy     string
	forced        bool
	model         string
	usage         *core.RunUsage
	files         []core.RunFile
	filesMore     int
	confirmed     bool
	// askedAgain is a run whose work its caller asks again (a task moved):
	// it takes no pending items as it ends and starts nothing after it.
	askedAgain bool
	// last is a run that ends with its workspace (its trash): never
	// claimed, it takes every asker's pending items, settled with it, and
	// starts nothing after it (S25).
	last bool
	// tellLater leaves what the run's end tells the chats that handed its
	// task off (outcomeOfRun), and what follows for the task (afterRun), to
	// the caller.
	tellLater bool
	// sessionLost says the program could not find the session it was to
	// resume (a failed run only).
	sessionLost bool
	// cutAt is when Quadit stopped under a run that would have worked on
	// (interrupted only); 0 for one that ended any other way.
	cutAt int64
}

// end ends a run that is in one of the states from: it writes the ending,
// revokes the run's token, settles its items and starts what comes next
// on its conversation. ended is false, and nothing is written, when the
// run is in another state.
//
// What the run carried was attached to it when it was claimed. A run that
// ended before its program took the prompt keeps them, except after a
// usage limit or a missing sign-in, or when it failed, when they are let
// go to be carried by the next run; a run that never was claimed takes its
// person's pending items, as it was going to carry them (of one stopped,
// stopRun chose which). A run whose program took the prompt and met a usage limit or
// a missing sign-in goes on in a new run, in the same session, once that
// clears; one Quadit stopped under goes on so at once (goesOnByItself), or
// its person is told that it waits (tellInterrupted). The claim's columns stay until it is reaped; a claim that was to
// end (claim_end), and a busy backoff (not_before), are ended with the run.
func (c *cx) end(run *core.Run, from []string, e ending) (ended bool, err error) {
	if ended, err = c.endAndGoOn(run, from, e); err != nil || !ended || e.tellLater || e.askedAgain || e.last {
		return ended, err
	}
	return true, c.afterRun(*run, 0)
}

// endAndGoOn is end short of what follows for its task (afterRun).
func (c *cx) endAndGoOn(run *core.Run, from []string, e ending) (ended bool, err error) {
	wasClaimed := run.State != core.RunRequested
	accepted := run.AcceptedAt != 0
	p := newPatch()
	p.put("state", run.State, e.state)
	p.put("reason", run.Reason, e.reason)
	p.put("ended_at", int64(0), c.at)
	p.put("summary", run.Summary, e.summary)
	if e.resetsAt != 0 {
		p.put("resets_at", run.ResetsAt, e.resetsAt)
	}
	if e.stoppedBy != "" {
		p.put("stop_requested_at", run.StopRequestedAt, c.at)
		p.put("stop_requested_by", run.StopRequestedBy, e.stoppedBy)
	}
	if e.forced {
		p.put("forced", run.Forced, true)
		p.set["forced_at"] = c.at
	}
	if e.model != "" {
		p.put("model", run.Model, e.model)
	}
	if e.usage != nil {
		p.put("usage", run.Usage, e.usage)
	}
	if len(e.files) > 0 || e.filesMore > 0 {
		p.put("files", run.Files, e.files)
		p.put("files_more", run.FilesMore, e.filesMore)
	}
	if e.state == core.RunStopped {
		p.put("stop_confirmed", nil, e.confirmed)
	}
	if run.ClaimEnd != "" {
		p.set["claim_end"] = ""
	}
	if run.NotBefore != 0 {
		p.set["not_before"], p.set["busy_reason"] = nil, nil
	}
	if e.sessionLost {
		p.set["session_lost"] = true
	}
	if ended, err = c.move(run, from, p); err != nil || !ended {
		return ended, err
	}
	if run.QuietSince != 0 { // it no longer waits for anyone to look
		if err := c.quietNoMore(*run); err != nil {
			return true, err
		}
	}
	if err := c.scheduleRunEnded(*run); err != nil {
		return true, err
	}
	if !e.tellLater {
		if err := c.outcomeOfRun(*run); err != nil {
			return true, err
		}
	}
	if wasClaimed {
		if err := c.closeTranscript(run.ID); err != nil {
			return true, err
		}
	}
	if err := c.revokeRunToken(run.ID); err != nil {
		return true, err
	}
	var conv core.AgentSession
	if err := c.tx.Get(c.ctx, &conv, store.Eq("id", run.SessionID)); err != nil {
		return true, err
	}
	// A run a person asked to stop, or that may not go on, goes on in
	// nothing.
	goesOn := (e.reason == core.RunUsageLimit || e.reason == core.RunNotSignedIn) && run.StopRequestedAt == 0
	restarts := 0
	if e.cutAt != 0 {
		settings, err := c.reads().agentSettings()
		if err != nil {
			return true, err
		}
		if goesOn = goesOnByItself(*run, settings, e.cutAt); goesOn {
			restarts = run.Restarts
			if run.LaunchedAt != 0 {
				restarts++
			}
		}
	}
	if goesOn {
		if goesOn, err = c.reads().goOn(*run); err != nil {
			return true, err
		}
	}
	// Another agent answers in the chat since: what this one leaves, with
	// what it was asked and did not answer, is that agent's.
	if !e.askedAgain && !e.last {
		ch, passed, err := c.passedChat(*run)
		if err != nil {
			return true, err
		}
		if passed {
			return true, c.passOn(ch, conv, *run, goesOn || cutShort(*run) || !accepted && e.state == core.RunFailed)
		}
	}
	// What its program took on goes on in its session; so does a
	// continuation that met the limit again before its program took the
	// prompt, and whatever Quadit stopped under.
	if goesOn && (accepted || run.ContinuesRun != "" || e.cutAt != 0) {
		_, err := c.goOnWith(conv, *run, run.ByAgent, restarts)
		return true, err
	}
	switch {
	case goesOn:
		if _, err := c.tx.Update(c.ctx, "notifications", map[string]any{"run_id": nil}, store.Eq("run_id", run.ID)); err != nil {
			return true, err
		}
	case !wasClaimed && e.last:
		all, err := c.reads().pending(conv, "")
		if err != nil {
			return true, err
		}
		if err := c.carry(all, run.ID); err != nil {
			return true, err
		}
	case !wasClaimed && !e.askedAgain && e.state != core.RunStopped:
		mine, err := c.reads().pending(conv, run.AskedBy)
		if err != nil {
			return true, err
		}
		// Outcomes for a person who is not a member now wait for them.
		waiting, err := c.reads().waitingOutcomes(mine)
		if err != nil {
			return true, err
		}
		mine = slices.DeleteFunc(mine, func(n core.Notification) bool { return waiting[n.ID] })
		if mine, err = c.reads().notStopped(mine, conv.ID, rootOf(*run)); err != nil {
			return true, err
		}
		if err := c.carry(mine, run.ID); err != nil {
			return true, err
		}
	}
	if e.askedAgain || e.last {
		return true, nil
	}
	// A run that failed before its program took the prompt lets what it
	// was given go, pending again, once what was pending before has been
	// looked at: a retry, or the conversation's next run, carries it.
	var given []string
	if wasClaimed && !accepted && !goesOn && e.state == core.RunFailed {
		var items []core.Notification
		if err := c.tx.List(c.ctx, &items, store.Where(store.Eq("run_id", run.ID))); err != nil {
			return true, err
		}
		for _, n := range items {
			given = append(given, n.ID)
		}
	}
	if err := c.startNext(conv, *run); err != nil {
		return true, err
	}
	if _, err := store.UpdateIn(c.ctx, c.tx, "notifications", map[string]any{"run_id": nil}, "id", given, store.Eq("run_id", run.ID)); err != nil {
		return true, err
	}
	return true, c.tellInterrupted(*run)
}

// openContinuation opens run, which goes on in conversation conv's
// session. Only a session that can still be resumed for its project (tied)
// is gone on in: one whose source changed, or whose program did, leaves it
// to start afresh at once (afresh).
func (c *cx) openContinuation(conv core.AgentSession, run core.Run) error {
	if err := c.openRun(run); err != nil {
		return err
	}
	program, tied, err := c.tied(conv, run)
	if err != nil || tied {
		return err
	}
	return c.afresh(&run, program)
}

// tied says whether conversation conv's session can still be resumed for
// run, by the resume rule (resumable) but its binding, which the grant
// asks: the place run would work in now is the one the session was made in
// (source:<id> of the project's live source, or tree:<id> of its task's
// live tree there), for the program it is to be made with now, which it
// says too.
func (c *cx) tied(conv core.AgentSession, run core.Run) (program string, tied bool, err error) {
	var agent core.Member
	if there, err := store.Find(c.ctx, c.tx, &agent, store.Eq("user_id", conv.AgentID)); err != nil || !there {
		return conv.Program, false, err
	}
	t, err := c.work(conv.ThreadID)
	if err != nil {
		return "", false, err
	}
	if program, err = c.reads().chosenProgram(run, agent, t); err != nil || conv.SessionState != core.SessionOK {
		return program, false, err
	}
	if run.ProjectID == "" {
		return program, t.IsChat() && resumable(conv, "chat:"+string(conv.ThreadID), program, conv.Binding), nil
	}
	var src core.ProjectSource
	if there, err := store.Find(c.ctx, c.tx, &src, store.Eq("project_id", run.ProjectID), store.Null("retired_at")); err != nil || !there {
		return program, false, err
	}
	folder := "source:" + src.ID
	if placeMode(t.IsChat(), src.Mode) == core.FolderWorktree {
		var tree core.Worktree
		if live, err := store.Find(c.ctx, c.tx, &tree, store.Eq("task_id", t.ID), store.Eq("source_id", src.ID), store.Eq("end_state", "")); err != nil || !live {
			return program, false, err
		}
		folder = "tree:" + tree.ID
	}
	return program, resumable(conv, folder, program, conv.Binding), nil
}

// afreshIfUntied starts afresh (afresh) a requested run that was to go on
// in a session that can no longer be resumed (tied), as a continuation
// opened so would be: its claim lapsed after the source changed.
func (c *cx) afreshIfUntied(run *core.Run) error {
	if run.ContinuesRun == "" || run.State != core.RunRequested {
		return nil
	}
	var conv core.AgentSession
	if err := c.tx.Get(c.ctx, &conv, store.Eq("id", run.SessionID)); err != nil {
		return err
	}
	program, tied, err := c.tied(conv, *run)
	if err != nil || tied {
		return err
	}
	return c.afresh(run, program)
}

// revokeRunToken revokes a run's token, at once.
func (c *cx) revokeRunToken(runID string) error {
	_, err := c.tx.Update(c.ctx, "api_tokens", map[string]any{"revoked_at": c.at}, store.Eq("run_id", runID), store.Null("revoked_at"))
	return err
}

// startNext starts what the conversation's pending items ask for, when its
// run ended: the oldest item that still asks decides who the
// next run is for, whether an agent asked, and what caused it, through the
// wake rule's last rows (decide). An item that makes no run gets its own
// not_started row, and the next oldest is looked at, until a run opens or
// nothing is pending. An item that no longer asks anything is settled by
// the run that ended; one of a task moved since asks in its new project.
func (c *cx) startNext(conv core.AgentSession, ended core.Run) error {
	var agent core.Member
	present, err := store.Find(c.ctx, c.tx, &agent, store.Eq("user_id", conv.AgentID), store.Null("removed_at"), store.Null("suspended_at"))
	if err != nil {
		return err
	}
	t, err := c.work(conv.ThreadID)
	if err != nil {
		return err
	}
	held := map[string]bool{} // in circles, with a run that says so already
	for {
		items, err := c.reads().pending(conv, "")
		if err != nil || len(items) == 0 {
			return err
		}
		// Outcomes for a person who is not a member now wait for them.
		waiting, err := c.reads().waitingOutcomes(items)
		if err != nil {
			return err
		}
		items = slices.DeleteFunc(items, func(n core.Notification) bool { return waiting[n.ID] || held[n.ID] })
		if len(items) == 0 {
			return nil
		}
		var asking []core.Notification
		if present {
			if asking, err = c.reads().stillAsking(items, t, t.ProjectID); err != nil {
				return err
			}
		}
		settled := slices.DeleteFunc(items, func(n core.Notification) bool {
			return slices.ContainsFunc(asking, func(a core.Notification) bool { return a.ID == n.ID })
		})
		if err := c.carry(settled, ended.ID); err != nil {
			return err
		}
		if len(asking) == 0 {
			return nil
		}
		// What starts the run: the oldest item that is no outcome, else the
		// oldest outcome.
		head := asking[0]
		if i := slices.IndexFunc(asking, func(n core.Notification) bool { return n.Type != core.NoteHandoff }); i > 0 {
			head = asking[i]
		}
		byAgent, err := c.isAgent(head.ActorID)
		if err != nil {
			return err
		}
		byAgent = byAgent && head.Type != core.NoteReview // for its person (asking)
		var v verdict
		if head.Type == core.NoteHandoff {
			// An outcome's run is an agent's asking.
			byAgent = true
			v, err = c.reads().decideOutcome(agent, conv, head.AskedBy, head.Root)
		} else {
			v, err = c.reads().decide(agent, conv, head.AskedBy, head.Root)
		}
		if err != nil || v.open {
			return err
		}
		if v.held {
			held[head.ID] = true
			continue
		}
		run := c.newRun(conv, t.ProjectID, head.AskedBy, head.Root, byAgent, head.Seq, head.Type, v)
		if err := c.openRun(run); err != nil {
			return err
		}
		if err := c.updateItems([]core.Notification{head}, map[string]any{"root": rootOf(run)}); err != nil {
			return err
		}
		if v.reason == "" {
			return nil
		}
		if v.reason == core.RunCircles {
			held[head.ID] = true
			continue
		}
		if err := c.carry([]core.Notification{head}, run.ID); err != nil {
			return err
		}
	}
}

// cutRunes is s cut to at most n characters, an ellipsis marking the cut.
func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// summaryOf is the summary a run's row keeps of its program's last
// message.
func summaryOf(final string) string {
	return cutRunes(strings.TrimSpace(auth.BlankTokens(final)), summaryMost)
}

// selfAssigned reports whether item n is an agent's own assignment that
// asks it to work: one made in a run, for that run's person (wakesItself);
// every other item an agent made itself asks nothing of it.
func selfAssigned(n core.Notification) bool {
	return n.Type == core.NoteAssigned && n.AskedBy != "" && n.ActorID == n.UserID
}
