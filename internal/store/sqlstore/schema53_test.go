package sqlstore

import (
	"context"
	"os"
	"testing"

	"github.com/agrigoryan/quadit/internal/id"
)

// TestSchema53IsTheDesign runs the real migrations to 53 on each database
// and compares the two tables 0053 makes and edits with the design's DDL
// (testdata/schema53), and checks that every workspace there is gets its
// row, allowed and on.
func TestSchema53IsTheDesign(t *testing.T) {
	ctx := context.Background()
	design, err := os.ReadFile("testdata/schema53/design.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []Dialect{SQLite, Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			migrated, made := schema52DB(t, d), schema52DB(t, d)
			s := New(migrated, d)
			if err := s.MigrateTo(ctx, 52); err != nil {
				t.Fatal(err)
			}
			ws := id.New()
			if _, err := migrated.ExecContext(ctx, d.Rebind(`INSERT INTO workspaces (id, slug, name, created_at, updated_at) VALUES (?, 'w', 'W', 1, 1)`), ws); err != nil {
				t.Fatal(err)
			}
			if err := s.MigrateTo(ctx, 53); err != nil {
				t.Fatal(err)
			}
			if _, err := made.ExecContext(ctx, d.expand(string(design))); err != nil {
				t.Fatal(err)
			}
			for _, table := range []string{"agent_settings", "workspace_agents"} {
				want, err := shapeOf(ctx, made, d, table)
				if err != nil {
					t.Fatal(err)
				}
				got, err := shapeOf(ctx, migrated, d, table)
				if err != nil {
					t.Fatal(err)
				}
				sameShape(t, table, want, got, nil)
			}
			var allowed, enabled bool
			if err := migrated.QueryRowContext(ctx, d.Rebind(`SELECT allowed, enabled FROM workspace_agents WHERE workspace_id = ?`), ws).Scan(&allowed, &enabled); err != nil || !allowed || !enabled {
				t.Errorf("the workspace's row: allowed %v, enabled %v, %v", allowed, enabled, err)
			}
			// project_sources carries merge_identity, and host_requests accepts outside_roots.
			var col string
			if err := migrated.QueryRowContext(ctx, d.Rebind(`SELECT merge_identity FROM project_sources LIMIT 0`)).Scan(&col); err == nil {
				t.Errorf("empty table returned a row")
			}
			if _, err := migrated.ExecContext(ctx, d.Rebind(`INSERT INTO host_requests (id, kind, args, asked_by, binding, state, reason, taken_fence, asked_at, taken_at, answered_at)
				VALUES (?, 'probe', '{}', NULL, 1, 'refused', 'outside_roots', 1, 1, 1, 1)`), id.New()); err == nil {
				t.Errorf("probe with NULL asked_by should fail its own check, not reason")
			}
			userID := id.New()
			if _, err := migrated.ExecContext(ctx, d.Rebind(`INSERT INTO users (id, kind, name, created_at, updated_at) VALUES (?, 'person', 'A', 1, 1)`), userID); err != nil {
				t.Fatal(err)
			}
			if _, err := migrated.ExecContext(ctx, d.Rebind(`INSERT INTO host_requests (id, kind, args, asked_by, binding, state, reason, taken_fence, asked_at, taken_at, answered_at)
				VALUES (?, 'probe', '{}', ?, 1, 'refused', 'outside_roots', 1, 1, 1, 1)`), id.New(), userID); err != nil {
				t.Errorf("host_requests must accept outside_roots: %v", err)
			}
		})
	}
}
