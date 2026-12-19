package engine_test

import (
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

func TestPhase5DContainersEngine(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sealer, err := auth.NewSealer([]byte("phase5d-test-install-secret-32by"))
		sw.ok("new sealer", err)
		sw.e = engine.New(st, sealer)
		sw.e.SetClock(sw.k.now)
		sw.take()
		sw.k.pass(engine.HoldQuiet + time.Second)
		ctx := sw.ctx()
		sw.ok("open hold", sw.h.Open(ctx))
		// Switch SVA's seeded source to worktree mode so tasks allocate container --shared clones.
		sw.ok("set SVA source to worktree", st.Write(ctx, sw.ws.ID, func(tx store.Tx) error {
			_, err := tx.Update(ctx, "project_sources", map[string]any{
				"mode": core.FolderWorktree, "base": "main", "merge_policy": core.MergeAuto, "push_policy": core.PushAfterMerge,
				"common_dir": "/src/SVA/.git", "common_id": "2:SVA", "base_ref": "refs/heads/main",
			}, store.Eq("project_id", sw.projectID("SVA")), store.Null("retired_at"))
			return err
		}))

		// Invalid isolation / container_image values are refused.
		badIso := "vm"
		if err := sw.e.SetAgents(ctx, sw.owner.ID, engine.AgentsChange{Isolation: &badIso}); err == nil {
			t.Fatal("expected invalid isolation refused")
		}
		badImg := "--privileged ubuntu"
		if err := sw.e.SetAgents(ctx, sw.owner.ID, engine.AgentsChange{ContainerImage: &badImg}); err == nil {
			t.Fatal("expected invalid container_image refused")
		}

		// Enable container isolation without a default image yet.
		iso := core.IsolationContainer
		sw.ok("enable container isolation", sw.e.SetAgents(ctx, sw.owner.ID, engine.AgentsChange{
			Enabled:   new(true),
			Isolation: &iso,
		}))
		// Mark host claude as NOT installed to prove container mode does not require host CLI.
		sw.ok("mark host claude missing", st.Atomic(ctx, func(db store.DB) error {
			_, err := db.Update(ctx, "programs", map[string]any{"found": false, "version": "", "path": ""}, store.Eq("program", core.ProgramClaude))
			return err
		}))

		// 1. Agent using host_login cannot run in container mode (waits needs_api_key_account).
		hostBot := sw.agent("hostbot")
		task1 := sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Host login task", "assignee": hostBot}).Ref
		sw.waitForReason(t, task1, core.WaitsNeedsAPIKeyAccount)
		if g, _, err := sw.r.Grant(sw.fence(), id.New()); err != nil || g != nil {
			t.Fatalf("host_login must not be granted in container mode: g=%+v err=%v", g, err)
		}

		// 2. Agent with an API-key account but no image anywhere waits with no_container_image.
		acc, err := sw.e.CreateAccount(ctx, sw.ws.ID, sw.owner.ID, engine.AccountCreateArgs{
			Program: core.ProgramClaude,
			Name:    "Container Claude",
			APIKey:  "sk-ant-container-test-key-123456",
		})
		sw.ok("create api_key account", err)
		cBot := sw.do(sw.owner.ID, "agent.create", M{
			"name":       "Container Bot",
			"handle":     "cbot",
			"program":    core.ProgramClaude,
			"account_id": acc.ID,
		}).Ref
		task2 := sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "No image task", "assignee": cBot}).Ref
		sw.waitForReason(t, task2, core.WaitsNoContainerImage)
		if g, _, err := sw.r.Grant(sw.fence(), id.New()); err != nil || g != nil {
			t.Fatalf("missing container image must not grant: g=%+v err=%v", g, err)
		}

		// 3. Setting a per-account container image unblocks the grant with Grant.Container.Image
		//    and creates a worktree row with isolation = 'container'.
		img := "ghcr.io/acme/quadit-claude:v1"
		updatedAcc, err := sw.e.UpdateAccount(ctx, sw.ws.ID, acc.ID, sw.owner.ID, engine.AccountUpdateArgs{
			ContainerImage: &img,
		})
		sw.ok("set account image", err)
		if updatedAcc.ContainerImage != img {
			t.Fatalf("ContainerImage = %q, want %q", updatedAcc.ContainerImage, img)
		}

		g, _, err := sw.r.Grant(sw.fence(), id.New())
		sw.ok("grant container run", err)
		if g == nil {
			t.Fatal("expected container run to be granted")
		}
		if g.Container == nil || g.Container.Image != img {
			t.Fatalf("expected Grant.Container.Image=%q, got %+v", img, g.Container)
		}
		if g.Agent.APIKey != "sk-ant-container-test-key-123456" {
			t.Fatalf("expected APIKey on container grant")
		}
		if g.Tree == nil || g.Tree.Isolation != core.IsolationContainer {
			t.Fatalf("expected Grant.Tree.Isolation=container, got %+v", g.Tree)
		}
		var wt core.Worktree
		sw.ok("read worktree", sw.db().Get(ctx, &wt, store.Eq("id", g.Tree.ID)))
		if wt.Isolation != core.IsolationContainer {
			t.Fatalf("worktree row Isolation = %q, want container", wt.Isolation)
		}

		// ReadAgents reports isolation and container_image.
		defImg := "ghcr.io/acme/quadit-default:latest"
		sw.ok("set default image", sw.e.SetAgents(ctx, sw.owner.ID, engine.AgentsChange{ContainerImage: &defImg}))
		adm, err := sw.e.ReadAgents(ctx, "host-1", true, true)
		sw.ok("ReadAgents", err)
		if adm.Isolation != core.IsolationContainer || adm.ContainerImage != defImg {
			t.Fatalf("ReadAgents = (%q, %q), want (container, %q)", adm.Isolation, adm.ContainerImage, defImg)
		}

		// 4. Projectless chats in container mode do NOT attach host sources.
		chatRes := sw.do(sw.owner.ID, "chat.create", M{"agent": cBot, "message": "hello without project"})
		if chatRes.Ref == "" {
			t.Fatal("expected projectless chat created")
		}
		gChat, _, err := sw.r.Grant(sw.fence(), id.New())
		sw.ok("grant projectless chat in container mode", err)
		if gChat == nil {
			t.Fatal("expected projectless chat granted")
		}
		if len(gChat.Sources) != 0 {
			t.Fatalf("expected no attached host sources in container mode, got %+v", gChat.Sources)
		}

		// 5. In-place sources are refused in container mode (source_not_ready).
		sw.ok("switch SVA back to in_place", st.Write(ctx, sw.ws.ID, func(tx store.Tx) error {
			_, err := tx.Update(ctx, "project_sources", map[string]any{"mode": core.FolderInPlace, "base": nil, "merge_policy": nil, "push_policy": nil},
				store.Eq("project_id", sw.projectID("SVA")), store.Null("retired_at"))
			return err
		}))
		taskInPlace := sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "In-place task", "assignee": cBot}).Ref
		sw.waitForReason(t, taskInPlace, core.WaitsSourceNotReady)
	})
}

func (sw *seamWorld) waitForReason(t *testing.T, taskID, want string) {
	t.Helper()
	var runs []core.Run
	sw.ok("list runs", sw.db().List(sw.ctx(), &runs, store.Where(store.Eq("state", core.RunRequested))))
	var found *core.Run
	for i := range runs {
		if runs[i].ThreadID != "" {
			var task core.Task
			if ok, err := store.Find(sw.ctx(), sw.db(), &task, store.Eq("id", taskID), store.Eq("thread_id", runs[i].ThreadID)); err == nil && ok {
				found = &runs[i]
				break
			}
		}
	}
	if found == nil {
		t.Fatalf("no requested run found for task %s", taskID)
	}
	waits, err := engine.RunsWaitFor(sw.ctx(), sw.db(), []core.Run{*found}, sw.k.now().UnixMilli())
	sw.ok("RunsWaitFor", err)
	if waits[found.ID].Reason != want {
		t.Fatalf("run %s wait reason = %q, want %q (full: %+v)", found.ID, waits[found.ID].Reason, want, waits[found.ID])
	}
}
