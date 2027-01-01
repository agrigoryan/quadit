package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// anyActionSchema is the version from which the tables of operations name
// no kind's origins, steps or outcomes.
const anyActionSchema = 74

// operationsBefore are operations as an install had them: a merge done and
// pushed, one refused, one canceled and one unresolved; a removal that
// failed for what it found, and the one that confirms it, under way.
const operationsBefore = `INSERT INTO operations (id, workspace_id, kind, origin, source_id, worktree_id, task_id, binding, state, step, steps, outcome, result, diagnostics, asked_by, request_id, intent, created_at, started_at, ended_at, updated_seq) VALUES ($801, $a1, 'merge', 'person', $301, $701, $e1, 1, 'done', 'pushed', 5, 'merged_pushed', '{"pushed_commits": 2}', '', $b1, $811, 'HASH', 1, 2, 9, 5);
INSERT INTO operation_merges (operation_id, origin, workspace_id, worktree_id, source_id, source_rev, branch, head, base, may_push, ask) VALUES ($801, 'person', $a1, $701, $301, 1, 'quadit/G-1', 'HEAD', 'main', TRUE, FALSE);
INSERT INTO operation_steps VALUES ($801, $a1, 1, 'checked', '{"checked": {"head": "h"}}', 3);
INSERT INTO operation_steps VALUES ($801, $a1, 2, 'merging:before', NULL, 4);
INSERT INTO operation_steps VALUES ($801, $a1, 3, 'merged', NULL, 5);
INSERT INTO operation_steps VALUES ($801, $a1, 4, 'pushing:before', NULL, 6);
INSERT INTO operation_steps VALUES ($801, $a1, 5, 'pushed', NULL, 7);
INSERT INTO operations (id, workspace_id, kind, origin, source_id, worktree_id, task_id, binding, state, outcome, result, diagnostics, request_id, intent, created_at, started_at, ended_at, updated_seq) VALUES ($802, $a1, 'merge', 'system', $301, $701, $e1, 1, 'failed', 'conflict', '{"paths": ["a.go"]}', 'it conflicts', $812, 'HASH', 10, 11, 11, 6);
INSERT INTO operation_merges (operation_id, origin, workspace_id, worktree_id, source_id, source_rev, branch, head, base, may_push, ask) VALUES ($802, 'system', $a1, $701, $301, 1, 'quadit/G-1', 'HEAD', 'main', TRUE, FALSE);
INSERT INTO operations (id, workspace_id, kind, origin, source_id, worktree_id, task_id, binding, state, outcome, asked_by, request_id, intent, ended_by, created_at, ended_at, updated_seq) VALUES ($803, $a1, 'merge', 'person', $301, $701, $e1, 1, 'canceled', 'by_person', $b1, $813, 'HASH', $b1, 12, 13, 7);
INSERT INTO operation_merges (operation_id, origin, workspace_id, worktree_id, source_id, source_rev, branch, head, base, may_push, ask) VALUES ($803, 'person', $a1, $701, $301, 1, 'quadit/G-1', 'HEAD', 'main', TRUE, FALSE);
INSERT INTO operations (id, workspace_id, kind, origin, source_id, worktree_id, task_id, binding, state, step, steps, result, asked_by, request_id, intent, created_at, started_at, updated_seq) VALUES ($804, $a1, 'merge', 'person', $301, $702, NULL, 1, 'unresolved', 'merging:before', 2, '{"reason": "interrupted"}', $b1, $814, 'HASH', 14, 15, 8);
INSERT INTO operation_merges (operation_id, origin, workspace_id, worktree_id, source_id, source_rev, branch, head, base, may_push, ask) VALUES ($804, 'person', $a1, $702, $301, 1, 'quadit/G-2', 'HEAD', 'main', TRUE, FALSE);
INSERT INTO operation_steps VALUES ($804, $a1, 1, 'checked', NULL, 15);
INSERT INTO operation_steps VALUES ($804, $a1, 2, 'merging:before', NULL, 16);
INSERT INTO operations (id, workspace_id, kind, origin, source_id, worktree_id, task_id, binding, state, step, steps, outcome, asked_by, request_id, intent, created_at, started_at, ended_at, updated_seq) VALUES ($805, $a1, 'remove', 'person', $301, $701, $e1, 1, 'failed', 'inspected', 1, 'needs_confirmation', $b1, $815, 'HASH', 17, 18, 19, 9);
INSERT INTO operation_steps VALUES ($805, $a1, 1, 'inspected', NULL, 18);
INSERT INTO inventories (id, workspace_id, operation_id, worktree_id, binding, mode, digest, facts, at) VALUES ($821, $a1, $805, $701, 1, 'tree', 'sha256:HASH', '{}', 18);
INSERT INTO operations (id, workspace_id, kind, origin, source_id, worktree_id, task_id, binding, state, step, steps, asked_by, request_id, intent, inventory_id, created_at, started_at, updated_seq) VALUES ($806, $a1, 'remove', 'person', $301, $701, $e1, 1, 'running', 'removing:before', 2, $b1, $816, 'HASH', $821, 20, 21, 10);
INSERT INTO operation_steps VALUES ($806, $a1, 1, 'inspected', NULL, 21);
INSERT INTO operation_steps VALUES ($806, $a1, 2, 'removing:before', NULL, 22);`

// TestTheOperationsOfAnInstallStayAsTheyWereForAnyAction: the tables are
// remade with every row and every key as it was, and what holds of an
// operation of any kind is still held.
func TestTheOperationsOfAnInstallStayAsTheyWereForAnyAction(t *testing.T) {
	values := strings.NewReplacer("HASH", strings.Repeat("a", 64), "HEAD", strings.Repeat("b", 40))
	for _, d := range []Dialect{SQLite, Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			ctx := context.Background()
			db := schema52DB(t, d)
			s := New(db, d)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			run := func(stmts string) error {
				for _, step := range stepsOf(values.Replace(stmts)) {
					if _, err := db.ExecContext(ctx, step.sql); err != nil {
						return fmt.Errorf("%s: %w", step.sql, err)
					}
				}
				return nil
			}
			must(s.MigrateTo(ctx, anyActionSchema-1))
			must(run(`ALTER TABLE agent_settings ADD COLUMN setup TEXT`)) // today's first rows carry it (columnsAddedSince)
			installRows(t, s)
			must(run(`ALTER TABLE agent_settings DROP COLUMN setup`))
			must(run(operationsBefore))
			tables := map[string]string{"operations": "id", "operation_steps": "operation_id, n", "operation_merges": "operation_id", "inventories": "id"}
			before := map[string][][]string{}
			for table, order := range tables {
				if before[table] = rowsOf(t, db, table, order); len(before[table]) == 0 {
					t.Fatalf("no rows of %s to keep", table)
				}
			}

			must(s.MigrateTo(ctx, anyActionSchema))
			for table, order := range tables {
				if now := rowsOf(t, db, table, order); !reflect.DeepEqual(now, before[table]) {
					t.Errorf("%s is\n%v\nwas\n%v", table, now, before[table])
				}
			}
			if d.Name == "sqlite" {
				if broken := rowsQuery(t, db, "PRAGMA foreign_key_check"); len(broken) > 0 {
					t.Errorf("keys that name nothing: %v", broken)
				}
			}

			const op = `INSERT INTO operations (id, workspace_id, kind, origin, source_id, worktree_id, binding, state, step, steps, outcome, asked_by, request_id, intent, created_at, started_at, ended_at, updated_seq) VALUES `
			for name, refused := range map[string]string{
				"a second open one on a tree":  op + `($831, $a1, 'merge', 'person', $301, $702, 1, 'queued', '', 0, '', $b1, $841, 'HASH', 1, NULL, NULL, 1);`,
				"one of no kind":               op + `($832, $a1, '', 'person', $301, $702, 1, 'failed', '', 0, 'conflict', $b1, $842, 'HASH', 1, 1, 1, 1);`,
				"one done with no outcome":     op + `($833, $a1, 'merge', 'person', $301, $702, 1, 'done', '', 0, '', $b1, $843, 'HASH', 1, 1, 1, 1);`,
				"one open with an outcome":     `UPDATE operations SET outcome = 'conflict' WHERE id = $804;`,
				"one canceled for no reason":   op + `($834, $a1, 'merge', 'person', $301, $702, 1, 'canceled', '', 0, 'bored', $b1, $844, 'HASH', 1, NULL, 1, 1);`,
				"the same request twice":       op + `($835, $a1, 'merge', 'person', $301, $702, 1, 'failed', '', 0, 'conflict', $b1, $811, 'HASH', 1, 1, 1, 1);`,
				"a step of no operation":       `INSERT INTO operation_steps VALUES ($899, $a1, 1, 'checked', NULL, 1);`,
				"a step with no name":          `INSERT INTO operation_steps VALUES ($804, $a1, 3, '', NULL, 1);`,
				"a merge's row of a removal":   `INSERT INTO operation_merges (operation_id, origin, workspace_id, worktree_id, source_id, source_rev, branch, head, base, may_push, ask) VALUES ($805, 'person', $a1, $701, $301, 1, 'b', 'HEAD', 'main', TRUE, FALSE);`,
				"an inventory confirmed twice": `UPDATE operations SET inventory_id = $821 WHERE id = $805;`,
			} {
				if err := run(refused); err == nil {
					t.Errorf("%s was taken", name)
				}
			}
			must(run(op + `($836, $a1, 'another', 'system', $301, $702, 1, 'done', 'its_step', 1, 'its_end', NULL, $846, 'HASH', 1, 1, 1, 1);
INSERT INTO operation_steps VALUES ($836, $a1, 1, 'its_step', NULL, 1);`))
		})
	}
}

// rowsOf are a table's rows, in order.
func rowsOf(t *testing.T, db *sql.DB, table, order string) [][]string {
	t.Helper()
	return rowsQuery(t, db, "SELECT * FROM "+table+" ORDER BY "+order)
}

// rowsQuery are a query's rows, each value named and as text.
func rowsQuery(t *testing.T, db *sql.DB, query string) [][]string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	for rows.Next() {
		values, into := make([]any, len(cols)), make([]any, len(cols))
		for i := range values {
			into[i] = &values[i]
		}
		if err := rows.Scan(into...); err != nil {
			t.Fatal(err)
		}
		row := make([]string, len(cols))
		for i, v := range values {
			if raw, ok := v.([]byte); ok {
				v = string(raw)
			}
			row[i] = fmt.Sprintf("%s=%v", cols[i], v)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}
