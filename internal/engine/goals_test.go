package engine_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// goalScene is mia's chat with @alpha about SVA, its run under way: what
// the run proposes, mia answers. @beta builds.
type goalScene struct {
	*world
	mia, alpha, beta, chat string
	r                      host
	c                      *claimed
	k                      *clock
}

func goalWorld(t *testing.T, st store.Store) *goalScene {
	t.Helper()
	w := newWorld(t, st)
	k := w.withClock()
	w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	g := &goalScene{world: w, mia: w.person("mia"), alpha: w.agent("alpha"), beta: w.agent("beta"), k: k}
	g.r = w.ready("SVA")
	w.set(g.r, map[string]any{"parallel": 8})
	g.chat = w.chat(g.mia, "@alpha", "Make the train level")
	g.c = w.claim(g.r)
	return g
}

func (g *goalScene) byChat(typ string, args M) *engine.Result {
	g.t.Helper()
	res, err := g.asRun(g.alpha, g.c.Run.ID, typ, args)
	g.ok(typ, err)
	return res
}

func (g *goalScene) epicOf(id string) core.Epic {
	g.t.Helper()
	var e core.Epic
	g.ok("the epic", g.db().Get(g.ctx(), &e, store.Eq("id", id)))
	return e
}

func (g *goalScene) decision(id string) core.Decision {
	g.t.Helper()
	var d core.Decision
	g.ok("the decision", g.db().Get(g.ctx(), &d, store.Eq("id", id)))
	return d
}

func (g *goalScene) waitOf(agent string) string {
	g.t.Helper()
	run := g.openRun(agent)
	waits, err := g.e.RunsWaitFor(g.ctx(), g.db(), []core.Run{run}, g.e.Now())
	g.ok("the waits", err)
	return waits[run.ID].Reason
}

var trainPromises = []M{{"text": "The train moves", "proof": "Tryout, with video"}, {"text": "It stops at the wall", "proof": "Test"}}

// TestAGoalsTasksWaitForItsApproval: proposed in a chat, a goal's list is
// asked of the chat's person on an approval that covers it as it is; its
// tasks wait until they agree, and then start; the epic keeps the list, who
// agreed and where.
func TestAGoalsTasksWaitForItsApproval(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		g := goalWorld(t, st)
		epic := g.byChat("goal.propose", M{"epic": "Train level", "promises": trainPromises, "left_out": "Music"}).Ref
		goal := g.epicOf(epic).Goal
		if goal == nil || goal.AgreedAt != 0 || goal.Asked == nil || len(goal.Asked.Promises) != 2 || goal.Asked.Promises[1].N != 2 {
			t.Fatalf("the goal proposed: %+v", goal)
		}
		d := g.decision(goal.Asked.DecisionID)
		if d.AskedID != g.mia || d.Action != "goal.agree" || !strings.Contains(d.Details, "P2: It stops at the wall (Test)") || !strings.Contains(d.Question, "“Train level”") {
			t.Fatalf("the decision: %+v", d)
		}
		key := g.byChat("task.create", M{"project": "SVA", "title": "Move it", "assignee": "@beta", "epic": "Train level", "promises": []int{2, 1, 1}}).Key
		if ps := g.task(key).Promises; len(ps) != 2 || ps[0] != 1 {
			t.Fatalf("the task's promises: %v", ps)
		}
		if why := g.waitOf(g.beta); why != core.WaitsGoal {
			t.Fatalf("its run waits for %q", why)
		}
		g.noClaim(g.r)

		// Nobody else's word counts, an agent's neither; nor is it asked another way.
		g.refused("forbidden", g.owner.ID, "decision.pick", M{"id": d.ID, "outcome": "approved"})
		if _, err := g.asRun(g.alpha, g.c.Run.ID, "goal.agree", M{"epic": epic, "promises": trainPromises}); err == nil {
			t.Fatal("an agent agreed to its own goal")
		}
		if _, err := g.asRun(g.alpha, g.c.Run.ID, "decision.open", M{"chat": g.chat, "kind": "approval", "question": "Ok?", "action": "goal.agree", "args": M{"epic": epic}}); err == nil {
			t.Fatal("a goal was asked around goal.propose")
		}
		if _, err := g.asRun(g.alpha, g.c.Run.ID, "decision.update", M{"id": d.ID, "details": "less"}); err == nil {
			t.Fatal("the words of the decision were changed under its list")
		}

		g.do(g.mia, "decision.pick", M{"id": d.ID, "outcome": "approved", "review": "yes"})
		goal = g.epicOf(epic).Goal
		if goal.AgreedBy != g.mia || goal.AgreedAt == 0 || goal.Asked != nil || len(goal.Promises) != 2 || goal.LeftOut != "Music" || goal.Review != core.ReviewYes || goal.ThreadID == "" {
			t.Fatalf("the goal agreed: %+v", goal)
		}
		if s := g.epicOf(epic).State; s != core.EpicActive {
			t.Fatalf("the epic is %s", s)
		}
		rs, err := engine.ReviewOf(g.ctx(), g.db(), g.task(key), g.e.Now())
		if err != nil || !rs.Applies || rs.Why != core.ReviewWhyGoal || rs.By != g.mia {
			t.Fatalf("its changes' reviews: %+v, %v", rs, err)
		}
		g.finish(g.r, g.c, "Agreed.")
		if why := g.waitOf(g.beta); why == core.WaitsGoal {
			t.Fatal("its run still waits for the goal")
		}
		(&outcomeWorld{world: g.world, r: g.r}).claimOf(key)
	})
}

// TestAChangedGoalAsksAgain: the agreed list holds while another is asked;
// numbers stay with their promises; a list proposed again takes the last
// one's place, whose decision answers nothing any more; asked for changes,
// it is sent back; and what is gone from the goal is gone from its tasks.
func TestAChangedGoalAsksAgain(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		g := goalWorld(t, st)
		epic := g.byChat("goal.propose", M{"epic": "Train level", "promises": trainPromises}).Ref
		first := g.epicOf(epic).Goal.Asked.DecisionID
		g.do(g.mia, "decision.pick", M{"id": first, "outcome": "declined", "note": "And rain"})
		if goal := g.epicOf(epic).Goal; !goal.Holds() || goal.Asked == nil || !goal.Asked.SentBack {
			t.Fatalf("sent back: %+v", goal)
		}
		g.byChat("goal.propose", M{"epic": epic, "promises": append([]M{{"text": "It rains"}}, trainPromises...)})
		goal := g.epicOf(epic).Goal
		if ps := goal.Asked.Promises; ps[0].N != 3 || ps[1].N != 1 || ps[2].N != 2 {
			t.Fatalf("the numbers: %+v", ps)
		}
		if s := g.decision(first).State; s != core.StateNotNeeded {
			t.Fatalf("the decision before is %s", s)
		}
		g.do(g.mia, "decision.pick", M{"id": goal.Asked.DecisionID, "outcome": "approved"})
		key := g.byChat("task.create", M{"project": "SVA", "title": "Move it", "assignee": "@beta", "epic": epic, "promises": []int{1, 2}}).Key

		// The same list again asks nothing.
		if _, err := g.asRun(g.alpha, g.c.Run.ID, "goal.propose", M{"epic": epic, "promises": append([]M{{"text": "It rains"}}, trainPromises...)}); err == nil {
			t.Fatal("asked for what was agreed")
		}
		// A reworded promise keeps its number; one is dropped. Until mia
		// agrees, the list agreed holds and work goes on.
		g.byChat("goal.propose", M{"epic": epic, "promises": []M{{"n": 1, "text": "The train moves by itself"}, {"text": "It rains"}}})
		goal = g.epicOf(epic).Goal
		if len(goal.Promises) != 3 || goal.Asked.Promises[0].N != 1 || g.waitOf(g.beta) == core.WaitsGoal {
			t.Fatalf("while asked: %+v", goal)
		}
		g.do(g.mia, "decision.pick", M{"id": goal.Asked.DecisionID, "outcome": "approved"})
		if ps := g.task(key).Promises; len(ps) != 1 || ps[0] != 1 {
			t.Fatalf("the task keeps %v", ps)
		}

		// Closed unanswered, a changed list is forgotten and the agreed one stays.
		g.byChat("goal.propose", M{"epic": epic, "promises": trainPromises})
		g.byChat("decision.close", M{"id": g.epicOf(epic).Goal.Asked.DecisionID})
		if goal = g.epicOf(epic).Goal; goal == nil || goal.Asked != nil || len(goal.Promises) != 2 {
			t.Fatalf("after its decision closed: %+v", goal)
		}
		// Another epic takes the task's promises away; so does no epic.
		g.do(g.mia, "task.update", M{"id": key, "epic": nil})
		if ps := g.task(key).Promises; len(ps) != 0 {
			t.Fatalf("out of its epic the task keeps %v", ps)
		}
		g.refused("invalid", g.mia, "task.update", M{"id": key, "promises": []int{1}})
		g.do(g.mia, "task.update", M{"id": key, "epic": epic, "promises": []int{1}})
		g.refused("invalid", g.mia, "task.update", M{"id": key, "promises": []int{9}})
	})
}

// TestAPersonWritesAGoalThemselves: what a person writes holds at once, a
// list asked meanwhile is no longer; an empty one leaves no goal; and a
// goal never agreed goes with its decision.
func TestAPersonWritesAGoalThemselves(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		g := goalWorld(t, st)
		epic := g.byChat("goal.propose", M{"epic": "Train level", "promises": trainPromises}).Ref
		asked := g.epicOf(epic).Goal.Asked.DecisionID
		g.do(g.mia, "goal.agree", M{"epic": epic, "promises": []M{{"text": "The train moves"}}})
		if goal := g.epicOf(epic).Goal; goal.Asked != nil || goal.AgreedBy != g.mia || goal.Promises[0].N != 1 || g.decision(asked).State != core.StateNotNeeded {
			t.Fatalf("written by mia: %+v", goal)
		}
		g.do(g.mia, "goal.agree", M{"epic": epic, "review": "no"})
		if goal := g.epicOf(epic).Goal; goal.Review != core.ReviewNo || len(goal.Promises) != 1 {
			t.Fatalf("its reviews alone: %+v", goal)
		}
		g.do(g.mia, "goal.agree", M{"epic": epic, "promises": []M{}})
		if goal := g.epicOf(epic).Goal; goal != nil {
			t.Fatalf("emptied: %+v", goal)
		}
		g.byChat("goal.propose", M{"epic": epic, "promises": trainPromises})
		g.byChat("decision.close", M{"id": g.epicOf(epic).Goal.Asked.DecisionID})
		if goal := g.epicOf(epic).Goal; goal != nil {
			t.Fatalf("never agreed, its decision closed: %+v", goal)
		}
	})
}

// standing is how far epic's goal is, its promises' states in order.
func (g *goalScene) standing(epic string) (*engine.GoalStanding, string) {
	g.t.Helper()
	st, err := engine.GoalOf(g.ctx(), g.db(), g.epicOf(epic), g.e.Now())
	g.ok("the standing", err)
	var states []string
	for _, p := range st.Promises {
		states = append(states, p.State)
	}
	return st, strings.Join(states, " ")
}

// taskKey is the key of the task of epic's last check.
func taskKey(g *goalScene, epic string) string {
	g.t.Helper()
	var t core.Task
	g.ok("the check", g.db().Get(g.ctx(), &t, store.Eq("id", g.epicOf(epic).Goal.Check.TaskID)))
	return t.Key
}

func (g *goalScene) clock() {
	g.t.Helper()
	g.ok("the goals' clock", g.e.CheckGoals(g.ctx()))
}

// TestAGoalIsCheckedOnceItsWorkIsMerged: with every promise's work done,
// Quadit has an agent check them all again, once, and the goal's chat hears
// how it went; what broke waits for its fix, and is then checked again,
// three times in a row at most by itself.
func TestAGoalIsCheckedOnceItsWorkIsMerged(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		g := goalWorld(t, st)
		epic := g.byChat("goal.propose", M{"epic": "Train level", "promises": trainPromises, "review": "yes"}).Ref
		g.do(g.mia, "decision.pick", M{"id": g.epicOf(epic).Goal.Asked.DecisionID, "outcome": "approved"})
		if r := g.epicOf(epic).Goal.Review; r != core.ReviewYes {
			t.Fatalf("its reviews as proposed: %q", r)
		}
		move := g.byChat("task.create", M{"project": "SVA", "title": "Move it", "epic": epic, "promises": []int{1}}).Key
		stop := g.byChat("task.create", M{"project": "SVA", "title": "Stop it", "epic": epic, "promises": []int{2}}).Key
		g.finish(g.r, g.c, "Two tasks.")
		if _, s := g.standing(epic); s != "not_started not_started" {
			t.Fatal(s)
		}
		done := func(key string) {
			g.k.pass(time.Second)
			g.do(g.mia, "task.update", M{"id": key, "status": "Done"})
		}
		done(move)
		g.clock()
		if st, s := g.standing(epic); s != "to_check not_started" || st.Due || g.epicOf(epic).Goal.Check != nil {
			t.Fatalf("%s, %+v", s, st)
		}
		done(stop)
		for round := 1; round <= core.GoalRounds; round++ {
			g.clock()
			g.clock() // another server's
			check := g.epicOf(epic).Goal.Check
			if check == nil || check.Round != round {
				t.Fatalf("round %d: %+v", round, check)
			}
			var ct core.Task
			g.ok("the check", g.db().Get(g.ctx(), &ct, store.Eq("id", check.TaskID)))
			if ct.AssigneeID == "" || ct.AskedBy != g.mia || g.handoffsOf(g.chat)[ct.Key] == "" {
				t.Fatalf("the check's task: %+v, handed off %v", ct, g.handoffsOf(g.chat))
			}
			if rs, err := engine.ReviewOf(g.ctx(), g.db(), ct, g.e.Now()); err != nil || rs.Applies {
				t.Fatalf("the check is reviewed: %+v, %v", rs, err)
			}
			o := &outcomeWorld{world: g.world, r: g.r}
			c := o.claimOf(ct.Key)
			if _, err := g.asRun(ct.AssigneeID, c.Run.ID, "goal.result", M{"promise": 2, "verdict": "fail"}); err == nil {
				t.Fatal("broken, without saying how")
			}
			for _, a := range []M{{"promise": 1, "verdict": "pass"}, {"promise": 2, "verdict": "fail", "note": "It goes through the wall"}} {
				_, err := g.asRun(ct.AssigneeID, c.Run.ID, "goal.result", a)
				g.ok("a result", err)
			}
			if st, s := g.standing(epic); !st.Checking || s != "to_check to_check" {
				t.Fatalf("under way: %s, %+v", s, st)
			}
			asked, err := g.asRun(ct.AssigneeID, c.Run.ID, "decision.open", M{"task": ct.Key, "question": "Which door?", "ask": g.mia, "options": []M{{"label": "A"}, {"label": "B"}}})
			g.ok("a question", err)
			g.do(g.mia, "decision.pick", M{"id": asked.Ref, "option": 1})
			_, err = g.asRun(ct.AssigneeID, c.Run.ID, "message.create", M{"task": ct.Key, "kind": "result", "body": "One broke."})
			g.ok("its result", err)
			_, err = g.asRun(ct.AssigneeID, c.Run.ID, "task.update", M{"id": ct.Key, "status": "Done"})
			g.ok("the check done", err)
			g.finish(g.r, c, "One broke.")
			if st, s := g.standing(epic); st.Checking || st.Due || s != "proven broken" {
				t.Fatalf("checked: %s, %+v", s, st)
			}
			var told []core.HandoffOutcome
			for _, ev := range g.eventsOf("handoff.updated") {
				if data, _ := ev.Payload(); data.Outcome != nil && data.Outcome.Task == ct.Key && data.Outcome.Decision == "" { // its question aside
					told = append(told, *data.Outcome)
				}
			}
			if len(told) != 1 || told[0].Outcome != core.OutcomeDone || told[0].Goal != epic {
				t.Fatalf("the chat is told of the goal's check once: %+v", told)
			}
			g.clock()
			if again := g.epicOf(epic).Goal.Check; again.TaskID != check.TaskID {
				t.Fatal("checked again with nothing fixed")
			}
			g.k.pass(time.Second)
			fix := g.do(g.mia, "task.create", M{"project": "SVA", "title": "Fix the wall", "epic": epic, "promises": []int{2}}).Key
			if st, s := g.standing(epic); s != "proven building" || st.Promises[1].Last == nil || st.Promises[1].Last.Note != "It goes through the wall" {
				t.Fatalf("its fix begun: %s, %+v", s, st)
			}
			g.do(g.mia, "task.update", M{"id": fix, "status": "Done"})
			if _, s := g.standing(epic); s != "proven to_check" {
				t.Fatalf("fixed: %s", s)
			}
		}
		last := g.epicOf(epic).Goal.Check.TaskID
		g.clock()
		if g.epicOf(epic).Goal.Check.TaskID != last {
			t.Fatal("a fourth check started by itself")
		}
		g.do(g.mia, "goal.check", M{"epic": "Train level"})
		if g.epicOf(epic).Goal.Check.TaskID == last {
			t.Fatal("asked by a person, it was not checked")
		}
		g.refused("conflict", g.mia, "goal.check", M{"epic": epic})
	})
}

// TestAGoalStaysInItsProject: it is proposed where its project's people
// read, to one of them, and nobody learns of an epic they may not read.
func TestAGoalStaysInItsProject(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		g := goalWorld(t, st)
		g.do(g.owner.ID, "project.create", M{"key": "SEC", "name": "Secret"})
		g.do(g.owner.ID, "epic.create", M{"project": "SEC", "name": "Hidden plan"})
		if _, err := g.asRun(g.alpha, g.c.Run.ID, "goal.propose", M{"project": "SEC", "epic": "Hidden plan", "promises": trainPromises}); err == nil {
			t.Fatal("another project's goal was proposed in this one's chat")
		}
		g.do(g.owner.ID, "member.update", M{"id": "@mia", "scope": M{"projects": []string{"SVA"}}})
		err := g.refused("not_found", g.mia, "goal.agree", M{"epic": "Hidden plam", "promises": trainPromises})
		if strings.Contains(fmt.Sprintf("%+v", *err), "Hidden plan") {
			t.Fatalf("a name nobody showed them: %+v", *err)
		}
	})
}

// TestAGoalNeverAgreedLeavesNothing: its decision closed, no task keeps its
// promises, and the next list starts afresh; one sent back is not taken
// away by another question of its agent.
func TestAGoalNeverAgreedLeavesNothing(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		g := goalWorld(t, st)
		epic := g.byChat("goal.propose", M{"epic": "Train level", "promises": trainPromises}).Ref
		g.do(g.mia, "milestone.create", M{"epic": epic, "name": "Beta"})
		key := g.do(g.mia, "task.create", M{"project": "SVA", "title": "Move it"}).Key
		g.do(g.mia, "task.update", M{"id": key, "milestone": "Beta", "promises": []int{1}})
		if task := g.task(key); task.EpicID != epic || len(task.Promises) != 1 {
			t.Fatalf("a milestone and a promise at once: %+v", task)
		}
		g.byChat("decision.close", M{"id": g.epicOf(epic).Goal.Asked.DecisionID})
		if ps := g.task(key).Promises; len(ps) != 0 {
			t.Fatalf("with no goal the task keeps %v", ps)
		}

		g.byChat("goal.propose", M{"epic": epic, "promises": trainPromises})
		asked := g.epicOf(epic).Goal.Asked.DecisionID
		g.do(g.mia, "decision.pick", M{"id": asked, "outcome": "declined", "note": "And rain"})
		g.byChat("decision.open", M{"chat": g.chat, "question": "Which rain?", "options": []M{{"label": "Light"}, {"label": "Heavy"}}})
		if s := g.decision(asked).State; s != core.StateSentBack {
			t.Fatalf("sent back, with another question asked, it is %s", s)
		}
		g.byChat("decision.close", M{"id": asked})
		if goal := g.epicOf(epic).Goal; goal != nil {
			t.Fatalf("closed, it leaves %+v", goal)
		}
	})
}

// TestACheckSaysOnlyWhatItSaw: what a check found stands for the promises
// as they were and the work merged as it began; the rest is checked again.
// It is over once its task is closed, and a check that found nothing broken
// ends the count of those that did.
func TestACheckSaysOnlyWhatItSaw(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		g := goalWorld(t, st)
		epic := g.do(g.mia, "epic.create", M{"project": "SVA", "name": "Train level"}).Ref
		g.do(g.mia, "goal.agree", M{"epic": epic, "promises": []M{{"text": "The train moves, @beta says"}, {"text": "It stops"}}})
		g.finish(g.r, g.c, "On it.")
		work := func(title string, n int) string {
			g.k.pass(time.Second)
			return g.do(g.mia, "task.create", M{"project": "SVA", "title": title, "epic": epic, "promises": []int{n}}).Key
		}
		done := func(key string) {
			g.k.pass(time.Second)
			g.do(g.mia, "task.update", M{"id": key, "status": "Done"})
		}
		// check runs the check now asked, saying verdicts of P1 and P2, and
		// calls during once its run is at work.
		o := &outcomeWorld{world: g.world, r: g.r}
		check := func(during func(), verdicts ...string) {
			t.Helper()
			var ct core.Task
			g.ok("the check", g.db().Get(g.ctx(), &ct, store.Eq("id", g.epicOf(epic).Goal.Check.TaskID)))
			c := o.claimOf(ct.Key)
			if during != nil {
				during()
			}
			for i, v := range verdicts {
				_, err := g.asRun(ct.AssigneeID, c.Run.ID, "goal.result", M{"promise": i + 1, "verdict": v, "note": "Seen"})
				if (v == "") != (err != nil) {
					t.Fatalf("P%d %q: %v", i+1, v, err)
				}
			}
			_, err := g.asRun(ct.AssigneeID, c.Run.ID, "task.update", M{"id": ct.Key, "status": "Done"})
			g.ok("the check done", err)
			if _, err := g.asRun(ct.AssigneeID, c.Run.ID, "goal.result", M{"promise": 2, "verdict": "unchecked", "note": "Late"}); err == nil {
				t.Fatal("a check that is over changed its word")
			}
			if st, _ := g.standing(epic); st.Checking {
				t.Fatal("done, it is still under way until its run ends")
			}
			g.finish(g.r, c, "Checked.")
		}
		states := func(want string) {
			t.Helper()
			if _, s := g.standing(epic); s != want {
				t.Fatalf("%s, want %s", s, want)
			}
		}

		move, stop := work("Move", 1), work("Stop", 2)
		done(move)
		g.do(g.mia, "goal.check", M{"epic": epic}) // before all is there
		if task := g.task(taskKey(g, epic)); strings.Contains(task.Description, "@beta") {
			t.Fatalf("the check calls on whom a promise names: %s", task.Description)
		}
		check(func() { done(stop) }, "pass", "pass")
		states("proven to_check")
		g.clock()
		check(func() {
			g.do(g.mia, "goal.agree", M{"epic": epic, "promises": []M{{"n": 1, "text": "The train moves by itself"}, {"n": 2, "text": "It stops"}}})
		}, "", "fail")
		states("to_check broken")

		done(work("Fix", 2))
		for range core.GoalRounds - 1 {
			g.clock()
			check(nil, "pass", "fail")
			done(work("Fix", 2))
		}
		g.clock()
		check(nil, "pass", "pass")
		states("proven proven")
		done(work("More", 2))
		g.do(g.mia, "epic.update", M{"id": epic, "state": "paused"})
		before := g.epicOf(epic).Goal.Check.TaskID
		g.clock()
		if g.epicOf(epic).Goal.Check.TaskID != before {
			t.Fatal("a paused epic was checked")
		}
		g.do(g.mia, "epic.update", M{"id": epic, "state": "active"})
		g.clock()
		if g.epicOf(epic).Goal.Check.TaskID == before {
			t.Fatal("after a check that found nothing broken, new work was not checked")
		}
	})
}

// TestAChatSendsBackWhatItHandedOff: a comment of a chat's run on a task it
// handed off that is open asks the task's agent, naming nobody; on a task
// that is done, or one it has nothing to do with, it asks nobody.
func TestAChatSendsBackWhatItHandedOff(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		g := goalWorld(t, st)
		mine := g.byChat("task.create", M{"project": "SVA", "title": "Count them", "assignee": "@beta"}).Key
		other := g.do(g.mia, "task.create", M{"project": "SVA", "title": "Paint it"}).Key
		g.do(g.mia, "task.update", M{"id": other, "assignee": "@beta"})
		asked := func(key string, want int) {
			t.Helper()
			g.byChat("message.create", M{"task": key, "body": "The count is missing."})
			if n := g.rows("notifications", store.Eq("user_id", g.beta), store.Eq("thread_id", g.task(key).ThreadID), store.Eq("type", core.NoteComment)); n != want {
				t.Fatalf("%s: %d comments for its agent, want %d", key, n, want)
			}
		}
		asked(mine, 1)
		asked(other, 0)
		// Its own agent, at work apart from the chat, goes on too.
		own := g.byChat("task.create", M{"project": "SVA", "title": "Sing it", "assignee": "@alpha"}).Key
		g.finish(g.r, g.c, "Two tasks.")
		o := &outcomeWorld{world: g.world, r: g.r}
		g.finish(g.r, o.claimOf(own), "Half of it.")
		g.do(g.mia, "message.create", M{"chat": g.chat, "body": "How is it?"})
		g.c = o.claimOf(g.chat)
		g.byChat("message.create", M{"task": own, "body": "The end is missing."})
		if !slices.ContainsFunc(g.runsOf(g.alpha), func(r core.Run) bool { return r.ThreadID == g.task(own).ThreadID && r.State == core.RunRequested }) {
			t.Fatalf("sent back to itself, it starts nothing: %+v", g.runsOf(g.alpha))
		}
		// Handed to a person in the same go, it is theirs.
		before := g.rows("notifications", store.Eq("user_id", g.alpha), store.Eq("type", core.NoteComment))
		g.byChat("message.create", M{"task": own, "body": "Listen to it.", "waiting_on": "@mia"})
		if n := g.rows("notifications", store.Eq("user_id", g.alpha), store.Eq("type", core.NoteComment)); n != before {
			t.Fatal("a task handed to a person went on with its agent")
		}
		g.do(g.mia, "task.update", M{"id": mine, "status": "Done"})
		asked(mine, 1)
	})
}
