package engine_test

import (
	"slices"
	"strconv"
	"strings"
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

// improveScene is an improvement the owner asked of @alpha, whose project
// merges by itself.
type improveScene struct {
	*autoScene
	id string
}

func improveWorld(t *testing.T, st store.Store) *improveScene {
	t.Helper()
	sw := held(t, st, "SVA")
	sw.worktrees(host{}, "SVA")
	sw.install("project_sources", map[string]any{"checked_binding": sw.h.Binding(), "merge_policy": core.MergeAuto, "push_policy": core.PushNever},
		store.Eq("project_id", sw.projectID("SVA")))
	is := &improveScene{autoScene: &autoScene{seamWorld: sw}}
	res := is.do(is.owner.ID, "improve.start", M{"project": "SVA", "what": "Make the board open faster", "agent": "@alpha"})
	is.id, is.key = res.Ref, res.Key
	is.k.pass(engine.HoldQuiet + time.Second)
	return is
}

func (is *improveScene) now() core.Improvement {
	is.t.Helper()
	var imp core.Improvement
	is.ok("the improvement", is.db().Get(is.ctx(), &imp, store.Eq("id", is.id)))
	return imp
}

func (is *improveScene) tries() []core.Try {
	is.t.Helper()
	var tries []core.Try
	is.ok("the tries", is.db().List(is.ctx(), &tries, store.Q{Where: []store.Cond{store.Eq("improvement_id", is.id)}, Order: "n"}))
	return tries
}

// says has the agent of the run under way make a change.
func (is *improveScene) says(typ string, args M) error {
	_, err := is.asRun(is.run(is.g.Ref.Run).AgentID, is.g.Ref.Run, typ, args)
	return err
}

func (is *improveScene) agentID() string { return is.task(is.key).AssigneeID }

// ends ends the run under way, its worktree at head.
func (is *improveScene) ends(end seam.Ended) {
	is.t.Helper()
	end.ID, end.Tree, end.SessionGen = id.New(), &wire.Tree{Head: headH1}, is.g.Session.Generation
	is.ok("end", is.r.End(is.g.Ref, end))
	is.reaped()
	is.k.pass(time.Second)
}

// measures is the one measurement waiting, nil for none.
func (is *improveScene) measures() *seam.QueuedOp {
	is.t.Helper()
	ops := slices.DeleteFunc(is.pending().Operations, func(q seam.QueuedOp) bool { return q.Kind != seam.OpMeasure })
	if len(ops) == 0 {
		return nil
	}
	if len(ops) > 1 || ops[0].Measure == nil {
		is.t.Fatalf("measurements waiting: %+v", ops)
	}
	return &ops[0]
}

// measured has the runner carry out the measurement waiting, of the version
// at head: it ends outcome, with found.
func (is *improveScene) measured(head, outcome string, found seam.Measurement) seam.MeasureAsked {
	is.t.Helper()
	q := is.measures()
	if q == nil {
		is.t.Fatalf("nothing is to be measured: %+v, %+v", is.now(), is.tries())
	}
	is.ok("start", is.r.Start(is.fence(), seam.OpStart{ID: q.ID, Kind: seam.OpMeasure, Tree: q.Tree, Version: q.Version}))
	is.ok("saved", is.r.Step(is.fence(), q.ID, seam.StepNone, seam.StepSaved, seam.StepFacts{Saved: head}))
	is.ok("measured", is.r.Step(is.fence(), q.ID, seam.StepSaved, seam.StepMeasured, seam.StepFacts{Measured: &found}))
	lines := 40
	is.ok("finish", is.r.Finish(is.fence(), q.ID, seam.Outcome{State: seam.OpDone, Outcome: outcome, Tree: &wire.Tree{Head: head, Ahead: 1, Lines: &lines}}))
	is.k.pass(time.Second)
	return *q.Measure
}

// proposes has the agent's first run propose how to measure, and end.
func (is *improveScene) proposes(limits M) {
	is.t.Helper()
	is.start()
	is.ok("propose", is.says("improve.propose", M{"what": "Time to open the board", "unit": "ms", "better": "lower", "script": "echo 1000 > \"$QUADIT_MEASURED\"",
		"always": []string{"The tests pass"}, "limits": limits, "why": "You said overnight."}))
	is.ends(seam.Ended{State: core.RunDone, Final: "I worked out how to measure it."})
}

// approved takes it to its first try: the start measures 1000.
func (is *improveScene) approved(limits M) {
	is.t.Helper()
	is.proposes(limits)
	is.measured(baseB0, seam.Measured, seam.Measurement{Values: []float64{1000, 1000, 1000, 1000, 1000}, SlowestMS: 40_000})
	is.do(is.owner.ID, "improve.approve", M{"id": is.id})
}

// tried makes the next try: its run, then its measurement, which ends
// outcome at value.
func (is *improveScene) tried(head, outcome string, value float64) {
	is.t.Helper()
	is.start()
	is.ok("the idea", is.says("improve.try", M{"idea": "Load the cards in one read"}))
	is.ends(seam.Ended{State: core.RunDone, Final: "Done."})
	is.measured(head, outcome, seam.Measurement{Values: []float64{value}})
}

func commit(digit int) string { return strings.Repeat(strconv.Itoa(digit), 40) }

func TestAnImprovementGoesTryByTryAndMergesItsBest(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		is := improveWorld(t, st)
		if imp := is.now(); imp.State != core.ImprovePreparing || imp.PersonID != is.owner.ID {
			t.Fatalf("started: %+v", imp)
		}
		is.proposes(M{"tries": 3, "minutes": 480})
		asked := is.measured(baseB0, seam.Measured, seam.Measurement{Values: []float64{1000, 1000, 1000, 1000, 1000}, SlowestMS: 40_000})
		if asked.Times != 5 || asked.Head != "" || asked.Try != nil || !strings.HasPrefix(asked.Script, "#!/bin/sh\n") {
			t.Errorf("the start is measured with %+v", asked)
		}
		imp := is.now()
		if imp.State != core.ImproveAsked || imp.StartHead != baseB0 || imp.Asked.DecisionID == "" {
			t.Fatalf("after the start was measured: %+v", imp)
		}
		if n := is.rows("notifications", store.Eq("user_id", is.owner.ID), store.Eq("entity_id", imp.Asked.DecisionID)); n != 1 {
			t.Errorf("its person has %d items asking them", n)
		}
		is.noGrant()

		is.do(is.owner.ID, "improve.approve", M{"id": is.id, "limits": M{"tries": 2}})
		if imp = is.now(); imp.State != core.ImproveRunning || imp.Limits.Tries != 2 || imp.Limits.Minutes != 480 || imp.Measure == nil || imp.Asked != nil {
			t.Fatalf("approved: %+v", imp)
		}
		if task := is.task(is.key); task.WaitingOnID != "" || task.StartedAt == 0 {
			t.Errorf("approved, its task is %+v", task)
		}
		is.tried(commit(5), seam.MeasuredKept, 700)
		tries := is.tries()
		if len(tries) != 2 || tries[0].State != core.TryKept || tries[0].Head != commit(5) || tries[0].Idea != "Load the cards in one read" || tries[1].State != core.TryChanging {
			t.Fatalf("after the first try: %+v", tries)
		}
		if is.now().BestTryID != tries[0].ID {
			t.Error("the try kept is not the best")
		}
		is.start()
		is.ok("the idea", is.says("improve.try", M{"idea": "Keep the cards in memory", "learned": "One read is enough"}))
		is.ends(seam.Ended{State: core.RunDone, Final: "Done."})
		if asked = *is.measures().Measure; asked.Beside != commit(5) || asked.Try.Best != 700 || asked.WithinMS != 120_000 {
			t.Errorf("the second try is measured with %+v", asked)
		}
		is.measured(commit(6), seam.MeasuredUndone, seam.Measurement{Values: []float64{710}})
		if tries = is.tries(); len(tries) != 2 || tries[1].State != core.TryUndone || tries[0].Lesson != "One read is enough" {
			t.Fatalf("after the second try: %+v", tries)
		}

		// Two tries made: the best and the start are measured side by side.
		if imp = is.now(); imp.State != core.ImproveFinishing || imp.EndedFor != core.ImproveNoTries {
			t.Fatalf("past its last try: %+v", imp)
		}
		asked = is.measured(commit(5), seam.Measured, seam.Measurement{Values: []float64{690}, Beside: []float64{990}})
		if asked.Head != commit(5) || asked.Beside != baseB0 || asked.Times != 1 {
			t.Errorf("the end is measured with %+v", asked)
		}
		if imp = is.now(); imp.State != core.ImproveEnded || !slices.Equal(imp.End, []float64{690}) || !slices.Equal(imp.StartAgain, []float64{990}) {
			t.Fatalf("ended: %+v", imp)
		}
		if said := is.said().Body; !strings.Contains(said, "went from 990 ms to 690 ms (-30%) in 2 tries, 1 of them kept") {
			t.Errorf("it says %q", said)
		}
		if is.task(is.key).CompletedAt == 0 {
			t.Error("its task is not done")
		}
		merges := is.merges()
		if len(merges) != 1 {
			t.Fatalf("its merges: %+v", merges)
		}
		if q, there := is.pendingOp(merges[0].ID); !there || q.Merge.Head != commit(5) {
			t.Errorf("merged: %+v", q)
		}
	})
}

// A try's agent is asked by no one's words: nothing is said on the task for
// each, but a person who writes meanwhile is answered.
func TestOnlyAPersonsWordsAreAnsweredDuringATry(t *testing.T) {
	t.Parallel()
	is := improveWorld(t, testdb.SQLite(t))
	is.approved(M{"tries": 9})
	before := is.rows("messages", store.Eq("thread_id", is.threadOf(is.key)))
	is.tried(commit(5), seam.MeasuredUndone, 1000)
	if n := is.rows("messages", store.Eq("thread_id", is.threadOf(is.key))); n != before {
		t.Errorf("%d messages were said of a try", n-before)
	}
	is.start()
	is.say(is.key, "Try the index first.")
	items := is.give(is.g)
	if len(items) != 1 {
		t.Fatalf("given: %+v", items)
	}
	is.ok("taken", is.r.Taken(is.g.Ref, []string{items[0].ID}))
	is.ends(seam.Ended{State: core.RunDone, Final: "I will."})
	if said := is.said().Body; said != "I will." {
		t.Errorf("the person is told %q", said)
	}
	if is.measures() == nil {
		t.Error("the try is not measured")
	}
}

// What its agent proposes is put to its person as one question, not with a
// reply beside it.
func TestAProposalIsAllItsAgentSays(t *testing.T) {
	t.Parallel()
	is := improveWorld(t, testdb.SQLite(t))
	is.start()
	is.ok("a shorter title", is.says("task.update", M{"id": is.key, "title": "Faster board"}))
	is.ok("propose", is.says("improve.propose", M{"what": "Time to open the board", "better": "lower", "script": "echo 1 > \"$QUADIT_MEASURED\""}))
	is.ends(seam.Ended{State: core.RunDone, Final: "I worked out how to measure it."})
	n, err := is.db().Count(is.ctx(), "messages", store.Eq("author_id", is.agentID()))
	if is.ok("count", err); n != 0 {
		t.Errorf("its agent said %d more things", n)
	}
}

// TestApprovedItWaitsOnNobody: not on the one who proposed how to measure
// either, whose task it may no longer be.
func TestApprovedItWaitsOnNobody(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		is := improveWorld(t, st)
		is.agent("gamma")
		is.proposes(M{"tries": 10, "minutes": 480})
		is.measured(baseB0, seam.Measured, seam.Measurement{Values: []float64{1000, 1000, 1000, 1000, 1000}, SlowestMS: 40_000})
		is.do(is.owner.ID, "task.update", M{"id": is.key, "assignee": "@gamma"})
		is.do(is.owner.ID, "improve.approve", M{"id": is.id})
		if task := is.task(is.key); task.WaitingOnID != "" {
			t.Fatalf("it waits on @%s", is.member(task.WaitingOnID).Handle)
		}
	})
}

func TestAMeasureThatDoesNotWorkGoesBackToItsAgent(t *testing.T) {
	t.Parallel()
	is := improveWorld(t, testdb.SQLite(t))
	is.proposes(nil)
	is.measured(baseB0, seam.MeasuredBroken, seam.Measurement{Broken: "no such file: bench.js"})
	imp := is.now()
	if imp.State != core.ImprovePreparing || imp.Asked.Broken == "" {
		t.Fatalf("%+v", imp)
	}
	is.proposes(nil)
	is.measured(baseB0, seam.Measured, seam.Measurement{Values: []float64{1, 1, 1, 1, 1}})
	if imp = is.now(); imp.State != core.ImproveAsked || imp.Failures != 0 || imp.Limits.Tries != core.ImproveTries {
		t.Fatalf("%+v", imp)
	}
}

func TestAProposalSentBackIsMadeAgain(t *testing.T) {
	t.Parallel()
	is := improveWorld(t, testdb.SQLite(t))
	is.proposes(nil)
	is.measured(baseB0, seam.Measured, seam.Measurement{Values: []float64{1, 1, 1, 1, 1}})
	is.do(is.owner.ID, "decision.pick", M{"id": is.now().Asked.DecisionID, "outcome": "declined", "note": "Measure the search instead."})
	if imp := is.now(); imp.State != core.ImprovePreparing || imp.Asked != nil {
		t.Fatalf("sent back: %+v", imp)
	}
	is.start() // its agent is told
}

func TestAPersonStopsAnImprovement(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		is := improveWorld(t, st)
		is.approved(nil)
		is.tried(commit(5), seam.MeasuredKept, 700)
		is.start()
		is.do(is.owner.ID, "improve.stop", M{"id": is.id})
		if imp := is.now(); imp.State != core.ImproveFinishing || is.measures() != nil {
			t.Fatalf("stopped while its agent is at it: %+v", imp)
		}
		is.ends(seam.Ended{State: core.RunStopped})
		is.measured(commit(5), seam.Measured, seam.Measurement{Values: []float64{700}, Beside: []float64{1000}})
		imp, tries := is.now(), is.tries()
		if imp.State != core.ImproveEnded || imp.EndedFor != core.ImproveByPerson || tries[1].State != core.TryCutOff {
			t.Fatalf("%+v, %+v", imp, tries)
		}
		// What it gained waits for the person who stopped it.
		task := is.task(is.key)
		if task.CompletedAt != 0 || task.WaitingOnID != is.owner.ID || len(is.merges()) != 0 {
			t.Fatalf("%+v, merges %+v", task, is.merges())
		}
		is.do(is.owner.ID, "task.update", M{"id": is.key, "status": "Done"})
		if len(is.merges()) != 1 {
			t.Error("called done, it does not merge")
		}
	})
}

func TestStoppedBeforeItBeganNothingIsLeft(t *testing.T) {
	t.Parallel()
	is := improveWorld(t, testdb.SQLite(t))
	is.start()
	is.do(is.owner.ID, "improve.stop", M{"id": is.id})
	is.ends(seam.Ended{State: core.RunStopped})
	if imp := is.now(); imp.State != core.ImproveEnded || is.task(is.key).CanceledAt == 0 {
		t.Fatalf("%+v", imp)
	}
	is.noGrant()
}

// Called done as it runs, its best version is what was done: nothing of the
// try under way merges.
func TestCalledDoneItMergesItsBest(t *testing.T) {
	t.Parallel()
	is := improveWorld(t, testdb.SQLite(t))
	is.approved(nil)
	is.tried(commit(5), seam.MeasuredKept, 700)
	is.start()
	is.do(is.owner.ID, "task.update", M{"id": is.key, "status": "Done"})
	is.ends(seam.Ended{State: core.RunStopped})
	if len(is.merges()) != 0 {
		t.Fatal("merged before it ended")
	}
	is.measured(commit(5), seam.Measured, seam.Measurement{Values: []float64{700}, Beside: []float64{1000}})
	if m := is.merges(); len(m) != 1 || is.task(is.key).CompletedAt == 0 {
		t.Fatalf("its merges: %+v", m)
	}
}

func TestACanceledImprovementEnds(t *testing.T) {
	t.Parallel()
	is := improveWorld(t, testdb.SQLite(t))
	is.approved(nil)
	is.tried(commit(5), seam.MeasuredKept, 700)
	is.start()
	is.do(is.owner.ID, "task.update", M{"id": is.key, "status": "Canceled"})
	is.ends(seam.Ended{State: core.RunStopped})
	if imp := is.now(); imp.State != core.ImproveEnded || is.measures() != nil || len(is.merges()) != 0 {
		t.Fatalf("%+v", imp)
	}
}

func TestItsAgentNeitherClosesNorChangesAnImprovement(t *testing.T) {
	t.Parallel()
	is := improveWorld(t, testdb.SQLite(t))
	is.approved(nil)
	is.start()
	for typ, args := range map[string]M{
		"task.update":     {"id": is.key, "status": "Done"},
		"improve.limits":  {"id": is.id, "limits": M{"endless": true}},
		"improve.stop":    {"id": is.id},
		"improve.propose": {"what": "x", "better": "lower", "script": "true"},
	} {
		if err := is.says(typ, args); err == nil {
			t.Errorf("its agent's %s was taken", typ)
		}
	}
}

// Runs that fail are made again, each after a longer wait, and then no more.
func TestAnImprovementWhoseAgentKeepsFailingEnds(t *testing.T) {
	t.Parallel()
	is := improveWorld(t, testdb.SQLite(t))
	is.approved(nil)
	is.tried(commit(5), seam.MeasuredKept, 700)
	for i := range 5 {
		is.start()
		is.ends(seam.Ended{State: core.RunFailed, Reason: core.RunProgramError})
		is.ok("the clock", is.e.GoOnImproving(is.ctx()))
		if i < 4 {
			is.noGrant()
		}
		is.k.pass(time.Hour)
		is.ok("the clock", is.e.GoOnImproving(is.ctx()))
	}
	is.measured(commit(5), seam.Measured, seam.Measurement{Values: []float64{700}, Beside: []float64{1000}})
	if imp := is.now(); imp.State != core.ImproveEnded || imp.EndedFor != core.ImproveFailed {
		t.Fatalf("%+v", imp)
	}
}

// One cut short as Quadit stopped is measured again, from what it had found.
func TestAMeasurementCutShortIsMadeAgain(t *testing.T) {
	t.Parallel()
	is := improveWorld(t, testdb.SQLite(t))
	is.approved(nil)
	is.start()
	is.ends(seam.Ended{State: core.RunDone, Final: "I put the cards in one read."})
	q := is.measures()
	is.ok("start", is.r.Start(is.fence(), seam.OpStart{ID: q.ID, Kind: seam.OpMeasure, Tree: q.Tree, Version: q.Version}))
	is.ok("saved", is.r.Step(is.fence(), q.ID, seam.StepNone, seam.StepSaved, seam.StepFacts{Saved: commit(7)}))
	is.ok("measured", is.r.Step(is.fence(), q.ID, seam.StepSaved, seam.StepMeasured, seam.StepFacts{Measured: &seam.Measurement{Values: []float64{600}}}))
	is.ok("finish", is.r.Finish(is.fence(), q.ID, seam.Outcome{State: seam.OpFailed, Reason: seam.ReasonInterrupted}))
	again := is.measures()
	if again == nil || again.ID == q.ID || again.Measure.Head != commit(7) || again.Measure.Found == nil || again.Measure.Found.Values[0] != 600 {
		t.Fatalf("measured again with %+v", again)
	}
	if tries := is.tries(); tries[0].Idea != "I put the cards in one read." {
		t.Errorf("its idea is %q", tries[0].Idea)
	}
}

// A try cut short waits for its person's Continue, and then goes on.
func TestATryCutShortGoesOnWithContinue(t *testing.T) {
	t.Parallel()
	is := improveWorld(t, testdb.SQLite(t))
	is.setContinues(false)
	is.approved(nil)
	is.start()
	cut := is.g.Ref.Run
	is.quit(is.g)
	is.ok("the clock", is.e.GoOnImproving(is.ctx()))
	is.waits(cut)
	is.do(is.owner.ID, "run.retry", M{"id": cut})
	is.k.pass(engine.HoldQuiet + time.Second)
	is.start()
	is.ends(seam.Ended{State: core.RunDone, Final: "Done."})
	if is.measures() == nil || len(is.tries()) != 1 {
		t.Fatalf("%+v, %+v", is.now(), is.tries())
	}
}

func TestAnotherAgentGoesOnWithTheTry(t *testing.T) {
	t.Parallel()
	is := improveWorld(t, testdb.SQLite(t))
	is.approved(nil)
	is.do(is.owner.ID, "agent.create", M{"program": "codex", "name": "Beta", "handle": "beta", "role": "member"})
	is.start()
	is.do(is.owner.ID, "task.update", M{"id": is.key, "assignee": "@beta"})
	is.ends(seam.Ended{State: core.RunDone, Final: "Halfway."})
	is.start()
	if got := is.run(is.g.Ref.Run).AgentID; got != is.agentID() || is.now().State != core.ImproveRunning {
		t.Fatalf("%s goes on: %+v", got, is.now())
	}
}

// Stopped while its last try was measured, that try is dropped, as the person
// was told, whatever it measured.
func TestATryMeasuredAsItIsStoppedIsDropped(t *testing.T) {
	t.Parallel()
	is := improveWorld(t, testdb.SQLite(t))
	is.approved(nil)
	is.tried(commit(5), seam.MeasuredKept, 700)
	is.start()
	is.ends(seam.Ended{State: core.RunDone, Final: "Done."})
	best := is.now().BestTryID
	is.do(is.owner.ID, "improve.stop", M{"id": is.id})
	is.measured(commit(6), seam.MeasuredKept, seam.Measurement{Values: []float64{500}})
	if imp, tries := is.now(), is.tries(); imp.BestTryID != best || tries[1].State == core.TryKept {
		t.Fatalf("%+v, %+v", imp, tries)
	}
	if asked := is.measured(commit(5), seam.Measured, seam.Measurement{Values: []float64{700}, Beside: []float64{1000}}); asked.Head != commit(5) {
		t.Errorf("it is left on %s", asked.Head)
	}
	if tries := is.tries(); tries[1].State != core.TryCutOff {
		t.Errorf("%+v", tries[1])
	}
}

// What was no better once more at the end, or could not be measured then, is
// a person's to look at before it merges.
func TestAGainNotSeenAgainAtTheEndWaitsForAPerson(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]struct {
		outcome string
		found   seam.Measurement
	}{
		"no better": {seam.Measured, seam.Measurement{Values: []float64{1050}, Beside: []float64{1000}}},
		"broken":    {seam.MeasuredBroken, seam.Measurement{Broken: "a test failed"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			is := improveWorld(t, testdb.SQLite(t))
			is.approved(M{"tries": 1})
			is.tried(commit(5), seam.MeasuredKept, 700)
			is.measured(commit(5), end.outcome, end.found)
			if task := is.task(is.key); is.now().State != core.ImproveEnded || task.CompletedAt != 0 || task.WaitingOnID != is.owner.ID || len(is.merges()) != 0 {
				t.Fatalf("%+v, merges %+v", task, is.merges())
			}
			is.do(is.owner.ID, "task.update", M{"id": is.key, "status": "Done"})
			if len(is.merges()) != 1 {
				t.Error("called done, it does not merge")
			}
		})
	}
}

// Called done before it was approved, what its agent committed to measure
// with is no result.
func TestCalledDoneBeforeItBeganNothingMerges(t *testing.T) {
	t.Parallel()
	is := improveWorld(t, testdb.SQLite(t))
	is.proposes(nil)
	is.measured(headH1, seam.Measured, seam.Measurement{Values: []float64{1000, 1000, 1000, 1000, 1000}})
	is.do(is.owner.ID, "task.update", M{"id": is.key, "status": "Done"})
	if is.now().State != core.ImproveEnded || len(is.merges()) != 0 {
		t.Fatalf("%+v, merges %+v", is.now(), is.merges())
	}
}

// A question seen before it was asked anew approves nothing.
func TestOnlyTheProposalSeenIsApproved(t *testing.T) {
	t.Parallel()
	is := improveWorld(t, testdb.SQLite(t))
	is.proposes(nil)
	is.measured(baseB0, seam.Measured, seam.Measurement{Values: []float64{1000, 1000, 1000, 1000, 1000}})
	is.refused("conflict", is.owner.ID, "improve.approve", M{"id": is.id, "decision": id.New()})
	is.do(is.owner.ID, "improve.approve", M{"id": is.id, "decision": is.now().Asked.DecisionID})
}

// Another agent asked something on the task neither makes the try nor
// proposes anything.
func TestAnotherAgentAskedOnTheTaskMakesNoTry(t *testing.T) {
	t.Parallel()
	is := improveWorld(t, testdb.SQLite(t))
	is.start()
	is.ends(seam.Ended{State: core.RunDone, Final: "What do you want better?"})
	is.do(is.owner.ID, "agent.create", M{"program": "codex", "name": "Beta", "handle": "beta", "role": "member"})
	is.do(is.owner.ID, "message.create", M{"task": is.key, "body": "@beta what do you think?"})
	is.k.pass(engine.HoldQuiet + time.Second)
	is.start()
	if g := is.g.Improve; g == nil || !g.Aside || g.TryNow() != nil {
		t.Fatalf("told %+v", g)
	}
	if err := is.says("improve.propose", M{"what": "x", "better": "lower", "script": "true"}); err == nil {
		t.Fatal("it proposed how to measure")
	}
}

// Preparing that keeps failing is its person's: nothing is asked of its
// agent again before they said something.
func TestPreparingThatKeepsFailingWaitsForItsPerson(t *testing.T) {
	t.Parallel()
	is := improveWorld(t, testdb.SQLite(t))
	for range 5 {
		is.start()
		is.ends(seam.Ended{State: core.RunFailed, Reason: core.RunProgramError})
		is.k.pass(time.Hour)
		is.ok("the clock", is.e.GoOnImproving(is.ctx()))
	}
	for range 3 {
		is.k.pass(time.Hour)
		is.ok("the clock", is.e.GoOnImproving(is.ctx()))
	}
	is.noGrant()
	if is.task(is.key).WaitingOnID != is.owner.ID {
		t.Fatalf("%+v", is.task(is.key))
	}
}

// With a person for its assignee, what was measured is kept and nothing is
// measured again and again; an agent goes on.
func TestGivenToAPersonAnImprovementWaits(t *testing.T) {
	t.Parallel()
	is := improveWorld(t, testdb.SQLite(t))
	agent := is.agentID()
	is.proposes(nil)
	is.do(is.owner.ID, "task.update", M{"id": is.key, "assignee": is.owner.ID})
	start := seam.Measurement{Values: []float64{1000, 1000, 1000, 1000, 1000}}
	is.measured(baseB0, seam.Measured, start)
	is.ok("the clock", is.e.GoOnImproving(is.ctx()))
	if is.measures() != nil || is.now().State != core.ImprovePreparing {
		t.Fatalf("%+v", is.now())
	}
	is.do(is.owner.ID, "task.update", M{"id": is.key, "assignee": agent})
	is.k.pass(engine.HoldQuiet + time.Second)
	is.start()
	is.ends(seam.Ended{State: core.RunDone, Final: "It is measured as I proposed."})
	is.measured(baseB0, seam.Measured, start)
	if is.now().State != core.ImproveAsked {
		t.Fatalf("%+v", is.now())
	}
}

func TestAnImprovementIsPurgedWithItsTask(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		is := improveWorld(t, st)
		is.approved(nil)
		is.tried(commit(5), seam.MeasuredKept, 700)
		is.start()
		is.do(is.owner.ID, "task.update", M{"id": is.key, "status": "Canceled"})
		is.ends(seam.Ended{State: core.RunStopped})
		is.install("worktrees", map[string]any{"end_state": core.TreeRemoved, "ended_at": is.e.Now(), "disk": core.DiskGone}, store.Eq("task_id", is.task(is.key).ID))
		is.do(is.owner.ID, "task.delete", M{"id": is.key})
		is.k.pass(365 * 24 * time.Hour)
		_, _, err := is.e.PurgeTrash(is.ctx(), time.Hour)
		is.ok("purge", err)
		for _, table := range []string{"improvements", "tries", "operation_measures"} {
			if n := is.rows(table); n != 0 {
				t.Errorf("%d %s are left", n, table)
			}
		}
	})
}
