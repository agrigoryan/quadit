package engine_test

import (
	"encoding/json"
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

func jsonArgs(m M) json.RawMessage {
	b, _ := json.Marshal(m)
	return b
}

// addWorkspace creates a second workspace on the same store/engine with its
// own owner, project, agent, and ready worktree source on the current binding.
func (sw *seamWorld) addWorkspace(slug, projectKey string) (wsID, ownerID, projectID, agentID string) {
	sw.t.Helper()
	ws, owner, err := sw.e.Bootstrap(sw.ctx(), engine.BootstrapArgs{
		WorkspaceSlug: slug, WorkspaceName: slug, OwnerName: "Owner " + slug, OwnerEmail: slug + "@example.com",
	})
	sw.ok("bootstrap "+slug, err)
	doIn := func(by, typ string, args M) *engine.Result {
		sw.t.Helper()
		res, err := sw.e.Apply(sw.ctx(), ws.ID, engine.Actor{UserID: by}, engine.Change{
			ID: id.New(), Type: typ, Args: jsonArgs(args),
		})
		sw.ok(typ, err)
		return res
	}
	pRes := doIn(owner.ID, "project.create", M{"key": projectKey, "name": projectKey})
	aRes := doIn(owner.ID, "agent.create", M{"name": "Bot " + slug, "handle": "bot-" + slug, "program": core.ProgramClaude})
	srcPath := testdb.OSPath("/src/" + slug + "/" + projectKey)
	if err := sw.st.Write(sw.ctx(), ws.ID, func(tx store.Tx) error {
		return tx.Insert(sw.ctx(), core.ProjectSource{
			ID: id.New(), WorkspaceID: ws.ID, ProjectID: pRes.Ref,
			Path: srcPath, Mode: core.FolderWorktree, Base: "main",
			MergePolicy: core.MergeAuto, PushPolicy: core.PushAfterMerge,
			Rev: 1, State: core.SourceReady, Canonical: srcPath,
			CommonDir: testdb.OSPath("/src/" + slug + "/" + projectKey + "/.git"), BaseRef: "refs/heads/main",
			Identity: "id:" + slug, CommonID: "repo:" + slug,
			CheckedBinding: sw.h.Binding(), ObsSeq: 1, SeenSeq: 1,
			CheckedAt: 1, SetBy: owner.ID, SetAt: 1, UpdatedSeq: tx.NextSeq(),
		})
	}); err != nil {
		sw.t.Fatal(err)
	}
	return ws.ID, owner.ID, pRes.Ref, aRes.Ref
}

// TestTwoWorkspacesAlternateOnOneSlotAndFewestRunningWinsOnTwo: when one
// install slot is contended, two workspaces with queued runs alternate
// rather than letting the workspace with older requests starve the other;
// with two slots, the workspace with fewer runs under way gets the second.
func TestTwoWorkspacesAlternateOnOneSlotAndFewestRunningWinsOnTwo(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sw.worktrees(host{}, "SVA")
		sw.install("project_sources", map[string]any{"checked_binding": sw.h.Binding()}, store.Eq("project_id", sw.projectID("SVA")))
		ws2, owner2, _, _ := sw.addWorkspace("other", "OTH")
		doIn := func(wsID, by, typ string, args M) {
			t.Helper()
			if _, err := sw.e.Apply(sw.ctx(), wsID, engine.Actor{UserID: by}, engine.Change{
				ID: id.New(), Type: typ, Args: jsonArgs(args),
			}); err != nil {
				t.Fatal(err)
			}
		}
		// Queue 3 runs in ws1 FIRST (older timestamps), then 3 runs in ws2.
		for i := range 3 {
			sw.k.pass(100 * time.Millisecond)
			sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "w1-" + string(rune('a'+i)), "assignee": "@alpha"})
		}
		for i := range 3 {
			sw.k.pass(100 * time.Millisecond)
			doIn(ws2, owner2, "task.create", M{"project": "OTH", "title": "w2-" + string(rune('a'+i)), "assignee": "@bot-other"})
		}

		// With 1 install slot: grants must alternate between ws1 and ws2.
		sw.install("agent_settings", map[string]any{"parallel": 1}, store.Eq("id", 1))
		var order []string
		for range 4 {
			g := sw.grant()
			order = append(order, g.Workspace)
			sw.noGrant(core.WaitsBusy)
			sw.ok("preparing", sw.r.Preparing(g.Ref))
			sw.ok("launched", sw.r.Launched(g.Ref))
			_, err := sw.r.Accept(g.Ref, seam.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true, SessionGen: g.Session.Generation})
			sw.ok("accept", err)
			sw.ok("end", sw.r.End(g.Ref, seam.Ended{ID: id.New(), State: wire.StateDone, Final: "Done.", SessionGen: g.Session.Generation}))
			sw.ok("reaped", sw.r.Reaped(sw.fence(), g.Ref.ClaimID))
		}
		if order[0] == order[1] || order[1] == order[2] || order[2] == order[3] {
			t.Fatalf("expected alternation between workspaces on 1 slot, got %v", order)
		}

		// With 2 install slots: ws1 has 1 running + 1 queued, ws2 has 0 running + 1 queued -> ws2 gets the 2nd slot.
		sw.install("agent_settings", map[string]any{"parallel": 2}, store.Eq("id", 1))
		g1 := sw.grant()
		g2 := sw.grant()
		if g1.Workspace == g2.Workspace {
			t.Fatalf("expected second slot to go to workspace with fewer running runs, both went to %s", g1.Workspace)
		}
	})
}

// TestWorkspaceAdmissionAndWaitReasons: workspace_not_allowed, workspace_off,
// workspace_busy (with its own counts) vs install busy.
func TestWorkspaceAdmissionAndWaitReasons(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sw.worktrees(host{}, "SVA")
		sw.install("project_sources", map[string]any{"checked_binding": sw.h.Binding()}, store.Eq("project_id", sw.projectID("SVA")))
		sw.install("agent_settings", map[string]any{"parallel": 4}, store.Eq("id", 1))
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "one", "assignee": "@alpha"})
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "two", "assignee": "@alpha"})
		ws2, owner2, _, _ := sw.addWorkspace("second", "SEC")

		waitOf := func(wsID string) engine.WaitsFor {
			t.Helper()
			var runs []core.Run
			if err := sw.st.In(wsID).List(sw.ctx(), &runs, store.Where(store.Eq("state", core.RunRequested))); err != nil {
				t.Fatal(err)
			}
			if len(runs) == 0 {
				t.Fatalf("no requested run in %s", wsID)
			}
			m, err := engine.RunsWaitFor(sw.ctx(), sw.st.In(wsID), runs, sw.k.now().UnixMilli())
			sw.ok("waits", err)
			return m[runs[0].ID]
		}
		setWA := func(wsID string, set map[string]any) {
			t.Helper()
			if err := sw.st.Write(sw.ctx(), wsID, func(tx store.Tx) error {
				_, err := tx.Update(sw.ctx(), "workspace_agents", set, store.Eq("workspace_id", wsID))
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}

		// Not allowed: grant skips ws1, waits says workspace_not_allowed.
		setWA(sw.ws.ID, map[string]any{"allowed": false})
		sw.noGrant()
		if w := waitOf(sw.ws.ID); w.Reason != core.WaitsWorkspaceNotAllowed {
			t.Fatalf("not allowed: want %s, got %+v", core.WaitsWorkspaceNotAllowed, w)
		}

		// Allowed, turned off: grant skips ws1, waits says workspace_off.
		setWA(sw.ws.ID, map[string]any{"allowed": true, "enabled": false})
		sw.noGrant()
		if w := waitOf(sw.ws.ID); w.Reason != core.WaitsWorkspaceOff {
			t.Fatalf("off: want %s, got %+v", core.WaitsWorkspaceOff, w)
		}

		// Turned back on with ceiling=1: first run granted, second waits workspace_busy with {1, 1},
		// while ws2 can still get a grant from the install's 4 slots.
		setWA(sw.ws.ID, map[string]any{"enabled": true, "ceiling": 1})
		g1 := sw.grant()
		if g1.Workspace != sw.ws.ID {
			t.Fatalf("expected grant in ws1, got %s", g1.Workspace)
		}
		sw.noGrant()
		w := waitOf(sw.ws.ID)
		if w.Reason != core.WaitsWorkspaceBusy || w.Busy == nil || w.Busy.Running != 1 || w.Busy.Parallel != 1 {
			t.Fatalf("workspace_busy: got %+v", w)
		}
		// ws2 still gets granted even while ws1 is at its ceiling.
		if _, err := sw.e.Apply(sw.ctx(), ws2, engine.Actor{UserID: owner2}, engine.Change{
			ID: id.New(), Type: "task.create", Args: jsonArgs(M{"project": "SEC", "title": "other", "assignee": "@bot-second"}),
		}); err != nil {
			t.Fatal(err)
		}
		g2 := sw.grant()
		if g2.Workspace != ws2 {
			t.Fatalf("expected ws2 to be granted while ws1 is at ceiling, got %s", g2.Workspace)
		}

		// Install parallel=2 with 2 running across workspaces -> clearing ws1's ceiling shows install busy {2, 2}.
		sw.install("agent_settings", map[string]any{"parallel": 2}, store.Eq("id", 1))
		setWA(sw.ws.ID, map[string]any{"ceiling": nil})
		w = waitOf(sw.ws.ID)
		if w.Reason != core.WaitsBusy || w.Busy == nil || w.Busy.Running != 2 || w.Busy.Parallel != 2 {
			t.Fatalf("install busy: got %+v", w)
		}
	})
}

// TestWorkspaceOffHoldsOperationsQueuedButLetsRunningFinish: a queued
// operation does not appear in Pending and Start refuses it while the
// workspace is off or not allowed; an already running operation finishes.
func TestWorkspaceOffHoldsOperationsQueuedButLetsRunningFinish(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ms := mergeWorld(t, st)
		setWA := func(set map[string]any) {
			t.Helper()
			if err := ms.st.Write(ms.ctx(), ms.ws.ID, func(tx store.Tx) error {
				_, err := tx.Update(ms.ctx(), "workspace_agents", set, store.Eq("workspace_id", ms.ws.ID))
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}

		// Queue a merge by asking as the person.
		res := ms.do(ms.owner.ID, "task.merge", M{"task": ms.key, "request_id": id.New()})
		opID := res.Ref
		if len(ms.pending().Operations) != 1 {
			t.Fatalf("expected 1 queued op, got %d", len(ms.pending().Operations))
		}

		// Workspace off: hidden from Pending, Start refuses workspace_off and keeps it queued.
		setWA(map[string]any{"enabled": false})
		if len(ms.pending().Operations) != 0 {
			t.Fatalf("off workspace must expose no queued operations")
		}
		if err := ms.r.Start(ms.fence(), seam.OpStart{ID: opID}); err == nil {
			t.Fatalf("Start must refuse when workspace is off")
		} else if ref, ok := seam.AsRefused(err); !ok || ref.Reason != core.WaitsWorkspaceOff {
			t.Fatalf("want refused %s, got %v", core.WaitsWorkspaceOff, err)
		}

		// Workspace not allowed: Start refuses workspace_not_allowed.
		setWA(map[string]any{"enabled": true, "allowed": false})
		if err := ms.r.Start(ms.fence(), seam.OpStart{ID: opID}); err == nil {
			t.Fatalf("Start must refuse when workspace is not allowed")
		} else if ref, ok := seam.AsRefused(err); !ok || ref.Reason != core.WaitsWorkspaceNotAllowed {
			t.Fatalf("want refused %s, got %v", core.WaitsWorkspaceNotAllowed, err)
		}

		// Turn back on, start it, then turn workspace off again: Finish still succeeds.
		setWA(map[string]any{"allowed": true, "enabled": true})
		ms.ok("start", ms.r.Start(ms.fence(), seam.OpStart{ID: opID}))
		setWA(map[string]any{"enabled": false})
		ms.ok("checked", ms.r.Step(ms.fence(), opID, seam.StepNone, seam.StepChecked, seam.StepFacts{
			Checked: &seam.MergeChecked{BaseBefore: baseB0, Head: headH1, PreviewTree: previewT1},
		}))
		ms.ok("finish", ms.r.Finish(ms.fence(), opID, seam.Outcome{
			State: seam.OpFailed, Reason: "conflict", Words: "conflict",
		}))
	})
}
