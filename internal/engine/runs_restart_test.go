package engine_test

import (
	"slices"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// quit is Quadit quit in order while g works: the runner is told to stop,
// ends g's run and reaps it, and a new process takes the hold.
func (sw *seamWorld) quit(g *seam.Grant) {
	sw.t.Helper()
	stopped := make(chan struct{})
	close(stopped)
	sw.r.Stopping = stopped
	sw.finished(g, seam.Ended{State: core.RunFailed, Reason: core.RunInterrupted, Final: "Halfway."})
	sw.take()
	sw.ok("settle", sw.r.Settle(sw.fence()))
}

// crash is Quadit gone with no word while g works: a new process takes the
// hold, settles what it finds and reaps it.
func (sw *seamWorld) crash(g *seam.Grant) {
	sw.t.Helper()
	sw.take()
	sw.ok("settle", sw.r.Settle(sw.fence()))
	sw.ok("reaped", sw.r.Reaped(sw.fence(), g.Ref.ClaimID))
}

// eachCut runs fn for both ways Quadit stops under a run, quit in order
// and crashed.
func eachCut(t *testing.T, fn func(t *testing.T, sw *seamWorld, cut func(*seam.Grant))) {
	t.Helper()
	for name, cut := range map[string]func(*seamWorld, *seam.Grant){"quit": (*seamWorld).quit, "crash": (*seamWorld).crash} {
		t.Run(name, func(t *testing.T) {
			testdb.Each(t, func(t *testing.T, st store.Store) {
				sw := held(t, st, "SVA")
				fn(t, sw, func(g *seam.Grant) { cut(sw, g) })
			})
		})
	}
}

// begins takes g through its launch to the accept, in the session it was
// granted.
func (sw *seamWorld) begins(g *seam.Grant) {
	sw.t.Helper()
	(&chatWorld{seamWorld: sw}).begin(g)
}

// setContinues is an install admin's switch of what goes on by itself.
func (sw *seamWorld) setContinues(on bool) {
	sw.t.Helper()
	sw.ok("the setting", sw.e.SetAgents(sw.ctx(), sw.owner.ID, engine.AgentsChange{ContinueInterrupted: &on}))
}

// waits checks that run waits for the owner: nothing is open after it, and
// one item in their inbox says so.
func (sw *seamWorld) waits(run string) {
	sw.t.Helper()
	sw.noGrant()
	if n := sw.rows("notifications", store.Eq("type", core.NoteInterrupted), store.Eq("user_id", sw.owner.ID), store.Eq("entity_id", run), store.Null("archived_at")); n != 1 {
		sw.t.Fatalf("%d items say the work waits, want 1", n)
	}
}

// waitsNoMore checks that nothing in the inbox says that work waits.
func (sw *seamWorld) waitsNoMore() {
	sw.t.Helper()
	if n := sw.rows("notifications", store.Eq("type", core.NoteInterrupted), store.Null("archived_at")); n != 0 {
		sw.t.Fatalf("%d items say that work waits", n)
	}
}

// TestWorkCutShortGoesOnInItsSession: what an agent worked on when Quadit
// was quit or crashed goes on once it runs again, in the same session, for
// the same person, told that it was cut short; nobody is asked anything.
func TestWorkCutShortGoesOnInItsSession(t *testing.T) {
	t.Parallel()
	eachCut(t, func(t *testing.T, sw *seamWorld, cut func(*seam.Grant)) {
		g, _ := sw.atWork()
		before := sw.run(g.Ref.Run)
		cut(g)
		if r := sw.run(g.Ref.Run); r.State != core.RunFailed || r.Reason != core.RunInterrupted {
			t.Fatalf("the run cut short: %s %s", r.State, r.Reason)
		}
		next := sw.grant()
		r := sw.run(next.Ref.Run)
		if r.ContinuesRun != before.ID || r.Line != core.LineOf(before) || r.Restarts != 1 || r.AskedBy != sw.owner.ID || r.SessionID != before.SessionID {
			t.Fatalf("the run that goes on: %+v", r)
		}
		if !next.Session.Resume || !next.Interrupted || len(next.Items) != 0 {
			t.Fatalf("its grant: resume %v, interrupted %v, items %v", next.Session.Resume, next.Interrupted, texts(next.Items))
		}
		if n := sw.rows("notifications", store.Eq("type", core.NoteInterrupted)); n != 0 {
			t.Fatalf("%d items about work that goes on", n)
		}
		sw.begins(next)
		sw.finished(next, seam.Ended{State: core.RunDone, Final: "Drawn."})
		sw.noGrant()
	})
}

// TestWhatIsWrittenMeanwhileReachesTheWorkThatGoesOn: a message that came
// before the cut and was not taken is carried by the run that goes on.
func TestWhatIsWrittenMeanwhileReachesTheWorkThatGoesOn(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		g, key := sw.atWork()
		sw.say(key, "In red.")
		sw.quit(g)
		sw.say(key, "And large.")
		next := sw.grant()
		if got := texts(next.Items); !slices.Equal(got, []string{"In red.", "And large."}) || !next.Session.Resume {
			t.Fatalf("carried %q, resumed %v", got, next.Session.Resume)
		}
	})
}

// TestWorkCutBeforeItsProgramBeganIsAskedOnce: a run launched whose
// program had not taken its prompt is asked again as it was, not continued.
func TestWorkCutBeforeItsProgramBeganIsAskedOnce(t *testing.T) {
	t.Parallel()
	eachCut(t, func(t *testing.T, sw *seamWorld, cut func(*seam.Grant)) {
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha", "message": "Draw it."})
		g := sw.grant()
		sw.ok("preparing", sw.r.Preparing(g.Ref))
		sw.ok("launched", sw.r.Launched(g.Ref))
		cut(g)
		next := sw.grant()
		if r := sw.run(next.Ref.Run); r.ContinuesRun != "" || r.CauseSeq != sw.run(g.Ref.Run).CauseSeq || r.Restarts != 1 {
			t.Fatalf("asked again: %+v", r)
		}
		if got := texts(next.Items); !slices.Equal(got, []string{"Draw it."}) {
			t.Fatalf("asked %q", got)
		}
		sw.begins(next)
		sw.finished(next, seam.Ended{State: core.RunDone})
		sw.noGrant()
	})
}

// TestWorkCutShortAgainAtOnceWaits: work that went on by itself and is cut
// short before it had five minutes waits for its person, as does work cut
// short too many times in a row; Continue starts the count again.
func TestWorkCutShortAgainAtOnceWaits(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		g, _ := sw.atWork()
		sw.quit(g)
		again := sw.grant()
		sw.begins(again)
		sw.k.pass(4 * time.Minute)
		sw.quit(again)
		sw.waits(again.Ref.Run)

		sw.do(sw.owner.ID, "run.retry", M{"id": again.Ref.Run})
		sw.waitsNoMore()
		g = sw.grant()
		if r := sw.run(g.Ref.Run); r.ContinuesRun != again.Ref.Run || r.Restarts != 0 || !g.Session.Resume || !g.Interrupted {
			t.Fatalf("continued by its person: %+v, resume %v", r, g.Session.Resume)
		}
		for i := range 5 {
			sw.begins(g)
			sw.k.pass(5 * time.Minute)
			sw.quit(g)
			g = sw.grant()
			if r := sw.run(g.Ref.Run); r.Restarts != i+1 {
				t.Fatalf("gone on %d times: %d", i+1, r.Restarts)
			}
		}
		sw.begins(g)
		sw.k.pass(5 * time.Minute)
		sw.quit(g)
		sw.waits(g.Ref.Run)
	})
}

// TestACrashCountsTheWorkNotTheTimeAway: a crash soon after the work went
// on is one, however long Quadit was away before it ran again.
func TestACrashCountsTheWorkNotTheTimeAway(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		g, _ := sw.atWork()
		sw.crash(g)
		again := sw.grant()
		sw.begins(again)
		sw.k.pass(8 * time.Hour)
		sw.crash(again)
		sw.waits(again.Ref.Run)
	})
}

// TestNothingWaitsForAProgramThatCrashed: the mark of the session's file,
// left by the run before the one that crashed, is no longer looked at.
func TestNothingWaitsForAProgramThatCrashed(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		g, key := sw.atWork()
		sw.finished(g, seam.Ended{State: core.RunDone, Mark: &wire.SessionMark{MTime: 5, Size: 7}})
		sw.say(key, "In red.")
		g = sw.grant()
		if g.Session.Mark == nil {
			t.Fatal("the session's mark was not handed")
		}
		sw.begins(g)
		sw.crash(g)
		if next := sw.grant(); next.Session.Mark != nil {
			t.Fatalf("it waits for a program that is gone: %+v", next.Session.Mark)
		}
	})
}

// TestTurnedOffWorkCutShortWaits: with the setting off, what was cut short
// waits and its person is told; Continue goes on with it in its session.
func TestTurnedOffWorkCutShortWaits(t *testing.T) {
	t.Parallel()
	eachCut(t, func(t *testing.T, sw *seamWorld, cut func(*seam.Grant)) {
		sw.setContinues(false)
		g, _ := sw.atWork()
		cut(g)
		sw.waits(g.Ref.Run)
		sw.do(sw.owner.ID, "run.retry", M{"id": g.Ref.Run})
		next := sw.grant()
		if r := sw.run(next.Ref.Run); r.ContinuesRun != g.Ref.Run || !next.Session.Resume || !next.Interrupted {
			t.Fatalf("continued: %+v, resume %v", r, next.Session.Resume)
		}
		sw.begins(next)
		sw.finished(next, seam.Ended{State: core.RunDone})
	})
}

// TestStoppedWorkNeverGoesOn: what a person asked to stop as Quadit
// stopped does not go on, and nobody is told that it waits.
func TestStoppedWorkNeverGoesOn(t *testing.T) {
	t.Parallel()
	eachCut(t, func(t *testing.T, sw *seamWorld, cut func(*seam.Grant)) {
		g, _ := sw.atWork()
		sw.do(sw.owner.ID, "run.stop", M{"id": g.Ref.Run})
		cut(g)
		sw.noGrant()
		if n := sw.rows("notifications", store.Eq("type", core.NoteInterrupted)); n != 0 {
			t.Fatalf("%d items about work a person stopped", n)
		}
	})
}

// TestWorkInterruptedWhileQuaditRunsWaits: a run lost while Quadit runs on
// is not a restart: it does not go on by itself.
func TestWorkInterruptedWhileQuaditRunsWaits(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		g, key := sw.atWork()
		sw.finished(g, seam.Ended{State: core.RunFailed, Reason: core.RunInterrupted})
		sw.waits(g.Ref.Run)
		sw.say(key, "In red.") // asked anew, it no longer waits
		sw.waitsNoMore()
	})
}

// TestASessionThatCannotBeResumedStartsAfreshWithTheAsk: work cut short
// whose session is given up goes on in a new one, with what it was asked.
func TestASessionThatCannotBeResumedStartsAfreshWithTheAsk(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sw.setContinues(false)
		g, key := sw.atWork()
		sw.quit(g)
		sw.do(sw.owner.ID, "session.fresh", M{"task": key, "agent": "@alpha"})
		sw.do(sw.owner.ID, "run.retry", M{"id": g.Ref.Run})
		next := sw.grant()
		if got := texts(next.Items); next.Session.Resume || !next.Interrupted || !slices.Equal(got, []string{"Draw it."}) {
			t.Fatalf("afresh: resume %v, interrupted %v, asked %q", next.Session.Resume, next.Interrupted, got)
		}
	})
}

// TestTheQuitQuestionKnowsWhatWouldWait: the runs that would wait for a
// person if Quadit stopped now are those the rule keeps from going on.
func TestTheQuitQuestionKnowsWhatWouldWait(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		wait := func(runs, wait int) {
			t.Helper()
			open, err := sw.e.OpenNow(sw.ctx())
			sw.ok("open now", err)
			if open.Runs != runs || open.Wait != wait {
				t.Fatalf("open %d, would wait %d; want %d, %d", open.Runs, open.Wait, runs, wait)
			}
		}
		wait(0, 0)
		g, _ := sw.atWork()
		wait(1, 0)
		sw.setContinues(false)
		wait(1, 1)
		sw.setContinues(true)
		sw.quit(g)
		again := sw.grant()
		wait(1, 0) // not launched: it goes back to the queue
		sw.begins(again)
		wait(1, 1)
		sw.k.pass(5 * time.Minute)
		wait(1, 0)
	})
}

// TestWorkNotLaunchedYetStartsLater: a run whose program was not launched
// only starts later, whatever the setting, and that is no restart of it.
func TestWorkNotLaunchedYetStartsLater(t *testing.T) {
	t.Parallel()
	eachCut(t, func(t *testing.T, sw *seamWorld, cut func(*seam.Grant)) {
		sw.setContinues(false)
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha", "message": "Draw it."})
		g := sw.grant()
		sw.ok("preparing", sw.r.Preparing(g.Ref))
		cut(g)
		next := sw.grant()
		if got := texts(next.Items); !slices.Equal(got, []string{"Draw it."}) || sw.run(next.Ref.Run).Restarts != 0 {
			t.Fatalf("asked %q, %d restarts", got, sw.run(next.Ref.Run).Restarts)
		}
		sw.waitsNoMore()
	})
}

// TestTheTimeToGetReadyIsNotWork: the five minutes count from when the
// program took its prompt, not from when it was got ready.
func TestTheTimeToGetReadyIsNotWork(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		g, _ := sw.atWork()
		sw.quit(g)
		again := sw.grant()
		sw.k.pass(time.Minute)
		sw.begins(again)
		sw.k.pass(4*time.Minute + 30*time.Second)
		sw.quit(again)
		sw.waits(again.Ref.Run)
	})
}

// TestOutcomesDoNotStartWorkThatWaits: a chat run that an outcome started
// and that waits for its person is not started by the clock instead.
func TestOutcomesDoNotStartWorkThatWaits(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		cw := newChatWorld(t, st)
		cw.agent("beta")
		cw.write("Plan the boss.")
		g := cw.next("Plan the boss.")
		cw.begin(g)
		if _, err := cw.asRun(cw.run(g.Ref.Run).AgentID, g.Ref.Run, "task.create", M{"project": "SVA", "title": "The lights", "assignee": cw.owner.ID}); err != nil {
			t.Fatal(err)
		}
		cw.finished(g, seam.Ended{State: core.RunDone, Final: "The lights are yours."})
		cw.do(cw.owner.ID, "task.update", M{"id": "SVA-1", "status": "Done"})
		g = cw.grant()
		if len(g.Items) != 1 || g.Items[0].Type != core.NoteHandoff {
			t.Fatalf("the outcome started no run: %+v", g.Items)
		}
		cw.setContinues(false)
		cw.ok("preparing", cw.r.Preparing(g.Ref))
		cw.ok("launched", cw.r.Launched(g.Ref))
		cw.quit(g)
		cw.waits(g.Ref.Run)
		cw.ok("the clock", cw.e.ExpireRuns(cw.ctx()))
		cw.waits(g.Ref.Run)
		cw.do(cw.owner.ID, "run.retry", M{"id": g.Ref.Run})
		if next := cw.grant(); len(next.Items) != 1 || cw.run(next.Ref.Run).CauseSeq != cw.run(g.Ref.Run).CauseSeq {
			t.Fatalf("continued with %d items: %+v", len(next.Items), cw.run(next.Ref.Run))
		}
	})
}

// TestAnotherAgentTakesWhatWasCutShort: in a chat given to another agent,
// before the cut or after it, what was asked and not answered is asked of
// that agent, and nobody is told that it waits.
func TestAnotherAgentTakesWhatWasCutShort(t *testing.T) {
	t.Parallel()
	for _, when := range []string{"before the cut", "after it"} {
		t.Run(when, func(t *testing.T) {
			testdb.Each(t, func(t *testing.T, st store.Store) {
				cw := newChatWorld(t, st)
				beta := cw.agent("beta")
				cw.setContinues(false)
				cw.write("Plan the boss.")
				g := cw.next("Plan the boss.")
				cw.begin(g)
				give := func() { cw.do(cw.owner.ID, "chat.set_agent", M{"id": cw.chat, "agent": "@beta"}) }
				if when == "before the cut" {
					give()
					cw.quit(g)
				} else {
					cw.quit(g)
					cw.waits(g.Ref.Run)
					give()
				}
				next := cw.next("Plan the boss.")
				if r := cw.run(next.Ref.Run); r.AgentID != beta {
					t.Fatalf("answered by %s", r.AgentID)
				}
				cw.waitsNoMore()
			})
		})
	}
}

// TestAFreshStartEndsTheWait: once a chat's context starts afresh, nothing
// asked before waits for its person.
func TestAFreshStartEndsTheWait(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		cw := newChatWorld(t, st)
		cw.setContinues(false)
		cw.write("Plan the boss.")
		g := cw.next("Plan the boss.")
		cw.begin(g)
		cw.quit(g)
		cw.waits(g.Ref.Run)
		cw.do(cw.owner.ID, "chat.reset", M{"id": cw.chat})
		cw.waitsNoMore()
	})
}

// TestAnotherPersonsMessageTakesUpWorkCutShort: a message of someone else
// that waited as the work was cut short starts the agent's next run, which
// is told to finish that work too: nobody has to say Continue.
func TestAnotherPersonsMessageTakesUpWorkCutShort(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sw.setContinues(false)
		mia := sw.person("mia")
		g, key := sw.atWork()
		sw.do(mia, "message.create", M{"task": key, "body": "@alpha in red."})
		sw.quit(g)
		next := sw.grant()
		if r := sw.run(next.Ref.Run); r.AskedBy != mia || !next.Session.Resume || !next.Interrupted || len(next.Items) != 1 {
			t.Fatalf("the next run: %+v, resume %v, interrupted %v", r, next.Session.Resume, next.Interrupted)
		}
		sw.waitsNoMore()
	})
}

// TestTheQuitQuestionLeavesOutWhatWasStopped: a run asked to stop neither
// goes on nor waits.
func TestTheQuitQuestionLeavesOutWhatWasStopped(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		g, _ := sw.atWork()
		sw.do(sw.owner.ID, "run.stop", M{"id": g.Ref.Run})
		open, err := sw.e.OpenNow(sw.ctx())
		sw.ok("open now", err)
		if open.Runs != 1 || open.GoOn != 0 || open.Wait != 0 {
			t.Fatalf("%+v", open)
		}
	})
}
