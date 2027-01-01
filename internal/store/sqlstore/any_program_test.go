package sqlstore

import (
	"context"
	"reflect"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// anyProgramSchema is the version from which the database takes any
// program the code names.
const anyProgramSchema = 64

// TestAnInstallThatRanTwoProgramsGetsTheNextOne upgrades an install with a
// program found and signed in, whose account an agent uses: all of it
// stays, and the install's next start adds the programs it had not.
func TestAnInstallThatRanTwoProgramsGetsTheNextOne(t *testing.T) {
	for _, d := range []Dialect{SQLite, Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			ctx := context.Background()
			db := schema52DB(t, d)
			s := New(db, d)
			if err := s.MigrateTo(ctx, anyProgramSchema-1); err != nil {
				t.Fatal(err)
			}
			exec := func(query string, args ...any) error {
				_, err := db.ExecContext(ctx, d.Rebind(query), args...)
				return err
			}
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			account := id.New()
			must(exec(`INSERT INTO programs (program, found, version, path, obs_seq, seen_seq, checked_at, sign_in_command) VALUES ('codex', TRUE, '0.177.1', '/bin/codex', 7, 6, 5, 'codex login')`))
			must(exec(`INSERT INTO accounts (id, kind, program, created_at) VALUES (?, 'host_login', 'codex', 1)`, account))
			must(exec(`INSERT INTO host_logins (account_id, program, signed_in, sign_in, obs_seq, signed_seq, checked_at) VALUES (?, 'codex', TRUE, 'subscription', 4, 4, 5)`, account))

			must(s.MigrateTo(ctx, 0))
			must(s.Atomic(ctx, func(db store.DB) error { return db.Install().EnsureInstallRows(ctx, false, 9) }))

			var codex core.Program
			if there, err := store.Find(ctx, s, &codex, store.Eq("program", "codex")); err != nil || !there {
				t.Fatalf("codex: there %v, %v", there, err)
			}
			if want := (core.Program{Program: "codex", Found: true, Version: "0.177.1", Path: "/bin/codex", ObsSeq: 7, SeenSeq: 6, CheckedAt: 5, SignInCommand: "codex login"}); !reflect.DeepEqual(codex, want) {
				t.Errorf("codex is %+v, want %+v", codex, want)
			}
			for _, program := range core.Programs {
				var n int
				must(db.QueryRowContext(ctx, d.Rebind(`SELECT COUNT(*) FROM programs p JOIN accounts a ON a.program = p.program JOIN host_logins h ON h.account_id = a.id WHERE p.program = ?`), program).Scan(&n))
				if n != 1 {
					t.Errorf("%s has %d sign-ins, want 1", program, n)
				}
			}
			if err := exec(`INSERT INTO accounts (id, kind, program, created_at) VALUES (?, 'host_login', 'no-such', 1)`, id.New()); err == nil {
				t.Error("an account of a program that is not there was taken")
			}
			if err := exec(`INSERT INTO programs (program) VALUES ('')`); err == nil {
				t.Error("a program with no name was taken")
			}
		})
	}
}
