// What a claimed run is given beside its place: what it carries, fixed
// when it is granted (agents_grant.go, design note v3.2, 3.2), a token of
// its own, and the facts its grant says. The reads that say why a run
// waits ask the grant's question (runs_offer.go, runs_outlook.go).

package engine

import (
	"cmp"
	"encoding/json"
	"slices"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
	"github.com/agrigoryan/quadit/internal/store"
)

// Sibling is another open task of the run's project that others work on
// now, in a worktree source (W16): one with a live worktree of the
// project, or a run open. Title is cut to 200 letters. Agent is the handle
// of the agent its open run is of, else of the agent it is assigned to, or
// ""; Branch its live worktree's.
type Sibling struct {
	Key    string `json:"key"`
	Title  string `json:"title"`
	Agent  string `json:"agent"`
	Branch string `json:"branch"`
}

// siblingsMost is the most siblings a claim names.
const siblingsMost = 10

// claimItemsMost is the most items a claim carries, and claimBytesMost
// the most bytes they take in its answer, well within what a computer
// reads of one; claimTextMost, the most bytes of a comment's body it hands
// as an item's text.
const (
	claimItemsMost = 100
	claimBytesMost = 1 << 20
	claimTextMost  = 16 << 10
)

// ClaimItem is one item a run carries: its id and feed position, its type,
// who made it, the words a prompt quotes, the question it is about when it
// answers or asks one (Decision), and the agent's own question, still
// open, that it is a comment on (Question). The words of an item about a comment are
// the comment's body as it is when the run is claimed, Markdown as
// written (an edit made while it waited is what the run is handed), cut
// past claimTextMost with a line that says so (cutNotice); those of any
// other item are its inbox snippet. Tokens are blanked out of both. The
// cause of a retry (Run.RetryOf) has the type retry_ and the state the run
// it asks again ended in (retry_failed, retry_stopped, retry_not_started).
type ClaimItem struct {
	ID       string `json:"id"`
	Seq      int64  `json:"seq"`
	Type     string `json:"type"`
	Author   string `json:"author"`
	Text     string `json:"text"`
	Decision string `json:"decision,omitempty"`
	Question string `json:"question,omitempty"`
	// Scheduled says a schedule posted the message, as its author.
	Scheduled bool `json:"scheduled,omitempty"`
	// Outcome is, on an item of type handoff, how a task the chat handed
	// off turned out: facts only, its people as handles.
	Outcome *core.HandoffOutcome `json:"outcome,omitempty"`
	// Given says an earlier run was handed it while it worked and never
	// said that it took it.
	Given bool `json:"given,omitempty"`
	// Retried is how the run ended that this one asks again (RetryOf), on
	// its cause, the first item; "" when it asks nothing again.
	Retried string `json:"retried,omitempty"`
}

// look is what a claim and a read need besides the run: its agent as it
// is now, its session, whether that is a chat's, what was chosen for it to
// be made with (chosenIn) and what it comes to (starts.settle).
type look struct {
	agent  core.Member
	conv   core.AgentSession
	chat   bool
	chosen []core.ModelChoice
	works  core.ModelChoice
}

// readLooks reads the agents and conversations of runs, whose work is
// works, by run.
func (r runReads) readLooks(runs []core.Run, works map[core.ThreadID]Work) (map[string]look, error) {
	out := map[string]look{}
	if len(runs) == 0 {
		return out, nil
	}
	var agentIDs, convIDs []string
	var threadIDs []core.ThreadID
	for _, run := range runs {
		agentIDs, convIDs = append(agentIDs, run.AgentID), append(convIDs, run.SessionID)
		threadIDs = append(threadIDs, run.ThreadID)
	}
	threads, err := store.ListIn[core.Thread](r.ctx, r.db, "id", threadIDs)
	if err != nil {
		return nil, err
	}
	chat := map[core.ThreadID]bool{}
	for _, th := range threads {
		chat[th.ID] = th.Kind == core.ThreadChat
	}
	chosen, err := r.readChosen(runs, works)
	if err != nil {
		return nil, err
	}
	agents, err := store.ListIn[core.Member](r.ctx, r.db, "user_id", agentIDs)
	if err != nil {
		return nil, err
	}
	convs, err := store.ListIn[core.AgentSession](r.ctx, r.db, "id", convIDs)
	if err != nil {
		return nil, err
	}
	agentOf := make(map[string]core.Member, len(agents))
	for _, m := range agents {
		agentOf[m.UserID] = m
	}
	convOf := make(map[string]core.AgentSession, len(convs))
	for _, cv := range convs {
		convOf[cv.ID] = cv
	}
	for _, run := range runs {
		out[run.ID] = look{agent: agentOf[run.AgentID], conv: convOf[run.SessionID], chat: chat[run.ThreadID], chosen: chosen[run.ID]}
	}
	return out, nil
}

// carried is what a claimed run carries: the items it hands out, the
// cause first, how many were left out, and the items that still ask.
type carried struct {
	items  []ClaimItem
	left   int
	asking []core.Notification
}

// handed are the items that still ask that the claim hands out.
func (cr carried) handed() []core.Notification {
	return slices.DeleteFunc(slices.Clone(cr.asking), func(n core.Notification) bool {
		return !slices.ContainsFunc(cr.items, func(i ClaimItem) bool { return i.ID == n.ID })
	})
}

// carryFor fixes what run, about to be claimed, carries: what it was
// given before (a retry, an earlier claim of it), and its person's pending
// items, those that still ask. still is false, and the run ended
// not_started no_longer_asked, when nothing it carries still asks (and it
// continues no line that does).
func (c *cx) carryFor(run *core.Run, l look, t Work) (carried, bool, error) {
	mine, err := c.reads().pending(l.conv, run.AskedBy)
	if err != nil {
		return carried{}, false, err
	}
	if mine, err = c.reads().notStopped(mine, l.conv.ID, rootOf(*run)); err != nil {
		return carried{}, false, err
	}
	var given []core.Notification
	if err := c.tx.List(c.ctx, &given, store.Q{Where: []store.Cond{store.Eq("run_id", run.ID)}, Order: "seq"}); err != nil {
		return carried{}, false, err
	}
	asking, err := c.reads().stillAsking(slices.Concat(given, mine), t, run.ProjectID)
	if err != nil {
		return carried{}, false, err
	}
	// An outcome of a task the run may not read is told it nothing: it is
	// settled with the run, unseen.
	if asking, err = c.heardOutcomes(asking, l.agent, run.AskedBy); err != nil {
		return carried{}, false, err
	}
	// A continuation goes on while anything its line carried still asks.
	still := len(asking) > 0
	if _, asked := askerOf(*run); !still && (run.ContinuesRun != "" || asked) {
		if still, err = c.reads().asksStill(*run); err != nil {
			return carried{}, false, err
		}
	}
	if !still {
		_, err := c.end(run, []string{core.RunRequested}, ending{state: core.RunNotStarted, reason: core.RunNoLongerAsked})
		return carried{}, false, err
	}
	slices.SortStableFunc(asking, func(a, b core.Notification) int {
		if d := cmp.Compare(boolRank(a.Seq != run.CauseSeq), boolRank(b.Seq != run.CauseSeq)); d != 0 {
			return d
		}
		return cmp.Compare(a.Seq, b.Seq)
	})
	// At most claimOutcomesMost outcomes: the rest wait, pending, for the
	// next run, which this one's end asks for.
	held := map[string]bool{}
	outcomes := 0
	asking = slices.DeleteFunc(asking, func(n core.Notification) bool {
		if n.Type != core.NoteHandoff {
			return false
		}
		if outcomes++; outcomes <= claimOutcomesMost {
			return false
		}
		held[n.ID] = true
		return true
	})
	items, err := c.claimItems(asking, t, run)
	if err != nil {
		return carried{}, false, err
	}
	// The cause and the latest, as many as a claim holds (handed): only
	// those are the run's; the rest stay pending, for the next run, and
	// are counted. What asks nothing any more is settled with the run.
	handed := handedItems(items)
	left := max(len(asking)-handed, 0)
	var carriedIDs, released []string
	for i, n := range asking {
		switch {
		case (i == 0 || i >= 1+left) && n.RunID == "":
			carriedIDs = append(carriedIDs, n.ID)
		case i > 0 && i < 1+left && n.RunID == run.ID:
			released = append(released, n.ID)
		}
	}
	for _, n := range mine {
		if !held[n.ID] && !slices.ContainsFunc(asking, func(a core.Notification) bool { return a.ID == n.ID }) {
			carriedIDs = append(carriedIDs, n.ID)
		}
	}
	for _, n := range given {
		if held[n.ID] {
			released = append(released, n.ID)
		}
	}
	if len(carriedIDs) > 0 {
		if _, err := store.UpdateIn(c.ctx, c.tx, "notifications", map[string]any{"run_id": run.ID}, "id", carriedIDs, store.Null("run_id")); err != nil {
			return carried{}, false, err
		}
	}
	if len(released) > 0 {
		if _, err := store.UpdateIn(c.ctx, c.tx, "notifications", map[string]any{"run_id": nil}, "id", released, store.Eq("run_id", run.ID)); err != nil {
			return carried{}, false, err
		}
	}
	if left > 0 {
		items = append(items[:1:1], items[1+left:]...)
	}
	if items == nil {
		items = []ClaimItem{}
	}
	return carried{items: items, left: left + len(held), asking: asking}, true, nil
}

// runToken makes run's token, shown once: the one an earlier claim made
// was revoked when that claim lapsed.
func (c *cx) runToken(run core.Run) (string, error) {
	if err := c.revokeRunToken(run.ID); err != nil {
		return "", err
	}
	token, prefix := auth.NewAPIToken()
	return token, c.tx.Insert(c.ctx, core.APIToken{ID: id.New(), UserID: run.AgentID, Name: "a run's token", TokenHash: auth.Hash(token), Prefix: prefix,
		Kind: core.TokenRun, RunID: run.ID, CreatedBy: run.AskedBy, CreatedAt: c.at})
}

// grantFacts are what a grant of a run says beside its items: the agent,
// the task or chat, the next ordinal, whether the last run was cut short,
// and who it is for.
type grantFacts struct {
	agent       seam.GrantAgent
	owner       wire.ClaimOwner
	nextOrdinal int64
	interrupted bool
	askedBy     string
}

// grantFacts reads the facts of a grant of run (grantFacts), on its task
// or chat t.
func (c *cx) grantFacts(run core.Run, l look, t Work) (grantFacts, error) {
	var out grantFacts
	a := l.agent
	out.agent = seam.GrantAgent{Handle: "@" + a.Handle, Name: a.Name, Program: l.works.Program, Model: l.works.Model, Effort: l.works.Effort, Instructions: a.Instructions}
	var project core.Project
	if t.ProjectID != "" {
		if err := c.tx.Get(c.ctx, &project, store.Eq("id", t.ProjectID)); err != nil {
			return out, err
		}
	}
	out.owner = wire.ClaimOwner{ID: t.ID, Key: t.Key, Title: t.Title, ProjectKey: project.Key, ProjectID: project.ID, ThreadID: string(t.ThreadID)}
	var err error
	if out.nextOrdinal, err = nextOrdinal(c.ctx, c.tx, run.ID); err != nil {
		return out, err
	}
	before, err := c.reads().lastEnded(run.SessionID)
	if err != nil {
		return out, err
	}
	// The last run was cut short: it was interrupted, or it met a limit
	// and this run, which was to go on in its session, starts afresh.
	out.interrupted = before.Reason == core.RunInterrupted ||
		run.ContinuesRun == "" && (before.AcceptedAt != 0 || before.ContinuesRun != "") &&
			(before.Reason == core.RunUsageLimit || before.Reason == core.RunNotSignedIn)
	var asker core.Member
	if _, err := store.Find(c.ctx, c.tx, &asker, store.Eq("user_id", run.AskedBy)); err != nil {
		return out, err
	}
	out.askedBy = "@" + asker.Handle
	return out, nil
}

// claimItems is items as a claim hands them, in their order: who made
// each, and its words, a comment's as it is now (handedText), any other's
// its inbox snippet, tokens blanked out of both. The cause of a run that
// asks another again (RetryOf), first, says the state that run ended in
// (Retried).
func (c *cx) claimItems(items []core.Notification, t Work, run *core.Run) ([]ClaimItem, error) {
	var actors, commentIDs []string
	for _, n := range items {
		actors = append(actors, n.ActorID)
		if n.EntityType == "message" {
			commentIDs = append(commentIDs, n.EntityID)
		}
	}
	people, err := store.ListIn[core.Member](c.ctx, c.tx, "user_id", actors)
	if err != nil {
		return nil, err
	}
	handleOf := map[string]string{}
	for _, m := range people {
		handleOf[m.UserID] = "@" + m.Handle
	}
	comments, err := store.ListIn[core.Message](c.ctx, c.tx, "id", commentIDs, store.Live)
	if err != nil {
		return nil, err
	}
	messageOf := map[string]core.Message{}
	var commentedOn []string
	for _, cm := range comments {
		messageOf[cm.ID] = cm
		commentedOn = append(commentedOn, cm.DecisionID)
	}
	answererOf, err := c.openQuestions(commentedOn, t)
	if err != nil {
		return nil, err
	}
	facts, err := c.outcomeFacts(items)
	if err != nil {
		return nil, err
	}
	retried := ""
	if run.RetryOf != "" {
		var of core.RunHead
		if err := c.tx.Get(c.ctx, &of, store.Eq("id", run.RetryOf)); err != nil {
			return nil, err
		}
		if of.Reason != core.RunCircles { // that one only waited: it is asked now for the first time
			retried = of.State
		}
	}
	out := make([]ClaimItem, 0, len(items))
	for i, n := range items {
		item := ClaimItem{ID: n.ID, Seq: n.Seq, Type: n.Type, Author: handleOf[n.ActorID], Text: auth.BlankTokens(n.Snippet), Given: n.GivenAt != 0}
		if n.EntityType == "message" {
			// A comment in the trash says nothing: a task's first message
			// deleted leaves the assignment it came with.
			item.Text = ""
			if cm, ok := messageOf[n.EntityID]; ok {
				item.Text, item.Scheduled = handedText(auth.BlankTokens(cm.Body), t.Key), cm.ScheduleID != ""
				if answererOf[cm.DecisionID] == n.UserID {
					item.Question = cm.DecisionID
				}
			}
		}
		if n.EntityType == "decision" {
			item.Decision = n.EntityID
		}
		item.Outcome = facts[n.ID]
		if i == 0 {
			item.Retried = retried
		}
		out = append(out, item)
	}
	return out, nil
}

// handedItems is how many of items, the cause first, a claim hands: the
// cause, and of the rest the latest, as many as fit in claimItemsMost and,
// as the answer writes them, in claimBytesMost.
func handedItems(items []ClaimItem) int {
	if len(items) == 0 {
		return 0
	}
	n, size := 1, jsonSize(items[0])
	for i := len(items) - 1; i > 0 && n < claimItemsMost; i-- {
		if size += jsonSize(items[i]); size > claimBytesMost {
			break
		}
		n++
	}
	return n
}

// jsonSize is how many bytes v takes in an answer.
func jsonSize(v any) int {
	b, err := json.Marshal(v)
	if err != nil {
		return 0
	}
	return len(b)
}

// handedText is a comment's body as a claim hands it: as written, cut past
// claimTextMost at a character's start with a line that says where the
// rest is (on task key).
func handedText(body, key string) string {
	if len(body) <= claimTextMost {
		return body
	}
	return cutBytes(body, claimTextMost) + "\n\n" + cutNotice(key)
}

// cutNotice is the line that ends a comment's body a claim cut: a
// computer puts it outside the comment's words.
func cutNotice(key string) string {
	return "(Cut here: the comment is longer. Read it whole on " + key + ".)"
}

// resumable says whether conversation conv's session can be resumed in
// folder, with program, under binding (W14): a session is found by the
// path it was made in, and kept in its binding's program home.
func resumable(conv core.AgentSession, folder, program string, binding int64) bool {
	return conv.SessionState == core.SessionOK && conv.NativeSession != "" && conv.Folder == folder && conv.Program == program &&
		conv.Binding == binding
}

// afresh makes a requested run that was to continue another in its
// session an ordinary request, to be made with program, its own line: it carries what every run of
// its line carried, back to the first, with the first's cause, and its
// claim says the last run was cut short. A continuation whose session cannot be resumed (another
// binding, the session lost, the program or source changed) goes on so,
// never silently and never with nothing to say. Its conversation gives up
// that session in the same write (giveUpSession): what the session was
// told is the fresh run's to tell again, never resumed beside it. The
// session of another program is set aside instead, as the run is granted
// (turnTo).
func (c *cx) afresh(run *core.Run, program string) error {
	line := core.LineOf(*run)
	items, err := c.reads().lineItems([]string{line})
	if err != nil {
		return err
	}
	p := newPatch()
	p.putRef("continues_run", run.ContinuesRun, "")
	p.set["line"] = run.ID // the line's business, not the feed's
	// Its own line now, it keeps what caused the first of the old one: a
	// retry asks that again.
	if run.CauseSeq == 0 && line != run.ID {
		var first core.Run
		if err := c.tx.Get(c.ctx, &first, store.Eq("id", line)); err != nil {
			return err
		}
		p.put("cause_seq", run.CauseSeq, first.CauseSeq)
		p.put("cause_type", run.CauseType, first.CauseType)
	}
	if moved, err := c.move(run, []string{core.RunRequested}, p); err != nil || !moved {
		return err
	}
	if err := c.giveUpSession(store.Eq("id", run.SessionID), store.Eq("program", program)); err != nil {
		return err
	}
	var ids []string
	for _, n := range items[line] {
		if n.RunID != run.ID {
			ids = append(ids, n.ID)
		}
	}
	_, err = store.UpdateIn(c.ctx, c.tx, "notifications", map[string]any{"run_id": run.ID}, "id", ids)
	return err
}

// giveUpSession makes the conversations where selects give up their
// program's session: the next run of each starts a new one.
//
// Its generation grows (design note v3.2, 3.2 step 6): a run that goes on
// from the session given up writes its list and mark no more.
func (c *cx) giveUpSession(where ...store.Cond) error {
	var convs []core.AgentSession
	if err := c.tx.List(c.ctx, &convs, store.Where(where...)); err != nil {
		return err
	}
	for _, conv := range convs {
		// A conversation with no session has nothing to give up.
		if conv.NativeSession == "" && conv.SessionState == core.SessionNone && conv.Folder == "" {
			continue
		}
		if _, err := c.tx.Update(c.ctx, "agent_sessions", map[string]any{"native_session": "", "session_state": core.SessionNone, "program": "",
			"folder": "", "binding": nil, "file_mark": "", "plan": nil, "seen_seq": 0, "generation": conv.Generation + 1, "updated_seq": c.tx.Seq()},
			store.Eq("id", conv.ID), store.Eq("generation", conv.Generation)); err != nil {
			return err
		}
	}
	return nil
}

// forgetSessions makes the conversations where selects give up every session
// they have, with whatever program.
func (c *cx) forgetSessions(where ...store.Cond) error {
	if err := c.giveUpSession(where...); err != nil {
		return err
	}
	var convs []core.AgentSession
	if err := c.tx.List(c.ctx, &convs, store.Where(where...)); err != nil {
		return err
	}
	ids := make([]string, len(convs))
	for i, conv := range convs {
		ids[i] = conv.ID
	}
	for _, chunk := range store.Chunks(ids) {
		if _, err := c.tx.Delete(c.ctx, "parked_sessions", store.In("session_id", chunk)); err != nil {
			return err
		}
	}
	return nil
}

// turnTo makes the session of conversation conv the one it has with program:
// the session of another is parked, and the one parked for program, if there
// is one, is gone on in from where it was left. Its generation grows, as
// giveUpSession's does.
func (c *cx) turnTo(conv core.AgentSession, program string) (core.AgentSession, error) {
	if conv.Program == program {
		return conv, nil
	}
	var back core.ParkedSession
	there, err := store.Find(c.ctx, c.tx, &back, store.Eq("session_id", conv.ID), store.Eq("program", program))
	if err != nil {
		return conv, err
	}
	if there {
		if _, err := c.tx.Delete(c.ctx, "parked_sessions", store.Eq("session_id", conv.ID), store.Eq("program", program)); err != nil {
			return conv, err
		}
	}
	if conv.SessionState == core.SessionOK {
		if err := c.tx.Insert(c.ctx, core.ParkedSession{SessionID: conv.ID, WorkspaceID: conv.WorkspaceID, ThreadID: conv.ThreadID, Program: conv.Program,
			NativeSession: conv.NativeSession, Folder: conv.Folder, Binding: conv.Binding, FileMark: conv.FileMark, Plan: conv.Plan, SeenSeq: conv.SeenSeq}); err != nil {
			return conv, err
		}
	} else if !there {
		return conv, nil
	}
	set := map[string]any{"native_session": "", "session_state": core.SessionNone, "program": "", "folder": "", "binding": nil, "file_mark": "",
		"plan": nil, "seen_seq": 0, "generation": conv.Generation + 1, "updated_seq": c.tx.Seq()}
	if there {
		set["native_session"], set["session_state"], set["program"] = back.NativeSession, core.SessionOK, back.Program
		set["folder"], set["binding"], set["file_mark"], set["seen_seq"] = back.Folder, back.Binding, back.FileMark, back.SeenSeq
		if back.Plan != nil {
			set["plan"] = back.Plan
		}
	}
	if _, err := c.tx.Update(c.ctx, "agent_sessions", set, store.Eq("id", conv.ID), store.Eq("generation", conv.Generation)); err != nil {
		return conv, err
	}
	err = c.tx.Get(c.ctx, &conv, store.Eq("id", conv.ID))
	return conv, err
}

// turned says whether conversation conv last worked with another program
// than program: what was done then is in no session of this one.
func (c *cx) turned(conv core.AgentSession, program string) (bool, error) {
	var last []core.Run
	err := c.tx.List(c.ctx, &last, store.Q{Where: []store.Cond{store.Eq("session_id", conv.ID), store.NotNull("accepted_at")}, Order: "-accepted_at,-id", Limit: 1})
	return len(last) > 0 && last[0].Program != "" && last[0].Program != program, err
}

// boolRank orders false before true.
func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}
