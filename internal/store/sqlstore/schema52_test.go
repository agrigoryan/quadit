package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// The tables of the design note's section 2 (testdata/schema52): made by
// 0052, and as they must be.
var schema52New = []string{"programs", "accounts", "host_logins", "agent_settings", "agent_hold", "quarantines", "quarantine_places",
	"host_requests", "project_sources", "worktrees", "run_sources", "operations", "operation_steps", "inventories", "operation_merges",
	"merge_approvals"}

// The tables 0052 edits that the design restates whole, with the columns
// of 0051 it keeps as they were (the note's 6a): everything else of theirs
// is the design's.
var schema52Kept = map[string][]string{
	"agent_sessions": nil,
	"runs": {"cause_seq", "cause_type", "by_agent", "program_session", "model", "place", "tasks_made", "stop_requested_by",
		"stop_confirmed", "forced", "forced_at", "resets_at", "summary", "usage", "files", "files_more"},
}

// The tables 0052 edits that the design gives only in part (stubs.sql):
// what it gives is there.
var schema52Partial = []string{"projects", "threads", "tasks", "chats", "decisions"}

// TestSchema52IsTheDesign runs the real migrations 0001 to 0052 on each
// database and compares the schema of every table the design owns with
// the design's DDL made on its own beside stubs of today's parents:
// columns (type, null, default), primary keys, unique keys, foreign keys,
// CHECKs and indexes (with their WHERE). What 0052 removes is gone.
func TestSchema52IsTheDesign(t *testing.T) {
	ctx := context.Background()
	stubs, err := os.ReadFile("testdata/schema52/stubs.sql")
	if err != nil {
		t.Fatal(err)
	}
	design, err := os.ReadFile("testdata/schema52/design.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []Dialect{SQLite, Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			migrated, made := schema52DB(t, d), schema52DB(t, d)
			if err := New(migrated, d).MigrateTo(ctx, 52); err != nil {
				t.Fatal(err)
			}
			if _, err := made.ExecContext(ctx, d.expand(onlyFor(d, string(stubs)+"\n"+string(design)))); err != nil {
				t.Fatal(err)
			}
			for _, table := range slices.Concat(schema52New, []string{"agent_sessions", "runs"}, schema52Partial) {
				want, err := shapeOf(ctx, made, d, table)
				if err != nil {
					t.Fatal(err)
				}
				got, err := shapeOf(ctx, migrated, d, table)
				if err != nil {
					t.Fatal(err)
				}
				switch kept, restated := schema52Kept[table]; {
				case slices.Contains(schema52New, table):
					sameShape(t, table, want, got, nil)
				case restated:
					sameShape(t, table, want, got, kept)
				default:
					for _, e := range want.all() {
						if !got.has(e) {
							t.Errorf("%s: the design's %s is not in the migrated schema", table, e)
						}
					}
				}
			}
			for _, gone := range []string{"runners", "runner_folders"} {
				if s, err := shapeOf(ctx, migrated, d, gone); err != nil {
					t.Fatal(err)
				} else if len(s.cols) > 0 {
					t.Errorf("%s is still there", gone)
				}
			}
			tokens, err := shapeOf(ctx, migrated, d, "api_tokens")
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range tokens.all() {
				if strings.Contains(e, "runner_id") {
					t.Errorf("api_tokens keeps %s", e)
				}
			}
		})
	}
}

// sameShape fails unless got is want, with kept: the columns got has
// beyond want's, which are exactly kept, and what is got's alone names
// one of them.
func sameShape(t *testing.T, table string, want, got shape, kept []string) {
	t.Helper()
	var extra []string
	for _, c := range got.colNames() {
		if !slices.Contains(want.colNames(), c) {
			extra = append(extra, c)
		}
	}
	slices.Sort(extra)
	kept = slices.Sorted(slices.Values(kept))
	if !slices.Equal(extra, kept) {
		t.Errorf("%s: the columns beyond the design's are %v, want 0051's kept %v", table, extra, kept)
	}
	for _, e := range want.all() {
		if !got.has(e) {
			t.Errorf("%s: the design's %s is not in the migrated schema", table, e)
		}
	}
	for _, e := range got.all() {
		if want.has(e) {
			continue
		}
		if !slices.ContainsFunc(kept, func(c string) bool { return regexp.MustCompile(`\b` + c + `\b`).MatchString(e) }) {
			t.Errorf("%s: the migrated schema has %s, which the design has not", table, e)
		}
	}
}

// shape is a table's schema as sets of normalized lines, one per column,
// key, CHECK and index. No columns: no such table.
type shape struct {
	cols  map[string]string // name -> its line
	other map[string]bool
}

func (s shape) colNames() []string {
	var out []string
	for c := range s.cols {
		out = append(out, c)
	}
	return out
}

func (s shape) all() []string {
	var out []string
	for _, l := range s.cols {
		out = append(out, l)
	}
	for l := range s.other {
		out = append(out, l)
	}
	slices.Sort(out)
	return out
}

func (s shape) has(e string) bool {
	if s.other[e] {
		return true
	}
	for _, l := range s.cols {
		if l == e {
			return true
		}
	}
	return false
}

// onlyFor keeps the lines of the design for d: one that starts --sqlite
// or --pg is that database's.
func onlyFor(d Dialect, text string) string {
	var b strings.Builder
	for l := range strings.SplitSeq(text, "\n") {
		switch {
		case strings.HasPrefix(l, "--sqlite"):
			if d.Name != "sqlite" {
				continue
			}
			l = strings.TrimPrefix(l, "--sqlite")
		case strings.HasPrefix(l, "--pg"):
			if d.Name != "postgres" {
				continue
			}
			l = strings.TrimPrefix(l, "--pg")
		}
		b.WriteString(l)
		b.WriteByte('\n')
	}
	return b.String()
}

// schema52DB is an empty database of d, gone when the test ends.
func schema52DB(t *testing.T, d Dialect) *sql.DB {
	t.Helper()
	if d.Name == "sqlite" {
		db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "quadit.sqlite")+"?_pragma=foreign_keys(1)")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	url := os.Getenv("QUADIT_TEST_POSTGRES")
	if url == "" {
		t.Skip("QUADIT_TEST_POSTGRES is not set")
	}
	schema := fmt.Sprintf("t%d_%d", time.Now().UnixNano(), os.Getpid())
	admin, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	db, err := sql.Open("pgx", url+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		admin.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
		admin.Close()
	})
	return db
}

var (
	spaces     = regexp.MustCompile(`\s+`)
	lineNote   = regexp.MustCompile(`--[^\n]*`)
	schemaName = regexp.MustCompile(`\bt\d+_\d+\.`)
)

// tidy is SQL text with its comments dropped and its spacing made one.
func tidy(s string) string {
	s = spaces.ReplaceAllString(lineNote.ReplaceAllString(s, ""), " ")
	s = strings.ReplaceAll(strings.ReplaceAll(s, "( ", "("), " )", ")")
	return strings.TrimSpace(s)
}

func shapeOf(ctx context.Context, db *sql.DB, d Dialect, table string) (shape, error) {
	if d.Name == "sqlite" {
		return sqliteShape(ctx, db, table)
	}
	return postgresShape(ctx, db, table)
}

func sqliteShape(ctx context.Context, db *sql.DB, table string) (shape, error) {
	s := shape{cols: map[string]string{}, other: map[string]bool{}}
	err := eachRow(ctx, db, `SELECT name, type, "notnull", COALESCE(dflt_value, '-'), pk FROM pragma_table_info(?)`, []any{table}, func(v []string) {
		s.cols[v[0]] = "column " + strings.Join(v, " ")
	})
	if err != nil || len(s.cols) == 0 {
		return s, err
	}
	fks := map[string][]string{} // id -> parent, from, to
	err = eachRow(ctx, db, `SELECT id, "table", "from", COALESCE("to", '') FROM pragma_foreign_key_list(?) ORDER BY id, seq`, []any{table}, func(v []string) {
		if fks[v[0]] == nil {
			fks[v[0]] = []string{v[1], "", ""}
		}
		fks[v[0]][1] += v[2] + ","
		fks[v[0]][2] += v[3] + ","
	})
	if err != nil {
		return s, err
	}
	for _, f := range fks {
		s.other["foreign key ("+f[1]+") -> "+f[0]+" ("+f[2]+")"] = true
	}
	type index struct{ name, unique, origin, partial string }
	var indexes []index
	err = eachRow(ctx, db, `SELECT name, "unique", origin, partial FROM pragma_index_list(?)`, []any{table}, func(v []string) {
		indexes = append(indexes, index{v[0], v[1], v[2], v[3]})
	})
	if err != nil {
		return s, err
	}
	for _, ix := range indexes {
		var cols []string
		if err := eachRow(ctx, db, `SELECT COALESCE(name, '<expr>') FROM pragma_index_info(?) ORDER BY seqno`, []any{ix.name}, func(v []string) {
			cols = append(cols, v[0])
		}); err != nil {
			return s, err
		}
		if ix.origin != "c" { // a key of the table's own
			s.other[map[string]string{"pk": "primary key", "u": "unique"}[ix.origin]+" ("+strings.Join(cols, ",")+")"] = true
			continue
		}
		where := ""
		if ix.partial == "1" {
			var text string
			if err := db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'index' AND name = ?`, ix.name).Scan(&text); err != nil {
				return s, err
			}
			_, w, _ := strings.Cut(tidy(text), " WHERE ")
			where = " where " + w
		}
		s.other["index "+ix.name+" unique="+ix.unique+" ("+strings.Join(cols, ",")+")"+where] = true
	}
	var text string
	if err := db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&text); err != nil {
		return s, err
	}
	for _, c := range checksIn(tidy(text)) {
		s.other["check "+c] = true
	}
	return s, nil
}

// checksIn is every CHECK (...) of a table's text, its parentheses
// matched.
func checksIn(text string) []string {
	var out []string
	for i := 0; ; {
		at := strings.Index(text[i:], "CHECK (")
		if at < 0 {
			return out
		}
		start := i + at + len("CHECK ")
		depth, end := 0, start
		for ; end < len(text); end++ {
			if text[end] == '(' {
				depth++
			} else if text[end] == ')' {
				if depth--; depth == 0 {
					break
				}
			}
		}
		out = append(out, text[start:end+1])
		i = end
	}
}

func postgresShape(ctx context.Context, db *sql.DB, table string) (shape, error) {
	s := shape{cols: map[string]string{}, other: map[string]bool{}}
	err := eachRow(ctx, db, `SELECT column_name, data_type, is_nullable, COALESCE(column_default, '-') FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1`, []any{table}, func(v []string) {
		s.cols[v[0]] = "column " + strings.Join(v, " ")
	})
	if err != nil || len(s.cols) == 0 {
		return s, err
	}
	err = eachRow(ctx, db, `SELECT contype::text, pg_get_constraintdef(oid) FROM pg_constraint
		WHERE conrelid = (quote_ident(current_schema()) || '.' || quote_ident($1))::regclass`, []any{table}, func(v []string) {
		s.other[v[0]+" "+schemaName.ReplaceAllString(v[1], "")] = true
	})
	if err != nil {
		return s, err
	}
	err = eachRow(ctx, db, `SELECT i.indexname, i.indexdef FROM pg_indexes i WHERE i.schemaname = current_schema() AND i.tablename = $1
		AND NOT EXISTS (SELECT 1 FROM pg_constraint c WHERE c.conindid = (quote_ident(i.schemaname) || '.' || quote_ident(i.indexname))::regclass)`,
		[]any{table}, func(v []string) {
			s.other["index "+schemaName.ReplaceAllString(v[1], "")] = true
		})
	return s, err
}

func eachRow(ctx context.Context, db *sql.DB, query string, args []any, fn func([]string)) error {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	for rows.Next() {
		vals := make([]sql.NullString, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		out := make([]string, len(cols))
		for i, v := range vals {
			out[i] = v.String
		}
		fn(out)
	}
	return rows.Err()
}
