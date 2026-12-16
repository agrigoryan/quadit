package engine_test

// What a run may still do: it goes on only while its workspace, project
// and task are there and its agent and person still stand where it works
// (goOn); a task moved, trashed or closed, a question answered, a
// continuation that cannot resume, each settled so, never left waiting.

import (
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestTheClockGoesRoundEveryWorkspace: a deleted workspace's runs are not
// looked at, and the next workspace's lapsed claim is put back all the
// same.
func TestTheClockGoesRoundEveryWorkspace(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		gone, w := newWorld(t, st), newWorld(t, st)
		gone.e = w.e
		k := w.withClock()
		for _, x := range []*world{gone, w} {
			x.do(x.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
			x.agent("alpha")
			x.do(x.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		}
		lost := gone.claim(gone.computer(gone.owner.ID, "SVA"))
		c := w.claim(w.computer(w.owner.ID, "SVA"))
		if _, err := st.Update(w.ctx(), "workspaces", map[string]any{"deleted_at": w.e.Now()}, store.Eq("id", gone.ws.ID)); err != nil {
			t.Fatal(err)
		}
		k.pass(time.Minute)
		w.expire()
		if r := w.run(c.Run.ID); r.State != core.RunRequested {
			t.Fatalf("the lapsed claim after a deleted workspace: %+v", r)
		}
		if r := gone.run(lost.Run.ID); r.State != core.RunClaimed {
			t.Fatalf("a deleted workspace's run was written: %+v", r)
		}
	})
}

// TestAPersonWhoLeftOneWorkspaceIsGoneFromIt: a person removed from this
// workspace but still a member of another no longer has runs here.
func TestAPersonWhoLeftOneWorkspaceIsGoneFromIt(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w, other := newWorld(t, st), newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		bea := w.person("bea")
		other.do(other.owner.ID, "member.add", M{"user": bea, "handle": "bea", "role": "member"})
		w.do(bea, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		run := w.openRun(alpha)
		w.do(w.owner.ID, "member.remove", M{"id": "@bea"})
		w.expire()
		if r := w.run(run.ID); r.Open() {
			t.Fatalf("a run for a person who left, still a member elsewhere: %+v", r)
		}
	})
}

// TestARunGoesOnOnlyWhileItMay: a run whose agent may no longer reach its
// project is claimed by no computer; one whose person may no longer write
// there takes no report, and its end is kept but posts no reply; one of a
// project in the trash is claimed by none.
func TestARunGoesOnOnlyWhileItMay(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		w.agent("alpha")
		bea := w.person("bea")
		comp := w.computer(w.owner.ID, "SVA", "OPS")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		w.do(w.owner.ID, "agent.update", M{"id": "@alpha", "scope": M{"projects": []string{"OPS"}}})
		w.noClaim(comp)
		w.do(w.owner.ID, "agent.update", M{"id": "@alpha", "scope": nil})

		beas := w.computer(bea, "SVA", "OPS")
		key := w.do(bea, "task.create", M{"project": "OPS", "title": "Rotate the keys", "assignee": "@alpha"}).Key
		c := w.claim(beas)
		w.accept(beas, c)
		w.do(w.owner.ID, "member.update", M{"id": "@bea", "scope": M{"read_only": true}})
		_, err := w.e.RenewRun(w.ctx(), w.ws.ID, report(beas, c))
		claimLost(t, err)
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(beas, c), engine.RunEnd{State: core.RunDone, Final: "Rotated."}); err != nil {
			t.Fatal(err)
		}
		if r := w.run(c.Run.ID); r.State != core.RunDone || r.Summary != "Rotated." {
			t.Fatalf("the end of a run whose person may no longer write: %+v", r)
		}
		for _, cm := range w.commentsOn(key) {
			if cm.RunID != "" {
				t.Fatalf("a reply was posted for a person who may no longer write: %q", cm.Body)
			}
		}

		w.do(w.owner.ID, "project.delete", M{"id": "SVA"})
		w.noClaim(comp)
	})
}

// TestAMovedTasksRunsStopAndAskAgain: a task that moves asks its run to
// stop, claimed or running: one claimed ends stopped at once, one running
// is stopped by its computer or, past two minutes, by the clock; its
// token stops at once and its own row keeps the project it ran in. The
// conversation follows the task and gives up its program session, and
// what the run carried is asked again in the new project, where a
// computer with a folder for it starts afresh.
func TestAMovedTasksRunsStopAndAskAgain(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		alpha := w.agent("alpha")
		sva, ops := w.computer(w.owner.ID, "SVA"), w.computer(w.owner.ID, "OPS")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		waiting := w.claim(sva)
		w.do(w.owner.ID, "task.move", M{"id": key, "project": "OPS"})
		if r := w.run(waiting.Run.ID); r.State != core.RunStopped {
			t.Fatalf("a claimed run of a task moved: %+v", r)
		}
		w.noClaim(sva)
		c := w.claim(ops)
		if c.Task.Project != "OPS" || len(c.Items) != 1 || c.Items[0].Type != core.NoteAssigned {
			t.Fatalf("the run asked again after the move: %s %d", c.Task.Project, len(c.Items))
		}
		w.accept(ops, c)
		opsID := w.run(c.Run.ID).ProjectID

		// Running, stopped by its computer.
		w.do(w.owner.ID, "task.move", M{"id": "OPS-1", "project": "SVA"})
		r := w.run(c.Run.ID)
		if r.State != core.RunRunning || r.StopRequestedAt == 0 || r.ProjectID != opsID {
			t.Fatalf("a running run of a task moved: %+v", r)
		}
		if _, err := w.asRun(alpha, c.Run.ID, "comment.create", M{"task": key, "body": "Still here."}); err == nil {
			t.Fatal("a moved run's token still acts")
		}
		var conv core.Conversation
		if err := w.db().Get(w.ctx(), &conv, store.Eq("agent_id", alpha)); err != nil {
			t.Fatal(err)
		}
		if conv.ProjectID == opsID || conv.SessionState == core.SessionOK || conv.NativeSession != "" {
			t.Fatalf("the conversation of a task moved: %+v", conv)
		}
		w.renew(ops, c)
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(ops, c), engine.RunEnd{State: core.RunStopped}); err != nil {
			t.Fatal(err)
		}
		again := w.claim(sva)
		if again.Task.Project != "SVA" || again.Conversation.Resume || again.ContinuesRun != "" || len(again.Items) == 0 {
			t.Fatalf("the run asked again after a running run was moved: %s", seen(again))
		}
		w.accept(sva, again)

		// Running, its stop never said: the clock ends it stopped.
		w.do(w.owner.ID, "task.move", M{"id": key, "project": "OPS"})
		k.pass(2*time.Minute + time.Second)
		w.expire()
		if r := w.run(again.Run.ID); r.State != core.RunStopped {
			t.Fatalf("a moved run whose stop was not said: %+v", r)
		}
		w.online(ops)
		if last := w.claim(ops); last.Task.Project != "OPS" || last.Conversation.Resume {
			t.Fatalf("after the clock stopped a moved run: %s", seen(last))
		}

		// Requested: not started, and asked again in the new project.
		beta := w.agent("beta")
		other := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Paint the sky", "assignee": "@beta"}).Key
		first := w.openRun(beta)
		w.do(w.owner.ID, "task.move", M{"id": other, "project": "OPS"})
		if r := w.run(first.ID); r.State != core.RunNotStarted {
			t.Fatalf("a requested run of a task moved: %+v", r)
		}
		if next := w.openRun(beta); next.ProjectID != opsID || next.State != core.RunRequested {
			t.Fatalf("the run asked again after a requested run was moved: %+v", next)
		}
	})
}

// finish2 ends a running run done with final.
func (w *world) finish2(r core.Runner, c *engine.Claim, final string) {
	w.t.Helper()
	if err := w.e.EndRun(w.ctx(), w.ws.ID, report(r, c), engine.RunEnd{State: core.RunDone, Final: final}); err != nil {
		w.t.Fatal(err)
	}
}

// limited ends a running run with a usage limit.
func (w *world) limited(r core.Runner, c *engine.Claim) {
	w.t.Helper()
	if err := w.e.EndRun(w.ctx(), w.ws.ID, report(r, c), engine.RunEnd{State: core.RunFailed, Reason: core.RunUsageLimit}); err != nil {
		w.t.Fatal(err)
	}
}

// TestAContinuationThatCannotResumeStartsAfresh: a run that was to go on in
// a session after a usage limit starts afresh, with what it carried and
// saying the last run was cut short, once its computer is removed or its
// session is lost; met by the limit again before it starts, it still goes
// on in that session.
func TestAContinuationThatCannotResumeStartsAfresh(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		laptop := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(laptop)
		w.accept(laptop, c)
		w.limited(laptop, c)
		next := w.openRun(alpha)
		if next.ContinuesRun != c.Run.ID {
			t.Fatalf("after a usage limit: %+v", next)
		}

		// Met by the limit again before its program took the prompt.
		k.pass(5 * time.Hour)
		w.online(laptop)
		again := w.claim(laptop)
		if !again.Conversation.Resume || again.ContinuesRun != c.Run.ID {
			t.Fatalf("the continuation's claim: resume %v, continues %q", again.Conversation.Resume, again.ContinuesRun)
		}
		w.limited(laptop, again)
		if next := w.openRun(alpha); next.ContinuesRun != c.Run.ID {
			t.Fatalf("a continuation met by the limit again: %+v", next)
		}

		// Its computer removed.
		if err := w.st.Write(w.ctx(), w.ws.ID, func(tx store.Tx) error {
			return engine.EndComputerRuns(w.ctx(), tx, w.ws.ID, laptop.ID, time.UnixMilli(w.e.Now()))
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.db().Update(w.ctx(), "runners", map[string]any{"removed_at": w.e.Now()}, store.Eq("id", laptop.ID)); err != nil {
			t.Fatal(err)
		}
		desk := w.computer(w.owner.ID, "SVA")
		fresh := w.claim(desk)
		if fresh.ContinuesRun != "" || fresh.Conversation.Resume || fresh.Conversation.NativeSession != "" || !fresh.Interrupted || len(fresh.Items) == 0 {
			t.Fatalf("a continuation whose computer was removed: continues %q, resume %v, session %q, interrupted %v, %d items",
				fresh.ContinuesRun, fresh.Conversation.Resume, fresh.Conversation.NativeSession, fresh.Interrupted, len(fresh.Items))
		}

		// Its session lost, on the same computer.
		w.accept(desk, fresh)
		w.limited(desk, fresh)
		if _, err := w.db().Update(w.ctx(), "conversations", map[string]any{"session_state": core.SessionLost}, store.Eq("agent_id", alpha)); err != nil {
			t.Fatal(err)
		}
		k.pass(5 * time.Hour)
		w.online(desk)
		lost := w.claim(desk)
		if lost.ContinuesRun != "" || lost.Conversation.Resume || lost.Conversation.NativeSession != "" || len(lost.Items) == 0 {
			t.Fatalf("a continuation whose session was lost: continues %q, resume %v, %d items", lost.ContinuesRun, lost.Conversation.Resume, len(lost.Items))
		}
	})
}

// TestWorkThatNoLongerAsksIsSettled: the clock settles a waiting run whose
// task was closed; trashing a task asks its running run to stop, and Stop
// works on a run of a task in the trash; closing a task leaves its running
// run to finish.
func TestWorkThatNoLongerAsksIsSettled(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		closed := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Closed", "assignee": "@alpha"}).Key
		w.do(w.owner.ID, "task.update", M{"id": closed, "status": "done"})
		w.expire()
		for _, r := range w.runsOf(alpha) {
			if r.Open() {
				t.Fatalf("a waiting run of a closed task after the clock: %+v", r)
			}
		}

		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(comp)
		w.accept(comp, c)
		w.do(w.owner.ID, "task.update", M{"id": key, "status": "done"})
		w.renew(comp, c)
		w.do(w.owner.ID, "task.delete", M{"id": key})
		if r := w.run(c.Run.ID); r.StopRequestedAt == 0 {
			t.Fatalf("a running run of a task trashed: %+v", r)
		}

		w.do(w.owner.ID, "task.restore", M{"id": key})
		w.do(w.owner.ID, "comment.create", M{"task": key, "body": "@alpha once more"})
		w.do(w.owner.ID, "task.update", M{"id": key, "status": "todo"})
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(comp, c), engine.RunEnd{State: core.RunStopped}); err != nil {
			t.Fatal(err)
		}
		open := w.openRun(alpha)
		w.do(w.owner.ID, "task.delete", M{"id": key})
		w.do(w.owner.ID, "run.stop", M{"id": open.ID})
		if r := w.run(open.ID); r.Open() {
			t.Fatalf("a run stopped on a task in the trash: %+v", r)
		}
	})
}

// TestOnlyWhatStillAsksStartsARun: a question answered before a computer
// takes the run asks nothing; an assignment taken away and given again by
// another is the other's.
func TestOnlyWhatStillAsksStartsARun(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		bea := w.person("bea")
		comp := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss"}).Key
		d := w.do(w.owner.ID, "decision.open", M{"task": key, "question": "Ink or pencil?", "ask": "@alpha", "options": []M{{"label": "Ink"}, {"label": "Pencil"}}}).Ref
		w.do(w.owner.ID, "decision.close", M{"id": d})
		w.expire()
		w.noClaim(comp)

		w.do(w.owner.ID, "task.update", M{"id": key, "assignee": "@alpha"})
		w.do(w.owner.ID, "task.update", M{"id": key, "assignee": nil})
		w.do(bea, "task.update", M{"id": key, "assignee": "@alpha"})
		w.expire()
		for _, r := range w.runsOf(alpha) {
			if r.Open() && r.AskedBy != bea {
				t.Fatalf("an open run for the one who gave the task first: %+v", r)
			}
		}
		_ = id.New
	})
}

// TestAnUnclearAnswerAsksOnlyWhileItsQuestionIsOpen: an answer found
// unclear asks its agent again only while the question is open and asks
// it; closed as no longer needed, it starts nothing.
func TestAnUnclearAnswerAsksOnlyWhileItsQuestionIsOpen(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss"}).Key
		d := w.do(w.owner.ID, "decision.open", M{"task": key, "question": "Ink or pencil?", "ask": "@alpha", "options": []M{{"label": "Ink"}, {"label": "Pencil"}}}).Ref
		w.do(alpha, "decision.pick", M{"id": d, "option": 1})
		w.do(w.owner.ID, "decision.unclear", M{"id": d, "note": "Which ink?"})
		if n := w.lastItem(alpha); n.Type != core.NoteUnclear {
			t.Fatalf("the agent's last item: %+v", n)
		}
		w.do(w.owner.ID, "decision.close", M{"id": d})
		w.expire()
		w.noClaim(comp)
	})
}

// TestOnlyRecentEmptyRunsHoldAnAgentBack: two empty runs asked by an agent
// hold back another agent's asking only while they are of the last hour;
// a run that only read or archived its inbox changed nothing.
func TestOnlyRecentEmptyRunsHoldAnAgentBack(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha, delta := w.agent("alpha"), w.agent("delta")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		w.ownRunsOf(delta, key, 2, 0)
		k.pass(2 * time.Hour)
		comp := w.computer(w.owner.ID, "SVA")
		c := w.claim(comp)
		if _, err := w.asRun(alpha, c.Run.ID, "notification.read", M{"all": true}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.asRun(alpha, c.Run.ID, "comment.create", M{"task": key, "body": "@delta your turn"}); err != nil {
			t.Fatal(err)
		}
		if r := w.runsOf(delta); r[len(r)-1].State != core.RunRequested {
			t.Fatalf("held back by empty runs of hours ago: %+v", r[len(r)-1].Reason)
		}
		if r := w.run(c.Run.ID); r.Changes != 1 {
			t.Fatalf("a run that read its inbox and commented counts %d changes", r.Changes)
		}
	})
}

// TestARunAsksItsOwnPerson: a question asked in a run with nobody named
// asks the person the run is for, not whoever gave the task first.
func TestARunAsksItsOwnPerson(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		bea := w.person("bea")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		mine := w.computer(w.owner.ID, "SVA")
		w.finish(mine, w.claim(mine), "Drawn.")
		w.do(bea, "comment.create", M{"task": key, "body": "@alpha which sword?"})
		var beas core.Run
		for _, r := range w.runsOf(alpha) {
			if r.AskedBy == bea {
				beas = r
			}
		}
		if beas.ID == "" {
			t.Fatalf("no run for Bea")
		}
		w.claim(w.computer(bea, "SVA"))
		d, err := w.asRun(alpha, beas.ID, "decision.open", M{"task": key, "question": "Katana or wakizashi?", "options": []M{{"label": "Katana"}, {"label": "Wakizashi"}}})
		if err != nil {
			t.Fatal(err)
		}
		var asked core.Decision
		if err := w.db().Get(w.ctx(), &asked, store.Eq("id", d.Ref)); err != nil {
			t.Fatal(err)
		}
		if asked.AskedID != bea {
			t.Fatalf("a run for Bea asked %s", asked.AskedID)
		}
	})
}

// TestAReplyNamesNobodyForGood: a run's reply that names another leaves
// no mention behind, so that one's answer in its thread does not wake the
// agent.
func TestAReplyNamesNobodyForGood(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		w.agent("beta")
		comp := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(comp)
		w.finish(comp, c, "Drawn; @beta can ink it.")
		var reply core.Comment
		for _, cm := range w.commentsOn(key) {
			if cm.RunID == c.Run.ID {
				reply = cm
			}
		}
		if n, err := w.db().Count(w.ctx(), "refs", store.Eq("from_id", reply.ID), store.Eq("to_type", "member")); err != nil || n != 0 {
			t.Fatalf("a run's reply left %d mentions (%v)", n, err)
		}
		w.do(w.owner.ID, "comment.create", M{"task": key, "body": "@beta go ahead", "parent": reply.ID})
		for _, r := range w.runsOf(alpha) {
			if r.Open() {
				t.Fatalf("the agent woke for a reply in its reply's thread: %+v", r.CauseType)
			}
		}
	})
}

// TestARunsReplyStaysAsSaid: a run's reply is not edited, by a later run of
// the agent or the agent itself; it can still be resolved.
func TestARunsReplyStaysAsSaid(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		w.finish(comp, w.claim(comp), "Drawn.")
		var reply core.Comment
		for _, cm := range w.commentsOn(key) {
			if cm.RunID != "" {
				reply = cm
			}
		}
		w.do(w.owner.ID, "comment.create", M{"task": key, "body": "@alpha again"})
		later := w.claim(comp)
		if _, err := w.asRun(alpha, later.Run.ID, "comment.update", M{"id": reply.ID, "body": "Drawn, and better."}); err == nil {
			t.Fatalf("a later run edited an earlier run's reply")
		}
		w.refused(engine.CodeForbidden, alpha, "comment.update", M{"id": reply.ID, "body": "Drawn, and better."})
		w.do(w.owner.ID, "comment.update", M{"id": reply.ID, "resolved": true})
	})
}

// TestAnAskedStopComesFirst: a running run asked to stop because its task
// was trashed is left by the clock to its computer's word for the two
// minutes a stop has, whatever else no longer stands; it ends stopped,
// said by the computer or, past them, by the clock.
func TestAnAskedStopComesFirst(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		for _, said := range []bool{true, false} {
			key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
			c := w.claim(comp)
			w.accept(comp, c)
			w.do(w.owner.ID, "task.delete", M{"id": key})
			w.expire()
			if r := w.run(c.Run.ID); r.State != core.RunRunning {
				t.Fatalf("a run asked to stop, after the clock within its two minutes: %+v", r)
			}
			if said {
				if err := w.e.EndRun(w.ctx(), w.ws.ID, report(comp, c), engine.RunEnd{State: core.RunStopped}); err != nil {
					t.Fatal(err)
				}
			} else {
				w.renew(comp, c)
				k.pass(2*time.Minute + time.Second)
				w.expire()
			}
			if r := w.run(c.Run.ID); r.State != core.RunStopped {
				t.Fatalf("a run asked to stop (said by its computer: %v): %+v", said, r)
			}
			w.online(comp)
		}
	})
}
