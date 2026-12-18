// A computer claims a run: the oldest run nothing keeps it from
// (offer.why, runs_offer.go), fixed with what it carries and given a token
// of its own. The reads that say why a run waits ask the same question of
// the person's computers (runs_offer.go, runs_outlook.go).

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
