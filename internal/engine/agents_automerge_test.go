package engine_test

import (
	"slices"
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

// autoScene is a task of @alpha's in a source of worktrees, ready here,
// that merges by itself and pushes after; its run granted, its tree made,
// the run under way.
type autoScene struct {
	*seamWorld
	key string
	g   *seam.Grant
}

func autoWorld(t *testing.T, st store.Store, policy string) *autoScene {
	t.Helper()
	sw := held(t, st, "SVA")
	sw.worktrees(host{}, "SVA")
	sw.install("project_sources", map[string]any{"checked_binding": sw.h.Binding(), "merge_policy": policy, "push_policy": core.PushAfterMerge},
		store.Eq("project_id", sw.projectID("SVA")))
	as := &autoScene{seamWorld: sw}
	as.key = sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
	sw.k.pass(engine.HoldQuiet + time.Second)
	as.start()
	return as
}

// start takes the task's next run through to running, its tree made.
func (as *autoScene) start() {
	as.t.Helper()
	g := as.grant()
	as.ok("preparing", as.r.Preparing(g.Ref))
	if g.Tree != nil && g.Tree.Disk == seam.DiskNone {
		as.ok("making", as.r.WorktreeStep(g.Ref, g.Tree.ID, seam.DiskNone, seam.DiskMaking, seam.TreeFacts{Branch: g.Tree.Branch, BaseOID: baseB0}))
		as.ok("made", as.r.WorktreeStep(g.Ref, g.Tree.ID, seam.DiskMaking, seam.DiskMade, seam.TreeFacts{Branch: g.Tree.Branch, BaseOID: baseB0}))
	}
	as.ok("launched", as.r.Launched(g.Ref))
	_, err := as.r.Accept(g.Ref, seam.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true, SessionGen: g.Session.Generation})
	as.ok("accept", err)
	as.g = g
}

// end ends the run as state, at head, and reaps it.
func (as *autoScene) end(state string) {
	as.t.Helper()
	as.ok("end", as.r.End(as.g.Ref, seam.Ended{ID: id.New(), State: state, Final: "Drawn.", Tree: &wire.Tree{Head: headH1}, SessionGen: as.g.Session.Generation}))
}

func (as *autoScene) reaped() {
	as.t.Helper()
	as.ok("reaped", as.r.Reaped(as.fence(), as.g.Ref.ClaimID))
}

// merges are the task's merges by itself, oldest first.
func (as *autoScene) merges() []core.Operation {
	as.t.Helper()
	var ops []core.Operation
	as.ok("merges", as.db().List(as.ctx(), &ops, store.Q{Where: []store.Cond{store.Eq("origin", core.OpBySystem), store.Eq("kind", core.OpMerge)},
		Order: "created_at, id"}))
	return ops
}

func (as *autoScene) pendingOp(opID string) (seam.QueuedOp, bool) {
	as.t.Helper()
	for _, q := range as.pending().Operations {
		if q.ID == opID {
			return q, true
		}
	}
	return seam.QueuedOp{}, false
}

func (as *autoScene) mergeFor(op core.Operation) string {
	as.t.Helper()
	asker, err := engine.MergeFor(as.ctx(), as.db(), op)
	as.ok("told to", err)
	return asker
}

// said is the last message on the task's thread.
func (as *autoScene) said() core.Message {
	as.t.Helper()
	var said []core.Message
	as.ok("messages", as.db().List(as.ctx(), &said, store.Q{Where: []store.Cond{store.Eq("thread_id", as.threadOf(as.key))}, Order: "-created_seq", Limit: 1}))
	if len(said) == 0 {
		as.t.Fatal("nothing said on the task")
	}
	return said[0]
}

// TestATaskMergesByItselfWhenItsAgentFinishes (C19ai): under merge auto, a
// task done when its run ends done is merged by Quadit: queued with the
// run's head, asked by nobody, listed once the claim is reaped, merged and
// pushed; the task's thread says so and the person the run was for is
// told. Nothing is queued while the run is open.
func TestATaskMergesByItselfWhenItsAgentFinishes(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		as := autoWorld(t, st, core.MergeAuto)
		as.do(as.owner.ID, "task.update", M{"id": as.key, "status": "Done"})
		if ops := as.merges(); len(ops) != 0 {
			t.Fatalf("merged while its run is open: %+v", ops)
		}
		as.end(core.RunDone)
		ops := as.merges()
		if len(ops) != 1 || ops[0].State != core.OpQueued || ops[0].AskedBy != "" || ops[0].TaskID != as.task(as.key).ID {
			t.Fatalf("the merge by itself: %+v", ops)
		}
		op := ops[0]
		var m core.OperationMerge
		as.ok("its merge row", as.db().Get(as.ctx(), &m, store.Eq("operation_id", op.ID)))
		if m.Origin != core.OpBySystem || m.Head != headH1 || !m.MayPush || m.Ask || m.RunID != "" || m.ChatThreadID != "" || m.DecisionID != "" {
			t.Fatalf("its merge row: %+v", m)
		}
		asker := as.mergeFor(op)
		if asker != as.run(as.g.Ref.Run).AskedBy || asker == "" {
			t.Fatalf("told to %q", asker)
		}
		if _, there := as.pendingOp(op.ID); there {
			t.Fatal("listed while the run's claim holds the tree")
		}
		as.reaped()
		q, there := as.pendingOp(op.ID)
		if !there || q.Merge == nil || q.Merge.Head != headH1 || q.Merge.Chat != "" {
			t.Fatalf("the merge as listed: %+v", q)
		}
		as.ok("start", as.r.Start(as.fence(), seam.OpStart{ID: op.ID, Kind: seam.OpMerge, Tree: q.Tree, Version: q.Version}))
		as.ok("checked", as.r.Step(as.fence(), op.ID, seam.StepNone, seam.StepChecked, seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: baseB0, Head: headH1, PreviewTree: previewT1}}))
		as.ok("merging", as.r.Step(as.fence(), op.ID, seam.StepChecked, seam.StepMergingBefore, seam.StepFacts{}))
		as.ok("merged", as.r.Step(as.fence(), op.ID, seam.StepMergingBefore, seam.StepMerged,
			seam.StepFacts{Merged: &seam.MergeResult{OID: mergeM1, Tree: previewT1, Parents: []string{baseB0, headH1}, Commits: 2}}))
		as.ok("pushing", as.r.Step(as.fence(), op.ID, seam.StepMerged, seam.StepPushingBefore,
			seam.StepFacts{Push: &seam.PushIntent{URL: "origin", Base: "main", Expected: baseB0, Result: mergeM1, Commits: 3}}))
		as.ok("pushed", as.r.Step(as.fence(), op.ID, seam.StepPushingBefore, seam.StepPushed, seam.StepFacts{Pushed: &seam.PushResult{}}))
		pushed := 3
		as.ok("finish", as.r.Finish(as.fence(), op.ID, seam.Outcome{State: seam.OpDone, Outcome: seam.MergedPushed, PushedCommits: &pushed}))
		f, _, err := as.e.OperationFacts(as.ctx(), as.ws.ID, op.ID)
		as.ok("facts", err)
		if v := engine.ViewOperation(f, engine.OperationSight{}); !strings.Contains(string(v.Result), `"commits":2`) ||
			!strings.Contains(string(v.Result), `"pushed_commits":3`) {
			t.Fatalf("the public result: %s", v.Result)
		}
		// The push's remote address is its project admins' alone (A7).
		for _, admin := range []bool{true, false} {
			v := engine.ViewOperation(f, engine.OperationSight{Diagnostics: true, Host: true, Admin: admin})
			var pushing string
			for _, st := range v.Steps {
				if st.Step == string(seam.StepPushingBefore) {
					pushing = string(st.Data)
				}
			}
			if pushing == "" || strings.Contains(pushing, `"url"`) != admin || !strings.Contains(pushing, `"expected"`) {
				t.Fatalf("the push's step read by an admin %v: %s", admin, pushing)
			}
		}

		var tree core.Worktree
		as.ok("the tree", as.db().Get(as.ctx(), &tree, store.Eq("id", q.Tree)))
		if tree.EndState != core.TreeMerged {
			t.Fatalf("the tree after the merge: %+v", tree)
		}
		said := as.said()
		if !strings.Contains(said.Body, "Quadit merged "+as.key) || !strings.Contains(said.Body, "pushed it to origin") {
			t.Fatalf("said: %q", said.Body)
		}
		var told []core.Notification
		as.ok("told", as.db().List(as.ctx(), &told, store.Where(store.Eq("user_id", asker), store.Eq("entity_id", said.ID))))
		if len(told) != 1 {
			t.Fatalf("the run's asker told: %+v", told)
		}
	})
}

// TestAMergeByItselfIsQueuedOnlyWhenItMay: not under merge ask; not for a
// task open when its run ends, but when a person marks it done after; not
// for a task a chat handed off. A failed one says why and leaves the tree
// live, and the next run that ends done tries again.
func TestAMergeByItselfIsQueuedOnlyWhenItMay(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ask := autoWorld(t, st, core.MergeAsk)
		ask.do(ask.owner.ID, "task.update", M{"id": ask.key, "status": "Done"})
		ask.end(core.RunDone)
		if ops := ask.merges(); len(ops) != 0 {
			t.Fatalf("merged by itself under ask: %+v", ops)
		}
	})
	testdb.Each(t, func(t *testing.T, st store.Store) {
		as := autoWorld(t, st, core.MergeAuto)
		as.end(core.RunDone)
		if ops := as.merges(); len(ops) != 0 {
			t.Fatalf("merged while the task is open: %+v", ops)
		}
		as.reaped()
		as.do(as.owner.ID, "task.update", M{"id": as.key, "status": "Done"})
		ops := as.merges()
		if len(ops) != 1 || as.mergeFor(ops[0]) == "" {
			t.Fatalf("marked done by a person: %+v", ops)
		}
		// It fails, and says why.
		q, there := as.pendingOp(ops[0].ID)
		if !there {
			t.Fatal("not listed")
		}
		as.ok("start", as.r.Start(as.fence(), seam.OpStart{ID: q.ID, Kind: seam.OpMerge, Tree: q.Tree, Version: q.Version}))
		as.ok("checked", as.r.Step(as.fence(), q.ID, seam.StepNone, seam.StepChecked, seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: baseB0, Head: headH1, PreviewTree: previewT1}}))
		// A conflict after the merge's intent is no failure: it is undone
		// (merge_aborted) or unresolved.
		as.ok("merging", as.r.Step(as.fence(), q.ID, seam.StepChecked, seam.StepMergingBefore, seam.StepFacts{}))
		if err := as.r.Finish(as.fence(), q.ID, seam.Outcome{State: seam.OpFailed, Reason: "conflict", Paths: []string{"boss.go"}}); err == nil {
			t.Fatal("failed conflict after the merge's intent")
		}
		as.ok("finish", as.r.Finish(as.fence(), q.ID, seam.Outcome{State: seam.OpFailed, Reason: seam.ReasonMergeAborted, Paths: []string{"boss.go"}}))
		if said := as.said(); !strings.Contains(said.Body, "did not merge") || !strings.Contains(said.Body, "cut short and undone") {
			t.Fatalf("said: %q", said.Body)
		}
		var tree core.Worktree
		as.ok("the tree", as.db().Get(as.ctx(), &tree, store.Eq("id", q.Tree)))
		if !tree.Live() {
			t.Fatalf("the tree after a failed merge: %+v", tree)
		}
		// The next run that ends done tries again.
		as.do(as.owner.ID, "task.update", M{"id": as.key, "status": "In Progress"})
		as.do(as.owner.ID, "message.create", M{"task": as.key, "body": "@alpha the colors, once more"})
		as.start()
		as.do(as.owner.ID, "task.update", M{"id": as.key, "status": "Done"})
		as.end(core.RunDone)
		if ops := as.merges(); len(ops) != 2 || ops[1].State != core.OpQueued {
			t.Fatalf("tried again: %+v", ops)
		}
	})
	testdb.Each(t, func(t *testing.T, st store.Store) {
		as := autoWorld(t, st, core.MergeAuto)
		chat := as.chat(as.owner.ID, "@alpha", "Watch the boss")
		as.ok("handed off", as.db().Insert(as.ctx(), core.Handoff{ID: id.New(), WorkspaceID: as.ws.ID, ThreadID: as.threadOf(chat), TaskID: as.task(as.key).ID,
			How: "assigned", CreatedAt: as.e.Now(), UpdatedSeq: 1}))
		as.do(as.owner.ID, "task.update", M{"id": as.key, "status": "Done"})
		as.end(core.RunDone)
		if ops := as.merges(); len(ops) != 0 {
			t.Fatalf("merged a task a chat handed off: %+v", ops)
		}
	})
}

// TestAMergeThatDidNotPushSaysWhy: a merge done and not pushed carries
// the runner's code in its public result's why, and the task's message
// says it in words a person can act on; a code that is none, or one on a
// merge that pushed, is refused.
func TestAMergeThatDidNotPushSaysWhy(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		as := autoWorld(t, st, core.MergeAuto)
		as.do(as.owner.ID, "task.update", M{"id": as.key, "status": "Done"})
		as.end(core.RunDone)
		as.reaped()
		op := as.merges()[0]
		q, _ := as.pendingOp(op.ID)
		as.ok("start", as.r.Start(as.fence(), seam.OpStart{ID: op.ID, Kind: seam.OpMerge, Tree: q.Tree, Version: q.Version}))
		as.ok("checked", as.r.Step(as.fence(), op.ID, seam.StepNone, seam.StepChecked, seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: baseB0, Head: headH1, PreviewTree: previewT1}}))
		as.ok("merging", as.r.Step(as.fence(), op.ID, seam.StepChecked, seam.StepMergingBefore, seam.StepFacts{}))
		as.ok("merged", as.r.Step(as.fence(), op.ID, seam.StepMergingBefore, seam.StepMerged,
			seam.StepFacts{Merged: &seam.MergeResult{OID: mergeM1, Tree: previewT1, Parents: []string{baseB0, headH1}}}))
		for _, bad := range []seam.Outcome{{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: "pushy"},
			{State: seam.OpDone, Outcome: seam.MergedPushed, Reason: core.NotPushedBaseAhead},
			{State: seam.OpDone, Outcome: seam.MergedNotPushed}, // the runner always says why
			{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: core.NotPushedNever, BaseAhead: 2}} {
			if err := as.r.Finish(as.fence(), op.ID, bad); err == nil {
				t.Fatalf("finished %+v", bad)
			}
		}
		as.ok("finish", as.r.Finish(as.fence(), op.ID, seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: core.NotPushedBaseAhead,
			BaseAhead: 2, Words: "not pushed: main has 2 commits no merge made"}))
		if said := as.said(); !strings.Contains(said.Body, "main has 2 commits that no task made, so Quadit did not push: push it yourself") ||
			strings.Contains(said.Body, "says why") {
			t.Fatalf("said: %q", said.Body)
		}
		f, _, err := as.e.OperationFacts(as.ctx(), as.ws.ID, op.ID)
		as.ok("facts", err)
		if v := engine.ViewOperation(f, engine.OperationSight{}); !strings.Contains(string(v.Result), `"why":"base_ahead"`) || !strings.Contains(string(v.Result), `"base_ahead":2`) {
			t.Fatalf("the public result: %s", v.Result)
		}
	})
}

// TestOnlyADoneRunsHeadIsMergedByItself (S7): the head merged is the one
// the task's last run in its tree reported as it ended done. A failed
// run's head is not merged when the task is marked done after; a later
// run that ended done reporting no head does not take an older one's. A
// run marking its task done queues it as a person does.
func TestOnlyADoneRunsHeadIsMergedByItself(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		as := autoWorld(t, st, core.MergeAuto)
		as.ok("end", as.r.End(as.g.Ref, seam.Ended{ID: id.New(), State: core.RunFailed, Reason: core.RunProgramError, Final: "Broke.",
			Tree: &wire.Tree{Head: headH1}, SessionGen: as.g.Session.Generation}))
		as.reaped()
		as.do(as.owner.ID, "task.update", M{"id": as.key, "status": "Done"})
		if ops := as.merges(); len(ops) != 0 {
			t.Fatalf("a failed run's head merged: %+v", ops)
		}
	})
	testdb.Each(t, func(t *testing.T, st store.Store) {
		as := autoWorld(t, st, core.MergeAuto)
		as.end(core.RunDone)
		as.reaped()
		as.k.pass(time.Minute)
		as.do(as.owner.ID, "message.create", M{"task": as.key, "body": "@alpha the colors, once more"})
		as.start()
		as.k.pass(time.Minute)
		as.ok("end", as.r.End(as.g.Ref, seam.Ended{ID: id.New(), State: core.RunDone, Final: "Nothing to change.", SessionGen: as.g.Session.Generation}))
		as.reaped()
		as.do(as.owner.ID, "task.update", M{"id": as.key, "status": "Done"})
		if ops := as.merges(); len(ops) != 0 {
			t.Fatalf("an older run's head merged: %+v", ops)
		}
	})
	testdb.Each(t, func(t *testing.T, st store.Store) {
		as := autoWorld(t, st, core.MergeAuto)
		as.end(core.RunDone)
		as.reaped()
		// Its agent marks it done (a save by anyone who may change it).
		as.do(as.run(as.g.Ref.Run).AgentID, "task.update", M{"id": as.key, "status": "Done"})
		if ops := as.merges(); len(ops) != 1 || ops[0].Origin != core.OpBySystem || ops[0].AskedBy != "" {
			t.Fatalf("marked done by its agent: %+v", ops)
		}
	})
}

// TestEveryNotPushedCodeHasWords: each code the runner gives a merge not
// pushed is one the engine takes (core.NotPushedWhys), with words of its
// own for the person.
func TestEveryNotPushedCodeHasWords(t *testing.T) {
	runner := []string{seam.NotPushedNever, seam.NotPushedNoRemote, seam.NotPushedBaseAhead, seam.NotPushedRangeTooBig, seam.NotPushedNoBase,
		seam.NotPushedDestination, seam.NotPushedOriginMoved, seam.NotPushedUnreadable, seam.NotPushedRefused, seam.NotPushedOutOfTime,
		seam.NotPushedInterrupted, seam.NotPushedUnknown}
	if !slices.Equal(runner, core.NotPushedWhys) {
		t.Fatalf("the runner's codes %v, the engine's %v", runner, core.NotPushedWhys)
	}
	none := engine.PushWords("", "main", 0)
	for _, code := range core.NotPushedWhys {
		if engine.PushWords(code, "main", 0) == none {
			t.Errorf("%s has no words of its own", code)
		}
	}
}
