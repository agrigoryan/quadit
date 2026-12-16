package server_test

import (
	"context"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// twoAgents is a site with the project SVA and two agents, @claude and
// @codex, by their tokens.
type twoAgents struct {
	*site
	claude, codex string
}

func newTwoAgents(t *testing.T, st store.Store) twoAgents {
	t.Helper()
	s := newSite(t, st)
	a := twoAgents{site: s, claude: s.agentToken(t, "claude"), codex: s.agentToken(t, "codex")}
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	return a
}

// task makes a task of SVA that the owner gives @claude, and returns its
// key.
func (a twoAgents) task(t *testing.T) string {
	t.Helper()
	return a.change(t, a.owner, "", "task.create", M{"project": "SVA", "title": "Boss fight", "assignee": "@claude"})["key"].(string)
}

// TestARunnersOpenRunCountsAsWorkWhileItIsOpen: a run Quadit's runner has
// open makes its agent working however long it takes; a session an agent
// recorded by hand stops counting after twelve hours.
func TestARunnersOpenRunCountsAsWorkWhileItIsOpen(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		r := newTwoAgents(t, st)
		key := r.task(t)
		r.change(t, nil, r.claude, "session.start", M{"task": key, "state": "waiting", "program": "claude", "machine_id": "3f9c0a7d5e21b864",
			"machine_name": "Aram's MacBook Pro", "folder": "~/devel/game", "item_seq": 1})
		r.change(t, nil, r.codex, "session.start", M{"task": key, "title": "By hand"})
		var tk core.Task
		if err := st.Get(context.Background(), &tk, store.Eq("key", key)); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Update(context.Background(), "agent_sessions", map[string]any{"started_at": time.Now().Add(-13 * time.Hour).UnixMilli()},
			store.Eq("task_id", tk.ID)); err != nil {
			t.Fatal(err)
		}
		var out struct {
			Agents []struct{ Handle, State, Task string }
		}
		r.call(t, r.owner, "", "GET", w+"/agents", nil, 200, &out)
		for _, a := range out.Agents {
			if a.Handle == "@claude" && (a.State != "working" || a.Task != key) || a.Handle == "@codex" && a.State == "working" {
				t.Errorf("%s is told %s on %q", a.Handle, a.State, a.Task)
			}
		}
	})
}
