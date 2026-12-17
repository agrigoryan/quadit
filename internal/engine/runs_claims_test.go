package engine_test

// Claims and reports: one computer per run, a claim held only while it is
// renewed and only so long before the program takes the prompt, Stop
// obeyed, and each report applied once, under its own claim.

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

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
			t.Fatalf("the second claim: %s", seen(second))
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
		// interrupted; what it carried stays with it: the comment, and the
		// assignment the run that failed unstarted gave back.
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
		if r := w.run(run.Run.ID); r.State != core.RunFailed || r.Reason != core.RunInterrupted || len(w.itemsOn(r.ID)) != 2 {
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

// expire runs the server's clock once.
func (w *world) expire() {
	w.t.Helper()
	if err := w.e.ExpireRuns(w.ctx()); err != nil {
		w.t.Fatal(err)
	}
}

// accept says the program took the run's prompt.
func (w *world) accept(r core.Runner, c *engine.Claim) {
	w.t.Helper()
	if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(r, c), id.New(), false); err != nil {
		w.t.Fatal(err)
	}
}

// renew renews a claim, failing the test when it is refused.
func (w *world) renew(r core.Runner, c *engine.Claim) {
	w.t.Helper()
	if _, err := w.e.RenewRun(w.ctx(), w.ws.ID, report(r, c)); err != nil {
		w.t.Fatal(err)
	}
}

// TestAClaimPastItsTimeIsLost: a claim not renewed in time is lost the
// moment its time is past, before the clock has gone round: renewing,
// accepting and reporting under it are refused. A running run whose claim
// lapsed is waited for a while (see ExpireRuns) but takes no report.
func TestAClaimPastItsTimeIsLost(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(comp)
		k.pass(46 * time.Second)
		_, err := w.e.RenewRun(w.ctx(), w.ws.ID, report(comp, c))
		claimLost(t, err)
		claimLost(t, w.e.AcceptRun(w.ctx(), w.ws.ID, report(comp, c), id.New(), false))

		// Running, its claim lapses: no report is taken in the wait.
		w.expire()
		w.online(comp)
		c = w.claim(comp)
		w.accept(comp, c)
		k.pass(46 * time.Second)
		claimLost(t, w.e.RunSteps(w.ctx(), w.ws.ID, report(comp, c), []json.RawMessage{json.RawMessage(`{"text":"late"}`)}))
		claimLost(t, w.e.EndRun(w.ctx(), w.ws.ID, report(comp, c), engine.RunEnd{State: core.RunDone, Final: "late"}))
	})
}

// TestAClaimMustBeTakenUpInTime: a computer that claims a run and renews
// its claim, but whose program never takes the prompt, loses it ten
// minutes after the claim: renewing does not stretch that. The clock puts
// the run back, one attempt spent.
func TestAClaimMustBeTakenUpInTime(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(comp)
		for range 20 {
			k.pass(30 * time.Second)
			w.renew(comp, c)
		}
		k.pass(30 * time.Second)
		_, err := w.e.RenewRun(w.ctx(), w.ws.ID, report(comp, c))
		claimLost(t, err)
		// Its token knows the same deadline.
		if _, err := w.asRun(alpha, c.Run.ID, "comment.create", M{"task": "SVA-1", "body": "Late."}); err == nil {
			t.Fatal("a claim's token acted past the time its program had to take the prompt")
		}
		w.expire()
		if r := w.run(c.Run.ID); r.State != core.RunRequested || r.Attempt != 2 {
			t.Fatalf("a claim never taken up, after the clock: %+v", r)
		}
	})
}

// TestStopIsObeyed: once a person asks a running run to stop, its computer
// may still renew (to stop the program in good order) but adds no steps,
// ends it only stopped or failed, posts no reply and starts nothing after
// it (a usage limit is no reason to go on); past two minutes after the
// ask every report is a lost claim, and the clock ends the run stopped.
func TestStopIsObeyed(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(comp)
		w.accept(comp, c)
		w.do(w.owner.ID, "run.stop", M{"id": c.Run.ID})
		w.renew(comp, c)
		err := w.e.RunSteps(w.ctx(), w.ws.ID, report(comp, c), []json.RawMessage{json.RawMessage(`{"text":"still going"}`)})
		if ee := (*engine.Error)(nil); !errors.As(err, &ee) || ee.Reason != engine.ReasonStopRequested {
			t.Fatalf("steps after a stop: %v", err)
		}
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(comp, c), engine.RunEnd{State: core.RunDone, Final: "Done anyway."}); err == nil {
			t.Fatalf("a stopped run ended done")
		}
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(comp, c), engine.RunEnd{State: core.RunFailed, Reason: core.RunUsageLimit, Final: "Out of credit."}); err != nil {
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

		// A stop the computer never confirms.
		w.do(w.owner.ID, "comment.create", M{"task": key, "body": "@alpha once more"})
		comp = w.computer(w.owner.ID, "SVA") // the first one's account waits for its limit to reset
		c = w.claim(comp)
		w.accept(comp, c)
		w.do(w.owner.ID, "run.stop", M{"id": c.Run.ID})
		for range 4 {
			k.pass(30 * time.Second)
			w.renew(comp, c)
		}
		// Past the two minutes, the claim is lost before the clock comes:
		// neither a renewal nor an end is taken.
		k.pass(30 * time.Second)
		_, err = w.e.RenewRun(w.ctx(), w.ws.ID, report(comp, c))
		claimLost(t, err)
		claimLost(t, w.e.EndRun(w.ctx(), w.ws.ID, report(comp, c), engine.RunEnd{State: core.RunFailed, Reason: core.RunProgramError}))
		claimLost(t, w.e.EndRun(w.ctx(), w.ws.ID, report(comp, c), engine.RunEnd{State: core.RunStopped}))
		w.expire()
		if r := w.run(c.Run.ID); r.State != core.RunStopped {
			t.Fatalf("a stop not confirmed in two minutes: %+v", r)
		}
		_, err = w.e.RenewRun(w.ctx(), w.ws.ID, report(comp, c))
		claimLost(t, err)
	})
}

// commentsOn is a task's comments.
func (w *world) commentsOn(key string) []core.Comment {
	w.t.Helper()
	var cms []core.Comment
	if err := w.db().List(w.ctx(), &cms, store.Where(store.Eq("task_id", w.task(key).ID))); err != nil {
		w.t.Fatal(err)
	}
	return cms
}

// TestOneFolderRunsOneProgram: a computer whose folder serves two projects
// runs one program in it at a time, however many it may run at once.
func TestOneFolderRunsOneProgram(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		w.agent("alpha")
		w.agent("beta")
		comp := w.computer(w.owner.ID, "SVA", "OPS")
		if _, err := w.db().Update(w.ctx(), "runner_folders", map[string]any{"label": "~/game"}, store.Eq("runner_id", comp.ID)); err != nil {
			t.Fatal(err)
		}
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		w.do(w.owner.ID, "task.create", M{"project": "OPS", "title": "Rotate the keys", "assignee": "@beta"})
		w.claim(comp)
		w.noClaim(comp)
	})
}

// TestAComputerFindsItsRunBehindOthers: a computer with a folder for one
// project finds its owner's run there behind as many of the owner's older
// runs in a project it has no folder for as a claim looks at.
func TestAComputerFindsItsRunBehindOthers(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		w.agent("alpha")
		changes := make([]engine.Change, 0, 210)
		for range 210 {
			raw, _ := json.Marshal(M{"project": "OPS", "title": "Older", "assignee": "@alpha"})
			changes = append(changes, engine.Change{ID: id.New(), Type: "task.create", Args: raw})
		}
		w.batch(w.owner.ID, changes...)
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(w.computer(w.owner.ID, "SVA"))
		if c.Task.Key != key {
			t.Fatalf("claimed %s, want %s", c.Task.Key, key)
		}
	})
}

// TestAReportIDIsItsRunsAndClaims: a report's id, reused for the same
// report on another run, is refused, not answered as done; and a report
// sent again from a computer that no longer stands is refused as any
// report of it would be.
func TestAReportIDIsItsRunsAndClaims(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		w.agent("beta")
		comp, comp2 := w.computer(w.owner.ID, "SVA"), w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Rotate the keys", "assignee": "@beta"})
		one, two := w.claim(comp), w.claim(comp2)
		step := []json.RawMessage{json.RawMessage(`{"text":"read the brief"}`)}
		rep := report(comp, one)
		if err := w.e.RunSteps(w.ctx(), w.ws.ID, rep, step); err != nil {
			t.Fatal(err)
		}
		other := report(comp2, two)
		other.ID = rep.ID
		if err := w.e.RunSteps(w.ctx(), w.ws.ID, other, step); err == nil {
			t.Fatalf("a report id of one run was answered as done on another")
		}
		gone := errors.New("this computer was removed")
		rep.Stands = func(store.Tx) error { return gone }
		if err := w.e.RunSteps(w.ctx(), w.ws.ID, rep, step); !errors.Is(err, gone) {
			t.Fatalf("a report sent again by a computer that is gone: %v", err)
		}
	})
}

// TestARunKeepsNoTokenAndNoMoreThanItsBounds: a token the program printed
// is blanked in the steps, the summary and the reply; a step's tool is cut
// to 64 characters and its time kept between the epoch and a little past
// now.
func TestARunKeepsNoTokenAndNoMoreThanItsBounds(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(comp)
		w.accept(comp, c)
		printed := "export QUADIT_TOKEN=" + c.Token
		steps := []json.RawMessage{
			json.RawMessage(`{"tool":"Bash","text":` + strconv.Quote(printed) + `}`),
			json.RawMessage(`{"tool":"` + strings.Repeat("x", 500) + `","at":` + strconv.FormatInt(w.e.Now()+10*24*3600_000, 10) + `}`),
			json.RawMessage(`{"text":"before time","at":-5}`),
		}
		if err := w.e.RunSteps(w.ctx(), w.ws.ID, report(comp, c), steps); err != nil {
			t.Fatal(err)
		}
		w.finish2(comp, c, "Drawn. "+printed)
		r := w.run(c.Run.ID)
		var kept []struct {
			Tool, Text string
			At         int64
		}
		if err := json.Unmarshal(r.Steps, &kept); err != nil {
			t.Fatal(err)
		}
		now := w.e.Now()
		if strings.Contains(string(r.Steps), c.Token) || !strings.Contains(kept[0].Text, "qd_[hidden]") {
			t.Errorf("a token in a step was kept")
		}
		if len([]rune(kept[1].Tool)) > 64 || kept[1].At > now+3600_000 || kept[2].At < 0 {
			t.Errorf("a step out of bounds: tool of %d characters, at %d and %d", len([]rune(kept[1].Tool)), kept[1].At, kept[2].At)
		}
		if strings.Contains(r.Summary, c.Token) {
			t.Errorf("a token in the summary was kept")
		}
		for _, cm := range w.commentsOn(key) {
			if strings.Contains(cm.Body, c.Token) {
				t.Errorf("a token was posted in the reply")
			}
		}
	})
}

// TestAStepsReportSentAgainIsTheSame: a steps report whose time is out of
// bounds, sent again later with the same id, is the same report: answered,
// not refused, and applied once.
func TestAStepsReportSentAgainIsTheSame(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(comp)
		w.accept(comp, c)
		rep := report(comp, c)
		steps := []json.RawMessage{json.RawMessage(`{"text":"before time","at":-5}`)}
		for range 2 {
			if err := w.e.RunSteps(w.ctx(), w.ws.ID, rep, steps); err != nil {
				t.Fatal(err)
			}
			k.pass(time.Second)
		}
		var kept []json.RawMessage
		if err := json.Unmarshal(w.run(c.Run.ID).Steps, &kept); err != nil || len(kept) != 1 {
			t.Fatalf("steps kept: %d, %v", len(kept), err)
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
		comp := w.computer(w.owner.ID, "SVA")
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
		comp := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(comp)
		w.accept(comp, c)
		rep := report(comp, c)
		steps := []json.RawMessage{json.RawMessage(`{"text":"sketching"}`)}
		if err := w.e.RunSteps(w.ctx(), w.ws.ID, rep, steps); err != nil {
			t.Fatal(err)
		}
		k.pass(25 * time.Hour)
		// A day of renewals, in one.
		if _, err := w.db().Update(w.ctx(), "runs", map[string]any{"claimed_until": w.e.Now() + 45_000}, store.Eq("id", c.Run.ID)); err != nil {
			t.Fatal(err)
		}
		if err := w.e.PruneRunRecords(w.ctx()); err != nil {
			t.Fatal(err)
		}
		if err := w.e.RunSteps(w.ctx(), w.ws.ID, rep, steps); err != nil {
			t.Fatal(err)
		}
		var kept []json.RawMessage
		if err := json.Unmarshal(w.run(c.Run.ID).Steps, &kept); err != nil || len(kept) != 1 {
			t.Fatalf("a day-old report sent again was applied again: %d steps, %v", len(kept), err)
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
		comp := w.computer(w.owner.ID, "SVA")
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

		w.do(w.owner.ID, "comment.create", M{"task": key, "body": "@alpha again"})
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
// claim lapses after its program made changes with its token ends failed,
// interrupted, saying it had begun; one that made none is asked again.
func TestAClaimThatLapsedAfterItsRunBegunIsNotAskedAgain(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key

		c := w.claim(comp)
		if _, err := w.asRun(alpha, c.Run.ID, "comment.create", M{"task": key, "body": "Starting on it."}); err != nil {
			t.Fatal(err)
		}
		k.pass(46 * time.Second)
		if err := w.e.ExpireRuns(w.ctx()); err != nil {
			t.Fatal(err)
		}
		r := w.run(c.Run.ID)
		if r.State != core.RunFailed || r.Reason != core.RunInterrupted || !strings.Contains(r.Summary, "had begun") || r.Attempt != 1 {
			t.Fatalf("a lapse after changes: %+v", r)
		}
	})
}

// TestAClaimedRunThatBegunIsNotAskedAgainWhenItsComputerIsRemoved: a
// claimed run whose program already made changes with its token ends
// failed, interrupted, saying it had begun, when its computer is removed,
// as when its claim lapses; one that made none goes back to the queue.
func TestAClaimedRunThatBegunIsNotAskedAgainWhenItsComputerIsRemoved(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		remove := func(comp core.Runner) {
			t.Helper()
			if err := w.st.Write(w.ctx(), w.ws.ID, func(tx store.Tx) error {
				return engine.EndComputerRuns(w.ctx(), tx, w.ws.ID, comp.ID, time.UnixMilli(w.e.Now()))
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := w.db().Update(w.ctx(), "runners", map[string]any{"removed_at": w.e.Now()}, store.Eq("id", comp.ID)); err != nil {
				t.Fatal(err)
			}
		}

		laptop := w.computer(w.owner.ID, "SVA")
		c := w.claim(laptop)
		remove(laptop)
		if r := w.run(c.Run.ID); r.State != core.RunRequested || r.Attempt != c.Run.Attempt {
			t.Fatalf("a run not begun, its computer removed: %+v", r)
		}

		desk := w.computer(w.owner.ID, "SVA")
		again := w.claim(desk)
		if again.Run.ID != c.Run.ID {
			t.Fatalf("claimed %s, not %s", again.Run.ID, c.Run.ID)
		}
		if _, err := w.asRun(alpha, again.Run.ID, "comment.create", M{"task": key, "body": "Starting on it."}); err != nil {
			t.Fatal(err)
		}
		remove(desk)
		if r := w.run(c.Run.ID); r.State != core.RunFailed || r.Reason != core.RunInterrupted || !strings.Contains(r.Summary, "had begun") {
			t.Fatalf("a run begun, its computer removed: %+v", r)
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
		comp := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		for i := range 120 {
			w.do(w.owner.ID, "comment.create", M{"task": key, "body": "@alpha and this too, " + strconv.Itoa(i)})
		}
		long := "@alpha " + strings.Repeat("long ", 4000) // 20 KiB
		w.do(w.owner.ID, "comment.create", M{"task": key, "body": long})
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
		comp := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		first := w.claim(comp)
		body := "Make it **bigger**:\n\n- a sword\n- a shield\n\n" + strings.Repeat("And red. ", 60)
		edited := w.do(w.owner.ID, "comment.create", M{"task": key, "body": "draft"}).Ref
		w.do(w.owner.ID, "comment.update", M{"id": edited, "body": body})
		gone := w.do(w.owner.ID, "comment.create", M{"task": key, "body": "Never mind this one."}).Ref
		w.do(w.owner.ID, "comment.delete", M{"id": gone})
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
