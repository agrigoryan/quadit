package engine_test

import (
	"slices"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// programWorld is modelWorld with the models of a second program.
func programWorld(t *testing.T, st store.Store) *seamWorld {
	sw := modelWorld(t, st)
	sw.ok("models", sw.r.Models(sw.fence(), core.ProgramCodex, []core.Model{
		{ID: "astra", Name: "Astra", Default: true, Levels: []string{"low", "high"}},
		{ID: "luna", Name: "Luna", Levels: []string{"low", "high"}},
	}, true))
	return sw
}

// turn is one run done from its grant to its end: what it was granted, the
// program's session it was in, and what it was told of a chat.
type turn struct {
	*seam.Grant
	session string
	told    []string
}

func (tn turn) works() string { return tn.Agent.Program + " " + tn.Agent.Model + " " + tn.Agent.Effort }

// turn does the next run, which ends saying final.
func (sw *seamWorld) turn(final string) turn {
	sw.t.Helper()
	g := sw.grant()
	sw.ok("preparing", sw.r.Preparing(g.Ref))
	sw.ok("launched", sw.r.Launched(g.Ref))
	tn := turn{Grant: g, session: g.Session.NativeSession}
	told := g.Since
	if !g.Session.Resume {
		tn.session, told = id.New(), g.History
	}
	for cursor := told.Cursor; cursor != ""; {
		page, err := sw.r.History(g.Ref, cursor, seam.MaxHistoryPage)
		sw.ok("history", err)
		tn.told = append(tn.told, texts(page.Items)...)
		cursor = page.Next
	}
	gen, err := sw.r.Accept(g.Ref, seam.Accepted{ID: id.New(), ProgramSession: tn.session, Fresh: !g.Session.Resume, SessionGen: g.Session.Generation})
	sw.ok("accept", err)
	sw.finished(g, seam.Ended{State: core.RunDone, Final: final, SessionGen: gen.SessionGen})
	return tn
}

// limited holds the accounts of program for an hour, as its usage limit does.
func (sw *seamWorld) limited(program string) {
	sw.t.Helper()
	sw.install("accounts", map[string]any{"held_until": sw.e.Now() + time.Hour.Milliseconds(), "held_reason": core.RunUsageLimit, "limit_streak": 1},
		store.Eq("program", program))
}

// TestATaskIsDoneWithTheProgramChosen: the program of a task goes before
// its agent's, a model is one of that program's, and another agent starts
// from how it is set.
func TestATaskIsDoneWithTheProgramChosen(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := programWorld(t, st)
		me := sw.owner.ID
		if e := sw.refused(engine.CodeInvalid, me, "task.create", M{"project": "SVA", "title": "A", "program": "hal"}); !slices.Contains(e.Allowed, core.ProgramCodex) {
			t.Errorf("an unknown program: %+v", e)
		}
		if e := sw.refused(engine.CodeInvalid, me, "task.create", M{"project": "SVA", "title": "A", "program": "codex", "model": "big"}); !slices.Contains(e.Allowed, "astra") {
			t.Errorf("another program's model: %+v", e)
		}
		key := sw.do(me, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha", "program": "codex", "model": "luna", "effort": "high"}).Key
		check := func(what string, change M, want string) {
			t.Helper()
			if change != nil {
				change["id"] = key
				sw.do(me, "task.update", change)
				sw.say(key, "Go on")
			}
			if got := sw.turn("Done.").works(); got != want {
				t.Errorf("%s works with %q, not %q", what, got, want)
			}
		}
		check("the task", nil, "codex luna high")
		check("the other program", M{"program": "claude"}, "claude mid high") // its own agent's model there
		check("a model alone", M{"model": "big"}, "claude big high")
		check("a program without a model", M{"program": "codex"}, "codex  high")
		check("the agent's own again", M{"program": "default", "effort": "default"}, "claude mid medium")

		sw.do(me, "task.update", M{"id": key, "program": "codex", "model": "luna", "effort": "high"})
		sw.do(me, "agent.create", M{"handle": "beta", "name": "Beta", "program": core.ProgramClaude})
		sw.do(me, "task.update", M{"id": key, "assignee": "@beta"})
		if task := sw.task(key); task.Program != "" || task.Model != "" || task.Effort != "high" {
			t.Errorf("handed to another agent, it is for %q %q %q", task.Program, task.Model, task.Effort)
		}
		// Nor does an agent that takes it work with what was chosen for the one before.
		sw.do(me, "task.update", M{"id": key, "program": "codex", "model": "luna", "effort": "default"})
		gamma := sw.agent("gamma")
		// One working by itself does not choose against a person by taking the task over in the same change.
		sw.refused(engine.CodeForbidden, gamma, "task.update", M{"id": key, "assignee": "@gamma", "program": "agy"})
		sw.do(gamma, "task.take", M{"id": key})
		if task := sw.task(key); task.AssigneeID != gamma || task.Chosen() != (core.ModelChoice{}) || task.ModelBy != "" {
			t.Errorf("taken by another agent, it is for %+v by %q", task.Chosen(), task.ModelBy)
		}
		sw.do(me, "task.update", M{"id": key, "program": "codex"})
		sw.do(me, "member.remove", M{"id": "@gamma"})
		if task := sw.task(key); task.AssigneeID != "" || task.Program != "" {
			t.Errorf("its agent gone, it is for %q of %q", task.Program, task.AssigneeID)
		}
		// What is chosen while nobody has it holds for whoever is given it.
		sw.do(me, "task.update", M{"id": key, "program": "codex"})
		sw.do(me, "task.update", M{"id": key, "assignee": "@beta"})
		if task := sw.task(key); task.Program != core.ProgramCodex {
			t.Errorf("chosen before it was given to anyone, it is for %q", task.Program)
		}
	})
}

// TestAChatGoesToAnotherProgramAndBack: each program has its own session in
// a chat. The one turned to is told what was said, its agent's own replies
// with the other program too, and the one turned back to goes on where it
// was.
func TestAChatGoesToAnotherProgramAndBack(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := programWorld(t, st)
		me := sw.owner.ID
		chat := sw.mainChat("SVA")
		ask := func(body string) { sw.do(me, "message.create", M{"chat": chat, "body": body}) }

		sw.chat(me, "@alpha", "Plan the boss")
		first := sw.turn("Claude's plan.")
		sw.do(me, "chat.set_model", M{"id": chat, "program": "codex"})
		ask("And the gate?")
		other := sw.turn("Codex's gate.")
		if other.works() != "codex  " || other.Session.Resume || !other.Session.Turned {
			t.Errorf("turned to Codex: %q, %+v", other.works(), other.Session)
		}
		if want := []string{"Plan the boss", "Claude's plan."}; !slices.Equal(other.told, want) {
			t.Errorf("Codex was told %q, not %q", other.told, want)
		}
		ask("And the wall?")
		if again := sw.turn("Codex's wall."); !again.Session.Resume || again.session != other.session || again.Session.Turned || len(again.told) != 0 {
			t.Errorf("Codex again: %+v, told %q", again.Session, again.told)
		}

		sw.do(me, "chat.set_model", M{"id": chat, "program": "default"})
		ask("And the moat?")
		back := sw.turn("Claude's moat.")
		if !back.Session.Resume || back.session != first.session || !back.Session.Turned {
			t.Errorf("back to Claude: %+v, was in %s", back.Session, first.session)
		}
		if want := []string{"And the gate?", "Codex's gate.", "And the wall?", "Codex's wall."}; !slices.Equal(back.told, want) {
			t.Errorf("Claude was told %q, not %q", back.told, want)
		}

		// A context reset forgets the sessions of both.
		sw.do(me, "chat.reset", M{"id": chat})
		sw.do(me, "chat.set_model", M{"id": chat, "program": "codex"})
		ask("And the roof?")
		if fresh := sw.turn("Codex's roof."); fresh.Session.Resume || len(fresh.told) != 0 {
			t.Errorf("after a reset: %+v, told %q", fresh.Session, fresh.told)
		}
	})
}

// TestWorkAtALimitGoesOnWithAnotherProgram: work stopped by its program's
// usage limit waits; with another program chosen for it, it goes on at once,
// asked again what the first was: nothing of that is in the new session.
func TestWorkAtALimitGoesOnWithAnotherProgram(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := programWorld(t, st)
		g, key := sw.atWork()
		sw.finished(g, seam.Ended{State: core.RunFailed, Reason: core.RunUsageLimit, SessionGen: 1})
		sw.noGrant()
		if w := sw.waitsFor(key); w.Reason != core.WaitsAccountHeld || w.Program != core.ProgramClaude || !slices.Contains(w.GoesOnWith, core.ProgramCodex) || slices.Contains(w.GoesOnWith, core.ProgramClaude) {
			t.Errorf("it waits: %+v", w)
		}
		sw.limited(core.ProgramCodex)
		if w := sw.waitsFor(key); slices.Contains(w.GoesOnWith, core.ProgramCodex) {
			t.Errorf("with both at their limit it waits: %+v", w)
		}
		sw.install("accounts", map[string]any{"held_until": nil, "held_reason": nil}, store.Eq("program", core.ProgramCodex))
		sw.do(sw.owner.ID, "task.update", M{"id": key, "program": "codex"})
		on := sw.turn("Done.")
		if on.Agent.Program != core.ProgramCodex || on.Session.Resume || !on.Session.Turned || !slices.Contains(texts(on.Items), "Draw it.") {
			t.Errorf("went on with %s, %+v, asked %q", on.Agent.Program, on.Session, texts(on.Items))
		}
	})
}

// TestAScheduleChoosesOfItsChatsProgram: a model named alone for a schedule
// is one of what the chat's replies are made with, and taking a model back
// leaves another program chosen for it.
func TestAScheduleChoosesOfItsChatsProgram(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := programWorld(t, st)
		me := sw.owner.ID
		chat := sw.mainChat("SVA")
		sw.chat(me, "@alpha", "Plan the boss")
		sw.turn("A plan.")
		sw.do(me, "chat.set_model", M{"id": chat, "program": "codex"})
		sid := sw.do(me, "schedule.create", M{"chat": chat, "body": "Look.", "timing": M{"kind": "every", "minutes": 60}, "model": "luna"}).Ref
		check := func(want core.ModelChoice) {
			t.Helper()
			var s core.Schedule
			sw.ok("schedule", sw.db().Get(sw.ctx(), &s, store.Eq("id", sid)))
			if s.Chosen() != want {
				t.Errorf("the schedule is for %+v, not %+v", s.Chosen(), want)
			}
		}
		check(core.ModelChoice{Program: "codex", Model: "luna"})
		sw.do(me, "schedule.update", M{"id": sid, "program": "claude", "model": "big"})
		sw.do(me, "schedule.update", M{"id": sid, "model": nil})
		check(core.ModelChoice{Program: "claude"})
	})
}

// TestWorkOfTheProgramForALimitGoesOnInItsSession: work cut short while
// another program did it at a limit goes on where that one was.
func TestWorkOfTheProgramForALimitGoesOnInItsSession(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := programWorld(t, st)
		sw.do(sw.owner.ID, "workspace.agents.set", M{"at_limit": M{"claude": "codex"}})
		sw.limited(core.ProgramClaude)
		g, _ := sw.atWork()
		if g.Agent.Program != core.ProgramCodex {
			t.Fatalf("at the limit it works with %s", g.Agent.Program)
		}
		sw.quit(g)
		if on := sw.grant(); on.Agent.Program != core.ProgramCodex || !on.Session.Resume || sw.run(on.Ref.Run).ContinuesRun == "" {
			t.Errorf("went on with %s, %+v, continuing %q", on.Agent.Program, on.Session, sw.run(on.Ref.Run).ContinuesRun)
		}
	})
}

// TestTheWorkspacesProgramForALimit: where a workspace has one program go on
// for another at its limit, the work takes it by itself and is back with its
// own once the limit is over; where that could not run either, it waits.
func TestTheWorkspacesProgramForALimit(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := programWorld(t, st)
		me := sw.owner.ID
		sw.refused(engine.CodeInvalid, me, "workspace.agents.set", M{"at_limit": M{"claude": "claude"}})
		sw.refused(engine.CodeInvalid, me, "workspace.agents.set", M{"at_limit": M{"claude": "hal"}})
		sw.do(me, "workspace.agents.set", M{"at_limit": M{"claude": "codex"}})
		key := sw.do(me, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha", "effort": "high"}).Key
		if got := sw.turn("Done.").works(); got != "claude mid high" {
			t.Errorf("before the limit it works with %q", got)
		}
		sw.limited(core.ProgramClaude)
		sw.say(key, "Go on")
		if got := sw.turn("Done.").works(); got != "codex  high" {
			t.Errorf("at the limit it works with %q", got)
		}
		if task := sw.task(key); task.Program != "" {
			t.Errorf("the task is now for %q", task.Program)
		}
		sw.limited(core.ProgramCodex)
		sw.say(key, "Go on")
		sw.noGrant()
		sw.k.pass(time.Hour + time.Second)
		if got := sw.turn("Done.").works(); got != "claude mid high" {
			t.Errorf("after the limit it works with %q", got)
		}
		sw.do(me, "workspace.agents.set", M{"at_limit": M{"claude": ""}})
		sw.limited(core.ProgramClaude)
		sw.say(key, "Go on")
		sw.noGrant()
	})
}

// waitsFor is why the requested run on the task with key waits.
func (sw *seamWorld) waitsFor(key string) engine.WaitsFor {
	sw.t.Helper()
	var run core.Run
	sw.ok("the run waiting", sw.db().Get(sw.ctx(), &run, store.Eq("thread_id", sw.task(key).ThreadID), store.Eq("state", core.RunRequested)))
	waits, err := sw.e.RunsWaitFor(sw.ctx(), sw.db(), []core.Run{run}, sw.e.Now())
	sw.ok("waits", err)
	return waits[run.ID]
}
