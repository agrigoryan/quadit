// A computer claims a run, and why a requested run waits. Both ask one
// question of a computer and a run, offer.why: what keeps this computer
// from taking this run now, the run's own standing first. A claim takes
// the oldest run nothing keeps it from; a read says, of the person's
// computers, what keeps the one closest to taking it.

package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// ClaimOwner is the task or the chat a claimed run works on.
type ClaimOwner struct {
	ID        string `json:"id"` // what the computer tells its worktrees by
	Key       string `json:"key"`
	Title     string `json:"title"`
	Project   string `json:"project"`    // its project's key
	ProjectID string `json:"project_id"` // and id, as the computer's folders name it
}

// Owner is the task or the chat the claim's run works on.
func (c Claim) Owner() ClaimOwner {
	if c.Chat != (ClaimOwner{}) {
		return c.Chat
	}
	return c.Task
}

// claimCandidates is how many of a person's requested runs a claim reads
// at a time, oldest first.
const claimCandidates = 200

// Claim is what a computer is given with the run it claimed: everything
// it needs to start the agent's program for it and to report on it.
type Claim struct {
	Run struct {
		ID           string `json:"id"`
		Attempt      int    `json:"attempt"`
		ClaimID      string `json:"claim_id"`
		ClaimedUntil int64  `json:"claimed_until"`
		// LeaseMS is how long the claim holds without a renewal, and
		// AcceptMS how long after the claim the program has to take the
		// prompt: a computer counts both from when the claim's answer
		// arrives (it may be made late in a long wait), by its own clock, and
		// renews before it starts the program.
		LeaseMS  int64 `json:"lease_ms"`
		AcceptMS int64 `json:"accept_ms"`
	} `json:"run"`
	// Token is the run's own token, shown once: it acts as the agent, held
	// to the person the run is for, until the run ends.
	Token string `json:"token"`
	Agent struct {
		Handle       string `json:"handle"`
		Name         string `json:"name"`
		Program      string `json:"program"`
		Model        string `json:"model"`
		Effort       string `json:"effort"`
		Instructions string `json:"instructions"`
	} `json:"agent"`
	// Task or Chat is what the run works on: exactly one is set.
	Task   ClaimOwner `json:"task,omitzero"`
	Chat   ClaimOwner `json:"chat,omitzero"`
	Folder string     `json:"folder"` // the label of the computer's folder for the task's project
	// Place is how the run works in that folder (ClaimPlace).
	Place   ClaimPlace `json:"place"`
	AskedBy string     `json:"asked_by"` // the handle of the person the run is for
	// Session is the program's session to go on in: resume is true
	// only when it can be resumed here, on this computer, in this folder,
	// with this program; else the program starts afresh.
	Session struct {
		NativeSession string `json:"native_session"`
		Generation    int    `json:"generation"`
		Resume        bool   `json:"resume"`
	} `json:"session"`
	// Interrupted says the session's previous run was cut short.
	Interrupted bool `json:"interrupted"`
	// ContinuesRun is the run this one goes on from (after a usage limit or
	// a missing sign-in); "" for none.
	ContinuesRun string `json:"continues_run"`
	// Items are what the run carries, the item that caused it first, then
	// oldest first: the cause and the latest, at most claimItemsMost and
	// claimBytesMost of them; ItemsLeft counts those left out, which stay
	// pending for the next run (all of them are in the agent's inbox).
	Items     []ClaimItem `json:"items"`
	ItemsLeft int         `json:"items_left"`
	// Work is, for a chat's run, its project's work in progress (WorkItem),
	// at most claimWorkMost; WorkMore says more was left out.
	Work     []WorkItem `json:"work,omitempty"`
	WorkMore bool       `json:"work_more,omitempty"`
	// History is, for a chat's run that starts a fresh session (no
	// resume), the chat's messages oldest first, at most claimHistoryMost,
	// none of them also in Items; HistoryMore says older ones exist.
	History     []HistoryItem `json:"history,omitempty"`
	HistoryMore bool          `json:"history_more,omitempty"`
	// NextOrdinal is the ordinal the run's transcript goes on at: 1 for a
	// run with none yet, else one past the highest an earlier claim wrote.
	NextOrdinal int64 `json:"next_ordinal"`
}

// ClaimPlace is how a claimed run works in its computer's folder: the
// folder's mode; in a worktree folder, the task's branch there when the
// server knows one (a computer that lost its record finds it by it) and
// the base its worktree was made from, else the folder's base ("" to let
// the computer choose); and its siblings.
type ClaimPlace struct {
	Mode     string    `json:"mode"`
	Branch   string    `json:"branch"`
	Base     string    `json:"base"`
	Siblings []Sibling `json:"siblings"`
}

// Sibling is another open task of the run's project that others work on
// now, in a worktree folder (W16): one with a live worktree of the
// project on any computer, or a run open anywhere. Title is cut to 200
// letters. Agent is the handle of the agent its open run is of, else of
// the agent it is assigned to, or ""; Branch its worktree's on this
// computer, else its newest elsewhere (of this project's folders).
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
// who made it, the words a prompt quotes, and the question it is about
// when it answers or asks one. The words of an item about a comment are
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
	// Outcome is, on an item of type handoff, how a task the chat handed
	// off turned out: facts only, its people as handles.
	Outcome *core.HandoffOutcome `json:"outcome,omitempty"`
}

// ClaimRun gives computer runnerID the oldest run of its owner's that it
// may take now, claimed (see offer.why), with a new token for it; nil when
// there is none. stands, when given, is the route's check that the
// computer and its credential still stand, made first inside the write.
// The computer's seen_at moves.
//
// A run claimed is fixed: its owner's pending items on the conversation
// are attached to it, and those that still ask something are handed out.
// A run that carries nothing that still asks (and continues none) ends
// not_started, no_longer_asked, and the next is looked at.
func (e *Engine) ClaimRun(ctx context.Context, workspaceID, runnerID string, stands func(store.Tx) error) (*Claim, error) {
	var claim *Claim
	err := e.runWrite(ctx, workspaceID, "run.claim", func(c *cx) error {
		if stands != nil {
			if err := stands(c.tx); err != nil {
				return err
			}
		}
		var r core.Runner
		if err := c.tx.Get(c.ctx, &r, store.Eq("id", runnerID), store.Null("removed_at")); err != nil {
			return err
		}
		if _, err := c.tx.Update(c.ctx, "runners", map[string]any{"seen_at": c.at}, store.Eq("id", r.ID)); err != nil {
			return err
		}
		r.SeenAt = c.at
		if r.Paused {
			return nil
		}
		offers, err := c.reads().readOffers([]core.Runner{r})
		if err != nil || len(offers) == 0 {
			return err
		}
		o := offers[0]
		// Only runs of the projects this computer has a folder for (and its
		// owner may write in) are looked at: those of other projects, however
		// many, hide none of them.
		projects := slices.Sorted(maps.Keys(o.folders))
		if len(projects) == 0 {
			return nil
		}
		// The requested runs are looked at oldest first, a page at a time,
		// until one is taken or none is left: however many cannot be taken
		// here, none hides one behind it that can. Only the run about to be
		// claimed, or started afresh, is asked whether it may go on.
		for skip := 0; ; {
			var heads []core.RunHead
			if err := c.tx.List(c.ctx, &heads, store.Q{Where: []store.Cond{store.Eq("state", core.RunRequested), store.Eq("asked_by", r.OwnerID),
				store.In("project_id", projects)}, Order: "requested_at,id", Limit: claimCandidates, Offset: skip}); err != nil {
				return err
			}
			candidates := make([]core.Run, len(heads))
			for i, h := range heads {
				candidates[i] = h.Run()
			}
			// The next page starts after this one's, less those that left the
			// queue on the way (ended carrying nothing, or taken elsewhere).
			skip += len(heads)
			looks, err := c.reads().readLooks(candidates)
			if err != nil {
				return err
			}
			st, err := c.reads().readStanding(candidates)
			if err != nil {
				return err
			}
			if err := c.reads().readBlocks(&st, candidates); err != nil {
				return err
			}
			for _, run := range candidates {
				look := looks[run.ID]
				// A continuation that cannot go on in its session here (its
				// session lost, the agent's program or this folder changed)
				// starts afresh, as an ordinary request with what it carried.
				if run.ContinuesRun != "" && look.conv.RunnerID == o.runner.ID &&
					!resumable(look.conv, o.runner.ID, o.folders[run.ProjectID], placeMode(look.chat, o.modes[run.ProjectID]), look.agent.Program) {
					if !st.goOn(run) {
						continue
					}
					c.actor = look.agent
					if err := c.afresh(&run); err != nil {
						return err
					}
					if err := c.tx.Get(c.ctx, &look.conv, store.Eq("id", run.SessionID)); err != nil {
						return err
					}
				}
				if o.why(run, look, st, c.at) != "" {
					continue
				}
				claimed, err := c.claim(&run, o, look)
				if err != nil {
					return err
				}
				if claimed != nil {
					claim = claimed
					return nil
				}
				// It ended carrying nothing, or someone else took it: what this
				// computer has open may have changed.
				skip--
				if offers, err = c.reads().readOffers([]core.Runner{r}); err != nil {
					return err
				}
				o = offers[0]
			}
			if len(heads) < claimCandidates {
				return nil
			}
		}
	})
	return claim, err
}

// look is what a claim and a read need besides the run: its agent as it
// is now, its session, and whether that is a chat's.
type look struct {
	agent core.Member
	conv  core.AgentSession
	chat  bool
}

// readLooks reads the agents and conversations of runs, by run.
func (r runReads) readLooks(runs []core.Run) (map[string]look, error) {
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
		out[run.ID] = look{agent: agentOf[run.AgentID], conv: convOf[run.SessionID], chat: chat[run.ThreadID]}
	}
	return out, nil
}

// claim claims run for the computer of offer o, fixes what it carries and
// makes its token. It answers nil when the run was no longer requested, or
// carried nothing that still asks and so ended.
func (c *cx) claim(run *core.Run, o offer, l look) (*Claim, error) {
	program := l.agent.Program
	claimID := id.New()
	c.actor = l.agent
	p := newPatch()
	p.put("state", run.State, core.RunClaimed)
	p.put("runner_id", run.RunnerID, o.runner.ID)
	p.put("claimed_at", run.ClaimedAt, c.at)
	// The claim's own id, its hold and the account it uses are the
	// computer's business, not the feed's.
	p.set["claim_id"], p.set["claimed_until"] = claimID, c.at+ClaimLease.Milliseconds()
	if a := o.accounts[program].ID; a != "" {
		p.set["account_id"] = a
	}
	p.put("program", run.Program, program)
	p.put("machine_name", run.MachineName, o.runner.Name)
	p.set["folder_label"] = o.folders[run.ProjectID] // the owner's business, not the feed's
	p.put("place", run.Place, &core.RunPlace{Mode: placeMode(l.chat, o.modes[run.ProjectID])})
	if moved, err := c.move(run, []string{core.RunRequested}, p); err != nil || !moved {
		return nil, err
	}

	// What it carries: what it was given before (a retry, an earlier claim
	// of it), and its person's pending items, those that still ask.
	mine, err := pending(c, l.conv, run.AskedBy)
	if err != nil {
		return nil, err
	}
	var given []core.Notification
	if err := c.tx.List(c.ctx, &given, store.Q{Where: []store.Cond{store.Eq("run_id", run.ID)}, Order: "seq"}); err != nil {
		return nil, err
	}
	t, err := c.work(run.ThreadID)
	if err != nil {
		return nil, err
	}
	asking, err := c.reads().stillAsking(slices.Concat(given, mine), t, run.ProjectID)
	if err != nil {
		return nil, err
	}
	// An outcome of a task the run may not read is told it nothing: it is
	// settled with the run, unseen.
	if asking, err = c.heardOutcomes(asking, l.agent, run.AskedBy); err != nil {
		return nil, err
	}
	// A continuation goes on while anything its line carried still asks.
	still := len(asking) > 0
	if !still && run.ContinuesRun != "" {
		if still, err = c.reads().asksStill(*run); err != nil {
			return nil, err
		}
	}
	if !still {
		if err := c.carry(mine, run.ID); err != nil {
			return nil, err
		}
		_, err := c.end(run, []string{core.RunClaimed}, ending{state: core.RunNotStarted, reason: core.RunNoLongerAsked})
		return nil, err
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
	items, err := c.claimItems(asking, t.Key, run)
	if err != nil {
		return nil, err
	}
	// The cause and the latest, as many as a claim holds (handed): only
	// those are the run's; the rest stay pending, for the next run, and
	// are counted. What asks nothing any more is settled with the run.
	handed := handedItems(items)
	left := max(len(asking)-handed, 0)
	var carried, released []string
	for i, n := range asking {
		switch {
		case (i == 0 || i >= 1+left) && n.RunID == "":
			carried = append(carried, n.ID)
		case i > 0 && i < 1+left && n.RunID == run.ID:
			released = append(released, n.ID)
		}
	}
	for _, n := range mine {
		if !held[n.ID] && !slices.ContainsFunc(asking, func(a core.Notification) bool { return a.ID == n.ID }) {
			carried = append(carried, n.ID)
		}
	}
	for _, n := range given {
		if held[n.ID] {
			released = append(released, n.ID)
		}
	}
	if len(carried) > 0 {
		if _, err := store.UpdateIn(c.ctx, c.tx, "notifications", map[string]any{"run_id": run.ID}, "id", carried, store.Null("run_id")); err != nil {
			return nil, err
		}
	}
	if len(released) > 0 {
		if _, err := store.UpdateIn(c.ctx, c.tx, "notifications", map[string]any{"run_id": nil}, "id", released, store.Eq("run_id", run.ID)); err != nil {
			return nil, err
		}
	}
	if left > 0 {
		items = append(items[:1:1], items[1+left:]...)
	}

	// Its token, shown once: the one an earlier claim made was revoked when
	// that claim lapsed.
	if err := c.revokeRunToken(run.ID); err != nil {
		return nil, err
	}
	token, prefix := auth.NewAPIToken()
	if err := c.tx.Insert(c.ctx, core.APIToken{ID: id.New(), UserID: run.AgentID, Name: "a run's token", TokenHash: auth.Hash(token), Prefix: prefix,
		Kind: core.TokenRun, RunID: run.ID, CreatedBy: o.runner.OwnerID, CreatedAt: c.at}); err != nil {
		return nil, err
	}

	out := &Claim{Token: token, Folder: run.FolderLabel, ContinuesRun: run.ContinuesRun, Items: []ClaimItem{}, ItemsLeft: left + len(held)}
	if out.Place, err = c.claimPlace(*run, o, t); err != nil {
		return nil, err
	}
	out.Run.ID, out.Run.Attempt, out.Run.ClaimID, out.Run.ClaimedUntil = run.ID, run.Attempt, claimID, run.ClaimedUntil
	out.Run.LeaseMS, out.Run.AcceptMS = ClaimLease.Milliseconds(), acceptWithin.Milliseconds()
	a := l.agent
	out.Agent.Handle, out.Agent.Name, out.Agent.Program, out.Agent.Model, out.Agent.Effort, out.Agent.Instructions =
		"@"+a.Handle, a.Name, a.Program, a.Model, a.Effort, a.Instructions
	var project core.Project
	if err := c.tx.Get(c.ctx, &project, store.Eq("id", t.ProjectID)); err != nil {
		return nil, err
	}
	owner := ClaimOwner{ID: t.ID, Key: t.Key, Title: t.Title, Project: project.Key, ProjectID: project.ID}
	if t.IsChat() {
		out.Chat = owner
	} else {
		out.Task = owner
	}
	if out.NextOrdinal, err = nextOrdinal(c.ctx, c.tx, run.ID); err != nil {
		return nil, err
	}
	conv := l.conv
	// A session's id goes only with a session that can be resumed here.
	out.Session.Generation = conv.Generation
	if out.Session.Resume = resumable(conv, o.runner.ID, run.FolderLabel, out.Place.Mode, program); out.Session.Resume {
		out.Session.NativeSession = conv.NativeSession
	}
	var before []core.Run
	if err := c.tx.List(c.ctx, &before, store.Q{Where: []store.Cond{store.Eq("session_id", conv.ID), store.In("state", core.EndedRunStates)},
		Order: "-ended_at,id", Limit: 1}); err != nil {
		return nil, err
	}
	// The last run was cut short: it was interrupted, or it met a limit
	// and this run, which was to go on in its session, starts afresh.
	out.Interrupted = len(before) == 1 && (before[0].Reason == core.RunInterrupted ||
		run.ContinuesRun == "" && (before[0].AcceptedAt != 0 || before[0].ContinuesRun != "") &&
			(before[0].Reason == core.RunUsageLimit || before[0].Reason == core.RunNotSignedIn))

	var asker core.Member
	if _, err := store.Find(c.ctx, c.tx, &asker, store.Eq("user_id", run.AskedBy)); err != nil {
		return nil, err
	}
	out.AskedBy = "@" + asker.Handle
	out.Items = items
	if t.IsChat() {
		handed := slices.DeleteFunc(slices.Clone(asking), func(n core.Notification) bool {
			return !slices.ContainsFunc(items, func(i ClaimItem) bool { return i.ID == n.ID })
		})
		if err := c.chatClaim(out, *run, *t.Chat, handed); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// claimItems is items as a claim hands them, in their order: who made
// each, and its words, a comment's as it is now (handedText), any other's
// its inbox snippet, tokens blanked out of both. The cause of a run that
// asks another again (RetryOf), first, has the type retry_ and the state
// that run ended in: its prompt says so.
func (c *cx) claimItems(items []core.Notification, key string, run *core.Run) ([]ClaimItem, error) {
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
	bodyOf := map[string]string{}
	for _, cm := range comments {
		bodyOf[cm.ID] = cm.Body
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
		retried = of.State
	}
	out := make([]ClaimItem, 0, len(items))
	for i, n := range items {
		item := ClaimItem{ID: n.ID, Seq: n.Seq, Type: n.Type, Author: handleOf[n.ActorID], Text: auth.BlankTokens(n.Snippet)}
		if n.EntityType == "message" {
			// A comment in the trash says nothing: a task's first message
			// deleted leaves the assignment it came with.
			item.Text = ""
			if body, ok := bodyOf[n.EntityID]; ok {
				item.Text = handedText(auth.BlankTokens(body), key)
			}
		}
		if n.EntityType == "decision" {
			item.Decision = n.EntityID
		}
		item.Outcome = facts[n.ID]
		if i == 0 && retried != "" {
			item.Type = "retry_" + retried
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

// resumable says whether conversation conv's session can be resumed by
// the computer runnerID, in its folder whose label is folder and whose
// mode is mode, with program (W14): a session is found by the path it was
// made in, which the mode changes.
func resumable(conv core.AgentSession, runnerID, folder, mode, program string) bool {
	return conv.SessionState == core.SessionOK && conv.NativeSession != "" && conv.RunnerID == runnerID && conv.FolderLabel == folder &&
		cmp.Or(conv.FolderMode, core.FolderInPlace) == mode && conv.Program == program
}

// afresh makes a requested run that was to continue another in its
// session an ordinary request, its own line: it carries what every run of
// its line carried, back to the first, with the first's cause, and its
// claim says the last run was cut short. A continuation whose session cannot be resumed (its computer
// removed, the session lost, the program or folder changed) goes on so,
// never silently and never with nothing to say. Its conversation gives up
// that session in the same write (giveUpSession): what the session was
// told is the fresh run's to tell again, never resumed beside it.
func (c *cx) afresh(run *core.Run) error {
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
	if err := c.giveUpSession(store.Eq("id", run.SessionID)); err != nil {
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
// program's session: the next run of each starts a new one, on any
// computer.
func (c *cx) giveUpSession(where ...store.Cond) error {
	_, err := c.tx.Update(c.ctx, "agent_sessions", map[string]any{"native_session": "", "session_state": core.SessionNone, "runner_id": nil,
		"folder_label": "", "updated_seq": c.tx.Seq()}, where...)
	return err
}

// boolRank orders false before true.
func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// offer is one computer as a claim or a read looks at it: whether it is
// online, its folders (of the projects its owner may write in now: a
// folder outlives the access it was added with), its accounts by program,
// how many runs it has open and where they work.
type offer struct {
	runner   core.Runner
	online   bool
	folders  map[string]string       // project id → the folder's label
	modes    map[string]string       // project id → the folder's mode
	bases    map[string]string       // project id → the folder's base
	accounts map[string]core.Account // program → its account here
	open     int
	// The places its open runs work in (W13): busy, the labels of the
	// folders a run works in in place; busyMain, of those a chat's run
	// works in the main checkout of; busyTasks, of those it works in in a
	// worktree, by label, the tasks.
	busy      map[string]bool
	busyMain  map[string]bool
	busyTasks map[string]map[core.ThreadID]bool // by folder, the threads of tasks at work there
}

// placeMode is where a run works in a folder of mode: a chat's in the
// folder of worktrees itself (core.PlaceMain), any other in the folder's
// mode.
func placeMode(chat bool, mode string) string {
	mode = cmp.Or(mode, core.FolderInPlace)
	if chat && mode == core.FolderWorktree {
		return core.PlaceMain
	}
	return mode
}

// placeBusy says whether another run works where run would work on this
// computer (W13): in place, a folder takes one run at a time; in a
// worktree folder, one task does, any number of tasks side by side. A run
// in place in a folder keeps any other there from it, whatever its mode.
//
// A chat's run in the main checkout of a worktree folder holds the
// folder's own lock, as a run in place does: it waits for another run
// there, a chat's or one in place, and for nothing else; tasks go on in
// their worktrees beside it.
func (o offer) placeBusy(run core.Run, chat bool) bool {
	label := o.folders[run.ProjectID]
	if o.busy[label] || o.busyMain[label] && o.modes[run.ProjectID] != core.FolderWorktree {
		return true
	}
	switch {
	case placeMode(chat, o.modes[run.ProjectID]) == core.PlaceMain:
		return o.busyMain[label]
	case o.modes[run.ProjectID] == core.FolderWorktree:
		return o.busyTasks[label][run.ThreadID]
	}
	return len(o.busyTasks[label]) > 0
}

// why is what keeps the computer of o from taking run, whose agent and
// conversation are l and whose standing st says, at now; "" when nothing
// does. It is the one place that says which runs a computer takes: what
// keeps every computer from the run (standing.why) first, then this
// computer's reasons, in the order of core.WaitsReasons. A run that
// continues another is no business of any computer but the one its
// session is on.
func (o offer) why(run core.Run, l look, st standing, now int64) string {
	if why := st.why(run); why != "" {
		return why
	}
	program := l.agent.Program
	signedIn, found := false, false
	for _, p := range o.runner.Programs {
		if p.Program == program {
			found, signedIn = true, p.SignedIn
		}
	}
	switch {
	case run.ContinuesRun != "" && l.conv.RunnerID != o.runner.ID:
		return core.WaitsNoComputer
	case o.folders[run.ProjectID] == "":
		return core.WaitsNoFolder
	case !found:
		return core.WaitsNotInstalled
	case !signedIn:
		return core.WaitsNotSignedIn
	case o.runner.Paused:
		return core.WaitsPaused
	case o.accounts[program].HeldUntil > now:
		return core.WaitsAccountHeld
	case o.open >= o.runner.Parallel:
		return core.WaitsBusy
	case o.placeBusy(run, l.chat):
		return core.WaitsFolderBusy
	// Last: offline is said only of a computer that would take the run as
	// soon as it is online.
	case !o.online:
		return core.WaitsOffline
	}
	return ""
}

// readOffers reads what each computer offers.
func (r runReads) readOffers(runners []core.Runner) ([]offer, error) {
	if len(runners) == 0 {
		return nil, nil
	}
	ids, owners := make([]string, len(runners)), make([]string, len(runners))
	for i, runner := range runners {
		ids[i], owners[i] = runner.ID, runner.OwnerID
	}
	folders, err := store.ListIn[core.RunnerFolder](r.ctx, r.db, "runner_id", ids)
	if err != nil {
		return nil, err
	}
	accounts, err := store.ListIn[core.Account](r.ctx, r.db, "runner_id", ids)
	if err != nil {
		return nil, err
	}
	open, err := store.ListIn[core.RunHead](r.ctx, r.db, "runner_id", ids, store.In("state", []string{core.RunClaimed, core.RunRunning}))
	if err != nil {
		return nil, err
	}
	members, err := store.ListIn[core.Member](r.ctx, r.db, "user_id", owners, store.Null("removed_at"), store.Null("suspended_at"))
	if err != nil {
		return nil, err
	}
	// Each computer's own, by its id.
	ownerOf := make(map[string]core.Member, len(members))
	for _, m := range members {
		ownerOf[m.UserID] = m
	}
	foldersOf, accountsOf, openOf := map[string][]core.RunnerFolder{}, map[string][]core.Account{}, map[string][]core.RunHead{}
	for _, f := range folders {
		foldersOf[f.RunnerID] = append(foldersOf[f.RunnerID], f)
	}
	for _, a := range accounts {
		accountsOf[a.RunnerID] = append(accountsOf[a.RunnerID], a)
	}
	for _, run := range open {
		openOf[run.RunnerID] = append(openOf[run.RunnerID], run)
	}
	out := make([]offer, len(runners))
	for i, runner := range runners {
		o := offer{runner: runner, online: RunnerOnline(runner.SeenAt, r.at), folders: map[string]string{}, modes: map[string]string{}, bases: map[string]string{},
			accounts: map[string]core.Account{}, busy: map[string]bool{}, busyMain: map[string]bool{}, busyTasks: map[string]map[core.ThreadID]bool{}}
		if owner, stands := ownerOf[runner.OwnerID]; stands {
			for _, f := range foldersOf[runner.ID] {
				if mayWorkIn(owner, f.ProjectID) {
					o.folders[f.ProjectID], o.modes[f.ProjectID], o.bases[f.ProjectID] = f.Label, cmp.Or(f.Mode, core.FolderInPlace), f.Base
				}
			}
		}
		for _, a := range accountsOf[runner.ID] {
			o.accounts[a.Program] = a
		}
		for _, run := range openOf[runner.ID] {
			o.open++
			switch core.ModeOf(run.Place) {
			case core.PlaceMain:
				o.busyMain[run.FolderLabel] = true
				continue
			case core.FolderWorktree:
			default:
				o.busy[run.FolderLabel] = true
				continue
			}
			if o.busyTasks[run.FolderLabel] == nil {
				o.busyTasks[run.FolderLabel] = map[core.ThreadID]bool{}
			}
			o.busyTasks[run.FolderLabel][run.ThreadID] = true
		}
		out[i] = o
	}
	return out, nil
}

// mayWorkIn reports whether a member may write in a project now: their
// role and their membership's reach.
func mayWorkIn(m core.Member, projectID string) bool {
	if !m.Role.AtLeast(core.RoleMember) || m.Scope != nil && m.Scope.ReadOnly {
		return false
	}
	return m.Scope.MayRead(projectID)
}

// runnerOnlineWithin is how recently a computer must have called to be
// online. It calls far more often while it runs or waits for a run.
const runnerOnlineWithin = 60_000 // ms

// RunnerOnline reports whether a computer last seen at seenAt is online at
// now (both ms). Every read that says so asks this.
func RunnerOnline(seenAt, now int64) bool {
	return seenAt != 0 && now-seenAt < runnerOnlineWithin
}

// WaitsFor is why a requested run waits: the reason (one of core.Waits*),
// or "" when a computer can take it at its next call (which one does is
// the claim's: whichever calls first); blocked, the key of the task that
// blocks its task, why it does (Cause, one of core.BlockedCauses) and for
// a closed one the computer whose worktree or run of it is waited for (its
// name, and its id in ComputerID); the
// computer closest to taking it, until when its account is held
// (account_held), and, offline, each of the person's computers that would
// take it were it online, with when it was last seen. The blocking task's
// key, and the computer a blocked run waits for, are for that task's
// project's readers alone: a read shows them only to them (TaskProject).
type WaitsFor struct {
	Reason      string         `json:"reason"`
	Task        string         `json:"task,omitempty"`
	Cause       string         `json:"cause,omitempty"`
	Computer    string         `json:"computer,omitempty"`
	ComputerID  string         `json:"computer_id,omitempty"`
	Until       int64          `json:"until,omitempty"`
	Offline     []ComputerSeen `json:"offline,omitempty"`
	taskProject string
	// mode is the folder's mode on the computer that would take it, when
	// one would now (Reason ""): the outlook says where it would start.
	mode string
}

// TaskProject is the project of the task Task names, "" for none.
func (w WaitsFor) TaskProject() string { return w.taskProject }

// waitsOn is what keeps every computer from run, by st (standing.why),
// with the blocking task when it is blocked.
func (st standing) waitsOn(run core.Run) WaitsFor {
	w := WaitsFor{Reason: st.why(run)}
	if w.Reason == core.WaitsBlocked {
		b := st.blocks[st.tasks[run.ThreadID].ID]
		w.Task, w.Cause, w.Computer, w.ComputerID, w.taskProject = b.key, b.cause, b.computer, b.computerID, b.projectID
	}
	return w
}

// ComputerSeen is a computer by its name, with when it last called (0 for
// never).
type ComputerSeen struct {
	Name   string `json:"name"`
	SeenAt int64  `json:"seen_at,omitempty"`
}

// waitsFor says, for run (its agent and conversation l, its standing st,
// whether anything still asks it), what keeps each of offers from taking
// it, and gives the one closest to taking it: what keeps every computer
// from it comes before any computer. A run nothing asks any more is ended
// by the claim that finds it, or by the clock: no computer takes it.
func waitsFor(offers []offer, run core.Run, l look, st standing, asking bool, now int64) WaitsFor {
	if w := st.waitsOn(run); w.Reason != "" {
		return w
	}
	if !asking {
		return WaitsFor{Reason: core.WaitsNoLongerAsked}
	}
	best, rank := WaitsFor{Reason: core.WaitsNoComputer}, slices.Index(core.WaitsReasons, core.WaitsNoComputer)
	var offline []ComputerSeen
	for _, o := range offers {
		why := o.why(run, l, st, now)
		if why == core.WaitsOffline {
			offline = append(offline, ComputerSeen{Name: o.runner.Name, SeenAt: o.runner.SeenAt})
		}
		r := len(core.WaitsReasons)
		if why != "" {
			r = slices.Index(core.WaitsReasons, why)
		}
		// Of two held accounts, the one held the shorter is the closer.
		sooner := why == core.WaitsAccountHeld && r == rank && o.accounts[l.agent.Program].HeldUntil < best.Until
		if r < rank || r == rank && !sooner {
			continue
		}
		rank, best = r, WaitsFor{Reason: why, Computer: o.runner.Name}
		if why == "" {
			best.mode = placeMode(l.chat, o.modes[run.ProjectID])
		}
		if why == core.WaitsAccountHeld {
			best.Until = o.accounts[l.agent.Program].HeldUntil
		}
	}
	switch best.Reason {
	case core.WaitsOffline:
		best.Offline = offline
	case core.WaitsNoFolder:
		// No computer of the person's could take it: none is named.
		best.Computer = ""
	}
	return best
}

// RunsWaitFor says, of each requested run given, why no computer of its
// person's has taken it yet at now (ms), by run id. Only a run still
// requested, and still of the project it was given in, when the reason is
// worked out gets one: one claimed, ended or moved since it was read is
// left out, never said to wait on what has changed. It reads the same in
// any number of runs: a few reads in all.
func RunsWaitFor(ctx context.Context, db store.DB, runs []core.Run, now int64) (map[string]WaitsFor, error) {
	out := map[string]WaitsFor{}
	given := map[string]string{} // run id → its project as given
	for _, run := range runs {
		if run.State == core.RunRequested {
			given[run.ID] = run.ProjectID
		}
	}
	if len(given) == 0 {
		return out, nil
	}
	fresh, err := store.ListIn[core.Run](ctx, db, "id", slices.Collect(maps.Keys(given)), store.Eq("state", core.RunRequested))
	if err != nil {
		return nil, err
	}
	var requested []core.Run
	for _, run := range fresh {
		if run.ProjectID == given[run.ID] {
			requested = append(requested, run)
		}
	}
	if len(requested) == 0 {
		return out, nil
	}
	r := runReads{ctx: ctx, db: db, at: now}
	var owners []string
	for _, run := range requested {
		owners = append(owners, run.AskedBy)
	}
	byOwner, err := r.offersOf(owners)
	if err != nil {
		return nil, err
	}
	looks, err := r.readLooks(requested)
	if err != nil {
		return nil, err
	}
	st, err := r.readStanding(requested)
	if err != nil {
		return nil, err
	}
	if err := r.readBlocks(&st, requested); err != nil {
		return nil, err
	}
	// Whether anything still asks each, as the clock and the claim ask it.
	asking, err := r.asksStillAll(requested)
	if err != nil {
		return nil, err
	}
	for _, run := range requested {
		out[run.ID] = waitsFor(byOwner[run.AskedBy], run, looks[run.ID], st, asking[run.ID], r.at)
	}
	return out, nil
}

// offersOf reads the live computers of the people given (a chunk of
// distinct people at a time), by person, each person's in the order they
// were made.
func (r runReads) offersOf(people []string) (map[string][]offer, error) {
	runners, err := store.ListIn[core.Runner](r.ctx, r.db, "owner_id", people, store.Null("removed_at"))
	if err != nil {
		return nil, err
	}
	slices.SortFunc(runners, func(a, b core.Runner) int {
		return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	offers, err := r.readOffers(runners)
	if err != nil {
		return nil, err
	}
	out := map[string][]offer{}
	for _, o := range offers {
		out[o.runner.OwnerID] = append(out[o.runner.OwnerID], o)
	}
	return out, nil
}

// Outlook is what would happen now if a person addressed an agent on a
// task: "starts" (on Computer), "queued" behind the conversation's open
// run, "none" when the item would ask the agent nothing (it may not read
// the task's project), or why it would wait or not start: no_asker for an
// agent asking outside any run, no_program, or a reason a requested run
// waits, with its facts (WaitsFor, the blocking task's key and computer
// among them, for that task's project's readers alone: TaskProject).
type Outlook struct {
	Outlook  string `json:"outlook"`
	Task     string `json:"task,omitempty"`
	Cause    string `json:"cause,omitempty"`
	Computer string `json:"computer,omitempty"`
	// ComputerID is, blocked, the id of the computer Computer names.
	ComputerID string         `json:"computer_id,omitempty"`
	Until      int64          `json:"until,omitempty"`
	Offline    []ComputerSeen `json:"offline,omitempty"`
	// Mode is, when it starts, the mode of the folder it would start in
	// on that computer: in place, or in the task's own worktree.
	Mode        string `json:"mode,omitempty"`
	taskProject string
}

// TaskProject is the project of the task Task names, "" for none.
func (o Outlook) TaskProject() string { return o.taskProject }

// What an outlook says beside the reasons.
const (
	OutlookStarts     = "starts"
	OutlookQueued     = "queued"
	OutlookNone       = "none"
	OutlookTaskClosed = "task_closed" // the task is closed: addressing the agent starts nothing
)

// Outlooks are what an outlook says beside the reasons, every one: the web
// app has words for each (cmd/webtypes writes them out for it).
var Outlooks = []string{OutlookStarts, OutlookQueued, OutlookNone, OutlookTaskClosed}

// RunOutlook says what would happen at now (ms) if someone addressed
// agent on task t, for askedBy ("" for nobody: an agent outside any run),
// an agent asking or not, by the wake rule's rows (decide) and the
// computers of askedBy (offer.why).
func RunOutlook(ctx context.Context, db store.DB, agent core.Member, askedBy string, byAgent bool, t Work, now int64) (Outlook, error) {
	if !agent.Scope.MayRead(t.ProjectID) || t.DeletedAt != 0 {
		return Outlook{Outlook: OutlookNone}, nil
	}
	if t.IsChat() {
		if t.ArchivedAt != 0 {
			return Outlook{Outlook: OutlookTaskClosed}, nil
		}
	} else {
		var status core.Status
		if err := db.Get(ctx, &status, store.Eq("id", t.StatusID)); err != nil {
			return Outlook{}, err
		}
		if !core.OpenCategory(status.Category) {
			return Outlook{Outlook: OutlookTaskClosed}, nil
		}
	}
	return runOutlook(ctx, db, agent, askedBy, byAgent, t, true, now)
}

// NewTaskOutlook says what would happen at now (ms) if a task were made in
// project p for agent, for askedBy as RunOutlook has it: RunOutlook's
// answer for a task not yet made, which has no conversation and the
// project's first status (task_closed when that is not open, or the
// project is archived).
func NewTaskOutlook(ctx context.Context, db store.DB, agent core.Member, askedBy string, byAgent bool, p core.Project, now int64) (Outlook, error) {
	if !agent.Scope.MayRead(p.ID) || p.DeletedAt != 0 {
		return Outlook{Outlook: OutlookNone}, nil
	}
	// A project archived makes no task; one whose first status is not
	// open makes a closed one: either starts nothing.
	if p.ArchivedAt != 0 {
		return Outlook{Outlook: OutlookTaskClosed}, nil
	}
	first, err := NewResolver(ctx, db, agent, now).defaultStatus(p)
	if err != nil || !core.OpenCategory(first.Category) {
		return Outlook{Outlook: OutlookTaskClosed}, err
	}
	t := TaskWork(core.Task{ID: id.New(), ThreadID: core.ThreadID(id.New()), WorkspaceID: p.WorkspaceID, ProjectID: p.ID, StatusID: first.ID})
	return runOutlook(ctx, db, agent, askedBy, byAgent, t, false, now)
}

// runOutlook is RunOutlook past the task's own state; t is made or not.
func runOutlook(ctx context.Context, db store.DB, agent core.Member, askedBy string, byAgent bool, t Work, made bool, now int64) (Outlook, error) {
	r := runReads{ctx: ctx, db: db, at: now}
	conv := core.AgentSession{ThreadID: t.ThreadID, AgentID: agent.UserID}
	if made {
		if _, err := store.Find(ctx, db, &conv, store.Eq("thread_id", t.ThreadID), store.Eq("agent_id", agent.UserID)); err != nil {
			return Outlook{}, err
		}
	}
	run := core.Run{WorkspaceID: t.WorkspaceID, AskedBy: askedBy, AgentID: agent.UserID, ThreadID: t.ThreadID, ProjectID: t.ProjectID}
	st, err := r.readStanding([]core.Run{run})
	if err != nil {
		return Outlook{}, err
	}
	if err := r.readBlocks(&st, []core.Run{run}); err != nil {
		return Outlook{}, err
	}
	if !made {
		// The task would stand as it is made.
		st.tasks[t.ThreadID] = t
	}
	// Whether the asker may give the agent work comes before anything
	// that would start or queue; a task that blocks this one, after
	// whether a run would start at all (decide), before its queue.
	w := st.waitsOn(run)
	if askedBy != "" && w.Reason != "" && w.Reason != core.WaitsBlocked {
		return Outlook{Outlook: w.Reason}, nil
	}
	v := verdict{reason: core.RunNoAsker}
	if askedBy != "" {
		var err error
		if v, err = r.decide(agent, conv, askedBy, byAgent); err != nil {
			return Outlook{}, err
		}
	}
	switch {
	case v.reason != "":
		return Outlook{Outlook: v.reason, Until: v.lifts}, nil
	case w.Reason == core.WaitsBlocked:
		return Outlook{Outlook: w.Reason, Task: w.Task, Cause: w.Cause, Computer: w.Computer, ComputerID: w.ComputerID, taskProject: w.taskProject}, nil
	case v.open:
		return Outlook{Outlook: OutlookQueued}, nil
	}
	byOwner, err := r.offersOf([]string{askedBy})
	if err != nil {
		return Outlook{}, err
	}
	// What would be written asks, by the time it is sent.
	w = waitsFor(byOwner[askedBy], run, look{agent: agent, conv: conv}, st, true, r.at)
	o := Outlook{Outlook: w.Reason, Task: w.Task, Cause: w.Cause, Computer: w.Computer, ComputerID: w.ComputerID, Until: w.Until, Offline: w.Offline, taskProject: w.taskProject}
	if w.Reason == "" {
		o.Outlook, o.Mode = OutlookStarts, w.mode
	}
	return o, nil
}
