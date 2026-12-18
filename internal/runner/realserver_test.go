package runner

// The real server, in process on SQLite, for the tests that hold the
// runner to the real routes (realroutes_test.go) and run it end to end
// (e2e_test.go): no fake in between.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/blob"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/server"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// realServer is a server of Quadit's own, in process, with one workspace
// (Games, games) set up by its owner, who acts with a token of theirs.
type realServer struct {
	t     *testing.T
	url   string
	owner string // the owner's token
	mu    sync.Mutex
	ahead time.Duration // the server's clock, moved on by a test
	// handled, when set, is told of each request to a path ending so as
	// its handler begins (handled.entered), sees its caller leave or its
	// own end (noticed) and ends (exited). Under mu.
	handled *handlerSeen
	// poll is how often waitFor looks: a server of the default limits is
	// looked at less often.
	poll time.Duration
}

// handlerSeen is what a test sees of the handlers of the requests to the
// path ending in suffix, by closed channels: the first such request's.
type handlerSeen struct {
	suffix                   string
	entered, noticed, exited chan struct{}
	once                     sync.Once
}

// see makes the next request to a path ending in suffix seen.
func (rs *realServer) see(suffix string) *handlerSeen {
	h := &handlerSeen{suffix: suffix, entered: make(chan struct{}), noticed: make(chan struct{}), exited: make(chan struct{})}
	rs.mu.Lock()
	rs.handled = h
	rs.mu.Unlock()
	return h
}

// seeing wraps the server's handler with what see asks for.
func (rs *realServer) seeing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rs.mu.Lock()
		h := rs.handled
		rs.mu.Unlock()
		first := false
		if h != nil && strings.HasSuffix(r.URL.Path, h.suffix) {
			h.once.Do(func() { first = true })
		}
		if !first {
			next.ServeHTTP(w, r)
			return
		}
		close(h.entered)
		go func() {
			<-r.Context().Done()
			close(h.noticed)
		}()
		defer close(h.exited)
		next.ServeHTTP(w, r)
	})
}

// within5 waits for ch to close, for five seconds at most.
func within5(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal(what)
	}
}

// ws is where the workspace's routes are.
const ws = "/api/v1/w/games"

// startRealServer starts the server and sets the install up.
func startRealServer(t *testing.T) *realServer { return startServer(t, true) }

// startServer starts the real server, with the API's limit raised for
// tests that poll, or (raise false) as it comes, its limits its own.
func startServer(t *testing.T, raise bool) *realServer {
	t.Helper()
	rs := &realServer{t: t, poll: 50 * time.Millisecond}
	dir := t.TempDir()
	files, err := blob.NewDisk(dir + "/files")
	if err != nil {
		t.Fatal(err)
	}
	sealer, _ := auth.NewSealer([]byte("a test secret, long enough"))
	// The listener the unstarted server made is the one it serves on: its
	// address is known before the handler is.
	hs := httptest.NewUnstartedServer(nil)
	rs.url = "http://" + hs.Listener.Addr().String()
	ctx, stop := context.WithCancel(context.Background())
	srv := server.New(ctx, server.Config{DataDir: dir, BaseURL: rs.url, Version: "test", Clock: rs.now,
		Log: slog.New(slog.DiscardHandler)}, testdb.SQLite(t), files, sealer)
	hs.Config.Handler = rs.seeing(srv.Handler())
	hs.Start()
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		srv.Run(ctx)
	}()
	t.Cleanup(func() {
		hs.CloseClientConnections()
		stop()
		<-ran
		hs.Close()
	})
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar, Transport: ownPage{}}
	rs.do(browser, "", "POST", "/api/v1/auth/setup", map[string]any{"name": "Aram", "email": "owner@example.com",
		"password": "correct-horse-battery", "workspace_name": "Games"}, 201, nil)
	rs.do(browser, "", "DELETE", ws+"/samples", nil, 204, nil)
	if raise {
		rs.do(browser, "", "PUT", "/api/v1/admin/settings/limits.api_per_minute", 1_000_000, 200, nil) // a test polls
	} else {
		rs.poll = time.Second // within the default limit, beside the runner's own calls
	}
	var tok struct{ Token string }
	rs.do(browser, "", "POST", ws+"/tokens", map[string]any{"name": "tests"}, 201, &tok)
	rs.owner = tok.Token
	return rs
}

// now is the server's clock: the wall clock, moved on by advance.
func (rs *realServer) now() time.Time {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return time.Now().Add(rs.ahead)
}

// advance moves the server's clock on.
func (rs *realServer) advance(d time.Duration) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	rs.ahead += d
}

// ownPage stamps a request as the web app's script on one of the server's
// own pages makes it: what a browser signed in sends.
type ownPage struct{}

func (ownPage) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if r.Body != nil && r.Body != http.NoBody {
		r.Header.Set("Content-Type", "application/json")
	}
	return http.DefaultTransport.RoundTrip(r)
}

// testCallWithin bounds each call a test makes to the real server.
const testCallWithin = 30 * time.Second

// do sends a request (with token, or as the client hc is) and decodes the
// answer, checking its status.
func (rs *realServer) do(hc *http.Client, token, method, path string, body any, want int, out any) string {
	rs.t.Helper()
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	// Each call is bounded on its own: a poll's deadline cannot cut a
	// call that hangs.
	ctx, cancel := context.WithTimeout(context.Background(), testCallWithin)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, method, rs.url+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		rs.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		rs.t.Fatalf("%s %s: status %d, want %d: %s", method, path, resp.StatusCode, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			rs.t.Fatalf("%s %s: %v: %s", method, path, err, raw)
		}
	}
	return string(raw)
}

// change applies one change as the owner and gives its result.
func (rs *realServer) change(typ string, args map[string]any) map[string]any {
	rs.t.Helper()
	var out struct {
		Results []map[string]any `json:"results"`
	}
	rs.do(nil, rs.owner, "POST", ws+"/changes", map[string]any{"id": id.New(), "type": typ, "args": args}, 200, &out)
	return out.Results[0]
}

// project makes a project and gives its id.
func (rs *realServer) project(key string) string {
	rs.t.Helper()
	made := rs.change("project.create", map[string]any{"key": key, "name": "Project " + key})
	pid, _ := made["ref"].(string)
	if pid == "" {
		rs.t.Fatalf("project %s has no id: %v", key, made)
	}
	return pid
}

// agent makes an agent of program.
func (rs *realServer) agent(handle, program string) {
	rs.t.Helper()
	rs.change("agent.create", map[string]any{"program": program, "name": strings.ToUpper(handle[:1]) + handle[1:], "handle": handle})
}

// task makes a task in project and gives its key.
func (rs *realServer) task(project, title string) string {
	rs.t.Helper()
	return rs.change("task.create", map[string]any{"project": project, "title": title})["key"].(string)
}

// assign assigns a task to an agent: a run is asked for.
func (rs *realServer) assign(key, agent string) {
	rs.t.Helper()
	rs.change("task.update", map[string]any{"id": key, "assignee": "@" + agent})
}

// computer makes a computer of the owner's and gives its id and token.
func (rs *realServer) computer(name string) (string, string) {
	rs.t.Helper()
	var made struct {
		Runner struct{ ID string }
		Token  string
	}
	rs.do(nil, rs.owner, "POST", ws+"/runners", map[string]any{"name": name}, 201, &made)
	return made.Runner.ID, made.Token
}

// taskRun is a run as the task's page shows it.
type taskRun struct {
	ID, State, Reason, Summary string
	AskedBy                    string `json:"asked_by"`
	Changes                    int
	ResetsAt                   int64  `json:"resets_at"`
	ContinuesRun               string `json:"continues_run"`
	RunnerID                   string `json:"runner_id"`
}

// taskPage is what the task's page holds of its runs and its comments.
type taskPage struct {
	Task struct {
		AssigneeID string `json:"assignee_id"`
		ProjectID  string `json:"project_id"`
	}
	Runs     []taskRun
	Comments []struct {
		ID, Body string
		AuthorID string `json:"author_id"`
		RunID    string `json:"run_id"`
	} `json:"messages"`
}

// page reads a task's page.
func (rs *realServer) page(key string) taskPage {
	rs.t.Helper()
	var p taskPage
	rs.do(nil, rs.owner, "GET", ws+"/tasks/"+key+"?raw=1", nil, 200, &p)
	slices.SortFunc(p.Runs, func(a, b taskRun) int { return strings.Compare(a.ID, b.ID) }) // ids go by time
	return p
}

// runItems is a run's transcript as a member reads it, and its usage.
type runItems struct {
	Items []RunItem
	Usage *Usage
	Stage string
	Ended bool
	More  bool  // a page: more after Rev
	Rev   int64 //
}

// items reads a run's transcript, all of it.
func (rs *realServer) items(run string) runItems {
	rs.t.Helper()
	var out runItems
	rs.do(nil, rs.owner, "GET", ws+"/runs/"+run+"/items?after=0&limit=1000", nil, 200, &out)
	return out
}

// runOf is the newest run on a task, as its page shows it.
func (rs *realServer) runOf(key string) taskRun {
	rs.t.Helper()
	runs := rs.page(key).Runs
	if len(runs) == 0 {
		return taskRun{}
	}
	return runs[len(runs)-1]
}
