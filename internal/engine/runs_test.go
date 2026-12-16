package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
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
func (w *world) asRun(agent, run, typ string, args any) (*engine.Result, error) {
	raw, _ := json.Marshal(args)
	return w.e.Apply(w.ctx(), w.ws.ID, engine.Actor{UserID: agent, Run: run}, engine.Change{ID: id.New(), Type: typ, Args: raw})
}

// computer is a computer of owner's, online, with claude signed in and a
// folder for each project key given.
func (w *world) computer(owner string, projects ...string) core.Runner {
	w.t.Helper()
	now := w.e.Now()
	r := core.Runner{ID: id.New(), WorkspaceID: w.ws.ID, OwnerID: owner, Name: "Computer " + id.New()[:4], Parallel: 2,
		Programs: []core.RunnerProgram{{Program: core.ProgramClaude, SignedIn: true}}, SeenAt: now, CreatedAt: now}
	err := w.st.Write(w.ctx(), w.ws.ID, func(tx store.Tx) error {
		if err := tx.Insert(w.ctx(), r); err != nil {
			return err
		}
		if err := tx.Insert(w.ctx(), core.Account{ID: id.New(), WorkspaceID: w.ws.ID, Kind: core.AccountCLILogin, Program: core.ProgramClaude,
			RunnerID: r.ID, OwnerID: owner, Billing: core.BillingUnknown}); err != nil {
			return err
		}
		for _, key := range projects {
			var p core.Project
			if err := tx.Get(w.ctx(), &p, store.Eq("key", key)); err != nil {
				return err
			}
			if err := tx.Insert(w.ctx(), core.RunnerFolder{ID: id.New(), WorkspaceID: w.ws.ID, RunnerID: r.ID, ProjectID: p.ID, Label: "~/" + key,
				Mode: core.FolderInPlace, CreatedAt: now}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return r
}

// online marks a computer as calling now.
func (w *world) online(r core.Runner) {
	w.t.Helper()
	if _, err := w.db().Update(w.ctx(), "runners", map[string]any{"seen_at": w.e.Now()}, store.Eq("id", r.ID)); err != nil {
		w.t.Fatal(err)
	}
}

// claim claims the next run for computer r, failing when there is none.
func (w *world) claim(r core.Runner) *engine.Claim {
	w.t.Helper()
	c, err := w.e.ClaimRun(w.ctx(), w.ws.ID, r.ID, nil)
	if err != nil || c == nil {
		w.t.Fatalf("claim on %s: %v, %v", r.Name, c, err)
	}
	return c
}

// noClaim checks that computer r finds no run to claim.
func (w *world) noClaim(r core.Runner) {
	w.t.Helper()
	if c, err := w.e.ClaimRun(w.ctx(), w.ws.ID, r.ID, nil); err != nil || c != nil {
		w.t.Fatalf("claim on %s: want none, got %+v, %v", r.Name, c, err)
	}
}

// report is a new report on a claimed run.
func report(r core.Runner, c *engine.Claim) engine.Report {
	return engine.Report{ID: id.New(), RunID: c.Run.ID, ClaimID: c.Run.ClaimID, RunnerID: r.ID}
}

// finish accepts a claimed run and ends it done with final.
func (w *world) finish(r core.Runner, c *engine.Claim, final string) {
	w.t.Helper()
	if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(r, c), id.New(), false); err != nil {
		w.t.Fatal(err)
	}
	if err := w.e.EndRun(w.ctx(), w.ws.ID, report(r, c), engine.RunEnd{State: core.RunDone, Final: final}); err != nil {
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
		w.do(w.owner.ID, "comment.create", M{"task": key, "body": "@ops have a look"})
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
		w.do(mia, "comment.create", M{"task": key, "body": "a note"})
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
		w.do(beta, "comment.create", M{"task": key, "body": "@alpha over to you"})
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
		w.do(w.owner.ID, "comment.create", M{"task": key, "body": "@gamma help"})
		if r := w.runsOf(gamma); len(r) != 1 || r[0].Reason != core.RunNoProgram || r[0].AskedBy != w.owner.ID {
			t.Fatalf("an agent with no program: %+v", r)
		}

		// 10. Otherwise a requested run, for the person.
		w.do(mia, "comment.create", M{"task": key, "body": "@alpha draw it"})
		open := w.openRun(alpha)
		if open.State != core.RunRequested || open.AskedBy != mia || open.CauseType != core.NoteMentioned || open.ByAgent {
			t.Fatalf("the requested run: %+v", open)
		}
		if n := w.lastItem(alpha); n.AskedBy != mia || n.RunID != "" {
			t.Fatalf("the item that asked for the run is not pending on it: %+v", n)
		}

		// 9. An open run: the next item waits.
		w.do(w.owner.ID, "comment.create", M{"task": key, "body": "@alpha and the sword"})
		if n := w.lastItem(alpha); n.AskedBy != w.owner.ID || n.RunID != "" {
			t.Fatalf("not pending: %+v", n)
		}
		if w.openRun(alpha).ID != open.ID {
			t.Fatalf("a second run opened on the conversation")
		}

		// 8. An agent asking in a run, past a cap: four runs on the task in
		// an hour, or two in a row that changed nothing.
		comp := w.computer(mia, "SVA")
		claim := w.claim(comp)
		w.ownRunsOf(beta, key, 4, 1)
		if _, err := w.asRun(alpha, claim.Run.ID, "comment.create", M{"task": key, "body": "@beta your turn"}); err != nil {
			t.Fatal(err)
		}
		if r := w.runsOf(beta); r[len(r)-1].Reason != core.RunCapped || !r[len(r)-1].ByAgent || r[len(r)-1].AskedBy != mia {
			t.Fatalf("past the cap on the task: %+v", r[len(r)-1])
		}
		delta := w.agent("delta")
		w.ownRunsOf(delta, key, 2, 0)
		if _, err := w.asRun(alpha, claim.Run.ID, "comment.create", M{"task": key, "body": "@delta your turn"}); err != nil {
			t.Fatal(err)
		}
		if r := w.runsOf(delta); r[len(r)-1].Reason != core.RunNoProgress {
			t.Fatalf("after two runs that changed nothing: %+v", r[len(r)-1])
		}
		// A person's words are held to no cap.
		w.do(mia, "comment.create", M{"task": key, "body": "@beta please"})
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
		var conv core.Conversation
		there, err := store.Find(w.ctx(), tx, &conv, store.Eq("task_id", t.ID), store.Eq("agent_id", agent))
		if err != nil {
			return err
		}
		if !there {
			conv = core.Conversation{ID: id.New(), WorkspaceID: w.ws.ID, Kind: core.ConversationTask, TaskID: t.ID, AgentID: agent, ProjectID: t.ProjectID,
				SessionState: core.SessionNone, CreatedAt: w.e.Now()}
			if err := tx.Insert(w.ctx(), conv); err != nil {
				return err
			}
		}
		for i := range n {
			now := w.e.Now() - int64(n-i)*1000
			if err := tx.Insert(w.ctx(), core.Run{ID: id.New(), WorkspaceID: w.ws.ID, ConversationID: conv.ID, AgentID: agent, TaskID: t.ID, ProjectID: t.ProjectID,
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
		mine, hers := w.computer(w.owner.ID, "SVA"), w.computer(mia, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key

		first := w.claim(mine)
		if len(first.Items) != 1 || first.Items[0].Type != core.NoteAssigned || first.AskedBy != "@aram" {
			t.Fatalf("the first run carries: %+v", first)
		}
		// While it works: two words of the owner's, one of Mia's.
		w.do(w.owner.ID, "comment.create", M{"task": key, "body": "@alpha bigger"})
		w.do(mia, "comment.create", M{"task": key, "body": "@alpha and red"})
		w.do(w.owner.ID, "comment.create", M{"task": key, "body": "@alpha with a sword"})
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
		var replies []core.Comment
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

// TestOneRunOneComputer: computers claiming at once, on one server or on
// several sharing the database, never both get a run; and one computer
// claiming twice at once for its last free folder gets one run.
func TestOneRunOneComputer(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		w.agent("beta")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})

		// Two engines on one database are two servers.
		other := engine.New(st, nil)
		a, b := w.computer(w.owner.ID, "SVA"), w.computer(w.owner.ID, "SVA")
		claims := race(t, 8, func(i int) (*engine.Claim, error) {
			e, r := w.e, a
			if i%2 == 1 {
				e, r = other, b
			}
			return e.ClaimRun(w.ctx(), w.ws.ID, r.ID, nil)
		})
		if claims != 1 {
			t.Fatalf("%d claims of one run", claims)
		}

		// Two more runs in the same project, and a computer free: claiming
		// twice at once for its one folder there, it gets one run.
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Sword sound", "assignee": "@beta"})
		w.agent("gamma")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Boss music", "assignee": "@gamma"})
		c := w.computer(w.owner.ID, "SVA")
		if claims := race(t, 2, func(int) (*engine.Claim, error) { return w.e.ClaimRun(w.ctx(), w.ws.ID, c.ID, nil) }); claims != 1 {
			t.Fatalf("%d claims for one folder", claims)
		}
	})
}

// race runs claim n times at once and counts the claims made.
func race(t *testing.T, n int, claim func(i int) (*engine.Claim, error)) int {
	t.Helper()
	got := make(chan *engine.Claim, n)
	errs := make(chan error, n)
	start := make(chan struct{})
	for i := range n {
		go func() {
			<-start
			c, err := claim(i)
			if err != nil {
				errs <- err
			}
			got <- c
		}()
	}
	close(start)
	made := 0
	for range n {
		if c := <-got; c != nil {
			made++
		}
	}
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	return made
}

// TestClaimsLapseAndLateReportsAreRefused: a claim not renewed goes back to
// the queue with its token revoked, and a report under it is refused as
// lost; three lapses and the run failed to start. A running run gone
// quiet is interrupted, its items kept; one asked to stop whose claim
// lapsed is stopped.
func TestClaimsLapseAndLateReportsAreRefused(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key

		first := w.claim(comp)
		if _, err := w.e.RenewRun(w.ctx(), w.ws.ID, report(comp, first)); err != nil {
			t.Fatal(err)
		}
		k.pass(46 * time.Second)
		if err := w.e.ExpireRuns(w.ctx()); err != nil {
			t.Fatal(err)
		}
		r := w.run(first.Run.ID)
		if r.State != core.RunRequested || r.Attempt != 2 || r.RunnerID != "" {
			t.Fatalf("after a lapse: %+v", r)
		}
		if _, err := w.asRun(alpha, r.ID, "comment.create", M{"task": key, "body": "late"}); err == nil {
			t.Fatalf("a lapsed claim's token still works")
		}
		_, err := w.e.RenewRun(w.ctx(), w.ws.ID, report(comp, first))
		claimLost(t, err)
		claimLost(t, w.e.AcceptRun(w.ctx(), w.ws.ID, report(comp, first), id.New(), false))

		// It is claimed again, under a new claim, and carries the same item.
		w.online(comp)
		second := w.claim(comp)
		if second.Run.ID != first.Run.ID || second.Run.ClaimID == first.Run.ClaimID || len(second.Items) != 1 || second.Run.Attempt != 2 {
			t.Fatalf("the second claim: %+v", second)
		}
		k.pass(46 * time.Second)
		if err := w.e.ExpireRuns(w.ctx()); err != nil {
			t.Fatal(err)
		}
		w.online(comp)
		w.claim(comp)
		k.pass(46 * time.Second)
		if err := w.e.ExpireRuns(w.ctx()); err != nil {
			t.Fatal(err)
		}
		if r := w.run(first.Run.ID); r.State != core.RunFailed || r.Reason != core.RunStartFailed {
			t.Fatalf("after three lapses: %+v", r)
		}

		// A running run gone quiet: waited for (a laptop asleep), then
		// interrupted; what it carried stays with it.
		w.do(w.owner.ID, "comment.create", M{"task": key, "body": "@alpha once more"})
		w.online(comp)
		run := w.claim(comp)
		if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(comp, run), id.New(), false); err != nil {
			t.Fatal(err)
		}
		k.pass(5 * time.Minute)
		if err := w.e.ExpireRuns(w.ctx()); err != nil {
			t.Fatal(err)
		}
		if r := w.run(run.Run.ID); r.State != core.RunRunning {
			t.Fatalf("a quiet run was given up early: %+v", r)
		}
		k.pass(6 * time.Minute)
		if err := w.e.ExpireRuns(w.ctx()); err != nil {
			t.Fatal(err)
		}
		if r := w.run(run.Run.ID); r.State != core.RunFailed || r.Reason != core.RunInterrupted || len(w.itemsOn(r.ID)) != 1 {
			t.Fatalf("a run gone quiet: %+v, items %+v", r, w.itemsOn(r.ID))
		}
		claimLost(t, w.e.EndRun(w.ctx(), w.ws.ID, report(comp, run), engine.RunEnd{State: core.RunDone, Final: "late"}))
		if n := len(w.runsOf(alpha)); n != 2 {
			t.Fatalf("something was replayed: %d runs", n)
		}

		// Asked to stop, then its claim lapses: stopped.
		w.do(w.owner.ID, "comment.create", M{"task": key, "body": "@alpha last one"})
		w.online(comp)
		last := w.claim(comp)
		if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(comp, last), id.New(), false); err != nil {
			t.Fatal(err)
		}
		w.do(w.owner.ID, "run.stop", M{"id": last.Run.ID})
		if _, err := w.asRun(alpha, last.Run.ID, "comment.create", M{"task": key, "body": "still going"}); err == nil {
			t.Fatalf("a stopped run's token still works")
		}
		k.pass(46 * time.Second)
		if err := w.e.ExpireRuns(w.ctx()); err != nil {
			t.Fatal(err)
		}
		if r := w.run(last.Run.ID); r.State != core.RunStopped || r.StopRequestedBy != w.owner.ID {
			t.Fatalf("a stopped run whose claim lapsed: %+v", r)
		}
	})
}

// TestAReportSentTwiceIsAppliedOnce: a computer that sends a report again
// with the same id gets the same answer, and the run moves once.
func TestAReportSentTwiceIsAppliedOnce(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(comp)
		accept, session := report(comp, c), id.New()
		for range 2 {
			if err := w.e.AcceptRun(w.ctx(), w.ws.ID, accept, session, true); err != nil {
				t.Fatal(err)
			}
		}
		var conv core.Conversation
		if err := w.db().Get(w.ctx(), &conv, store.Eq("id", w.run(c.Run.ID).ConversationID)); err != nil || conv.Generation != 1 || conv.NativeSession != session {
			t.Fatalf("accepted twice: %+v, %v", conv, err)
		}
		steps := report(comp, c)
		step := []json.RawMessage{json.RawMessage(`{"tool":"Read","text":"the brief"}`)}
		for range 2 {
			if err := w.e.RunSteps(w.ctx(), w.ws.ID, steps, step); err != nil {
				t.Fatal(err)
			}
		}
		var kept []json.RawMessage
		if err := json.Unmarshal(w.run(c.Run.ID).Steps, &kept); err != nil || len(kept) != 1 {
			t.Fatalf("steps sent twice: %s, %v", w.run(c.Run.ID).Steps, err)
		}
		other := []json.RawMessage{json.RawMessage(`{"tool":"Edit"}`)}
		if err := w.e.RunSteps(w.ctx(), w.ws.ID, steps, other); err == nil {
			t.Fatalf("a report id was taken again for other steps")
		}
	})
}

// TestARunIsHeldToItsPerson: what a run's token does is held to the person
// the run is for: their role and projects bound the agent's; a run
// administers no one; their leaving ends what the run may do, and the
// clock ends the run. The changes it made are counted.
func TestARunIsHeldToItsPerson(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		alpha := w.do(w.owner.ID, "agent.create", M{"program": "claude", "name": "Alpha", "handle": "alpha", "role": "admin", "scope": M{"needs_approval": []string{}}}).Ref
		mia := w.person("mia")
		w.do(w.owner.ID, "member.update", M{"id": "@mia", "scope": M{"projects": []string{"SVA"}}})
		key := w.do(mia, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		ops := w.do(w.owner.ID, "task.create", M{"project": "OPS", "title": "Rotate the keys"}).Key
		comp := w.computer(mia, "SVA")
		c := w.claim(comp)

		if _, err := w.asRun(alpha, c.Run.ID, "comment.create", M{"task": key, "body": "On it."}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.asRun(alpha, c.Run.ID, "task.update", M{"id": key, "title": "Draw the big boss"}); err != nil {
			t.Fatal(err)
		}
		for typ, args := range map[string]M{
			"comment.create": {"task": ops, "body": "outside Mia's projects"},
			"member.update":  {"id": "@mia", "title": "Boss"},
			"agent.update":   {"id": "@alpha", "description": "mine now"},
			"project.create": {"key": "NEW", "name": "Above Mia's role"},
		} {
			if _, err := w.asRun(alpha, c.Run.ID, typ, args); err == nil {
				t.Errorf("%s in Mia's run was taken", typ)
			}
		}
		// Another agent's run is not this agent's to act with.
		beta := w.agent("beta")
		if _, err := w.asRun(beta, c.Run.ID, "comment.create", M{"task": key, "body": "borrowed"}); err == nil {
			t.Fatalf("another agent acted with the run")
		}
		if got := w.run(c.Run.ID).Changes; got != 2 {
			t.Fatalf("changes counted: %d", got)
		}

		// Mia is suspended: the run may do nothing more, and the clock ends it.
		w.do(w.owner.ID, "member.update", M{"id": "@mia", "suspended": true})
		_, err := w.asRun(alpha, c.Run.ID, "comment.create", M{"task": key, "body": "Still here."})
		if ee := (*engine.Error)(nil); !errors.As(err, &ee) || ee.Code != engine.CodeForbidden {
			t.Fatalf("a suspended person's run acted: %v", err)
		}
		if err := w.e.ExpireRuns(w.ctx()); err != nil {
			t.Fatal(err)
		}
		if r := w.run(c.Run.ID); r.State != core.RunFailed || r.Reason != core.RunInterrupted {
			t.Fatalf("a run of a suspended person: %+v", r)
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
		one, two := w.computer(w.owner.ID, "SVA"), w.computer(w.owner.ID, "SVA")
		agents := []string{alpha, beta}
		handles := []string{"@beta", "@alpha"}
		computers := []core.Runner{one, two}
		for i := 0; ; i++ {
			comp := computers[i%2]
			w.online(comp)
			c, err := w.e.ClaimRun(w.ctx(), w.ws.ID, comp.ID, nil)
			if err != nil {
				t.Fatal(err)
			}
			if c == nil {
				break
			}
			if i > 20 {
				t.Fatalf("the agents went on past every cap")
			}
			if _, err := w.asRun(agents[i%2], c.Run.ID, "comment.create", M{"task": key, "body": handles[i%2] + " your turn"}); err != nil {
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
