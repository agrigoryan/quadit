// Whole tables out and back in, as column -> value maps, for
// backups that work across databases: out from one moment of the
// database (Snapshot), in all at once (Restore).

package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// Snapshot calls fn with the database as it stood at one moment: a
// transaction that only reads, at repeatable read. On Postgres that is a
// snapshot taken at its first statement; on SQLite in WAL mode a read
// transaction sees the database as it was at its first read, and does not
// stop writers (a read-only transaction begins deferred, not immediate).
func (s *Store) Snapshot(ctx context.Context, fn func(store.Snapshot) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	err = fn(conn{runner: runner{handle: tx, dialect: s.d}})
	// Nothing was written: ending the transaction only lets go of the
	// moment it held.
	if rbErr := tx.Rollback(); err == nil && !errors.Is(rbErr, sql.ErrTxDone) {
		err = rbErr
	}
	return err
}

// Dump calls each with every row of a table as column -> value. Columns
// holding their zero value are left out.
func (c conn) Dump(ctx context.Context, table string, each func(row map[string]any) error) error {
	m, err := metaNamed(table)
	if err != nil {
		return err
	}
	rows, err := c.query(ctx, "SELECT "+m.cols+" FROM "+m.name)
	if err != nil {
		return err
	}
	defer rows.Close() // rows.Err below reports what went wrong while reading
	for rows.Next() {
		record := reflect.New(m.table.Type).Elem()
		if err := rows.Scan(m.dests(record)...); err != nil {
			return err
		}
		row := make(map[string]any, len(m.fields))
		for i := range m.fields {
			f := &m.fields[i]
			v := record.Field(f.idx)
			if v.IsZero() {
				continue
			}
			row[f.col] = v.Interface()
		}
		if err := each(row); err != nil {
			return err
		}
	}
	return rows.Err()
}

// loadDefaults supplies schema defaults for NOT NULL columns added in newer
// migrations when restoring an archive exported by an earlier schema version.
var loadDefaults = map[string]any{
	"accounts.kind":                       "host_login",
	"agent_settings.isolation":            "host",
	"agent_settings.continue_interrupted": true,
	"agent_settings.setup":                core.SetupClean, // as the agents worked before there was a choice
	"project_sources.kind":                "local",
	"worktrees.isolation":                 "host",
}

// loadArgs turns a row from an archive into the values to store, one per
// column of the table, in column order. A column the row leaves out, or
// holds null in, gets the zero value, which a NOT NULL column needs.
func loadArgs(m *meta, table string, row map[string]any) ([]any, error) {
	args := make([]any, len(m.fields))
	for i := range m.fields {
		f := &m.fields[i]
		zero := reflect.Zero(m.table.Type.Field(f.idx).Type).Interface()
		val, ok := row[f.col]
		if f.json {
			// A JSON column is NULL only when the row has no value in it:
			// false, 0 and "" are values (a sign-in method turned off).
			args[i] = nil
			if ok && val != nil {
				raw, err := json.Marshal(val)
				if err != nil {
					return nil, fmt.Errorf("%s.%s: %w", table, f.col, err)
				}
				args[i] = string(raw)
			}
			continue
		}
		if !ok || val == nil {
			if def, has := loadDefaults[table+"."+f.col]; has {
				val = def
			} else {
				val = zero
			}
		} else if s, isStr := val.(string); isStr && s == "" {
			if def, has := loadDefaults[table+"."+f.col]; has {
				val = def
			}
		}
		arg, err := toDB(f, reflect.ValueOf(val))
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", table, f.col, err)
		}
		if arg == nil && !f.null {
			arg = zero
		}
		args[i] = arg
	}
	return args, nil
}

// Restore runs fn in one transaction whose Loader loads an archive's rows
// and brings them up to this schema: all of it is stored, or none.
func (s *Store) Restore(ctx context.Context, fn func(store.Loader) error) error {
	return s.inTx(ctx, func(r runner) error { return fn(conn{runner: r}) })
}

// Load inserts rows produced by Dump (after a trip through JSON), all in one
// transaction.
func (s *Store) Load(ctx context.Context, table string, rows []map[string]any) error {
	return s.Restore(ctx, func(l store.Loader) error { return l.Load(ctx, table, rows) })
}

// Load inserts rows produced by Dump. In a conn bound to a workspace, a
// row of a workspace table is put in that workspace whatever it says. The
// rows go in loadRowsPerInsert to a statement.
func (c conn) Load(ctx context.Context, table string, rows []map[string]any) error {
	m, err := metaNamed(table)
	if err != nil {
		return err
	}
	row := "(" + placeholders(len(m.fields)) + ")"
	for batch := range slices.Chunk(rows, loadRowsPerInsert) {
		values := make([]string, 0, len(batch))
		args := make([]any, 0, len(batch)*len(m.fields))
		for _, r := range batch {
			rowArgs, err := loadArgs(m, table, r)
			if err != nil {
				return err
			}
			if c.workspaceID != "" && !m.table.Global {
				for i := range m.fields {
					if m.fields[i].col == "workspace_id" {
						rowArgs[i] = c.workspaceID
					}
				}
			}
			values = append(values, row)
			args = append(args, rowArgs...)
		}
		if _, err := c.exec(ctx, "INSERT INTO "+m.name+" ("+m.cols+") VALUES "+strings.Join(values, ", "), args...); err != nil {
			return fmt.Errorf("%s: %w", table, err)
		}
	}
	return nil
}

// loadRowsPerInsert is how many rows Load puts in one statement: few
// enough that the values of the widest table stay well within what either
// database takes in one statement.
const loadRowsPerInsert = 100

// Overwrite sets the matching rows to what an archive row says, column by
// column. The columns named in keep are left as they are now: a row's place
// in the feed belongs to this database, not to the archive.
func (s *Store) Overwrite(ctx context.Context, table string, row map[string]any, keep []string, where ...store.Cond) error {
	return s.inTx(ctx, func(r runner) error { return conn{runner: r}.Overwrite(ctx, table, row, keep, where...) })
}

// Overwrite is Store.Overwrite on this conn: in a conn bound to a
// workspace, only that workspace's rows match.
func (c conn) Overwrite(ctx context.Context, table string, row map[string]any, keep []string, where ...store.Cond) error {
	m, err := metaNamed(table)
	if err != nil {
		return err
	}
	args, err := loadArgs(m, table, row)
	if err != nil {
		return err
	}
	var sets []string
	var vals []any
	for i := range m.fields {
		col := m.fields[i].col
		if col == "id" || col == "workspace_id" || slices.Contains(keep, col) {
			continue
		}
		sets = append(sets, ident(col)+" = ?")
		vals = append(vals, args[i])
	}
	whereSQL, whereArgs, err := c.where(m, where)
	if err != nil {
		return err
	}
	_, err = c.exec(ctx, "UPDATE "+m.name+" SET "+strings.Join(sets, ", ")+" WHERE "+whereSQL, append(vals, whereArgs...)...)
	return err
}

// BindPastLoaded is store.Loader's, inside a transaction of Restore.
func (c conn) BindPastLoaded(ctx context.Context, now int64) error {
	if _, err := c.exec(ctx, `INSERT INTO agent_hold (id) VALUES (1) ON CONFLICT DO NOTHING`); err != nil {
		return err
	}
	var most int64
	for _, col := range []string{"agent_hold.binding", "worktrees.binding", "operations.binding", "inventories.binding", "agent_sessions.binding", "parked_sessions.binding",
		"runs.binding", "project_sources.checked_binding"} {
		table, column, _ := strings.Cut(col, ".")
		var n int64
		if err := c.row(ctx, "SELECT COALESCE(MAX("+column+"), 0) FROM "+table).Scan(&n); err != nil {
			return err
		}
		most = max(most, n)
	}
	if _, err := c.exec(ctx, `UPDATE agent_hold SET binding = ? WHERE id = 1`, most+1); err != nil {
		return err
	}
	_, err := c.exec(ctx, `UPDATE agent_hold SET bound_at = ? WHERE id = 1 AND host_id IS NOT NULL`, now)
	return err
}
