package sqlstore_test

import (
	"context"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestLoadBackfillsKindDefaultsForPre56Archives verifies that restoring an
// archive exported before migrations 0055/0056 (missing accounts.kind and
// project_sources.kind) supplies the schema defaults instead of failing CHECKs.
func TestLoadBackfillsKindDefaultsForPre56Archives(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		wsID, userID, projID, srcID, accID := id.New(), id.New(), id.New(), id.New(), id.New()
		if err := st.Restore(ctx, func(l store.Loader) error {
			if err := l.Load(ctx, "workspaces", []map[string]any{{
				"id": wsID, "slug": "legacy", "name": "Legacy", "created_at": int64(1), "updated_at": int64(1),
			}}); err != nil {
				return err
			}
			if err := l.Load(ctx, "users", []map[string]any{{
				"id": userID, "kind": core.KindPerson, "name": "Ann", "email": "ann@example.com", "created_at": int64(1), "updated_at": int64(1),
			}}); err != nil {
				return err
			}
			if err := l.Load(ctx, "projects", []map[string]any{{
				"id": projID, "workspace_id": wsID, "key": "LEG", "name": "Legacy",
				"created_by": userID, "created_at": int64(1), "updated_at": int64(1), "created_seq": int64(1), "updated_seq": int64(1),
			}}); err != nil {
				return err
			}
			// Pre-55 accounts row: no "kind" field in the archive JSON.
			if err := l.Load(ctx, "programs", []map[string]any{{
				"program": core.ProgramClaude, "found": false,
			}}); err != nil {
				return err
			}
			if err := l.Load(ctx, "accounts", []map[string]any{{
				"id": accID, "program": core.ProgramClaude, "created_at": int64(1),
			}}); err != nil {
				return err
			}
			// Pre-56 project_sources row: no "kind" field in the archive JSON.
			return l.Load(ctx, "project_sources", []map[string]any{{
				"id": srcID, "workspace_id": wsID, "project_id": projID,
				"path": "/tmp/legacy", "mode": core.FolderInPlace, "rev": 1, "state": core.SourceUnchecked,
				"set_by": userID, "set_at": int64(1), "updated_seq": int64(1),
			}})
		}); err != nil {
			t.Fatalf("restore legacy rows: %v", err)
		}
		var src core.ProjectSource
		if err := st.In(wsID).Get(ctx, &src, store.Eq("id", srcID)); err != nil {
			t.Fatal(err)
		}
		if src.Kind != core.SourceKindLocal {
			t.Fatalf("project_sources.kind = %q, want %q", src.Kind, core.SourceKindLocal)
		}
		var acc core.Account
		if err := st.In("").Get(ctx, &acc, store.Eq("id", accID)); err != nil {
			t.Fatal(err)
		}
		if acc.Kind != core.AccountHostLogin {
			t.Fatalf("accounts.kind = %q, want %q", acc.Kind, core.AccountHostLogin)
		}
	})
}
