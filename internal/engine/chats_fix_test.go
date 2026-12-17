package engine_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// lastOutcome is the facts the newest outcome told the chat carries, read
// from its line.
func (o *outcomeWorld) lastOutcome() *core.HandoffOutcome {
	o.t.Helper()
	line := o.eventsOf("handoff.updated")
	for _, ev := range slices.Backward(line) {
		data, _ := ev.Payload()
		if data.Outcome != nil {
			return data.Outcome
		}
	}
	return nil
}

// TestInAChatOnlyItsAgentAnswers: every person's message in a chat goes to
// the chat's agent, whatever it mentions, the opening one too; another
// agent named there is told nothing and starts nothing; a person named
// is told as ever.
func TestInAChatOnlyItsAgentAnswers(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia, bea := w.person("mia"), w.person("bea")
		alpha, beta := w.agent("alpha"), w.agent("beta")
		chat := w.chat(mia, "@alpha", "@beta and @bea, look at the arena")
		if run := w.openRun(alpha); run.TaskID != w.task(chat).ID || run.AskedBy != mia {
			t.Fatalf("the chat's agent, for the opening message: %+v", run)
		}
		if len(w.inbox(beta)) != 0 || len(w.runsOf(beta)) != 0 {
			t.Fatalf("another agent named: items %+v, runs %+v", w.inbox(beta), w.runsOf(beta))
		}
		if items := w.inbox(bea); len(items) != 1 || items[0].Type != core.NoteMentioned {
			t.Fatalf("a person named: %+v", items)
		}
		// A later message naming another agent alone: still the chat's.
		w.do(mia, "comment.create", M{"task": chat, "body": "@beta, the lights"})
		got := 0
		for _, n := range w.inbox(alpha) {
			if n.Type == core.NoteComment && n.AskedBy == mia {
				got++
			}
		}
		if got != 2 || len(w.inbox(beta)) != 0 || len(w.runsOf(beta)) != 0 {
			t.Fatalf("a later message: alpha's comments %d, beta's items %+v", got, w.inbox(beta))
		}
	})
}

// TestAChatIsToldATaskLeftOpen: a run that ends done and leaves its task
// open, waiting on no person, is told (left_open), with whether it posted
// a result, by the run's agent, once a run: the task's next run to start
// clears it. Each condition is told and cleared by itself: a second
// question after the first was answered is told; failed twice stays told
// through a wait on a person, and a third failure says nothing more.
// Failed twice counts runs that failed (not starting among them), not
// one a person stopped.
func TestAChatIsToldATaskLeftOpen(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world

		// Beta's run posts a result and leaves the arena open.
		c := o.claimOf("SVA-2")
		w.accept(o.r, c)
		if _, err := w.asRun(o.beta, c.Run.ID, "comment.create", M{"task": "SVA-2", "body": "Built, see the branch.", "kind": "result", "waiting_on": "@beta"}); err != nil {
			t.Fatal(err)
		}
		w.finish2(o.r, c, "Built.")
		out := o.lastOutcome()
		if len(o.told()) != 1 || out == nil || out.Outcome != core.OutcomeLeftOpen || !out.Result || out.By != o.beta {
			t.Fatalf("left open with a result: %d told, %+v", len(o.told()), out)
		}
		back := o.claimOf(o.chat)
		if item := back.Items[0]; item.Outcome == nil || item.Outcome.Outcome != core.OutcomeLeftOpen || !item.Outcome.Result || item.Outcome.By != "@beta" {
			t.Fatalf("the claim's outcome: %+v", back.Items)
		}
		w.finish(o.r, back, "Read it.")

		// Sent back: its next run starts, which clears left_open; it ends
		// done again with no result, told again.
		w.do(o.mia, "comment.create", M{"task": "SVA-2", "body": "@beta the arena needs walls"})
		c = o.claimOf("SVA-2")
		w.finish(o.r, c, "Walls.")
		out = o.lastOutcome()
		if len(o.told()) != 2 || out.Outcome != core.OutcomeLeftOpen || out.Result {
			t.Fatalf("left open again: %d told, %+v", len(o.told()), out)
		}
		w.finish(o.r, o.claimOf(o.chat), "Walls, I see.")

		// A question to mia: told; answered and the task given back to
		// beta to wait on, which clears it; a second question: told again.
		for i, q := range []string{"Round or square?", "Stone or wood?"} {
			d := w.do(w.owner.ID, "decision.open", M{"task": "SVA-2", "question": q, "ask": "@mia", "options": []M{{"label": "A"}, {"label": "B"}}})
			if got := len(o.told()); got != 3+i {
				t.Fatalf("question %d: %d told", i+1, got)
			}
			if out := o.lastOutcome(); out.Outcome != core.OutcomeWaiting || out.Decision != q || out.On != o.mia {
				t.Fatalf("question %d: %+v", i+1, out)
			}
			w.do(o.mia, "decision.pick", M{"id": d.Ref, "option": "A"})
			w.do(o.mia, "task.update", M{"id": "SVA-2", "waiting_on": "@beta"})
		}

		// Two runs failed, one of them not starting the program: told; a
		// stop by a person between does not break the two.
		fail := func(started bool) {
			t.Helper()
			w.do(o.mia, "comment.create", M{"task": "SVA-2", "body": "@beta again"})
			c := o.claimOf("SVA-2")
			reason := core.RunStartFailed
			if started {
				w.accept(o.r, c)
				reason = core.RunProgramError
			}
			if err := w.e.EndRun(w.ctx(), w.ws.ID, report(o.r, c), engine.RunEnd{State: core.RunFailed, Reason: reason}); err != nil {
				t.Fatal(err)
			}
		}
		before := len(o.told())
		fail(false)
		w.do(o.mia, "comment.create", M{"task": "SVA-2", "body": "@beta stop that"})
		c = o.claimOf("SVA-2")
		w.accept(o.r, c)
		w.do(o.mia, "run.stop", M{"id": c.Run.ID})
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(o.r, c), engine.RunEnd{State: core.RunStopped}); err != nil {
			t.Fatal(err)
		}
		if got := len(o.told()); got != before {
			t.Fatalf("one failure and a stop: %d told, want %d", got, before)
		}
		fail(true)
		if out := o.lastOutcome(); len(o.told()) != before+1 || out.Outcome != core.OutcomeFailed || out.By != o.beta || out.Reason != core.RunProgramError {
			t.Fatalf("failed twice: %d told, %+v", len(o.told()), out)
		}

		// Waiting on mia meanwhile is told by itself; a third failure says
		// nothing more while failed twice stands.
		w.do(o.mia, "task.update", M{"id": "SVA-2", "waiting_on": "@mia"})
		if got := len(o.told()); got != before+2 {
			t.Fatalf("waiting on a person after failed twice: %d told", got)
		}
		w.do(o.mia, "task.update", M{"id": "SVA-2", "waiting_on": "@beta"})
		fail(true)
		if got := len(o.told()); got != before+2 {
			t.Fatalf("a third failure: %d told", got)
		}
		var h core.Handoff
		if err := w.db().Get(w.ctx(), &h, store.Eq("chat_id", w.task(o.chat).ID), store.Eq("task_id", w.task("SVA-2").ID)); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(h.Told, core.OutcomeFailed) || slices.Contains(h.Told, core.OutcomeWaiting) {
			t.Fatalf("the row's conditions told: %v", h.Told)
		}
	})
}

// TestAChatHearsOnlyWhatItsAgentReads: the chat's agent hears of a task
// only while both its person and itself read the task's project: an
// outcome of a task moved where only the person reads is not told, and an
// outcome told before the agent lost that project is not handed by the
// claim, nor is the task in the claim's work.
func TestAChatHearsOnlyWhatItsAgentReads(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		ops := w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"}).Ref
		sva := w.task(o.chat).ProjectID
		w.do(w.owner.ID, "agent.update", M{"id": o.alpha, "scope": M{"projects": []string{sva}}})
		w.do(w.owner.ID, "task.update", M{"id": "SVA-3", "assignee": nil})
		moved := w.do(w.owner.ID, "task.move", M{"id": "SVA-3", "project": "OPS"}).Key
		w.do(o.mia, "task.update", M{"id": moved, "status": "Done"})
		if got := len(o.told()); got != 0 {
			t.Fatalf("a task the agent may not read: %d told", got)
		}

		// Told while both read; the agent loses the project before the claim.
		w.do(w.owner.ID, "agent.update", M{"id": o.alpha, "scope": nil})
		w.do(o.mia, "task.update", M{"id": moved, "status": "Todo"})
		w.do(o.mia, "task.update", M{"id": moved, "status": "Canceled"})
		if got := len(o.told()); got != 1 {
			t.Fatalf("both read: %d told", got)
		}
		w.do(w.owner.ID, "agent.update", M{"id": o.alpha, "scope": M{"projects": []string{sva}}})
		w.do(o.mia, "comment.create", M{"task": o.chat, "body": "Where are we?"})
		c := o.claimOf(o.chat)
		for _, item := range c.Items {
			if item.Type == core.NoteHandoff && item.Outcome != nil && item.Outcome.Task == moved {
				t.Fatalf("an outcome the agent may no longer hear: %+v", item)
			}
		}
		for _, work := range c.Work {
			if work.Key == moved {
				t.Fatalf("work the agent may not read: %+v", c.Work)
			}
		}
		_ = ops
	})
}

// TestAChatIsAPersonsToKeep: no run, nor agent, renames, archives,
// deletes or restores a chat; a caller who may not reach the chat's
// project is told that before anything says it is a chat. An archived
// chat starts nothing, its open runs asked to stop; an approval asked on
// a chat and answered wakes its agent.
func TestAChatIsAPersonsToKeep(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		other := w.chat(o.mia, "@alpha", "Another plan")
		c := o.claimOf(o.chat)
		for _, a := range []struct {
			typ  string
			args M
		}{
			{"task.update", M{"id": other, "title": "Renamed"}},
			{"task.update", M{"id": other, "archived": true}},
			{"task.delete", M{"id": other}},
		} {
			if _, err := w.asRun(o.alpha, c.Run.ID, a.typ, a.args); !isCode(err, engine.CodeForbidden) {
				t.Fatalf("a run's %s %v: %v", a.typ, a.args, err)
			}
		}
		w.do(o.mia, "task.delete", M{"id": other})
		if _, err := w.asRun(o.alpha, c.Run.ID, "task.restore", M{"id": other}); !isCode(err, engine.CodeForbidden) {
			t.Fatalf("a run's restore: %v", err)
		}
		w.do(o.mia, "task.restore", M{"id": other})

		// An approval on the chat, answered: the chat's agent is woken.
		d, err := w.asRun(o.alpha, c.Run.ID, "decision.open", M{"task": o.chat, "kind": core.DecisionApproval, "question": "Merge SVA-2 into main?"})
		if err != nil {
			t.Fatal(err)
		}
		if chat := w.task(o.chat); chat.WaitingOnID != "" {
			t.Fatalf("a chat waits on no one: %+v", chat)
		}
		w.finish(o.r, c, "Asked.")
		w.do(o.mia, "decision.pick", M{"id": d.Ref, "outcome": core.OutcomeApproved})
		if run := w.openRun(o.alpha); run.TaskID != w.task(o.chat).ID || run.CauseType != core.NotePicked {
			t.Fatalf("the answer wakes the chat's agent: %+v", run)
		}

		// Archived: its open run is asked to stop, and a message starts
		// nothing.
		w.do(o.mia, "task.update", M{"id": o.chat, "archived": true})
		for _, run := range w.runsOf(o.alpha) {
			if run.TaskID == w.task(o.chat).ID && run.Open() {
				t.Fatalf("an archived chat's run: %+v", run)
			}
		}
		runs := len(w.runsOf(o.alpha))
		w.do(o.mia, "comment.create", M{"task": o.chat, "body": "Still there?"})
		if got := len(w.runsOf(o.alpha)); got != runs {
			t.Fatalf("a message to an archived chat: %d runs, then %d", runs, got)
		}

		// A caller who may not reach the chat's project is told so first.
		ops := w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"}).Ref
		bea := w.person("bea")
		w.do(w.owner.ID, "member.update", M{"id": bea, "scope": M{"projects": []string{ops}}})
		for _, a := range []struct {
			typ  string
			args M
		}{
			{"task.update", M{"id": other, "status": "Done"}},
			{"task.update", M{"id": other, "title": "Mine"}},
			{"task.take", M{"id": other}},
			{"task.move", M{"id": other, "project": "OPS"}},
			{"relation.add", M{"task": other, "other": "SVA-2"}},
		} {
			_, err := w.try(bea, a.typ, a.args)
			var e *engine.Error
			if !errors.As(err, &e) || e.Code != engine.CodeForbidden || e.Reason == engine.ReasonChat {
				t.Fatalf("%s by a caller out of reach: %v", a.typ, err)
			}
		}
	})
}

// TestAChatIsNoTaskElsewhere: resources, watches and notes refuse a chat;
// a suspended agent takes none; a chat on a status deleted moves to an
// open one and still answers; a project's new key renames its chats; the
// new task's kind is task; the trash's purge takes deleted chats, and
// the hand-offs of purged tasks with the items they made.
func TestAChatIsNoTaskElsewhere(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		for _, a := range []struct {
			typ  string
			args M
		}{
			{"resource.create", M{"name": "gpu"}},
		} {
			w.do(w.owner.ID, a.typ, a.args)
		}
		for _, a := range []struct {
			typ  string
			args M
		}{
			{"resource.acquire", M{"resource": "gpu", "task": o.chat}},
			{"watch.set", M{"type": "task", "subject": o.chat}},
			{"notify", M{"user": "@mia", "task": o.chat, "message": "hi"}},
		} {
			_, err := w.try(w.owner.ID, a.typ, a.args)
			var e *engine.Error
			if !errors.As(err, &e) || e.Reason != engine.ReasonChat {
				t.Fatalf("%s of a chat: %v", a.typ, err)
			}
		}
		w.do(w.owner.ID, "member.update", M{"id": o.beta, "suspended": true})
		if _, err := w.try(o.mia, "chat.create", M{"project": "SVA", "agent": "@beta", "message": "hi"}); !isCode(err, engine.CodeInvalid) {
			t.Fatalf("a chat with a suspended agent: %v", err)
		}
		if kind := w.task("SVA-2").Kind; kind != core.TaskOrdinary {
			t.Fatalf("a new task's kind: %q", kind)
		}

		// The chat's status deleted: it moves to an open one, and answers.
		chat := w.task(o.chat)
		var todo core.Status
		if err := w.db().Get(w.ctx(), &todo, store.Eq("id", chat.StatusID)); err != nil {
			t.Fatal(err)
		}
		var all []core.Status
		if err := w.db().List(w.ctx(), &all, store.Where(store.Eq("project_id", chat.ProjectID), store.Live)); err != nil {
			t.Fatal(err)
		}
		moveTo := ""
		for _, s := range all {
			if s.ID != todo.ID && s.Category == core.CatDone {
				moveTo = s.ID
			}
		}
		w.do(w.owner.ID, "status.delete", M{"id": todo.ID, "move_to": moveTo})
		chat = w.task(o.chat)
		var now core.Status
		if err := w.db().Get(w.ctx(), &now, store.Eq("id", chat.StatusID)); err != nil || !core.OpenCategory(now.Category) || now.ID == todo.ID {
			t.Fatalf("the chat's status after its own was deleted: %+v, %v", now, err)
		}
		runs := len(w.runsOf(o.alpha))
		w.do(o.mia, "comment.create", M{"task": o.chat, "body": "Still with me?"})
		if got := len(w.runsOf(o.alpha)); got != runs+1 {
			t.Fatalf("a message after the status went: %d runs, then %d", runs, got)
		}

		// Its project's new key: the chat's key follows.
		w.do(w.owner.ID, "project.update", M{"id": "SVA", "key": "SAM"})
		if got := w.task(chat.ID).Key; got != "SAM-1" {
			t.Fatalf("the chat's key after the project's changed: %s", got)
		}
		w.finish(o.r, o.claimOf("SAM-1"), "Here.")

		// The trash purged: a deleted chat goes with its messages, a task
		// purged takes its hand-off rows and the items they made.
		other := w.do(o.mia, "chat.create", M{"project": "SAM", "agent": "@alpha", "message": "Another plan"}).Key
		w.finish(o.r, o.claimOf(other), "Hi.")
		w.do(o.mia, "task.update", M{"id": "SAM-2", "status": "Done"})
		if len(o.told()) == 0 {
			t.Fatal("no outcome told before the purge")
		}
		w.do(o.mia, "task.delete", M{"id": other})
		w.do(o.mia, "task.delete", M{"id": "SAM-2"})
		if _, _, err := w.e.PurgeTrash(w.ctx(), -time.Hour); err != nil {
			t.Fatal(err)
		}
		otherID := w.eventsOf("chat.created")[1].EntityID
		if n := w.rows("tasks", store.Eq("id", otherID)) + w.rows("comments", store.Eq("task_id", otherID)); n != 0 {
			t.Fatalf("a deleted chat purged: %d rows left", n)
		}
		if n := w.rows("handoffs", store.Eq("chat_id", chat.ID)); n != 1 {
			t.Fatalf("hand-offs left after a task's purge: %d, want SAM-3's alone", n)
		}
		for _, n := range o.told() {
			if n.Snippet != "" && strings.HasPrefix(n.Snippet, "SAM-2 ") {
				t.Fatalf("an item of a purged hand-off: %+v", n)
			}
		}
	})
}

// TestAnInheritedHandoffIsTheEngines: a worker that may reach only its
// own task's project still makes a task there, and the chat in another
// project hands it off all the same: the row is the engine's bookkeeping.
func TestAnInheritedHandoffIsTheEngines(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		ops := w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"}).Ref
		w.do(w.owner.ID, "agent.update", M{"id": o.beta, "scope": M{"projects": []string{ops}}})
		r := w.computer(o.mia, "OPS")
		w.set(r, map[string]any{"parallel": 8})
		w.do(o.mia, "comment.create", M{"task": o.chat, "body": "Ops too"})
		c := o.claimOf(o.chat)
		made, err := w.asRun(o.alpha, c.Run.ID, "task.create", M{"project": "OPS", "title": "The servers", "assignee": "@beta"})
		if err != nil {
			t.Fatal(err)
		}
		w.finish(o.r, c, "Beta has the servers.")
		worker := w.claim(r)
		if worker.Task.Key != made.Key {
			t.Fatalf("the worker's run: %s", worker.Task.Key)
		}
		sub, err := w.asRun(o.beta, worker.Run.ID, "task.create", M{"project": "OPS", "title": "The disks"})
		if err != nil {
			t.Fatalf("a worker out of the chat's project makes a task: %v", err)
		}
		if got := w.handoffsOf(o.chat)[sub.Key]; got != core.HandoffCreated {
			t.Fatalf("the inherited hand-off: %v", w.handoffsOf(o.chat))
		}
	})
}

// TestAChatsOutcomesKeepToTheCapsAndWait: an outcome's run counts against
// its agent's own cap of 12 an hour too: past it the outcome waits,
// pending. An outcome whose run was asked, its person then suspended, is
// not spent when the clock ends that run: it waits, and starts once they
// are back.
func TestAChatsOutcomesKeepToTheCapsAndWait(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world

		// Its agent's own cap: twelve runs it asked of itself elsewhere.
		w.do(o.mia, "task.create", M{"project": "SVA", "title": "Elsewhere"})
		w.ownRunsOf(o.alpha, "SVA-4", 12, 1)
		before := len(w.runsOf(o.alpha))
		w.do(o.mia, "task.update", M{"id": "SVA-2", "status": "Done"})
		told := o.told()
		if len(told) != 1 || told[0].RunID != "" || len(w.runsOf(o.alpha)) != before {
			t.Fatalf("past the agent's cap: %+v, runs %d then %d", told, before, len(w.runsOf(o.alpha)))
		}
		if _, err := w.db().Delete(w.ctx(), "runs", store.Eq("task_id", w.task("SVA-4").ID)); err != nil {
			t.Fatal(err)
		}
		w.expire()
		run := w.openRun(o.alpha)
		if run.CauseType != core.NoteHandoff {
			t.Fatalf("the cap gone, the clock starts the outcome: %+v", run)
		}

		// Its person suspended before the claim: the run ends, the outcome
		// waits; back, it starts again.
		w.do(w.owner.ID, "member.update", M{"id": o.mia, "suspended": true})
		w.expire()
		if got := w.run(run.ID); got.State != core.RunNotStarted {
			t.Fatalf("the run for a suspended person: %+v", got)
		}
		if items := o.told(); items[len(items)-1].RunID != "" {
			t.Fatalf("the outcome was spent on a run that never started: %+v", items)
		}
		w.do(w.owner.ID, "member.update", M{"id": o.mia, "suspended": false})
		w.expire()
		c := o.claimOf(o.chat)
		if len(c.Items) != 1 || c.Items[0].Outcome == nil || c.Items[0].Outcome.Outcome != core.OutcomeDone {
			t.Fatalf("the outcome after its person came back: %+v", c.Items)
		}
	})
}

// TestAChatGoesOnInItsSessionAfterALimit: a chat's run in the main
// checkout that meets a usage limit goes on in the same session.
func TestAChatGoesOnInItsSessionAfterALimit(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		w.agent("alpha")
		w.do(mia, "task.create", M{"project": "SVA", "title": "A task"})
		r := w.computer(mia, "SVA")
		w.worktrees(r, "SVA")
		w.chat(mia, "@alpha", "Plan it")
		c := w.claim(r)
		if c.Place.Mode != core.PlaceMain {
			t.Fatalf("the chat's place: %+v", c.Place)
		}
		w.accept(r, c)
		w.limited(r, c)
		k.pass(5 * time.Hour)
		w.online(r)
		again := w.claim(r)
		if !again.Conversation.Resume || again.ContinuesRun != c.Run.ID {
			t.Fatalf("after the limit: resume %v, continues %q", again.Conversation.Resume, again.ContinuesRun)
		}
	})
}

// TestAChatsTextStaysItsOwn: a token in a handed-off task's title reaches
// neither the outcome nor the work a claim hands; a move into a project
// where the task's status is closed tells the chat it is; a search index
// rebuilt holds no chat.
func TestAChatsTextStaysItsOwn(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		secret := "qd_a1b2c3d4_" + strings.Repeat("a1", 20)
		w.do(o.mia, "task.update", M{"id": "SVA-2", "title": "The arena " + secret})
		w.do(o.mia, "task.update", M{"id": "SVA-2", "status": "Done"})
		c := o.claimOf(o.chat)
		raw := strings.Join(func() []string {
			var out []string
			for _, i := range c.Items {
				if i.Outcome != nil {
					out = append(out, i.Outcome.Title)
				}
				out = append(out, i.Text)
			}
			for _, wi := range c.Work {
				out = append(out, wi.Title)
			}
			return out
		}(), "\n")
		if strings.Contains(raw, secret) || !strings.Contains(raw, "The arena") {
			t.Fatalf("a token in a claim: %s", raw)
		}
		w.finish(o.r, c, "Done.")

		// Moved where the same status name is closed: told closed.
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		ops := w.task(w.do(w.owner.ID, "task.create", M{"project": "OPS", "title": "x"}).Key).ProjectID
		var opsTodo core.Status
		if err := w.db().Get(w.ctx(), &opsTodo, store.Eq("project_id", ops), store.Eq("name", "Todo")); err != nil {
			t.Fatal(err)
		}
		w.do(w.owner.ID, "status.update", M{"id": opsTodo.ID, "category": core.CatDone})
		before := len(o.told())
		w.do(w.owner.ID, "task.update", M{"id": "SVA-3", "assignee": nil})
		w.do(w.owner.ID, "task.move", M{"id": "SVA-3", "project": "OPS"})
		if out := o.lastOutcome(); len(o.told()) != before+1 || out.Outcome != core.OutcomeDone {
			t.Fatalf("moved into a closed status: %d told, %+v", len(o.told())-before, out)
		}

		// The index rebuilt: the chat's words are not in it.
		if err := w.e.Reindex(w.ctx(), w.ws.ID); err != nil {
			t.Fatal(err)
		}
		hits, err := w.db().Search(w.ctx(), store.SearchQuery{Text: "boss", Viewer: o.mia})
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hits {
			if h.ScopeID == w.task(o.chat).ID {
				t.Fatalf("a chat in the rebuilt index: %+v", h)
			}
		}
	})
}

// TestAResultOnAHandedOffTaskIsTheChats: a result posted on a task a
// chat's run made is not handed back to the chat's agent as the task's
// creator (no item, no run of it on the task, the task not set waiting on
// it): the chat hears it, once, as left open with a result. On a task the
// same agent made outside a chat, the result goes back to it as before.
func TestAResultOnAHandedOffTaskIsTheChats(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		runsOn := func(key string) int {
			n := 0
			for _, run := range w.runsOf(o.alpha) {
				if run.TaskID == w.task(key).ID {
					n++
				}
			}
			return n
		}
		itemsOn := func(key string) int {
			n := 0
			for _, item := range o.inbox(o.alpha) {
				if item.TaskID == w.task(key).ID {
					n++
				}
			}
			return n
		}

		c := o.claimOf("SVA-2")
		w.accept(o.r, c)
		if _, err := w.asRun(o.beta, c.Run.ID, "comment.create", M{"task": "SVA-2", "body": "Built, see the branch.", "kind": "result"}); err != nil {
			t.Fatal(err)
		}
		w.finish2(o.r, c, "Built.")
		if n, items, waits := runsOn("SVA-2"), itemsOn("SVA-2"), w.task("SVA-2").WaitingOnID; n != 0 || items != 0 || waits != "" {
			t.Fatalf("the result handed back to the chat's agent: %d runs, %d items, waiting on %q", n, items, waits)
		}
		if out := o.lastOutcome(); len(o.told()) != 1 || out == nil || out.Outcome != core.OutcomeLeftOpen || !out.Result {
			t.Fatalf("the chat told: %d, %+v", len(o.told()), out)
		}
		w.finish(o.r, o.claimOf(o.chat), "Read it.")

		// Outside a chat: a task alpha makes for beta in its run on a task of mia's.
		plan := w.do(o.mia, "task.create", M{"project": "SVA", "title": "Plan the gates", "assignee": "@alpha"}).Key
		c = o.claimOf(plan)
		w.accept(o.r, c)
		made, err := w.asRun(o.alpha, c.Run.ID, "task.create", M{"project": "SVA", "title": "The gates", "assignee": "@beta"})
		if err != nil {
			t.Fatal(err)
		}
		key := made.Key
		w.finish2(o.r, c, "Planned.")
		c = o.claimOf(key)
		w.accept(o.r, c)
		if _, err := w.asRun(o.beta, c.Run.ID, "comment.create", M{"task": key, "body": "Gates done.", "kind": "result"}); err != nil {
			t.Fatal(err)
		}
		w.finish2(o.r, c, "Gates.")
		if n, waits := runsOn(key), w.task(key).WaitingOnID; n != 1 || waits != o.alpha {
			t.Fatalf("a result on the agent's own task: %d runs of it, waiting on %q", n, waits)
		}
	})
}

// TestAResultIsToldHoweverTheRunEnds: a result on a handed-off task is
// told to the chat as left open with a result when the run that posted it
// ends in any way with the task open (failed, stopped, as well as done),
// and at once when it is posted with no run at work on the task; once a
// result. A chat that will not hear it (archived) leaves the result to go
// back to the task's creator as before.
func TestAResultIsToldHoweverTheRunEnds(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ends := map[string]func(w *world, o *outcomeWorld, c *engine.Claim){
			"failed": func(w *world, o *outcomeWorld, c *engine.Claim) {
				if err := w.e.EndRun(w.ctx(), w.ws.ID, report(o.r, c), engine.RunEnd{State: core.RunFailed, Reason: core.RunProgramError}); err != nil {
					t.Fatal(err)
				}
			},
			"stopped": func(w *world, o *outcomeWorld, c *engine.Claim) {
				w.do(o.mia, "run.stop", M{"id": c.Run.ID})
				if err := w.e.EndRun(w.ctx(), w.ws.ID, report(o.r, c), engine.RunEnd{State: core.RunStopped}); err != nil {
					t.Fatal(err)
				}
			},
			"at a usage limit": func(w *world, o *outcomeWorld, c *engine.Claim) {
				if err := w.e.EndRun(w.ctx(), w.ws.ID, report(o.r, c), engine.RunEnd{State: core.RunFailed, Reason: core.RunUsageLimit}); err != nil {
					t.Fatal(err)
				}
			},
		}
		for name, end := range ends {
			o := newOutcomeWorld(t, st)
			w := o.world
			c := o.claimOf("SVA-2")
			w.accept(o.r, c)
			if _, err := w.asRun(o.beta, c.Run.ID, "comment.create", M{"task": "SVA-2", "body": "Built.", "kind": "result"}); err != nil {
				t.Fatal(err)
			}
			if len(o.told()) != 0 {
				t.Fatalf("%s: told while the run works", name)
			}
			end(w, o, c)
			if out := o.lastOutcome(); len(o.told()) != 1 || out == nil || out.Outcome != core.OutcomeLeftOpen || !out.Result {
				t.Fatalf("%s: %d told, %+v", name, len(o.told()), out)
			}
		}

		// No run at work: told at once, each result once.
		o := newOutcomeWorld(t, st)
		w := o.world
		for i, body := range []string{"Built by hand.", "Built again by hand."} {
			w.do(o.mia, "comment.create", M{"task": "SVA-2", "body": body, "kind": "result"})
			if out := o.lastOutcome(); len(o.told()) != i+1 || out == nil || out.Outcome != core.OutcomeLeftOpen || !out.Result || out.By != o.mia {
				t.Fatalf("result %d with no run: %d told, %+v", i+1, len(o.told()), out)
			}
		}

		// The chat archived: it hears nothing, and the result goes back to
		// its creator, alpha, as to any creator.
		o = newOutcomeWorld(t, st)
		w = o.world
		w.do(o.mia, "task.update", M{"id": o.chat, "archived": true})
		c := o.claimOf("SVA-2")
		w.accept(o.r, c)
		if _, err := w.asRun(o.beta, c.Run.ID, "comment.create", M{"task": "SVA-2", "body": "Built.", "kind": "result"}); err != nil {
			t.Fatal(err)
		}
		w.finish2(o.r, c, "Built.")
		if waits := w.task("SVA-2").WaitingOnID; waits != o.alpha || len(o.told()) != 0 {
			t.Fatalf("archived chat: waiting on %q, %d told", waits, len(o.told()))
		}
	})
}
