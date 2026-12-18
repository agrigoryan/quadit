package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// logBuffer collects what servers made after it is set up log, for a test
// to wait for a line.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logBuffer) has(text string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Contains(l.buf.String(), text)
}

// captureLogs sends the default logger, which a server made without its
// own logs to, into a buffer until the test ends.
func captureLogs(t *testing.T) *logBuffer {
	t.Helper()
	logs := &logBuffer{}
	was := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(was) })
	return logs
}

// siteWorkspaceID is the id of the site's one workspace.
func siteWorkspaceID(t *testing.T, st store.Store) string {
	t.Helper()
	var wss []core.Workspace
	if err := st.List(context.Background(), &wss, store.Q{}); err != nil || len(wss) != 1 {
		t.Fatalf("workspaces: %v %v", wss, err)
	}
	return wss[0].ID
}

// deliveryOf is the one delivery made to a webhook.
func deliveryOf(t *testing.T, st store.Store, hookID string) core.WebhookDelivery {
	t.Helper()
	var list []core.WebhookDelivery
	if err := st.List(context.Background(), &list, store.Where(store.Eq("webhook_id", hookID))); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		return core.WebhookDelivery{}
	}
	return list[0]
}

// tasksWebhook makes a webhook for the task events, once the dispatcher has
// handled every event before it, and returns its id. The dispatcher hands an
// event to the webhooks there are when it gets to it: a webhook made while
// the set-up's events still wait (on a loaded machine) would be sent those
// too, and a test that counts its deliveries would find more than its own.
func (s *site) tasksWebhook(t *testing.T, st store.Store, url string) string {
	t.Helper()
	eventually(t, "the dispatcher to handle the events so far", func() bool {
		var wss []core.Workspace
		if err := st.List(context.Background(), &wss, store.Q{}); err != nil {
			t.Fatal(err)
		}
		for _, ws := range wss {
			if ws.DispatchedSeq < ws.Seq {
				return false
			}
		}
		return true
	})
	return s.change(t, s.owner, "", "webhook.create", M{"name": "tasks", "url": url, "event_types": []string{"task.*"}})["ref"].(string)
}

func TestADeliveryOutlivesABriefOutage(t *testing.T) {
	// Not in parallel: it reads the process's default logger (captureLogs).
	t.Run("a webhook that cannot be read for a moment is not given up", func(t *testing.T) {
		logs := captureLogs(t)
		st := newFaultyStore(testdb.SQLite(t))
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		rcv := newReceiver(t, "")
		hook := s.tasksWebhook(t, st.Store, rcv.srv.URL)
		fired := st.faults.arm(fault{op: "get", table: "webhooks", times: 1,
			match: func(_ map[string]any, where []store.Cond) bool { return whereHas(where, "id", hook) }})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Dock crane"})
		eventually(t, "the delivery to fail on its webhook, and to be given up or kept", func() bool {
			return fired() == 1 && (deliveryOf(t, st.Store, hook).State == "dead" || logs.has("webhook delivery: reading its webhook"))
		})
		if d := deliveryOf(t, st.Store, hook); d.State != "pending" {
			t.Fatalf("after a failed read the delivery is %q (%s), want it pending for another try", d.State, d.Error)
		}
	})
	t.Run("a sent delivery is recorded though the first write fails", func(t *testing.T) {
		st := newFaultyStore(testdb.SQLite(t))
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		rcv := newReceiver(t, "")
		hook := s.tasksWebhook(t, st.Store, rcv.srv.URL)
		fired := st.faults.arm(fault{op: "update", table: "webhook_deliveries", times: 1,
			match: func(set map[string]any, _ []store.Cond) bool { return set["state"] == "ok" }})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Dock crane"})
		eventually(t, "the delivery to be recorded as done", func() bool { return deliveryOf(t, st.Store, hook).State == "ok" })
		if fired() != 1 || rcv.types() != "task.created" {
			t.Fatalf("fault fired %d times; receiver got %q", fired(), rcv.types())
		}
	})
}

func TestAJobOutlivesABriefOutage(t *testing.T) {
	// Not in parallel: it times the background work against a fault, which a busy machine delays.
	// queueJob puts a notify job for an inbox item in the queue, due now.
	queueJob := func(t *testing.T, st store.Store, jobID, wsID, itemID string) {
		t.Helper()
		now := time.Now().UnixMilli()
		j := core.Job{ID: jobID, Kind: "notify", WorkspaceID: wsID, Payload: []byte(`{"id":"` + itemID + `"}`), RunAt: now, CreatedAt: now}
		if err := st.Insert(context.Background(), j); err != nil {
			t.Fatal(err)
		}
	}
	jobOf := func(t *testing.T, st store.Store, jobID string) core.Job {
		t.Helper()
		var j core.Job
		if err := st.Get(context.Background(), &j, store.Eq("id", jobID)); err != nil {
			t.Fatal(err)
		}
		return j
	}
	t.Run("a job that ran is recorded though the first write fails", func(t *testing.T) {
		st := newFaultyStore(testdb.SQLite(t))
		newSite(t, st)
		job := id.New()
		fired := st.faults.arm(fault{op: "update", table: "jobs", times: 1,
			match: func(set map[string]any, where []store.Cond) bool {
				_, done := set["done_at"]
				return done && whereHas(where, "id", job)
			}})
		queueJob(t, st.Store, job, siteWorkspaceID(t, st.Store), "an item that is gone")
		eventually(t, "the job to be recorded as done", func() bool { return jobOf(t, st.Store, job).DoneAt != 0 })
		if fired() != 1 {
			t.Fatalf("fault fired %d times", fired())
		}
	})
	t.Run("an inbox item that cannot be read for a moment is tried again", func(t *testing.T) {
		st := newFaultyStore(testdb.SQLite(t))
		newSite(t, st)
		item := id.New()
		st.faults.arm(fault{op: "get", table: "notifications", times: 1,
			match: func(_ map[string]any, where []store.Cond) bool { return whereHas(where, "id", item) }})
		job := id.New()
		queueJob(t, st.Store, job, siteWorkspaceID(t, st.Store), item)
		eventually(t, "the job to run once", func() bool { j := jobOf(t, st.Store, job); return j.DoneAt != 0 || j.Error != "" })
		if j := jobOf(t, st.Store, job); j.DoneAt != 0 || !strings.Contains(j.Error, errOutage.Error()) {
			t.Fatalf("after a failed read the job is done at %d with error %q; want it waiting to be tried again", j.DoneAt, j.Error)
		}
		eventually(t, "the job to be done on its second try", func() bool { return jobOf(t, st.Store, job).DoneAt != 0 })
	})
}

func TestAWakeUpOutlivesABriefOutage(t *testing.T) {
	// Not in parallel: it times the background work against a fault, which a busy machine delays.
	st := newFaultyStore(testdb.SQLite(t))
	s := newSite(t, st)
	jobs := func(kind string) int {
		n, err := st.Store.Count(context.Background(), "jobs", store.Eq("kind", kind))
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	// The daily jobs are queued when the server starts; wait for them, so
	// the fault meets the wake-up.
	eventually(t, "the daily jobs to be queued", func() bool { return jobs("trash.purge") > 0 })
	_, bea := s.invitedPerson(t)
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	fired := st.faults.arm(fault{op: "insert", table: "jobs", times: 1})
	s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Dock crane", "assignee": bea})
	eventually(t, "the wake-up for the inbox item to be queued on a later pass", func() bool { return jobs("notify") == 1 })
	if fired() != 1 {
		t.Fatalf("fault fired %d times", fired())
	}
}

func TestARequestThatMeetsAnOutageSaysSo(t *testing.T) {
	st := newFaultyStore(testdb.SQLite(t))
	s := newSite(t, st)
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Boss design"})
	var ready, started struct{ ID string }
	s.call(t, s.owner, "", "POST", w+"/files?name=notes.txt", []byte("hello"), 201, &ready)
	s.call(t, s.owner, "", "POST", w+"/files?name=clip.bin&size=10", []byte("1234"), 201, &started)
	var made struct{ ID string }
	s.call(t, s.owner, "", "POST", "/api/v1/admin/backups", M{}, 201, &made)
	rcv := newReceiver(t, "")
	hook := s.change(t, s.owner, "", "webhook.create", M{"name": "tasks", "url": rcv.srv.URL, "event_types": []string{"never.matches"}})["ref"].(string)
	repeat := id.New()

	cases := []struct {
		name         string
		method, path string
		body         any
		storeFault   fault
	}{
		{"the next part of an upload", "PATCH", w + "/files/" + started.ID + "?offset=4", []byte("567890"),
			fault{op: "get", table: "files", match: idIs(started.ID)}},
		{"an upload started again with its own id", "POST", w + "/files?name=again.txt&size=1&id=" + repeat, []byte("x"),
			fault{op: "get", table: "files", match: idIs(repeat)}},
		{"an import of an uploaded file", "POST", w + "/import", M{"kind": "markdown", "file": ready.ID},
			fault{op: "get", table: "files", match: idIs(ready.ID)}},
		{"a backup's download", "GET", "/api/v1/admin/backups/" + made.ID + "/download", nil,
			fault{op: "get", table: "backups", match: idIs(made.ID)}},
		{"a restore from a backup", "POST", "/api/v1/admin/backups/" + made.ID + "/restore-item", M{"workspace": "games", "task": "SVA-1"},
			fault{op: "get", table: "backups", match: idIs(made.ID)}},
		{"a webhook's test", "POST", w + "/webhooks/" + hook + "/test", nil,
			fault{op: "get", table: "webhooks", match: idIs(hook)}},
		{"a browser turning push off", "DELETE", "/api/v1/push/subscriptions", M{"endpoint": "https://push.example.com/x"},
			fault{op: "delete", table: "push_subscriptions"}},
		{"a test push", "POST", "/api/v1/push/test", nil,
			fault{op: "count", table: "push_subscriptions"}},
		{"a delivery sent again", "POST", w + "/deliveries/" + id.New() + "/redeliver", nil,
			fault{op: "count", table: "webhook_deliveries"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.storeFault.times = 1
			fired := st.faults.arm(tc.storeFault)
			s.call(t, s.owner, "", tc.method, tc.path, tc.body, 500, nil)
			if fired() != 1 {
				t.Fatalf("the fault fired %d times", fired())
			}
		})
	}

}

func TestAFileOnAPageThatCannotBeReadIsNotShown(t *testing.T) {
	// Not in parallel: on a busy machine, the background work may meet the fault armed for the request.
	st := newFaultyStore(testdb.SQLite(t))
	s := newSite(t, st)
	var file struct{ ID string }
	s.call(t, s.owner, "", "POST", w+"/files?name=notes.txt", []byte("hello"), 201, &file)
	page := s.change(t, s.owner, "", "doc.create", M{"title": "Handbook", "markdown": "How we work."})["ref"].(string)
	s.change(t, s.owner, "", "attachment.add", M{"file": file.ID, "doc": page})
	s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
	var tok struct{ Token string }
	s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "@artist"}, 201, &tok)
	s.call(t, nil, tok.Token, "GET", w+"/files/"+file.ID, nil, 200, nil)

	// The page is found by its thread, which the file's attachment is in.
	byThread := func(_ map[string]any, where []store.Cond) bool {
		return slices.ContainsFunc(where, func(c store.Cond) bool { return c.Col == "thread_id" })
	}
	fired := st.faults.arm(fault{op: "get", table: "docs", times: 1, match: byThread})
	s.call(t, nil, tok.Token, "GET", w+"/files/"+file.ID, nil, 404, nil)
	if fired() != 1 {
		t.Fatalf("the fault fired %d times", fired())
	}
}

// pullsGitHub stands in for GitHub with one pull request, naming SVA-1,
// and keeps the comments posted on it.
type pullsGitHub struct {
	mu       sync.Mutex
	comments []string
	srv      *httptest.Server
}

func newPullsGitHub(t *testing.T) *pullsGitHub {
	g := &pullsGitHub{}
	pull := M{"number": 7, "title": "Fix the jump", "body": "", "state": "open", "draft": false, "html_url": "https://github.example/acme/game/pull/7",
		"updated_at": "2026-11-14T10:00:00Z", "merged_at": nil, "head": M{"ref": "sva-1-jump", "sha": "abc123"}, "user": M{"login": "coder"}}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/pulls"):
			_ = json.NewEncoder(w).Encode([]M{pull})
		case strings.HasSuffix(r.URL.Path, "/check-runs"):
			_ = json.NewEncoder(w).Encode(M{"check_runs": []M{}})
		case strings.HasSuffix(r.URL.Path, "/comments") && r.Method == http.MethodPost:
			var b struct{ Body string }
			_ = json.NewDecoder(r.Body).Decode(&b)
			g.comments = append(g.comments, b.Body)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte("{}"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *pullsGitHub) said() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.comments...)
}

func TestAGitHubSyncOutlivesABriefOutage(t *testing.T) {
	// Not in parallel: it times the background work against a fault, which a busy machine delays.
	st := newFaultyStore(testdb.SQLite(t))
	s := newSite(t, st)
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Jump feels floaty"})
	gh := newPullsGitHub(t)
	in := s.change(t, s.owner, "", "integration.create", M{"kind": "github", "secret": "ghp_secret",
		"config": M{"repo": "acme/game", "api_url": gh.srv.URL, "comment_back": true}})["ref"].(string)
	integration := func() core.Integration {
		var row core.Integration
		if err := st.Store.Get(context.Background(), &row, store.Eq("id", in)); err != nil {
			t.Fatal(err)
		}
		return row
	}

	t.Run("a comment back waits for a workspace that cannot be read", func(t *testing.T) {
		st.faults.arm(fault{op: "get", table: "workspaces", times: 1, match: idIs(siteWorkspaceID(t, st.Store))})
		s.call(t, s.owner, "", "POST", w+"/integrations/"+in+"/sync", nil, 409, nil)
		s.call(t, s.owner, "", "POST", w+"/integrations/"+in+"/sync", nil, 200, nil)
		said := gh.said()
		if len(said) != 1 || !strings.Contains(said[0], "/games/task/SVA-1") {
			t.Fatalf("comments on the pull request: %q", said)
		}
	})
	t.Run("what a sync did is remembered though the first write fails", func(t *testing.T) {
		if _, err := st.Store.Update(context.Background(), "integrations", map[string]any{"last_sync_at": 0}, store.Eq("id", in)); err != nil {
			t.Fatal(err)
		}
		fired := st.faults.arm(fault{op: "update", table: "integrations", times: 1,
			match: func(set map[string]any, where []store.Cond) bool {
				return set["last_sync_at"] != nil && idIs(in)(set, where)
			}})
		s.call(t, s.owner, "", "POST", w+"/integrations/"+in+"/sync", nil, 200, nil)
		if fired() != 1 || integration().LastSyncAt == 0 {
			t.Fatalf("fault fired %d times; the sync was not remembered", fired())
		}
	})
	t.Run("a call from GitHub", func(t *testing.T) {
		t.Run("for an integration that cannot be read is not answered as unknown", func(t *testing.T) {
			st.faults.arm(fault{op: "get", table: "integrations", times: 1, match: idIs(in)})
			s.call(t, nil, "", "POST", "/hooks/github/"+in, []byte("{}"), 500, nil)
		})
		t.Run("too large to read is refused as such", func(t *testing.T) {
			s.call(t, nil, "", "POST", "/hooks/github/"+in, bytes.Repeat([]byte("x"), 6<<20), 400, nil)
		})
	})
	t.Run("a pass another server runs is left to it", func(t *testing.T) {
		heldElsewhere(t, st.Store, "integrations", in, w+"/integrations/"+in+"/sync", s)
	})
	t.Run("a pass under way is asked for again, and runs past its hold", func(t *testing.T) {
		gets := 0
		overrun(t, st, s, "integrations", in, w+"/integrations/"+in+"/sync", fault{op: "get", table: "integrations",
			match: func(set map[string]any, where []store.Cond) bool {
				if !idIs(in)(set, where) {
					return false
				}
				gets++
				return gets == 2 // the pass's own read, after the request's
			}})
	})
}

func TestARepositorySyncThatCannotRememberSaysSo(t *testing.T) {
	// Not in parallel: it times the background work against a fault, which a busy machine delays.
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	st := newFaultyStore(testdb.SQLite(t))
	s := newSite(t, st)
	tmp := t.TempDir()
	origin, work := filepath.Join(tmp, "origin.git"), filepath.Join(tmp, "work")
	gitIn(t, tmp, "init", "--quiet", "--bare", "-b", "main", origin)
	gitIn(t, tmp, "clone", "--quiet", origin, work)
	if err := os.MkdirAll(filepath.Join(work, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "docs", "design.md"), []byte("# Design\n\nThe boss has three phases.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, work, "add", "--all")
	gitIn(t, work, "commit", "--quiet", "-m", "first")
	gitIn(t, work, "push", "--quiet", "origin", "HEAD:main")
	src := s.change(t, s.owner, "", "source.create", M{"title": "Game docs", "repo": origin, "subdir": "docs"})["ref"].(string)
	s.call(t, s.owner, "", "POST", w+"/sources/"+src+"/sync", nil, 200, nil)
	var pages []core.Doc
	if err := st.Store.List(context.Background(), &pages, store.Where(store.Eq("source_path", "design.md"))); err != nil || len(pages) != 1 {
		t.Fatalf("the page of design.md: %v %v", pages, err)
	}
	s.change(t, s.owner, "", "doc.write", M{"doc": pages[0].ID, "markdown": "# Design\n\nThe boss has four phases.\n"})

	fired := st.faults.arm(fault{op: "update", table: "docs", times: 1,
		match: func(set map[string]any, _ []store.Cond) bool {
			return set["source_hash"] != nil && set["source_hash"] != ""
		}})
	s.call(t, s.owner, "", "POST", w+"/sources/"+src+"/sync", nil, 500, nil) // the database's failure, not the source's
	if fired() != 1 {
		t.Fatalf("the fault fired %d times", fired())
	}
	heldElsewhere(t, st.Store, "doc_sources", src, w+"/sources/"+src+"/sync", s)
	overrun(t, st, s, "doc_sources", src, w+"/sources/"+src+"/sync",
		fault{op: "list", table: "docs", match: func(_ map[string]any, where []store.Cond) bool { return whereHas(where, "source_id", src) }})
}

// overrun checks two things of a pass paused midway (by pause, a fault
// that holds): that a sync asked for by hand meanwhile, on the same
// server, is answered 409 at once rather than waiting to run again; and
// that once its hold is taken over (it ran past it, and another server's
// pass took the row), the paused pass writes no outcome over its
// successor's.
func overrun(t *testing.T, st *faultyStore, s *site, table, rowID, path string, pause fault) {
	t.Helper()
	ctx := context.Background()
	release := make(chan struct{})
	pause.hold, pause.times = release, 1
	paused := st.faults.arm(pause)
	first := make(chan struct{})
	go func() {
		defer close(first)
		resp, err := s.owner.Post(s.url+path, "application/json", nil)
		if err == nil {
			resp.Body.Close()
		}
	}()
	eventually(t, "the pass to be under way", func() bool { return paused() == 1 })
	again := make(chan int, 1)
	go func() {
		resp, err := s.owner.Post(s.url+path, "application/json", nil)
		if err != nil {
			again <- 0
			return
		}
		resp.Body.Close()
		again <- resp.StatusCode
	}()
	waited := false
	select {
	case code := <-again:
		if code != http.StatusConflict {
			t.Errorf("a sync asked for while one runs was answered %d, want 409", code)
		}
	case <-time.After(10 * time.Second):
		t.Error("a sync asked for while one runs waited for it")
		waited = true
	}
	successor := time.Now().Add(time.Hour).UnixMilli()
	if _, err := st.Store.Update(ctx, table, map[string]any{"sync_until": successor, "last_error": "the successor's"}, store.Eq("id", rowID)); err != nil {
		t.Fatal(err)
	}
	close(release)
	<-first
	if waited {
		<-again
	}
	var until int64
	var lastError string
	switch table {
	case "integrations":
		var in core.Integration
		if err := st.Store.Get(ctx, &in, store.Eq("id", rowID)); err != nil {
			t.Fatal(err)
		}
		until, lastError = in.SyncUntil, in.LastError
	default:
		var src core.DocSource
		if err := st.Store.Get(ctx, &src, store.Eq("id", rowID)); err != nil {
			t.Fatal(err)
		}
		until, lastError = src.SyncUntil, src.LastError
	}
	if until != successor || lastError != "the successor's" {
		t.Fatalf("the pass that ran past its hold wrote over its successor's: hold %d (want %d), last error %q", until, successor, lastError)
	}
	if _, err := st.Store.Update(ctx, table, map[string]any{"sync_until": 0, "last_error": ""}, store.Eq("id", rowID)); err != nil {
		t.Fatal(err)
	}
}

// heldElsewhere checks that a sync another server is running (its claim on
// the row not run out) is left to it, asked for by hand too, and that a
// pass run once the claim ran out clears its own.
func heldElsewhere(t *testing.T, st store.Store, table, rowID, path string, s *site) {
	t.Helper()
	ctx := context.Background()
	until := func() int64 {
		var n int64
		switch table {
		case "integrations":
			var in core.Integration
			if err := st.Get(ctx, &in, store.Eq("id", rowID)); err != nil {
				t.Fatal(err)
			}
			n = in.SyncUntil
		default:
			var src core.DocSource
			if err := st.Get(ctx, &src, store.Eq("id", rowID)); err != nil {
				t.Fatal(err)
			}
			n = src.SyncUntil
		}
		return n
	}
	claim := time.Now().Add(time.Hour).UnixMilli()
	if _, err := st.Update(ctx, table, map[string]any{"sync_until": claim}, store.Eq("id", rowID)); err != nil {
		t.Fatal(err)
	}
	if out := s.call(t, s.owner, "", "POST", path, nil, 409, nil); !strings.Contains(out, "under way") {
		t.Fatalf("a sync held elsewhere was answered: %s", out)
	}
	if got := until(); got != claim {
		t.Fatalf("the other server's claim was changed to %d", got)
	}
	if _, err := st.Update(ctx, table, map[string]any{"sync_until": time.Now().Add(-time.Minute).UnixMilli()}, store.Eq("id", rowID)); err != nil {
		t.Fatal(err)
	}
	s.call(t, s.owner, "", "POST", path, nil, 200, nil)
	if got := until(); got != 0 {
		t.Fatalf("the pass left its claim: %d", got)
	}
}

func TestAToolCallWhoseParamsDoNotReadIsToldSo(t *testing.T) {
	t.Parallel()
	s := newSite(t, testdb.SQLite(t))
	s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
	var tok struct{ Token string }
	s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "@artist"}, 201, &tok)
	var answer struct {
		Error struct {
			Code    int
			Message string
		}
	}
	s.call(t, nil, tok.Token, "POST", "/mcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":["whoami"]}`), 200, &answer)
	if answer.Error.Code != -32602 || !strings.Contains(answer.Error.Message, "the params do not read") {
		t.Fatalf("the answer's error: %+v", answer.Error)
	}
}

func TestADeliveryInFlightAtShutdownIsKeptForTheNextStart(t *testing.T) {
	// Not in parallel: it times the background work against a fault, which a busy machine delays.
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		// A receiver that takes the request and does not answer until the test ends.
		arrived, ended := make(chan struct{}, 1), make(chan struct{})
		slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
			select {
			case arrived <- struct{}{}:
			default:
			}
			select {
			case <-req.Context().Done():
			case <-ended:
			}
		}))
		t.Cleanup(slow.Close)
		t.Cleanup(func() { close(ended) })
		hook := s.tasksWebhook(t, st, slow.URL)
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Dock crane"})
		select {
		case <-arrived:
		case <-time.After(12 * time.Second):
			t.Fatal("the delivery never reached the receiver")
		}

		start := time.Now()
		s.stopRun()
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("the background work took %s to stop; the send should end when the server stops", took)
		}
		// Run has returned, so what the delivery came to is recorded by now.
		d := deliveryOf(t, st, hook)
		if d.State != core.DeliveryPending || d.Attempts != 0 || d.NextAt > time.Now().UnixMilli() || !strings.Contains(d.Error, "stopped") {
			t.Fatalf("after shutdown the delivery is %q, %d attempts, next at %d (now %d), error %q; want it pending, due now, its attempt not counted",
				d.State, d.Attempts, d.NextAt, time.Now().UnixMilli(), d.Error)
		}
	})
}

// TestAQueueThatCannotBeReadIsLogged: a round of the jobs, or of the
// webhooks' deliveries, that cannot read its queue says so in the log, and
// the next round goes on.
func TestAQueueThatCannotBeReadIsLogged(t *testing.T) {
	// Not in parallel: it reads the process's default logger (captureLogs).
	for _, c := range []struct{ name, fails, logged string }{
		{"the due jobs", "list jobs", "jobs: the due jobs could not be read"},
		{"the webhooks", "list webhooks", "webhook deliveries: the webhooks could not be read"},
		{"a webhook's queue", "list webhook_deliveries", "webhook deliveries: a webhook's queue could not be read"},
	} {
		t.Run(c.name, func(t *testing.T) {
			logs := captureLogs(t)
			st := newFaultyStore(testdb.SQLite(t))
			s := newSite(t, st)
			s.change(t, s.owner, "", "webhook.create", M{"name": "tasks", "url": newReceiver(t, "").srv.URL, "event_types": []string{"task.*"}})
			op, table, _ := strings.Cut(c.fails, " ")
			// The read fails for as long as the test runs, not once: the
			// dispatcher reads the same tables, and a single failure could
			// be its read and never the queue's.
			fired := st.faults.arm(fault{op: op, table: table})
			eventually(t, "the failed read to be logged", func() bool { return fired() >= 1 && logs.has(c.logged) })
		})
	}
}

// TestADeliveryWhoseWorkspaceIsGoneIsEnded: a delivery of a workspace
// that is not there any more is ended and says why; one whose workspace
// cannot be read for a moment is tried again.
func TestADeliveryWhoseWorkspaceIsGoneIsEnded(t *testing.T) {
	// Not in parallel: it times the background work against a fault, which a busy machine delays.
	st := newFaultyStore(testdb.SQLite(t))
	s := newSite(t, st)
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	hook := s.tasksWebhook(t, st.Store, newReceiver(t, "").srv.URL)
	wsID := siteWorkspaceID(t, st.Store)
	gone := st.faults.arm(fault{op: "get", table: "workspaces", err: &store.NotFoundError{What: "workspace"},
		match: func(_ map[string]any, where []store.Cond) bool { return whereHas(where, "id", wsID) }})
	s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Dock crane"})
	eventually(t, "the delivery to be ended", func() bool { return deliveryOf(t, st.Store, hook).State == core.DeliveryDead })
	if d := deliveryOf(t, st.Store, hook); d.Error != "the workspace is gone" || gone() != 1 {
		t.Fatalf("the delivery ended with %q after %d reads of its workspace; want it ended at the first, saying the workspace is gone", d.Error, gone())
	}
}

// TestAPushIsNotHeldBehindALongJob: telling a person of an inbox item has
// a queue of its own: a backup that takes its time holds no push or mail
// behind it.
func TestAPushIsNotHeldBehindALongJob(t *testing.T) {
	st := newFaultyStore(testdb.SQLite(t))
	newSite(t, st)
	slow := make(chan struct{})
	held := st.faults.arm(fault{op: "insert", table: "backups", times: 1, hold: slow})
	t.Cleanup(func() { close(slow) }) // before the site stops, which waits for the backup
	now := time.Now().UnixMilli()
	for _, j := range []core.Job{
		{ID: id.New(), Kind: "backup", RunAt: now, CreatedAt: now},
		{ID: id.New(), Kind: "notify", WorkspaceID: siteWorkspaceID(t, st.Store), Payload: []byte(`{"id":"` + id.New() + `"}`), RunAt: now + 1, CreatedAt: now},
	} {
		if err := st.Store.Insert(context.Background(), j); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "the backup to be under way", func() bool { return held() == 1 })
	eventually(t, "the push job to be done while the backup runs", func() bool {
		n, err := st.Store.Count(context.Background(), "jobs", store.Eq("kind", "notify"), store.NotNull("done_at"))
		return err == nil && n == 1
	})
}

// TestBackgroundWorkThatPanicsIsSkipped: an event the dispatcher panics on
// is logged and skipped, and later events are dispatched; a job that
// panics is tried again, as one that failed.
func TestBackgroundWorkThatPanicsIsSkipped(t *testing.T) {
	st := newFaultyStore(testdb.SQLite(t))
	s := newSite(t, st)
	ctx := context.Background()
	_, bea := s.invitedPerson(t)
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	jobs := func(where ...store.Cond) int {
		n, err := st.Store.Count(ctx, "jobs", append(where, store.Eq("kind", "notify"))...)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	fired := st.faults.arm(fault{op: "insert", table: "jobs", times: 1, panics: true})
	s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Dock crane", "assignee": bea})
	eventually(t, "the dispatcher to meet the fault", func() bool { return fired() == 1 })
	s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Harbor lights", "assignee": bea})
	eventually(t, "the next inbox item to be queued", func() bool { return jobs() == 1 })

	item := id.New()
	job := id.New()
	st.faults.arm(fault{op: "get", table: "notifications", times: 1, panics: true,
		match: func(_ map[string]any, where []store.Cond) bool { return whereHas(where, "id", item) }})
	now := time.Now().UnixMilli()
	if err := st.Store.Insert(ctx, core.Job{ID: job, Kind: "notify", WorkspaceID: siteWorkspaceID(t, st.Store), Payload: []byte(`{"id":"` + item + `"}`),
		RunAt: now, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the job that panicked to be tried again and done", func() bool {
		return jobs(store.Eq("id", job), store.NotNull("done_at"), store.Gt("attempts", 1)) == 1
	})
}

// TestAnEventTheDispatcherPanicsOnLeavesNoHalfOfItsDeliveries: a panic
// while one event's webhook deliveries are queued takes back the ones it
// queued before, so the event reaches none of its webhooks rather than
// some; the events after it reach all of theirs.
func TestAnEventTheDispatcherPanicsOnLeavesNoHalfOfItsDeliveries(t *testing.T) {
	st := newFaultyStore(testdb.SQLite(t))
	s := newSite(t, st)
	ctx := context.Background()
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	coordinator := s.agentToken(t, "coordinator")
	s.change(t, s.owner, "", "rule.create", M{"name": "a new task to plan", "match": M{"event_types": []string{"task.created"}},
		"action": M{"kind": "notify", "user_id": "@coordinator"}})
	hooks := []string{s.tasksWebhook(t, st.Store, newReceiver(t, "").srv.URL), s.tasksWebhook(t, st.Store, newReceiver(t, "").srv.URL)}
	calls := 0
	fired := st.faults.arm(fault{op: "upsert", table: "webhook_deliveries", times: 1, panics: true,
		match: func(map[string]any, []store.Cond) bool { calls++; return calls == 2 }})
	made := s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Dock crane"})
	from, to := int64(made["first_seq"].(float64)), int64(made["seq"].(float64))
	eventually(t, "the dispatcher to meet the fault", func() bool { return fired() == 1 })
	s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Harbor lights"})
	deliveries := func(where ...store.Cond) int {
		n, err := st.Store.Count(ctx, "webhook_deliveries", where...)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	eventually(t, "the next event to reach both webhooks", func() bool { return deliveries(store.Gt("seq", to)) >= len(hooks) })
	if n := deliveries(store.Gte("seq", from), store.Lte("seq", to)); n != 0 {
		t.Fatalf("the event the dispatcher panicked on reached %d of its %d webhooks", n, len(hooks))
	}
	// Nor do its rules run: the next task's rule tells, the first's does not.
	inbox := func() string {
		return s.call(t, nil, coordinator, "GET", "/api/v1/w/-/inbox?format=text&all=1", nil, 200, nil)
	}
	eventually(t, "the rule to tell of the next task", func() bool { return strings.Contains(inbox(), "SVA-2") })
	if got := inbox(); strings.Contains(got, "SVA-1 ") {
		t.Fatalf("a rule ran for the event the dispatcher panicked on: %s", got)
	}
}
