package server_test

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestSpeedAtTenThousandTasks checks the promise that the server answers
// quickly with 10,000 tasks in a workspace, filled as a workspace in use
// is: two projects, descriptions of about a kilobyte, three comments a
// task on average, some of them mentions, relations between tasks, and an
// agent that sees one project only. It takes a while to fill the
// database, so it runs only when asked for:
//
//	QUADIT_PERF=1 go test -run TestSpeed -v ./internal/server
func TestSpeedAtTenThousandTasks(t *testing.T) {
	t.Parallel()
	if os.Getenv("QUADIT_PERF") == "" {
		t.Skip("set QUADIT_PERF=1 to run")
	}
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Narrow", "handle": "narrow", "scope": M{"projects": []string{"SVA"}}})
		s.change(t, s.owner, "", "label.create", M{"name": "art", "project": "SVA"})
		statuses := []string{"Backlog", "Todo", "In Progress", "Done", "Canceled"}
		var changes []M
		send := func(c M) {
			changes = append(changes, c)
			if len(changes) == 500 {
				s.call(t, s.owner, "", "POST", w+"/changes", M{"changes": changes}, 200, nil)
				changes = nil
			}
		}
		start := time.Now()
		const tasks, comments, relations = 10_000, 30_000, 2_000
		description := strings.Repeat("Some words to search for: alien samurai boss fight. ", 20) // about 1 KB
		for n := range tasks {
			args := M{"project": []string{"SVA", "OPS"}[n%2], "title": fmt.Sprintf("Task number %d about sprites and explosions", n), "status": statuses[n%5],
				"description": description, "priority": n % 5}
			if n%3 == 0 {
				args["assignee"] = "@artist"
			}
			if n%6 == 0 {
				args["labels"] = []string{"art"}
			}
			send(M{"id": id.New(), "type": "task.create", "args": args})
		}
		// A task's key in a project: its tasks are every other one made.
		key := func(i int) string { return fmt.Sprintf("%s-%d", []string{"SVA", "OPS"}[i%2], 1+i%(tasks/2)) }
		for i := range relations {
			send(M{"id": id.New(), "type": "relation.add", "args": M{"task": key(2 * i), "type": "relates", "other": key(2*i + 1)}})
		}
		for i := range comments {
			body := "A comment about the boss fight and how the sprites should explode."
			if i%50 == 0 {
				body = "@artist please look at this"
			}
			send(M{"id": id.New(), "type": "comment.create", "args": M{"task": key(i * 37), "body": body}, "quiet": true})
		}
		t.Logf("%s: made %d tasks, %d relations and %d comments in %s", st.Dialect(), tasks, relations, comments, time.Since(start).Round(time.Millisecond))

		var artist, narrow struct{ Token string }
		s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "@artist"}, 201, &artist)
		s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "@narrow"}, 201, &narrow)
		timed := func(what string, limit time.Duration, fn func()) {
			t.Helper()
			fn() // once to warm up
			best := time.Hour
			for range 5 {
				at := time.Now()
				fn()
				if d := time.Since(at); d < best {
					best = d
				}
			}
			t.Logf("%s: %-34s %s", st.Dialect(), what, best.Round(100*time.Microsecond))
			if best > limit {
				t.Errorf("%s took %s, over the %s it should stay under", what, best, limit)
			}
		}
		get := func(token, path string) func() {
			return func() { s.call(t, nil, token, "GET", "/api/v1/w/-"+path, nil, 200, nil) }
		}
		const fast = 100 * time.Millisecond
		timed("my work", fast, get(artist.Token, "/my-work?format=text"))
		timed("inbox", fast, get(artist.Token, "/inbox?format=text"))
		timed("tasks assigned to me, open", fast, get(artist.Token, "/tasks?assignee=me&open=1&sort=priority&format=text"))
		timed("count by status", fast, get(artist.Token, "/tasks?status=started&count=1"))
		timed("one task", fast, get(artist.Token, "/tasks/SVA-2500?format=text"))
		timed("context pack", fast, get(artist.Token, "/tasks/SVA-2500/context?format=text"))
		timed("search", fast, get(artist.Token, "/search?q=explosions&format=text"))
		timed("feed from a position", fast, get(artist.Token, "/events?after=30000&limit=100&format=text"))
		timed("feed for my tasks", fast, get(artist.Token, "/events?after=30000&mine=1&limit=100&format=text"))
		timed("feed, one project's agent", fast, get(narrow.Token, "/events?after=30000&limit=100&format=text"))
		timed("one change", fast, func() {
			s.change(t, nil, artist.Token, "comment.create", M{"task": "SVA-2500", "body": "a comment"})
		})
		timed("dashboard", 500*time.Millisecond, get(artist.Token, "/dashboard"))
		// The web app's starting copy is the whole workspace at once; it is
		// read once per session, so it may take longer than a single answer.
		const starting = 500 * time.Millisecond
		timed("bootstrap (whole workspace)", starting, func() { s.call(t, s.owner, "", "GET", w+"/bootstrap", nil, 200, nil) })
		timed("bootstrap, one project's agent", starting, get(narrow.Token, "/bootstrap"))
	})
}

// TestSpeedOfADatabaseWhoseRowsLinkManyRows checks that the cells of a
// database are worked out in time proportional to the links they follow:
// a relation, a formula reading it and a rollup over it, on 400 rows that
// each link the same 400 rows of another database. Gated like the test
// above:
//
//	QUADIT_PERF=1 go test -run TestSpeedOfADatabase -v ./internal/server
func TestSpeedOfADatabaseWhoseRowsLinkManyRows(t *testing.T) {
	t.Parallel()
	if os.Getenv("QUADIT_PERF") == "" {
		t.Skip("set QUADIT_PERF=1 to run")
	}
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		do := func(typ string, args M) string { return s.change(t, s.owner, "", typ, args)["ref"].(string) }
		const n = 400
		servers := do("doc.create", M{"title": "Servers", "kind": "database", "project": "SVA"})
		do("property.create", M{"database": servers, "name": "Load", "type": "number"})
		create := func(args func(i int) M) []string {
			var ids []string
			var changes []M
			for i := range n {
				a := args(i)
				a["id"] = id.New()
				ids = append(ids, a["id"].(string))
				changes = append(changes, M{"id": id.New(), "type": "doc.create", "args": a})
			}
			s.call(t, s.owner, "", "POST", w+"/changes", M{"changes": changes}, 200, nil)
			return ids
		}
		linked := create(func(i int) M {
			return M{"parent": servers, "title": fmt.Sprintf("server-%d", i), "props": M{"Load": i}}
		})
		sprites := do("doc.create", M{"title": "Sprites", "kind": "database", "project": "SVA"})
		do("property.create", M{"database": sprites, "name": "Server", "type": "relation", "config": M{"database": servers}})
		do("property.create", M{"database": sprites, "name": "Where", "type": "formula", "config": M{"formula": `length(prop("Server"))`}})
		do("property.create", M{"database": sprites, "name": "Total", "type": "rollup", "config": M{"relation": "Server", "target": "Load", "fn": "sum"}})
		create(func(i int) M {
			return M{"parent": sprites, "title": fmt.Sprintf("sprite-%d", i), "props": M{"Server": linked}}
		})

		s.call(t, s.owner, "", "GET", w+"/docs/"+sprites+"/rows", nil, 200, nil) // once to warm up
		at := time.Now()
		out := s.call(t, s.owner, "", "GET", w+"/docs/"+sprites+"/rows", nil, 200, nil)
		took := time.Since(at)
		t.Logf("%s: %d rows linking %d rows each: %s", st.Dialect(), n, n, took.Round(time.Millisecond))
		if !strings.Contains(out, fmt.Sprint(n*(n-1)/2)) {
			t.Fatalf("the rollup does not sum the linked rows: %.300s", out)
		}
		if limit := 500 * time.Millisecond; took > limit {
			t.Errorf("the rows took %s, over the %s they should stay under", took, limit)
		}
	})
}
