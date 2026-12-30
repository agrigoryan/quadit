package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// The helpers of the queue's tests.

// clock is a time a test moves on by hand.
type clock struct{ at time.Time }

func (k *clock) now() time.Time       { return k.at }
func (k *clock) pass(d time.Duration) { k.at = k.at.Add(d) }
func (w *world) withClock() *clock    { k := &clock{at: time.Now()}; w.e.SetClock(k.now); return k }
func (w *world) ctx() context.Context { return context.Background() }

// asRun applies a change as agent with the token of run's present claim.
func (w *world) asRun(agent, run, typ string, args any) (*engine.Result, error) {
	return w.asRunToken(agent, run, w.tokenOf(run), typ, args)
}

// asRunToken applies a change as agent with run's token whose id is token.
func (w *world) asRunToken(agent, run, token, typ string, args any) (*engine.Result, error) {
	raw, _ := json.Marshal(args)
	return w.e.Apply(w.ctx(), w.ws.ID, engine.Actor{UserID: agent, Run: run, Token: token}, engine.Change{ID: id.New(), Type: typ, Args: raw})
}

// tokenOf is the id of run's newest token ("" when it has none).
func (w *world) tokenOf(run string) string {
	w.t.Helper()
	var tokens []core.APIToken
	if err := w.db().List(w.ctx(), &tokens, store.Q{Where: []store.Cond{store.Eq("run_id", run)}, Order: "-created_at,id"}); err != nil {
		w.t.Fatal(err)
	}
	if len(tokens) == 0 {
		return ""
	}
	return tokens[0].ID
}

// host stands for the install's agents in a test, made ready by w.ready.
type host struct{}

// ready makes the install's agents ready to take runs of the projects
// whose keys are given (testdb.Agents).
func (w *world) ready(projects ...string) host {
	w.t.Helper()
	testdb.Agents(w.t, w.st, w.ws.ID, projects...)
	return host{}
}

// heldLongSince takes the agents' hold on w's database (agentsHold): its
// bind is long past, so no quiet is left for a read to say.
func (w *world) heldLongSince() {
	w.t.Helper()
	w.agentsHold()
}

// holds are the agents' holds the tests took, one per database: the
// worlds made on one database share it, under one host, so that a test
// after another on the same database takes it again as the same machine.
var holds sync.Map // store.Store → *heldOn

// heldOn is the hold on one database, while a test uses it.
type heldOn struct {
	mu    sync.Mutex
	host  string
	h     *engine.Hold
	users map[*testing.T]bool
}

// agentsHold is the agents' hold on w's database, taken at the first
// need, with no quiet to wait out.
func (w *world) agentsHold() *engine.Hold {
	w.t.Helper()
	return holdOn(w.t, w.e, w.st)
}

// holdOn is the agents' hold on st (holds), taken by e at the first need
// and let go once no test uses it.
func holdOn(t *testing.T, e *engine.Engine, st store.Store) *engine.Hold {
	t.Helper()
	v, _ := holds.LoadOrStore(st, &heldOn{host: id.New(), users: map[*testing.T]bool{}})
	on := v.(*heldOn)
	on.mu.Lock()
	defer on.mu.Unlock()
	if on.h == nil {
		// Taken as an hour ago: its quiet, which reads say, is long past.
		back := engine.New(st, nil)
		back.SetClock(func() time.Time { return time.Now().Add(-time.Hour) })
		h, err := back.TakeHold(context.Background(), engine.HoldOptions{Host: on.host, Quiet: -1})
		if err == nil {
			err = h.Open(context.Background()) // its pass ended
		}
		if err != nil {
			t.Fatal(err)
		}
		on.h = h
	}
	if !on.users[t] {
		on.users[t] = true
		t.Cleanup(func() {
			on.mu.Lock()
			defer on.mu.Unlock()
			if delete(on.users, t); len(on.users) == 0 && on.h != nil {
				on.h.Close()
				on.h = nil
			}
		})
	}
	return on.h
}

// launch grants the next run on st, as the runner does, and launches it,
// its program taking the prompt at once.
func launch(t *testing.T, e *engine.Engine, st store.Store) *seam.Grant {
	t.Helper()
	h := holdOn(t, e, st)
	r := e.Runner(context.Background(), h)
	g, wait, err := r.Grant(seam.Fence(h.Fence()), id.New())
	if err != nil || g == nil {
		t.Fatalf("no grant: %v, %v", wait, err)
	}
	if err := r.Preparing(g.Ref); err != nil {
		t.Fatal(err)
	}
	if err := r.Launched(g.Ref); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Accept(g.Ref, seam.Accepted{ID: id.New(), ProgramSession: id.New(), SessionGen: g.Session.Generation}); err != nil {
		t.Fatal(err)
	}
	return g
}

// rebind is "run agents here" on another machine: the hold moves to a
// new host, under a new binding and fence, and the sources are checked
// under it.
func (w *world) rebind() {
	w.t.Helper()
	old := w.agentsHold()
	v, _ := holds.Load(w.st)
	on := v.(*heldOn)
	on.mu.Lock()
	old.Close()
	on.host = id.New()
	h, err := w.e.RebindHold(w.ctx(), engine.HoldOptions{Host: on.host, Quiet: -1}, old.Host(), old.Fence())
	if err == nil {
		err = h.Open(w.ctx())
	}
	on.h = h
	on.mu.Unlock()
	if err != nil {
		w.t.Fatal(err)
	}
	w.install("project_sources", map[string]any{"checked_binding": h.Binding()})
}

// runners are the engine's sides of the seam the tests made, one for each
// engine and hold, kept as the runner keeps its own: a grant's scan goes
// on where the last one stopped.
var runners sync.Map // runnerKey → *engine.Runner

type runnerKey struct {
	e *engine.Engine
	h *engine.Hold
}

// agents is the engine's side of the seam under w's hold, on w's clock.
func (w *world) agents() *engine.Runner {
	w.t.Helper()
	key := runnerKey{w.e, w.agentsHold()}
	if r, ok := runners.Load(key); ok {
		return r.(*engine.Runner)
	}
	r, _ := runners.LoadOrStore(key, w.e.Runner(context.Background(), key.h))
	w.t.Cleanup(func() { runners.Delete(key) })
	return r.(*engine.Runner)
}

// fence is the hold's fence.
func (w *world) fence() seam.Fence { return seam.Fence(w.agentsHold().Fence()) }

// claimed is a grant as the tests read it: its run, its source's folder
// and place, and a chat's history read in whole.
type claimed struct {
	*seam.Grant
	Run struct {
		ID      string
		ClaimID string
		Attempt int
	}
	Folder string
	Place  struct {
		Mode, Branch, Base string
		Siblings           []wire.Sibling
	}
	// History is a fresh chat session's history, every page of it.
	History []wire.Item
}

// Owner is the task or the chat the run works on.
func (c *claimed) Owner() wire.ClaimOwner {
	if c.Chat != (wire.ClaimOwner{}) {
		return c.Chat
	}
	return c.Task
}

// grant is the next grant, or nil with the reasons none was made.
func (w *world) grant() (*claimed, []string) {
	w.t.Helper()
	r := w.agents()
	g, wait, err := r.Grant(w.fence(), id.New())
	if err != nil {
		w.t.Fatalf("grant: %v", err)
	}
	if g == nil {
		return nil, wait.Reasons
	}
	c := &claimed{Grant: g}
	c.Run.ID, c.Run.ClaimID, c.Run.Attempt = g.Ref.Run, g.Ref.ClaimID, g.Attempt
	if len(g.Sources) > 0 {
		// A chat works in a worktree source's main checkout.
		c.Folder, c.Place.Mode = g.Sources[0].Path, g.Sources[0].Mode
		if g.Chat != (wire.ClaimOwner{}) && c.Place.Mode == core.FolderWorktree {
			c.Place.Mode = core.PlaceMain
		}
	}
	if g.Tree != nil {
		c.Place.Branch, c.Place.Base = g.Tree.Branch, g.Tree.Base
	}
	c.Place.Siblings = g.Siblings
	told := g.History
	if g.Session.Resume {
		told = g.Since
	}
	for cursor := told.Cursor; cursor != ""; {
		page, err := r.History(g.Ref, cursor, seam.MaxHistoryPage)
		if err != nil {
			w.t.Fatalf("history: %v", err)
		}
		c.History = append(c.History, page.Items...)
		cursor = page.Next
	}
	return c, nil
}

// claim is the next grant, failing when there is none.
func (w *world) claim(host) *claimed {
	w.t.Helper()
	c, why := w.grant()
	if c == nil {
		w.t.Fatalf("claim: none (%v)", why)
	}
	return c
}

// noClaim checks that the agents are granted no run.
func (w *world) noClaim(host) {
	w.t.Helper()
	if c, _ := w.grant(); c != nil {
		w.t.Fatalf("claim: want none, got %s", seen(c))
	}
}

// seen is what a failing test prints of a claim: chosen fields, never its
// token.
func seen(c *claimed) string {
	if c == nil {
		return "no claim"
	}
	return fmt.Sprintf("run %s (attempt %d) of %s for %s, %d items, continues %q", c.Run.ID, c.Run.Attempt, c.Owner().Key, c.AskedBy, len(c.Items), c.ContinuesRun)
}

// acceptRun says, as the runner does, that the run's program was launched
// and took the prompt in session (a new one when fresh).
func (w *world) acceptRun(c *claimed, session string, fresh bool) error {
	w.t.Helper()
	r := w.agents()
	if err := r.Preparing(c.Ref); err != nil {
		return err
	}
	if err := r.Launched(c.Ref); err != nil {
		return err
	}
	_, err := r.Accept(c.Ref, seam.Accepted{ID: id.New(), ProgramSession: session, Fresh: fresh, SessionGen: c.Session.Generation})
	return err
}

// endRun ends the run as end says and, once that is written, reaps its
// claim as the runner does when its groups are gone.
func (w *world) endRun(c *claimed, end engine.RunEnd) error {
	w.t.Helper()
	return w.endRef(c.Ref, c.Session.Generation, end)
}

// endRef is endRun of the claim ref names.
func (w *world) endRef(ref seam.ClaimRef, generation int, end engine.RunEnd) error {
	w.t.Helper()
	var ended seam.Ended
	raw, err := json.Marshal(end)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &ended); err != nil {
		return err
	}
	ended.ID, ended.SessionGen = id.New(), generation
	r := w.agents()
	if err := r.End(ref, ended); err != nil {
		return err
	}
	return r.Reaped(ref.Fence, ref.ClaimID)
}

// reap says, as the runner does once its scan finds c's run ended and
// nothing of it is left, that its claim is reaped.
func (w *world) reap(c *claimed) {
	w.t.Helper()
	w.ok("reaped", w.agents().Reaped(c.Ref.Fence, c.Ref.ClaimID))
}

// ok fails the test when err is one, saying what it was doing.
func (w *world) ok(what string, err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatalf("%s: %v", what, err)
	}
}

// refOf is the claim a claimed run is held under now.
func refOf(run core.Run) seam.ClaimRef {
	return seam.ClaimRef{Run: run.ID, ClaimID: run.ClaimID, Fence: seam.Fence(run.Fence), SessionGen: run.SessionGen}
}

// finish accepts a claimed run and ends it done with final.
func (w *world) finish(_ host, c *claimed, final string) {
	w.t.Helper()
	if err := w.acceptRun(c, id.New(), false); err != nil {
		w.t.Fatal(err)
	}
	if err := w.endRun(c, engine.RunEnd{State: core.RunDone, Final: final}); err != nil {
		w.t.Fatal(err)
	}
}

// runsOf is an agent's runs, oldest first.
func (w *world) runsOf(agent string) []core.Run {
	w.t.Helper()
	var runs []core.Run
	if err := w.db().List(w.ctx(), &runs, store.Q{Where: []store.Cond{store.Eq("agent_id", agent)}, Order: "requested_at,id"}); err != nil {
		w.t.Fatal(err)
	}
	slices.SortStableFunc(runs, func(a, b core.Run) int { return int(a.UpdatedSeq - b.UpdatedSeq) })
	return runs
}

// run reads one run.
func (w *world) run(runID string) core.Run {
	w.t.Helper()
	var r core.Run
	if err := w.db().Get(w.ctx(), &r, store.Eq("id", runID)); err != nil {
		w.t.Fatal(err)
	}
	return r
}

// openRun is the agent's one open run.
func (w *world) openRun(agent string) core.Run {
	w.t.Helper()
	var open []core.Run
	for _, r := range w.runsOf(agent) {
		if r.Open() {
			open = append(open, r)
		}
	}
	if len(open) != 1 {
		w.t.Fatalf("want one open run of the agent, got %+v", open)
	}
	return open[0]
}

// itemsOn is the items of the run given.
func (w *world) itemsOn(runID string) []core.Notification {
	w.t.Helper()
	var ns []core.Notification
	if err := w.db().List(w.ctx(), &ns, store.Q{Where: []store.Cond{store.Eq("run_id", runID)}, Order: "seq"}); err != nil {
		w.t.Fatal(err)
	}
	return ns
}

// lastItem is the newest item in a member's inbox.
func (w *world) lastItem(userID string) core.Notification {
	w.t.Helper()
	in := w.inbox(userID)
	if len(in) == 0 {
		w.t.Fatalf("no item for %s", userID)
	}
	return in[len(in)-1]
}

// claimLost checks that err is the refusal of a report whose claim is gone.
func claimLost(t *testing.T, err error) {
	t.Helper()
	if r, ok := seam.AsRefused(err); ok && r.Reason == engine.ReasonClaimLost {
		return
	}
	var ee *engine.Error
	if !errors.As(err, &ee) || ee.Code != engine.CodeConflict || ee.Reason != engine.ReasonClaimLost {
		t.Fatalf("want claim_lost, got %v", err)
	}
}

// TestTheWakeRule walks the wake rule row by row: what one inbox item of an
// agent's starts.
func TestTheWakeRule(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		alpha, beta := w.agent("alpha"), w.agent("beta")
		mia := w.person("mia")
		key := w.do(mia, "task.create", M{"project": "SVA", "title": "Draw the boss"}).Key
		none := func(what string, n core.Notification) {
			t.Helper()
			if n.AskedBy != "" || n.RunID != "" {
				t.Fatalf("%s: a waking item: %+v", what, n)
			}
		}
		runs := func(agent string) int { return len(w.runsOf(agent)) }

		// 1. Not about a task.
		w.do(w.owner.ID, "notify", M{"user": "@alpha", "message": "hello"})
		none("an item about no task", w.lastItem(alpha))

		// 2. A project the agent may not read: it hears nothing at all.
		scoped := w.do(w.owner.ID, "agent.create", M{"program": "claude", "name": "Ops", "handle": "ops", "scope": M{"projects": []string{"OPS"}}}).Ref
		w.do(w.owner.ID, "message.create", M{"task": key, "body": "@ops have a look"})
		if len(w.inbox(scoped)) != 0 || runs(scoped) != 0 {
			t.Fatalf("an agent was told of a project it may not read")
		}

		// 3. The agent's own doing.
		own := w.do(mia, "task.create", M{"project": "SVA", "title": "Sketch"}).Key
		w.do(alpha, "task.update", M{"id": own, "assignee": "@alpha"})
		if runs(alpha) != 0 {
			t.Fatalf("an agent's own assignment started a run: %+v", w.runsOf(alpha))
		}

		// 4. A status change; a comment not addressed to it.
		w.do(w.owner.ID, "task.update", M{"id": key, "status": "In Progress"})
		none("a status change", w.lastItem(alpha))
		w.do(alpha, "watch.set", M{"type": "task", "subject": key})
		w.do(mia, "message.create", M{"task": key, "body": "a note"})
		if n := w.lastItem(alpha); n.Type != core.NoteComment || n.Addressed {
			t.Fatalf("not the follower's item: %+v", n)
		} else {
			none("a comment heard as a follower", n)
		}
		if runs(alpha) != 0 {
			t.Fatalf("items that ask nothing started a run")
		}

		// 5. Written by a rule in someone's name.
		rule := w.do(w.owner.ID, "rule.create", M{"name": "Give", "match": M{"event_types": []string{"task.created"}},
			"action": M{"kind": "assign", "user_id": alpha}}).Ref
		given := w.do(mia, "task.create", M{"project": "SVA", "title": "Given by a rule"}).Key
		if err := w.e.System(w.ctx(), w.ws.ID, w.owner.ID, func(s *engine.Sys) error {
			s.From(rule)
			return s.Do("task.update", M{"id": given, "assignee": "@alpha"})
		}); err != nil {
			t.Fatal(err)
		}
		if n := w.lastItem(alpha); n.Type != core.NoteAssigned {
			t.Fatalf("the rule did not give the agent the task: %+v", n)
		} else {
			none("a rule's item", n)
		}
		if runs(alpha) != 0 {
			t.Fatalf("a rule's item started a run")
		}

		// 6. Nobody it is for: an agent outside any run.
		w.do(beta, "message.create", M{"task": key, "body": "@alpha over to you"})
		r := w.runsOf(alpha)
		if len(r) != 1 || r[0].State != core.RunNotStarted || r[0].Reason != core.RunNoAsker {
			t.Fatalf("an agent's words outside a run: %+v", r)
		}
		if n := w.lastItem(alpha); n.RunID != r[0].ID {
			t.Fatalf("the item is not attached to its not_started run: %+v", n)
		}

		// 7. The agent has no program.
		gamma := w.agent("gamma")
		if _, err := w.db().Update(w.ctx(), "members", map[string]any{"program": ""}, store.Eq("user_id", gamma)); err != nil {
			t.Fatal(err)
		}
		w.do(w.owner.ID, "message.create", M{"task": key, "body": "@gamma help"})
		if r := w.runsOf(gamma); len(r) != 1 || r[0].Reason != core.RunNoProgram || r[0].AskedBy != w.owner.ID {
			t.Fatalf("an agent with no program: %+v", r)
		}

		// 10. Otherwise a requested run, for the person.
		w.do(mia, "message.create", M{"task": key, "body": "@alpha draw it"})
		open := w.openRun(alpha)
		if open.State != core.RunRequested || open.AskedBy != mia || open.CauseType != core.NoteMentioned || open.ByAgent {
			t.Fatalf("the requested run: %+v", open)
		}
		if n := w.lastItem(alpha); n.AskedBy != mia || n.RunID != "" {
			t.Fatalf("the item that asked for the run is not pending on it: %+v", n)
		}

		// 9. An open run: the next item waits.
		w.do(w.owner.ID, "message.create", M{"task": key, "body": "@alpha and the sword"})
		if n := w.lastItem(alpha); n.AskedBy != w.owner.ID || n.RunID != "" {
			t.Fatalf("not pending: %+v", n)
		}
		if w.openRun(alpha).ID != open.ID {
			t.Fatalf("a second run opened on the conversation")
		}

		// 8. An agent asking in a run, past a cap: four runs on the task in
		// an hour, or two in a row that changed nothing.
		comp := w.ready("SVA")
		claim := w.claim(comp)
		w.ownRunsOf(beta, key, 4, 1)
		if _, err := w.asRun(alpha, claim.Run.ID, "message.create", M{"task": key, "body": "@beta your turn"}); err != nil {
			t.Fatal(err)
		}
		if r := w.runsOf(beta); r[len(r)-1].Reason != core.RunCapped || !r[len(r)-1].ByAgent || r[len(r)-1].AskedBy != mia {
			t.Fatalf("past the cap on the task: %+v", r[len(r)-1])
		}
		delta := w.agent("delta")
		w.ownRunsOf(delta, key, 2, 0)
		if _, err := w.asRun(alpha, claim.Run.ID, "message.create", M{"task": key, "body": "@delta your turn"}); err != nil {
			t.Fatal(err)
		}
		if r := w.runsOf(delta); r[len(r)-1].Reason != core.RunNoProgress {
			t.Fatalf("after two runs that changed nothing: %+v", r[len(r)-1])
		}
		// A person's words are held to no cap.
		w.do(mia, "message.create", M{"task": key, "body": "@beta please"})
		if r := w.runsOf(beta); r[len(r)-1].State != core.RunRequested {
			t.Fatalf("a person's words were capped: %+v", r[len(r)-1])
		}
	})
}

// ownRunsOf writes n ended runs an agent asked of agent on the task key,
// an hour's worth for the caps, each having made changes changes.
func (w *world) ownRunsOf(agent, key string, n, changes int) {
	w.t.Helper()
	t := w.task(key)
	err := w.st.Write(w.ctx(), w.ws.ID, func(tx store.Tx) error {
		var conv core.AgentSession
		there, err := store.Find(w.ctx(), tx, &conv, store.Eq("thread_id", t.ThreadID), store.Eq("agent_id", agent))
		if err != nil {
			return err
		}
		if !there {
			conv = core.AgentSession{ID: id.New(), WorkspaceID: w.ws.ID, ThreadID: t.ThreadID, AgentID: agent,
				SessionState: core.SessionNone, CreatedAt: w.e.Now()}
			if err := tx.Insert(w.ctx(), conv); err != nil {
				return err
			}
		}
		for i := range n {
			now := w.e.Now() - int64(n-i)*1000
			if err := tx.Insert(w.ctx(), core.Run{ID: id.New(), WorkspaceID: w.ws.ID, SessionID: conv.ID, ThreadID: t.ThreadID, AgentID: agent, ProjectID: t.ProjectID,
				State: core.RunDone, ByAgent: true, AskedBy: w.owner.ID, Attempt: 1, Changes: changes, RequestedAt: now, ClaimedAt: now, EndedAt: now}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		w.t.Fatal(err)
	}
}

// TestPendingItemsMakeTheNextRun: words for an agent while it works wait,
// and its run's end starts exactly one next run carrying them; two people's
// words make two runs, one for each, each carrying only that person's.
func TestPendingItemsMakeTheNextRun(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		mia := w.person("mia")
		mine, hers := w.ready("SVA"), w.ready("SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key

		first := w.claim(mine)
		if len(first.Items) != 1 || first.Items[0].Type != core.NoteAssigned || first.AskedBy != "@aram" {
			t.Fatalf("the first run carries: %+v", first)
		}
		// While it works: two words of the owner's, one of Mia's.
		w.do(w.owner.ID, "message.create", M{"task": key, "body": "@alpha bigger"})
		w.do(mia, "message.create", M{"task": key, "body": "@alpha and red"})
		w.do(w.owner.ID, "message.create", M{"task": key, "body": "@alpha with a sword"})
		if n := len(w.runsOf(alpha)); n != 1 {
			t.Fatalf("words during a run opened another: %d runs", n)
		}
		w.noClaim(hers) // Mia's words wait for the run on the conversation
		w.finish(mine, first, "Drawn.")

		// The oldest pending item decides: the owner's next run carries both
		// of the owner's words, and Mia's stay pending.
		second := w.claim(mine)
		if len(second.Items) != 2 || second.Items[0].Text != "@alpha bigger" || second.Items[1].Text != "@alpha with a sword" {
			t.Fatalf("the second run carries: %+v", second.Items)
		}
		w.noClaim(hers)
		w.finish(mine, second, "Bigger, with a sword.")
		third := w.claim(hers)
		if len(third.Items) != 1 || third.Items[0].Text != "@alpha and red" || third.AskedBy != "@mia" {
			t.Fatalf("Mia's run carries: %+v", third)
		}
		w.finish(hers, third, "Red.")

		// Every waking item ends up on exactly one run, and the replies are
		// the runs', for their people.
		for _, n := range w.inbox(alpha) {
			if n.AskedBy != "" && n.RunID == "" {
				t.Fatalf("an item was left pending: %+v", n)
			}
		}
		runs := w.runsOf(alpha)
		if len(runs) != 3 || slices.ContainsFunc(runs, func(r core.Run) bool { return r.State != core.RunDone }) {
			t.Fatalf("the runs: %+v", runs)
		}
		var replies []core.Message
		if err := w.db().List(w.ctx(), &replies, store.Q{Where: []store.Cond{store.NotNull("run_id")}, Order: "created_seq"}); err != nil {
			t.Fatal(err)
		}
		if len(replies) != 3 || replies[2].Body != "Red." || replies[2].AuthorID != alpha {
			t.Fatalf("the replies: %+v", replies)
		}
		if n := w.lastItem(mia); n.EntityID != replies[2].ID || !n.Addressed {
			t.Fatalf("Mia was not given the reply to her words: %+v", n)
		}
		// A reply wakes no one: it mentions nobody and the agent is not its
		// own asker.
		if n := len(w.runsOf(alpha)); n != 3 {
			t.Fatalf("a reply started a run")
		}
	})
}

// TestTheCapsCountAcrossComputers: two agents passing work back and forth
// in runs on two people's computers are held to the same caps: the runs
// count wherever they ran.
func TestTheCapsCountAcrossComputers(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha, beta := w.agent("alpha"), w.agent("beta")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		one, two := w.ready("SVA"), w.ready("SVA")
		agents := []string{alpha, beta}
		handles := []string{"@beta", "@alpha"}
		computers := []host{one, two}
		for i := 0; ; i++ {
			comp := computers[i%2]
			c, _ := w.grant()
			if c == nil {
				break
			}
			if i > 20 {
				t.Fatalf("the agents went on past every cap")
			}
			if _, err := w.asRun(agents[i%2], c.Run.ID, "message.create", M{"task": key, "body": handles[i%2] + " your turn"}); err != nil {
				t.Fatal(err)
			}
			w.finish(comp, c, "Passed on.")
		}
		var capped int
		for _, agent := range agents {
			runs := w.runsOf(agent)
			last := runs[len(runs)-1]
			if last.Reason == core.RunCapped {
				capped++
			}
			var claimed int
			for _, r := range runs {
				if r.ClaimedAt != 0 && r.ByAgent {
					claimed++
				}
			}
			if claimed > 4 {
				t.Fatalf("%d runs an agent asked for were claimed on one task", claimed)
			}
		}
		if capped != 1 {
			t.Fatalf("the run_cap stopped the passing %d times", capped)
		}
	})
}
