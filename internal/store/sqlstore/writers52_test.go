package sqlstore

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// writerCase is one of the design's writer-level cases
// (testdata/schema52/cases.txt, the note's harness, section 2.10): its
// statements, each with what it must have done, and whether the whole of
// it must be taken (ok) or refused (fail).
type writerCase struct {
	ok    bool
	name  string
	steps []writerStep
}

// writerStep is a statement and the rows it must change (rows < 0: any),
// or a read whose one value must be eq.
type writerStep struct {
	sql      string
	rows     int64
	read, eq string
}

// TestTheDesignsWritersOnTheRealSchema runs the design's writer-level
// cases, in order, on the real migrations 0001 to 0052 of each database:
// each case in a transaction of its own, which an ok case commits whole
// with every count and value as the case says, and a fail case cannot (a
// statement refused, a count or a value not as said, or the commit
// refused). The cases' parents are the stubs' (testdata/schema52/stubs.sql);
// here each is made as the real tables need it (parentRow).
func TestTheDesignsWritersOnTheRealSchema(t *testing.T) {
	cases := readWriterCases(t, "testdata/schema52/cases.txt")
	if len(cases) < 200 {
		t.Fatalf("read %d cases", len(cases))
	}
	for _, d := range []Dialect{SQLite, Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			ctx := context.Background()
			db := schema52DB(t, d)
			if err := New(db, d).MigrateTo(ctx, 52); err != nil {
				t.Fatal(err)
			}
			p := &parents{}
			for _, c := range cases {
				err := runWriterCase(ctx, db, d, p, c)
				switch {
				case c.ok && err != nil:
					t.Errorf("ok %s: %v", c.name, err)
				case !c.ok && err == nil:
					t.Errorf("fail %s: taken", c.name)
				}
			}
		})
	}
}

// runWriterCase runs c in one transaction: nil when every step did as it
// says and the commit was taken.
func runWriterCase(ctx context.Context, db *sql.DB, d Dialect, p *parents, c writerCase) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	for _, s := range c.steps {
		if err := runWriterStep(ctx, tx, d, p, s); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func runWriterStep(ctx context.Context, tx *sql.Tx, d Dialect, p *parents, s writerStep) error {
	if s.read != "" {
		got, err := readOne(ctx, tx, d, s.read)
		if err != nil {
			return err
		}
		if got != s.eq {
			return fmt.Errorf("%s: %q, want %q", s.read, got, s.eq)
		}
		return nil
	}
	var res sql.Result
	for _, q := range p.real(s.sql) {
		var err error
		if res, err = tx.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("%s: %w", s.sql, err)
		}
	}
	if s.rows >= 0 {
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != s.rows {
			return fmt.Errorf("%s: %d rows, want %d", s.sql, n, s.rows)
		}
	}
	return nil
}

// readOne is the one value of a read as text, "" for NULL, as the
// harness reads it: on Postgres as the value's own text (a boolean t or f).
func readOne(ctx context.Context, tx *sql.Tx, d Dialect, q string) (string, error) {
	if d.Name == "postgres" {
		var v string
		err := tx.QueryRowContext(ctx, "SELECT COALESCE(("+strings.TrimSuffix(q, ";")+")::text, '')").Scan(&v)
		return v, err
	}
	rows, err := tx.QueryContext(ctx, q)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v any
		if err := rows.Scan(&v); err != nil {
			return "", err
		}
		switch v := v.(type) {
		case nil:
			out = append(out, "")
		case int64:
			out = append(out, strconv.FormatInt(v, 10))
		case []byte:
			out = append(out, string(v))
		default:
			out = append(out, fmt.Sprint(v))
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	switch len(out) {
	case 0:
		return "", nil
	case 1:
		return out[0], nil
	}
	return "", fmt.Errorf("%s: %d rows", q, len(out))
}

// caseID is an id of the cases: $ and up to 12 hex digits.
var caseID = regexp.MustCompile(`\$([0-9a-f]{1,12})\b`)

// caseUUID is the quoted UUID the cases' id of hex stands for.
func caseUUID(hex string) string { return fmt.Sprintf("'00000000-0000-0000-0000-%012s'", hex) }

// readWriterCases reads the cases file: a case is "ok|fail <name>", its
// lines, and a blank line; a line is a statement, "?rows N" on the
// statement before it, or "?eq <select> => <value>".
func readWriterCases(t *testing.T, path string) []writerCase {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []writerCase
	var cur *writerCase
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "#"):
		case strings.TrimSpace(line) == "":
			if cur != nil {
				out, cur = append(out, *cur), nil
			}
		case cur == nil:
			exp, name, _ := strings.Cut(line, " ")
			cur = &writerCase{ok: exp == "ok", name: name}
		default:
			line = caseID.ReplaceAllStringFunc(line, func(m string) string { return caseUUID(m[1:]) })
			switch {
			case strings.HasPrefix(line, "?rows "):
				n, err := strconv.ParseInt(strings.TrimPrefix(line, "?rows "), 10, 64)
				if err != nil || len(cur.steps) == 0 {
					t.Fatalf("%s: %q", cur.name, line)
				}
				cur.steps[len(cur.steps)-1].rows = n
			case strings.HasPrefix(line, "?eq "):
				q, v, ok := strings.Cut(strings.TrimPrefix(line, "?eq "), " => ")
				if !ok {
					t.Fatalf("%s: %q", cur.name, line)
				}
				cur.steps = append(cur.steps, writerStep{read: q, eq: v})
			default:
				cur.steps = append(cur.steps, writerStep{sql: line, rows: -1})
			}
		}
	}
	if cur != nil {
		out = append(out, *cur)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// parents makes the cases' parent rows as the real tables need them: the
// stubs give only the columns the design's keys name.
type parents struct {
	n int // numbers tasks and chats
}

var (
	stubWorkspace = regexp.MustCompile(`^INSERT INTO workspaces VALUES \(('[^']+'), NULL\);$`)
	stubUser      = regexp.MustCompile(`^INSERT INTO users VALUES \(('[^']+')\);$`)
	stubProject   = regexp.MustCompile(`^INSERT INTO projects VALUES \(('[^']+'), ('[^']+')\);$`)
	stubThread    = regexp.MustCompile(`^INSERT INTO threads VALUES \(('[^']+'), ('[^']+'), ('[^']+'|NULL), ('[a-z]+')\);$`)
	stubTask      = regexp.MustCompile(`^INSERT INTO tasks VALUES \(('[^']+'), ('[^']+'), ('[^']+'), ('[^']+')\);$`)
	stubChat      = regexp.MustCompile(`^INSERT INTO chats \(([^)]*)\) VALUES \((.*)\);$`)
	stubDecision  = regexp.MustCompile(`^INSERT INTO decisions \(([^)]*)\) VALUES \((.*)\);$`)
)

// statusOf is the id of the status the cases' project p is given.
func statusOf(p string) string {
	return strings.Replace(p, "'00000000-0000-0000-0000-", "'00000000-0000-0000-0001-", 1)
}

// firstUser is the cases' first person, who made the parents they need a
// maker for.
const firstUser = "'00000000-0000-0000-0000-0000000000b1'"

// real is the statement s, or a stub parent's row made whole.
func (p *parents) real(s string) []string {
	if m := stubWorkspace.FindStringSubmatch(s); m != nil {
		return []string{fmt.Sprintf("INSERT INTO workspaces (id, slug, name, created_at, updated_at) VALUES (%s, %s, 'W', 1, 1)", m[1], m[1])}
	}
	if m := stubUser.FindStringSubmatch(s); m != nil {
		return []string{fmt.Sprintf("INSERT INTO users (id, kind, name, email, created_at, updated_at) VALUES (%s, 'person', 'P', %s, 1, 1)", m[1], m[1])}
	}
	if m := stubProject.FindStringSubmatch(s); m != nil {
		key := "'P" + strings.Trim(m[1], "'")[24:] + "'"
		return []string{fmt.Sprintf("INSERT INTO projects (id, workspace_id, key, name, created_by, created_at, updated_at, created_seq, updated_seq) "+
			"VALUES (%s, %s, %s, 'P', %s, 1, 1, 1, 1)", m[1], m[2], key, firstUser),
			fmt.Sprintf("INSERT INTO statuses (id, workspace_id, project_id, name, category, rank, is_default, created_at, updated_seq) "+
				"VALUES (%s, %s, %s, 'Todo', 'unstarted', 'a', TRUE, 1, 1)", statusOf(m[1]), m[2], m[1])}
	}
	if m := stubThread.FindStringSubmatch(s); m != nil {
		return []string{fmt.Sprintf("INSERT INTO threads (id, workspace_id, project_id, kind, created_at) VALUES (%s, %s, %s, %s, 1)", m[1], m[2], m[3], m[4])}
	}
	if m := stubTask.FindStringSubmatch(s); m != nil {
		p.n++
		return []string{fmt.Sprintf("INSERT INTO tasks (id, workspace_id, thread_id, project_id, number, key, title, status_id, rank, created_by, created_at, "+
			"updated_at, created_seq, updated_seq, activity_seq) VALUES (%s, %s, %s, %s, %d, 'T-%d', 'T', %s, 'a', %s, 1, 1, 1, 1, 1)",
			m[1], m[2], m[3], m[4], p.n, p.n, statusOf(m[4]), firstUser)}
	}
	if m := stubChat.FindStringSubmatch(s); m != nil {
		p.n++
		return []string{fmt.Sprintf("INSERT INTO chats (%s, number, title, created_at, created_seq, updated_seq, activity_seq) VALUES (%s, %d, 'C', 1, 1, 1, 1)",
			m[1], m[2], p.n)}
	}
	if m := stubDecision.FindStringSubmatch(s); m != nil {
		return []string{fmt.Sprintf("INSERT INTO decisions (%s, question, rank, created_at, updated_at, created_seq, updated_seq) VALUES (%s, 'Q', 'a', 1, 1, 1, 1)",
			m[1], m[2])}
	}
	return []string{strings.TrimSuffix(s, ";")}
}
