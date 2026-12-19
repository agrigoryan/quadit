package engine_test

import (
	"encoding/json"
	"fmt"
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
			ID: id.New(), WorkspaceID: ws.ID, ProjectID: pRes.Ref, Kind: core.SourceKindLocal,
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

// TestSourceRootsAndMergeIdentity: a workspace admin who is not an install
// admin may set, change, repin or clear a source only inside the
// workspace's roots (both asked path and the holder's canonical path from
// the check); policy-only changes need no root check; removing a root flags
// existing sources outside_roots for install admins alone; merge_identity
// is stored on project_sources and shown on SourceView to every reader.
func TestSourceRootsAndMergeIdentity(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st)
		// Add a workspace admin who is NOT an install admin.
		wsAdmin := sw.person("wsadmin")
		sw.do(sw.owner.ID, "member.update", M{"id": wsAdmin, "role": "admin"})
		setRoots := func(roots []string) {
			t.Helper()
			if err := sw.st.Write(sw.ctx(), sw.ws.ID, func(tx store.Tx) error {
				_, err := tx.Update(sw.ctx(), "workspace_agents", map[string]any{"roots": roots}, store.Eq("workspace_id", sw.ws.ID))
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}

		// Empty roots: workspace admin is refused outside_roots.
		sw.refused(engine.CodeOutsideRoots, wsAdmin, "project.source.set", M{
			"project": "SVA", "expect": nil, "path": testdb.OSPath("/srv/acme/app"), "mode": "worktree",
		})

		// Give /srv/acme as a root: outside path refused naming root; inside accepted.
		root := testdb.OSPath("/srv/acme")
		setRoots([]string{root})
		e := sw.refused(engine.CodeOutsideRoots, wsAdmin, "project.source.set", M{
			"project": "SVA", "expect": nil, "path": testdb.OSPath("/srv/other/app"), "mode": "worktree",
		})
		if e.Message == "" || !contains(e.Message, root) {
			t.Fatalf("outside_roots message must name roots (%s): %q", root, e.Message)
		}

		// Symlink out: asked path is inside /srv/acme, but holder's canonical path leaves it -> request refused outside_roots.
		res := sw.do(wsAdmin, "project.source.set", M{
			"project": "SVA", "expect": nil, "path": testdb.OSPath("/srv/acme/link"), "mode": "worktree",
		})
		body, _ := json.Marshal(seam.SourceFacts{
			Path: testdb.OSPathParts("/etc/secret"), State: core.SourceReady, DefaultBranch: "main",
		})
		sw.serve(res.Ref, seam.Answer{State: seam.AnswerDone, Body: body})
		q, _, err := sw.e.HostRequest(sw.ctx(), res.Ref)
		sw.ok("request", err)
		if q.State != core.RequestRefused || q.Reason != engine.CodeOutsideRoots {
			t.Fatalf("symlink out must fail request with outside_roots, got %+v", q)
		}
		if _, there := sw.source("SVA"); there {
			t.Fatalf("source must not be created when canonical path left roots")
		}

		// Valid folder inside /srv/acme: accepted and checked with merge_identity = "quadit".
		appPath := testdb.OSPath("/srv/acme/app")
		res = sw.do(wsAdmin, "project.source.set", M{
			"project": "SVA", "expect": nil, "path": appPath, "mode": "worktree",
		})
		body, _ = json.Marshal(seam.SourceFacts{
			Path: testdb.OSPathParts("/srv/acme/app"), State: core.SourceReady, DefaultBranch: "main",
		})
		sw.serve(res.Ref, seam.Answer{State: seam.AnswerDone, Body: body})
		s, there := sw.source("SVA")
		if !there || s.Path != appPath {
			t.Fatalf("expected source at %s, got %+v (there=%v)", appPath, s, there)
		}
		ref, err := sw.r.SourceBegin(sw.fence(), s.ID)
		sw.ok("begin", err)
		sw.ok("checked", sw.r.SourceChecked(ref, seam.SourceFacts{
			Path: testdb.OSPathParts("/srv/acme/app"), FolderID: "1:2",
			Common: testdb.OSPath("/srv/acme/app/.git"), CommonID: "1:3",
			BaseRef: "refs/heads/main", MergeIdentity: "quadit", State: core.SourceReady,
		}))
		// Every reader sees merge_identity; outside_roots is false while inside roots.
		readMember, err := sw.e.ReadProjectSource(sw.ctx(), sw.ws.ID, sw.projectID("SVA"), false, false, nil)
		sw.ok("read member", err)
		if readMember.Source.MergeIdentity != "quadit" || readMember.Source.OutsideRoots {
			t.Fatalf("member read: %+v", readMember.Source)
		}
		readAdmin, err := sw.e.ReadProjectSource(sw.ctx(), sw.ws.ID, sw.projectID("SVA"), true, true, nil)
		sw.ok("read install admin", err)
		if readAdmin.Source.MergeIdentity != "quadit" || readAdmin.Source.OutsideRoots {
			t.Fatalf("install admin read: %+v", readAdmin.Source)
		}

		// Install admin removes the root: existing source stays ready, shows outside_roots to install admin only,
		// policy-only change by wsAdmin still works, clear by wsAdmin is refused outside_roots.
		setRoots([]string{testdb.OSPath("/srv/other")})
		readMember, err = sw.e.ReadProjectSource(sw.ctx(), sw.ws.ID, sw.projectID("SVA"), false, false, nil)
		sw.ok("read member after root removal", err)
		if readMember.Source.OutsideRoots {
			t.Fatalf("non-install-admin must not see outside_roots flag: %+v", readMember.Source)
		}
		readAdmin, err = sw.e.ReadProjectSource(sw.ctx(), sw.ws.ID, sw.projectID("SVA"), true, true, nil)
		sw.ok("read install admin after root removal", err)
		if !readAdmin.Source.OutsideRoots {
			t.Fatalf("install admin must see outside_roots=true: %+v", readAdmin.Source)
		}
		s, _ = sw.source("SVA")
		sw.do(wsAdmin, "project.source.set", M{
			"project": "SVA", "expect": M{"id": s.ID, "rev": s.Rev},
			"path": appPath, "mode": "worktree", "merge": "ask",
		})
		s, _ = sw.source("SVA")
		// Moving an out-of-roots source to an in-root path must also be refused for non-install-admins.
		sw.refused(engine.CodeOutsideRoots, wsAdmin, "project.source.set", M{
			"project": "SVA", "expect": M{"id": s.ID, "rev": s.Rev},
			"path": testdb.OSPath("/srv/other/moved"), "mode": "worktree",
		})
		sw.refused(engine.CodeOutsideRoots, wsAdmin, "project.source.clear", M{
			"project": "SVA", "expect": M{"id": s.ID, "rev": s.Rev},
		})
		// Install admin can still clear it.
		clearRes := sw.asAdmin("project.source.clear", M{
			"project": "SVA", "expect": M{"id": s.ID, "rev": s.Rev},
		})
		sw.serve(clearRes.Ref, seam.Answer{State: seam.AnswerDone})

		// Delayed symlink by a scoped install-admin token (InstallAdmin=false on Actor, even though owner.IsAdmin=true):
		// initially missing at set time, then symlinked outside roots before SourceChecked -> must NOT become ready.
		setRoots([]string{root})
		delayedPath := testdb.OSPath("/srv/acme/delayed")
		delRes := sw.do(sw.owner.ID, "project.source.set", M{
			"project": "SVA", "expect": nil, "path": delayedPath, "mode": "in_place",
		})
		missBody, _ := json.Marshal(seam.SourceFacts{State: core.SourceMissing})
		sw.serve(delRes.Ref, seam.Answer{State: seam.AnswerDone, Body: missBody})
		ds, ok := sw.source("SVA")
		if !ok || ds.SetByInstallAdmin {
			t.Fatalf("scoped install-admin set must record SetByInstallAdmin=false: %+v", ds)
		}
		dref, err := sw.r.SourceBegin(sw.fence(), ds.ID)
		sw.ok("begin delayed", err)
		sw.ok("checked delayed", sw.r.SourceChecked(dref, seam.SourceFacts{
			Path: testdb.OSPathParts("/etc/secret"), FolderID: "9:9", State: core.SourceReady,
		}))
		ds, _ = sw.source("SVA")
		if ds.State == core.SourceReady {
			t.Fatalf("delayed symlink from scoped install-admin token must not become ready: %+v", ds)
		}
	})
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// TestGrantResumesAcrossRunningGroupsAfterBudgetExhausted: when 10+
// workspaces with zero running claims each hold 20 blocked requests
// (exhausting grantCallMost = 200), the next Grant call resumes into the
// higher-running group instead of restarting at zero-running forever.
func TestGrantResumesAcrossRunningGroupsAfterBudgetExhausted(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sw.worktrees(host{}, "SVA")
		sw.install("project_sources", map[string]any{"checked_binding": sw.h.Binding()}, store.Eq("project_id", sw.projectID("SVA")))
		sw.install("agent_settings", map[string]any{"parallel": 2}, store.Eq("id", 1))
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "First", "assignee": "@alpha"})
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Second", "assignee": "@alpha"})

		// Take 1 running claim in sw.ws so it has Running = 1 and 1 runnable request left.
		g1, _, err := sw.r.Grant(sw.fence(), id.New())
		if err != nil || g1 == nil || g1.Workspace != sw.ws.ID {
			t.Fatalf("first grant: %+v %v", g1, err)
		}

		// Create 10 workspaces with Running = 0, each with 20 blocked requests (source missing).
		for i := range 10 {
			slug := fmt.Sprintf("blk%02d", i)
			wsID, ownerID, projectID, _ := sw.addWorkspace(slug, "BLK")
			doIn := func(typ string, args M) {
				t.Helper()
				if _, err := sw.e.Apply(sw.ctx(), wsID, engine.Actor{UserID: ownerID}, engine.Change{
					ID: id.New(), Type: typ, Args: jsonArgs(args),
				}); err != nil {
					t.Fatalf("%s: %v", typ, err)
				}
			}
			for j := range 20 {
				doIn("task.create", M{"project": "BLK", "title": fmt.Sprintf("T%d", j), "assignee": "@bot-" + slug})
			}
			if err := sw.st.Write(sw.ctx(), wsID, func(tx store.Tx) error {
				_, err := tx.Update(sw.ctx(), "project_sources", map[string]any{"state": core.SourceMissing}, store.Eq("project_id", projectID))
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}

		// First Grant scans the 10 blocked zero-running workspaces (200 candidates = grantCallMost)
		// and returns nil; the next Grant must resume past them and grant sw.ws's second runnable run.
		var got *seam.Grant
		for range 3 {
			g, _, err := sw.r.Grant(sw.fence(), id.New())
			if err != nil {
				t.Fatalf("grant: %v", err)
			}
			if g != nil {
				got = g
				break
			}
		}
		if got == nil || got.Workspace != sw.ws.ID {
			t.Fatalf("expected second grant in %s after scan resume, got %+v", sw.ws.ID, got)
		}
	})
}
