package engine_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

func TestPhase5CGitSourcesEngine(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st)
		sealer, err := auth.NewSealer([]byte("test-secret-key-for-git-sources!"))
		sw.ok("new sealer", err)
		sw.e = engine.New(st, sealer)
		sw.e.SetClock(sw.k.now)
		sw.take()
		sw.k.pass(engine.HoldQuiet + time.Second)

		// Give the workspace NO local roots so a non-install workspace admin cannot set local folders,
		// and verify they CAN set a server-managed git repository source.
		wsAdmin := sw.person("wsadmin")
		sw.do(sw.owner.ID, "member.update", M{"id": wsAdmin, "role": "admin"})
		if _, _, err := sw.e.SetWorkspaceGrant(sw.ctx(), sw.ws.ID, sw.owner.ID, "", engine.WorkspaceGrantChange{
			Allowed: new(true),
			Roots:   &[]string{},
		}); err != nil {
			t.Fatalf("set workspace grant: %v", err)
		}

		// Create a workspace secret bound to github.com for HTTPS authentication.
		secRes := sw.do(wsAdmin, "secret.set", M{
			"name":  "GIT_PAT",
			"value": "ghp_super_secret_token_987654",
			"hosts": []string{"github.com"},
		})
		secretID := secRes.Ref

		// Refusals: credentials in URL, ext::, non-install-admin file://, push=never, mode=in_place,
		// secret host mismatch, plaintext HTTP with secret.
		sw.refused(engine.CodeInvalid, wsAdmin, "project.source.set", M{
			"project": "SVA", "expect": nil, "kind": "git", "url": "https://user:pass@github.com/org/repo.git", "mode": "worktree",
		})
		sw.refused(engine.CodeInvalid, wsAdmin, "project.source.set", M{
			"project": "SVA", "expect": nil, "kind": "git", "url": "https://gitlab.com/org/repo.git", "secret_id": secretID, "mode": "worktree",
		})
		sw.refused(engine.CodeInvalid, wsAdmin, "project.source.set", M{
			"project": "SVA", "expect": nil, "kind": "git", "url": "http://github.com/org/repo.git", "secret_id": secretID, "mode": "worktree",
		})
		sw.refused(engine.CodeInvalid, wsAdmin, "project.source.set", M{
			"project": "SVA", "expect": nil, "kind": "git", "url": "ext::sh -c id", "mode": "worktree",
		})
		sw.refused(engine.CodeOutsideRoots, wsAdmin, "project.source.set", M{
			"project": "SVA", "expect": nil, "kind": "git", "url": "file:///tmp/repo.git", "mode": "worktree",
		})
		sw.refused(engine.CodeInvalid, wsAdmin, "project.source.set", M{
			"project": "SVA", "expect": nil, "kind": "git", "url": "https://github.com/org/repo.git", "mode": "in_place",
		})
		sw.refused(engine.CodeInvalid, wsAdmin, "project.source.set", M{
			"project": "SVA", "expect": nil, "kind": "git", "url": "https://github.com/org/repo.git", "mode": "worktree", "push": "never",
		})
		sw.refused(engine.CodeInvalid, wsAdmin, "project.source.set", M{
			"project": "SVA", "expect": nil, "kind": "git", "url": "https://github.com/org/repo.git", "mode": "worktree", "subfolder": "../escape",
		})

		// Workspace admin sets a git source with secret + subfolder (even with roots = []).
		res := sw.do(wsAdmin, "project.source.set", M{
			"project":   "SVA",
			"expect":    nil,
			"kind":      "git",
			"url":       "https://github.com/org/monorepo.git",
			"secret_id": secretID,
			"subfolder": "apps/api",
			"mode":      "worktree",
			"merge":     "auto",
		})
		if res.Key != "request" {
			t.Fatalf("expected request, got %+v", res)
		}

		// Pending exposes the decrypted AuthToken for the clone request.
		work := sw.pending()
		if len(work.Requests) != 1 || work.Requests[0].ID != res.Ref {
			t.Fatalf("pending requests: %+v", work.Requests)
		}
		if work.Requests[0].AuthToken != "ghp_super_secret_token_987654" {
			t.Fatalf("expected decrypted AuthToken in Pending, got %q", work.Requests[0].AuthToken)
		}
		var reqArgs engine.SourceRequestArgs
		if err := json.Unmarshal(work.Requests[0].Args, &reqArgs); err != nil {
			t.Fatalf("unmarshal request args: %v", err)
		}
		if reqArgs.Kind != core.SourceKindGit || !id.Valid(reqArgs.NewSourceID) || reqArgs.Subfolder != "apps/api" {
			t.Fatalf("unexpected request args: %+v", reqArgs)
		}

		// Runner answers done with cloned toplevel path.
		clonePath := testdb.OSPath("/data/agents/clones/" + reqArgs.NewSourceID)
		facts := seam.SourceFacts{
			State:         core.SourceReady,
			Path:          []string{clonePath},
			FolderID:      "dev:1:ino:100",
			Toplevel:      clonePath,
			Common:        filepath.Join(clonePath, ".git"),
			CommonID:      "dev:1:ino:101",
			HeadBranch:    "main",
			DefaultBranch: "main",
			BaseRef:       "refs/heads/main",
			BaseOID:       "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		}
		body, _ := json.Marshal(facts)
		sw.serve(res.Ref, seam.Answer{State: seam.AnswerDone, Body: body})

		// Source row is created with NewSourceID, kind = git, push = after_merge, and source_git row.
		s, there := sw.source("SVA")
		if !there || s.ID != reqArgs.NewSourceID || s.Kind != core.SourceKindGit || s.Path != clonePath || s.PushPolicy != core.PushAfterMerge {
			t.Fatalf("unexpected source row: %+v", s)
		}
		// SourceBegin sets Kind = git, and SourceChecked marks it ready without failing roots.
		ref, err := sw.r.SourceBegin(sw.fence(), s.ID)
		sw.ok("SourceBegin", err)
		if ref.Kind != core.SourceKindGit {
			t.Fatalf("SourceRef.Kind = %q, want git", ref.Kind)
		}
		sw.ok("SourceChecked", sw.r.SourceChecked(ref, facts))

		// ReadProjectSource returns git metadata (and hides secret_id from non-admins).
		rsAdmin, err := sw.e.ReadProjectSource(sw.ctx(), sw.ws.ID, s.ProjectID, true, true, nil)
		sw.ok("ReadProjectSource admin", err)
		if rsAdmin.Source == nil || rsAdmin.Source.Kind != core.SourceKindGit || rsAdmin.Source.URL != "https://github.com/org/monorepo.git" ||
			rsAdmin.Source.Subfolder != "apps/api" || rsAdmin.Source.SecretID != secretID || rsAdmin.Source.OutsideRoots || rsAdmin.Source.State != core.SourceReady {
			t.Fatalf("admin SourceView mismatch: %+v", rsAdmin.Source)
		}
		rsMember, err := sw.e.ReadProjectSource(sw.ctx(), sw.ws.ID, s.ProjectID, false, false, nil)
		sw.ok("ReadProjectSource member", err)
		if rsMember.Source.SecretID != "" {
			t.Fatalf("non-admin must not see secret_id, got %q", rsMember.Source.SecretID)
		}

		// Secret cannot be deleted while referenced by a live git source.
		sw.refused(engine.CodeConflict, wsAdmin, "secret.delete", M{"id": secretID})

		// Policy/secret-only update on the same URL + subfolder applies immediately.
		upd := sw.do(wsAdmin, "project.source.set", M{
			"project":   "SVA",
			"expect":    M{"id": s.ID, "rev": s.Rev},
			"kind":      "git",
			"url":       "https://github.com/org/monorepo.git",
			"secret_id": "",
			"subfolder": "apps/api",
			"mode":      "worktree",
			"merge":     "ask",
		})
		if upd.Key != "source" {
			t.Fatalf("expected immediate policy update, got %+v", upd)
		}
		s, _ = sw.source("SVA")
		if s.Rev != 2 || s.MergePolicy != core.MergeAsk {
			t.Fatalf("expected rev=2 merge=ask, got %+v", s)
		}
		// Now that the source no longer references the secret, deleting the secret succeeds.
		sw.do(wsAdmin, "secret.delete", M{"id": secretID})

		// Unpushed merges guard (E46): insert a done merge with merged_not_pushed on this git source.
		agentID := sw.agent("bot")
		taskRes := sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Git task"})
		treeID := id.New()
		opID := id.New()
		if err := sw.st.Write(sw.ctx(), sw.ws.ID, func(tx store.Tx) error {
			if err := tx.Insert(sw.ctx(), core.Worktree{
				ID: treeID, WorkspaceID: sw.ws.ID, ProjectID: s.ProjectID, SourceID: s.ID, SourceRev: s.Rev,
				Binding: sw.h.Binding(), TaskID: taskRes.Ref, Generation: 1, Slot: 1, AgentID: agentID,
				Branch: "quadit/SVA-1-aaaaaaaaaaaa", Base: "main", Setup: core.SetupDone, Isolation: core.IsolationHost, Disk: core.DiskGone,
				EndState: core.TreeMerged, OpenedAt: 1, CreatedAt: 1, EndedAt: 2, UpdatedSeq: tx.NextSeq(),
			}); err != nil {
				return err
			}
			if err := tx.Insert(sw.ctx(), core.Operation{
				ID: opID, WorkspaceID: sw.ws.ID, SourceID: s.ID, WorktreeID: treeID,
				TaskID: taskRes.Ref, Kind: core.OpMerge, Origin: core.OpByPerson, AskedBy: sw.owner.ID,
				Binding: sw.h.Binding(), State: core.OpDone, Outcome: seam.MergedNotPushed,
				RequestID: id.New(), Intent: strings.Repeat("a", 64), CreatedAt: 1, StartedAt: 2, EndedAt: 3, UpdatedSeq: tx.NextSeq(),
			}); err != nil {
				return err
			}
			return tx.Insert(sw.ctx(), core.OperationMerge{
				OperationID: opID, Kind: core.OpMerge, Origin: core.OpByPerson, WorkspaceID: sw.ws.ID,
				WorktreeID: treeID, SourceID: s.ID, SourceRev: s.Rev, Branch: "quadit/SVA-1-aaaaaaaaaaaa",
				Base: "main", Head: strings.Repeat("b", 40), MayPush: true, ChatKind: core.ThreadChat,
			})
		}); err != nil {
			t.Fatalf("seed unpushed merge op: %v", err)
		}

		// Clearing, replacing, and repinning the git source are all refused with unpushed_work.
		sw.refused(engine.CodeUnpushedWork, wsAdmin, "project.source.clear", M{
			"project": "SVA",
			"expect":  M{"id": s.ID, "rev": s.Rev},
		})
		sw.refused(engine.CodeUnpushedWork, wsAdmin, "project.source.set", M{
			"project": "SVA",
			"expect":  M{"id": s.ID, "rev": s.Rev},
			"kind":    "git",
			"url":     "https://github.com/org/other.git",
			"mode":    "worktree",
		})

		// A later merged_pushed on the same base reconciles the earlier unpushed merge,
		// allowing base-change / clear requests to proceed.
		opID2 := id.New()
		if err := sw.st.Write(sw.ctx(), sw.ws.ID, func(tx store.Tx) error {
			if err := tx.Insert(sw.ctx(), core.Operation{
				ID: opID2, WorkspaceID: sw.ws.ID, SourceID: s.ID, WorktreeID: treeID,
				TaskID: taskRes.Ref, Kind: core.OpMerge, Origin: core.OpByPerson, AskedBy: sw.owner.ID,
				Binding: sw.h.Binding(), State: core.OpDone, Outcome: seam.MergedPushed,
				RequestID: id.New(), Intent: strings.Repeat("c", 64), CreatedAt: 4, StartedAt: 5, EndedAt: 6, UpdatedSeq: tx.NextSeq(),
			}); err != nil {
				return err
			}
			return tx.Insert(sw.ctx(), core.OperationMerge{
				OperationID: opID2, Kind: core.OpMerge, Origin: core.OpByPerson, WorkspaceID: sw.ws.ID,
				WorktreeID: treeID, SourceID: s.ID, SourceRev: s.Rev, Branch: "quadit/SVA-1-aaaaaaaaaaaa",
				Base: "main", Head: strings.Repeat("d", 40), MayPush: true, ChatKind: core.ThreadChat,
			})
		}); err != nil {
			t.Fatalf("seed pushed merge op: %v", err)
		}
		// Changing base branch on a git source must route through a runner request (not policy fast-path).
		baseChg := sw.do(wsAdmin, "project.source.set", M{
			"project":   "SVA",
			"expect":    M{"id": s.ID, "rev": s.Rev},
			"kind":      "git",
			"url":       "https://github.com/org/monorepo.git",
			"subfolder": "apps/api",
			"base":      "develop",
			"mode":      "worktree",
		})
		if baseChg.Key != "request" {
			t.Fatalf("changing base branch on a git source must ask runner, got %+v", baseChg)
		}
	})
}
