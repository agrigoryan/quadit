package sqlstore

import (
	"context"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// chosenAtOnceSchema is the version from which the agents' runs at once are
// kept only when an install admin chose them.
const chosenAtOnceSchema = 66

// TestOnlyAChosenLimitOfRunsAtOnceIsKept upgrades installs that kept a
// number: a 2 no admin ever sent was the default, and follows the default
// from now on; one an admin sent stays, a 2 as well. Doing it again to the
// rows of an archive comes to the same.
func TestOnlyAChosenLimitOfRunsAtOnceIsKept(t *testing.T) {
	const turnedOn = `{"enabled":true,"parallel":null,"paused":null}`
	for _, c := range []struct {
		name   string
		stored int
		sent   []string // the data of the audit log's agents.updated
		want   int
	}{
		{"never changed", 2, nil, core.AgentsParallelDefault},
		{"only turned on", 2, []string{turnedOn}, core.AgentsParallelDefault},
		{"2 chosen", 2, []string{turnedOn, `{"enabled":null,"parallel":2,"paused":null}`, turnedOn}, 2},
		{"another chosen", 5, []string{`{"parallel":5}`}, 5},
	} {
		for _, d := range []Dialect{SQLite, Postgres} {
			t.Run(c.name+"/"+d.Name, func(t *testing.T) {
				ctx := context.Background()
				db := schema52DB(t, d)
				s := New(db, d)
				must := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				exec := func(query string, args ...any) {
					t.Helper()
					_, err := db.ExecContext(ctx, d.Rebind(query), args...)
					must(err)
				}
				must(s.MigrateTo(ctx, chosenAtOnceSchema-1))
				exec(`DELETE FROM agent_settings`)
				exec(`INSERT INTO agent_settings (id, enabled, parallel, paused, updated_at, new_workspaces_allowed, isolation, container_image)
					VALUES (1, TRUE, ?, TRUE, 7, FALSE, 'container', 'img')`, c.stored)
				for _, data := range c.sent {
					exec(`INSERT INTO audit_log (id, at, action, data) VALUES (?, 1, 'agents.updated', ?)`, id.New(), data)
				}
				check := func() {
					t.Helper()
					var got core.AgentSettings
					must(s.Get(ctx, &got, store.Eq("id", 1)))
					if got.AtOnce() != c.want || (got.Parallel != nil) != (c.want != core.AgentsParallelDefault) {
						t.Errorf("%d at once (chosen: %v), want %d", got.AtOnce(), got.Parallel != nil, c.want)
					}
					got.Parallel = nil
					if want := (core.AgentSettings{ID: 1, Enabled: true, Paused: true, ContinueInterrupted: true, Isolation: core.IsolationContainer, ContainerImage: "img", Setup: core.SetupClean, UpdatedAt: 7}); got != want {
						t.Errorf("the rest is %+v, want %+v", got, want)
					}
				}
				must(s.MigrateTo(ctx, 0))
				check()
				exec(`UPDATE agent_settings SET parallel = ?`, c.stored) // as an archive of before loads it
				must(s.UpgradeLoaded(ctx, chosenAtOnceSchema-1))
				check()
			})
		}
	}
}
