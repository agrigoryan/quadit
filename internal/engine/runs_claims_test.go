package engine_test

// Claims and reports: one computer per run, a claim held only while it is
// renewed and only so long before the program takes the prompt, Stop
// obeyed, and each report applied once, under its own claim.

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestOneRunOneClaim: claims made at once, on one server or on several
// sharing the database, never both get a run; and two claims at once for
// a source in place, with two runs waiting there, get one run.
func TestOneRunOneClaim(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		w.agent("beta")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})

		// Two engines on one database are two servers.
		other := engine.New(st, nil)
		w.set(w.ready("SVA"), map[string]any{"parallel": 8})
		// Each server has its runner, under the one hold.
		fence := w.fence()
		runners := []*engine.Runner{w.agents(), other.Runner(w.ctx(), w.agentsHold())}
		claims := race(t, 8, func(i int) (*seam.Grant, error) {
			g, _, err := runners[i%2].Grant(fence, id.New())
			return g, err
		})
		if claims != 1 {
			t.Fatalf("%d claims of one run", claims)
		}

		// Two more runs in the same project, which the first one's end
		// frees: claiming twice at once for its one source, one run.
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Sword sound", "assignee": "@beta"})
		w.agent("gamma")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Boss music", "assignee": "@gamma"})
		var open core.Run
		if err := w.db().Get(w.ctx(), &open, store.In("state", []string{core.RunClaimed})); err != nil {
			t.Fatal(err)
		}
		if err := w.endRef(refOf(open), 0, engine.RunEnd{State: core.RunFailed, Reason: core.RunProgramError}); err != nil {
			t.Fatal(err)
		}
		if claims := race(t, 2, func(i int) (*seam.Grant, error) {
			g, _, err := runners[i%2].Grant(fence, id.New())
			return g, err
		}); claims != 1 {
			t.Fatalf("%d claims for one source", claims)
		}
	})
}

// race runs claim n times at once and counts the claims made.
func race(t *testing.T, n int, claim func(i int) (*seam.Grant, error)) int {
	t.Helper()
	got := make(chan *seam.Grant, n)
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

// TestClaimsLapseAndLateReportsAreRefused: a claim whose program never
// took the prompt goes back to the queue once acceptWithin is past, its
// token revoked, and a report under it is refused as lost; three lapses
// and the run failed to start. One asked to stop whose stop is never
// confirmed is stopped.
func TestClaimsLapseAndLateReportsAreRefused(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		comp := w.ready("SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key

		first := w.claim(comp)
		k.pass(11 * time.Minute)
		if err := w.e.ExpireAndReap(w.ctx()); err != nil {
			t.Fatal(err)
		}
		r := w.run(first.Run.ID)
		if r.State != core.RunRequested || r.Attempt != 2 || r.ClaimID != "" || r.ClaimedAt != 0 || r.Fence != 0 || r.Place != nil {
			t.Fatalf("after a lapse: %+v", r)
		}
		if _, err := w.asRun(alpha, r.ID, "message.create", M{"task": key, "body": "late"}); err == nil {
			t.Fatalf("a lapsed claim's token still works")
		}
		claimLost(t, w.acceptRun(first, id.New(), false))

		// It is claimed again, under a new claim, and carries the same item.
		second := w.claim(comp)
		if second.Run.ID != first.Run.ID || second.Run.ClaimID == first.Run.ClaimID || len(second.Items) != 1 || second.Run.Attempt != 2 {
			t.Fatalf("the second claim: %s", seen(second))
		}
		k.pass(11 * time.Minute)
		if err := w.e.ExpireAndReap(w.ctx()); err != nil {
			t.Fatal(err)
		}
		w.claim(comp)
		k.pass(11 * time.Minute)
		if err := w.e.ExpireAndReap(w.ctx()); err != nil {
			t.Fatal(err)
		}
		if r := w.run(first.Run.ID); r.State != core.RunFailed || r.Reason != core.RunStartFailed {
			t.Fatalf("after three lapses: %+v", r)
		}

		// A running run is not the clock's to end: it waits for its end,
		// or for the recovery of the agents' hold.
		w.do(w.owner.ID, "message.create", M{"task": key, "body": "@alpha once more"})
		run := w.claim(comp)
		if err := w.acceptRun(run, id.New(), false); err != nil {
			t.Fatal(err)
		}
		k.pass(time.Hour)
		if err := w.e.ExpireAndReap(w.ctx()); err != nil {
			t.Fatal(err)
		}
		if r := w.run(run.Run.ID); r.State != core.RunRunning {
			t.Fatalf("a quiet run was given up by the clock: %+v", r)
		}

		// Asked to stop, its stop never confirmed: stopped.
		w.do(w.owner.ID, "run.stop", M{"id": run.Run.ID})
		if _, err := w.asRun(alpha, run.Run.ID, "message.create", M{"task": key, "body": "still going"}); err == nil {
			t.Fatalf("a stopped run's token still works")
		}
		k.pass(3 * time.Minute)
		if err := w.e.ExpireAndReap(w.ctx()); err != nil {
			t.Fatal(err)
		}
		if r := w.run(run.Run.ID); r.State != core.RunStopped || r.StopRequestedBy != w.owner.ID {
			t.Fatalf("a stopped run never confirmed: %+v", r)
		}
		claimLost(t, w.endRun(run, engine.RunEnd{State: core.RunDone, Final: "late"}))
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
		comp := w.ready("SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(comp)
		r := w.agents()
		w.ok("preparing", r.Preparing(c.Ref))
		w.ok("launched", r.Launched(c.Ref))
		accept := seam.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true, SessionGen: c.Session.Generation}
		for range 2 {
			if _, err := r.Accept(c.Ref, accept); err != nil {
				t.Fatal(err)
			}
		}
		var conv core.AgentSession
		if err := w.db().Get(w.ctx(), &conv, store.Eq("id", w.run(c.Run.ID).SessionID)); err != nil || conv.Generation != 1 || conv.NativeSession != accept.ProgramSession {
			t.Fatalf("accepted twice: %+v, %v", conv, err)
		}
		accept.ProgramSession = id.New()
		if _, err := r.Accept(c.Ref, accept); err == nil {
			t.Fatalf("a report id was taken again for another session")
		}
	})
}

// expire runs the server's clock once.
func (w *world) expire() {
	w.t.Helper()
	if err := w.e.ExpireAndReap(w.ctx()); err != nil {
		w.t.Fatal(err)
	}
}

// accept says the program took the run's prompt.
func (w *world) accept(_ host, c *claimed) {
	w.t.Helper()
	if err := w.acceptRun(c, id.New(), false); err != nil {
		w.t.Fatal(err)
	}
}

// TestAClaimMustBeTakenUpInTime: a claim whose program, launched, never
// takes the prompt lapses ten minutes after the launch, before the clock
// comes: its token no longer acts, and an accept after it is superseded,
// the run ended failed, interrupted (no launched run is asked again). A
// claim never prepared lapses a minute after the grant; the clock puts its
// run back, one attempt spent.
func TestAClaimMustBeTakenUpInTime(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		comp := w.ready("SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(comp)
		r := w.agents()
		w.ok("launched", errors.Join(r.Preparing(c.Ref), r.Launched(c.Ref)))
		k.pass(10*time.Minute + time.Second)
		// Its token knows the same deadline.
		if _, err := w.asRun(alpha, c.Run.ID, "message.create", M{"task": "SVA-1", "body": "Late."}); err == nil {
			t.Fatal("a claim's token acted past the time its program had to take the prompt")
		}
		if _, err := r.Accept(c.Ref, seam.Accepted{ID: id.New(), ProgramSession: id.New(), SessionGen: c.Session.Generation}); !errors.Is(err, seam.ErrSuperseded) {
			t.Fatalf("an accept past its time: %v", err)
		}
		if run := w.run(c.Run.ID); run.State != core.RunFailed || run.Reason != core.RunInterrupted {
			t.Fatalf("a launched claim never taken up: %+v", run)
		}
		w.ok("reaped", r.Reaped(c.Ref.Fence, c.Ref.ClaimID))

		w.do(w.owner.ID, "message.create", M{"task": "SVA-1", "body": "@alpha again"})
		c = w.claim(comp)
		k.pass(time.Minute + time.Second)
		if _, err := w.asRun(alpha, c.Run.ID, "message.create", M{"task": "SVA-1", "body": "Late."}); err == nil {
			t.Fatal("a claim's token acted past the time it had to be prepared")
		}
		w.expire()
		if run := w.run(c.Run.ID); run.State != core.RunRequested || run.Attempt != 2 {
			t.Fatalf("a claim never prepared, after the clock: %+v", run)
		}
	})
}

// TestStopIsObeyed: once a person asks a running run to stop, the agents
// may still report on it (to stop the program in good order) but end it
// only stopped or failed, post no reply and start nothing after it (a
// usage limit is no reason to go on); past two minutes after the ask its
// transcript and its end are a lost claim and the clock ends the run
// stopped, not confirmed; an end the holder says after that changes
// nothing.
func TestStopIsObeyed(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		comp := w.ready("SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(comp)
		w.accept(comp, c)
		w.do(w.owner.ID, "run.stop", M{"id": c.Run.ID})
		err := w.endRun(c, engine.RunEnd{State: core.RunDone, Final: "Done anyway."})
		if r, ok := seam.AsRefused(err); !ok || r.Reason != engine.ReasonStopRequested {
			t.Fatalf("a stopped run ended done: %v", err)
		}
		if err := w.endRun(c, engine.RunEnd{State: core.RunFailed, Reason: core.RunUsageLimit, Final: "Out of credit."}); err != nil {
			t.Fatal(err)
		}
		if runs := w.runsOf(alpha); len(runs) != 1 || runs[0].State != core.RunFailed {
			t.Fatalf("after a stop and a usage limit: %+v", runs)
		}
		for _, cm := range w.commentsOn(key) {
			if cm.RunID != "" {
				t.Fatalf("a stopped run replied: %+v", cm)
			}
		}

		// A stop the agents never confirm (the account's limit cleared
		// first).
		w.do(w.owner.ID, "message.create", M{"task": key, "body": "@alpha once more"})
		w.install("accounts", map[string]any{"held_until": nil, "held_reason": nil, "limit_streak": 0}, store.Eq("program", core.ProgramClaude))
		c = w.claim(comp)
		w.accept(comp, c)
		w.do(w.owner.ID, "run.stop", M{"id": c.Run.ID})
		k.pass(2 * time.Minute)
		// Past the two minutes, the transcript is a lost claim before the
		// clock comes.
		k.pass(30 * time.Second)
		_, err = w.write(comp, c, engine.TranscriptWrite{Stage: core.StageWorking})
		claimLost(t, err)
		claimLost(t, w.endRun(c, engine.RunEnd{State: core.RunStopped}))
		if r := w.run(c.Run.ID); r.State != core.RunRunning {
			t.Fatalf("an end past the stop window was applied: %+v", r)
		}
		before := w.run(c.Run.ID).UpdatedSeq
		w.expire()
		if r := w.run(c.Run.ID); r.State != core.RunStopped || r.StopConfirmed == nil || *r.StopConfirmed {
			t.Fatalf("a stop not confirmed in two minutes: %+v", r)
		}
		// Its program found gone after that end (as expire has it), the feed tells it too: pages stop saying it may
		// hold up new work.
		var told []core.Event
		if err := w.db().List(w.ctx(), &told, store.Q{Where: []store.Cond{store.Eq("entity_id", c.Run.ID), store.Eq("type", "run.updated"), store.Gt("seq", before)}, Order: "seq"}); err != nil {
			t.Fatal(err)
		}
		if r := w.run(c.Run.ID); r.ReapedAt == 0 || len(told) != 2 || r.UpdatedSeq != told[1].Seq {
			t.Fatalf("after its program was found gone: %+v, told %+v", r, told)
		}
		if data, _ := told[1].Payload(); data.Changes["reaped_at"].To == nil {
			t.Fatalf("what the feed tells of it: %+v", data)
		}
		claimLost(t, w.endRun(c, engine.RunEnd{State: core.RunStopped}))
		if r := w.run(c.Run.ID); r.State != core.RunStopped || *r.StopConfirmed {
			t.Fatalf("an end said after the clock ended the run: %+v", r)
		}
	})
}

// commentsOn is a task's comments.
func (w *world) commentsOn(key string) []core.Message {
	w.t.Helper()
	var cms []core.Message
	if err := w.db().List(w.ctx(), &cms, store.Where(store.Eq("thread_id", w.work(key).ThreadID))); err != nil {
		w.t.Fatal(err)
	}
	return cms
}

// TestAClaimFindsItsRunBehindOthers: the agents, with a source for one
// project, find a run there behind 210 older runs in a project with no
// source: each grant looks at a page of the queue, the next going on where
// it stopped, so a few grants in a row find it.
func TestAClaimFindsItsRunBehindOthers(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		w.agent("alpha")
		for range 210 {
			k.pass(time.Millisecond)
			w.do(w.owner.ID, "task.create", M{"project": "OPS", "title": "Older", "assignee": "@alpha"})
		}
		k.pass(time.Millisecond)
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		w.ready("SVA")
		var c *claimed
		for range 12 {
			if c, _ = w.grant(); c != nil {
				break
			}
		}
		if c == nil {
			t.Fatal("twelve grants did not find the run")
		}
		if c.Owner().Key != key {
			t.Fatalf("claimed %s, want %s", c.Owner().Key, key)
		}
	})
}

// TestAReportIDIsItsRunsAndClaims: a report's id, reused for the same
// report on another run, is refused, not answered as done.
func TestAReportIDIsItsRunsAndClaims(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		w.agent("beta")
		comp, comp2 := w.ready("SVA"), host{}
		w.worktrees(comp, "SVA") // two tasks side by side
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Rotate the keys", "assignee": "@beta"})
		one, two := w.claim(comp), w.claim(comp2)
		r := w.agents()
		w.ok("one launched", errors.Join(r.Preparing(one.Ref), r.Launched(one.Ref)))
		w.ok("two launched", errors.Join(r.Preparing(two.Ref), r.Launched(two.Ref)))
		accept := seam.Accepted{ID: id.New(), ProgramSession: id.New(), SessionGen: one.Session.Generation}
		if _, err := r.Accept(one.Ref, accept); err != nil {
			t.Fatal(err)
		}
		accept.SessionGen = two.Session.Generation
		if _, err := r.Accept(two.Ref, accept); err == nil {
			t.Fatalf("a report id of one run was answered as done on another")
		}
	})
}

// TestARunKeepsNoToken: a token the program printed is blanked in the
// summary and the reply.
func TestARunKeepsNoToken(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp := w.ready("SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(comp)
		w.accept(comp, c)
		printed := "export QUADIT_TOKEN=" + c.Token
		w.finish2(comp, c, "Drawn. "+printed)
		r := w.run(c.Run.ID)
		if strings.Contains(r.Summary, c.Token) || !strings.Contains(r.Summary, "qd_[hidden]") {
			t.Errorf("a token in the summary was kept")
		}
		for _, cm := range w.commentsOn(key) {
			if strings.Contains(cm.Body, c.Token) {
				t.Errorf("a token was posted in the reply")
			}
		}
	})
}

// TestATokenAcrossTheCutIsBlanked: a last message too long to keep whole
// is blanked before it is cut, so a token across the cut leaves none of
// its characters in the reply.
func TestATokenAcrossTheCutIsBlanked(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp := w.ready("SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(comp)
		w.accept(comp, c)
		w.finish2(comp, c, strings.Repeat("a", 64<<10-51)+c.Token)
		replied := false
		for _, cm := range w.commentsOn(key) {
			if cm.RunID == c.Run.ID {
				replied = true
				if strings.Contains(cm.Body, c.Token[:40]) {
					t.Errorf("a token across the cut was posted in part")
				}
			}
		}
		if !replied {
			t.Fatal("no reply")
		}
	})
}

// TestAnOpenRunKeepsItsReportRecords: the records of an open run's reports
// are kept however old, so that a report sent again a day later is still
// answered and not applied twice.
func TestAnOpenRunKeepsItsReportRecords(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp := w.ready("SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(comp)
		r := w.agents()
		w.ok("launched", errors.Join(r.Preparing(c.Ref), r.Launched(c.Ref)))
		accept := seam.Accepted{ID: id.New(), ProgramSession: id.New(), SessionGen: c.Session.Generation}
		if _, err := r.Accept(c.Ref, accept); err != nil {
			t.Fatal(err)
		}
		k.pass(25 * time.Hour)
		if err := w.e.PruneRunRecords(w.ctx()); err != nil {
			t.Fatal(err)
		}
		// Applied again, it would be refused: the run is no longer claimed.
		if _, err := r.Accept(c.Ref, accept); err != nil {
			t.Fatalf("a day-old report sent again: %v", err)
		}
	})
}

// TestAnEndedRunLeavesNothingBehind: once a run has ended its token goes,
// and the records of its reports a day later; purging its task takes both.
func TestAnEndedRunLeavesNothingBehind(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp := w.ready("SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(comp)
		w.finish(comp, c, "Drawn.")
		left := func() (tokens, records int) {
			t.Helper()
			n, err := w.db().Count(w.ctx(), "api_tokens", store.Eq("run_id", c.Run.ID))
			if err != nil {
				t.Fatal(err)
			}
			m, err := w.db().Count(w.ctx(), "changes", store.Eq("ref", c.Run.ID))
			if err != nil {
				t.Fatal(err)
			}
			return n, m
		}
		if err := w.e.PruneRunRecords(w.ctx()); err != nil {
			t.Fatal(err)
		}
		if tokens, records := left(); tokens != 0 || records == 0 {
			t.Fatalf("just after the end: %d tokens, %d records", tokens, records)
		}
		k.pass(25 * time.Hour)
		if err := w.e.PruneRunRecords(w.ctx()); err != nil {
			t.Fatal(err)
		}
		if _, records := left(); records != 0 {
			t.Fatalf("a day after the end: %d records", records)
		}

		w.do(w.owner.ID, "message.create", M{"task": key, "body": "@alpha again"})
		c = w.claim(comp)
		w.finish(comp, c, "Again.")
		w.do(w.owner.ID, "task.delete", M{"id": key})
		k.pass(31 * 24 * time.Hour)
		if _, _, err := w.e.PurgeTrash(w.ctx(), 30*24*time.Hour); err != nil {
			t.Fatal(err)
		}
		if tokens, records := left(); tokens+records != 0 {
			t.Fatalf("after its task was purged: %d tokens, %d records", tokens, records)
		}
	})
}

// TestAClaimThatLapsedAfterItsRunBegunIsNotAskedAgain: a claimed run whose
// claim lapses after its program made changes with its token, or after its
// program was launched, ends failed, interrupted, saying it had begun: no
// launched run goes back to requested (H5).
func TestAClaimThatLapsedAfterItsRunBegunIsNotAskedAgain(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		comp := w.ready("SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key

		c := w.claim(comp)
		if _, err := w.asRun(alpha, c.Run.ID, "message.create", M{"task": key, "body": "Starting on it."}); err != nil {
			t.Fatal(err)
		}
		k.pass(11 * time.Minute)
		if err := w.e.ExpireAndReap(w.ctx()); err != nil {
			t.Fatal(err)
		}
		r := w.run(c.Run.ID)
		if r.State != core.RunFailed || r.Reason != core.RunInterrupted || !strings.Contains(r.Summary, "had begun") || r.Attempt != 1 {
			t.Fatalf("a lapse after changes: %+v", r)
		}

		w.do(w.owner.ID, "message.create", M{"task": key, "body": "@alpha again"})
		c = w.claim(comp)
		if _, err := w.db().Update(w.ctx(), "runs", map[string]any{"preparing_at": w.e.Now(), "launched_at": w.e.Now()}, store.Eq("id", c.Run.ID)); err != nil {
			t.Fatal(err)
		}
		k.pass(11 * time.Minute)
		if err := w.e.ExpireAndReap(w.ctx()); err != nil {
			t.Fatal(err)
		}
		if r := w.run(c.Run.ID); r.State != core.RunFailed || r.Reason != core.RunInterrupted || !strings.Contains(r.Summary, "had begun") {
			t.Fatalf("a lapse after the launch: %+v", r)
		}
	})
}

// TestAClaimCarriesABoundedNumberOfItemsEachCut: a claim carries the
// cause and the latest items, at most a hundred, with a count of those
// left out, and each item's text cut.
func TestAClaimCarriesABoundedNumberOfItemsEachCut(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp := w.ready("SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		for i := range 120 {
			w.do(w.owner.ID, "message.create", M{"task": key, "body": "@alpha and this too, " + strconv.Itoa(i)})
		}
		long := "@alpha " + strings.Repeat("long ", 4000) // 20 KiB
		w.do(w.owner.ID, "message.create", M{"task": key, "body": long})
		c := w.claim(comp)
		last := c.Items[len(c.Items)-1]
		if len(c.Items) != 100 || c.ItemsLeft != 22 || c.Items[0].Type != core.NoteAssigned || !strings.HasSuffix(c.Items[len(c.Items)-2].Text, ", 119") {
			t.Fatalf("%d items, %d left out, the first %+v", len(c.Items), c.ItemsLeft, c.Items[0])
		}
		kept, line, cut := strings.Cut(last.Text, "\n\n(Cut here: the comment is longer. Read it whole on "+key+".)")
		if !cut || line != "" || len(kept) != 16<<10 || !strings.HasPrefix(long, kept) {
			t.Fatalf("the long comment is handed as %d bytes, cut %v: %q", len(last.Text), cut, last.Text[len(last.Text)-80:])
		}
	})
}

// TestARunIsHandedTheCommentAsItIsWhenItIsClaimed: a comment waiting for a
// run is handed whole, Markdown as written and as edited while it waited,
// not its inbox snippet; one deleted while it waited asks nothing and is
// not handed.
func TestARunIsHandedTheCommentAsItIsWhenItIsClaimed(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		comp := w.ready("SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		first := w.claim(comp)
		body := "Make it **bigger**:\n\n- a sword\n- a shield\n\n" + strings.Repeat("And red. ", 60)
		edited := w.do(w.owner.ID, "message.create", M{"task": key, "body": "draft"}).Ref
		w.do(w.owner.ID, "message.update", M{"id": edited, "body": body})
		gone := w.do(w.owner.ID, "message.create", M{"task": key, "body": "Never mind this one."}).Ref
		w.do(w.owner.ID, "message.delete", M{"id": gone})
		w.finish(comp, first, "Drawn.")

		next := w.claim(comp)
		if len(next.Items) != 1 || next.Items[0].Text != body {
			t.Fatalf("the run is handed %+v", next.Items)
		}
		var deleted []core.Notification
		for _, n := range w.inbox(alpha) {
			if n.EntityID == gone {
				deleted = append(deleted, n)
			}
		}
		if len(deleted) != 1 || deleted[0].RunID != first.Run.ID {
			t.Fatalf("the deleted comment's item was not settled by the run that ended: %+v", deleted)
		}
	})
}
