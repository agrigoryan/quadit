package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// agents stands for the install's agents in a server test: the server
// runs them, with no route of theirs, so a test makes their grants and
// reports through the server's engine, as the runner does (seam), under
// the hold the first of them takes, with no quiet to wait out.
type agents struct {
	s  *site
	ws string
}

// readyAgents makes the install's agents ready to take runs of the
// projects whose keys are given (testdb.Agents).
func (s *site) readyAgents(t *testing.T, projects ...string) *agents {
	t.Helper()
	ws := siteWorkspaceID(t, s.st)
	testdb.Agents(t, s.st, ws, projects...)
	a := &agents{s: s, ws: ws}
	a.runner(t) // the agents are held: no read says they are elsewhere
	return a
}

// holds are the agents' holds the tests took, one per database, under
// one host, so that a test after another on the same database takes it
// again as the same machine; runners, the engine's sides of the seam,
// one for each server's engine and hold.
var (
	holds   sync.Map // store.Store → *heldOn
	runners sync.Map // runnerKey → *runner
)

// heldOn is the hold on one database, while a test uses it.
type heldOn struct {
	mu    sync.Mutex
	host  string
	h     *engine.Hold
	users map[*testing.T]bool
}

type runnerKey struct {
	e *engine.Engine
	h *engine.Hold
}

// runner is the engine's side of the seam and the fence of the hold it is
// under.
type runner struct {
	*engine.Runner
	fence seam.Fence
}

// runner is the server's side of the seam, made at the first need, under
// the hold on the site's database, taken with no quiet to wait out and
// let go once no test uses it.
func (a *agents) runner(t *testing.T) *runner {
	t.Helper()
	e := a.s.srv.Engine()
	v, _ := holds.LoadOrStore(a.s.st, &heldOn{host: id.New(), users: map[*testing.T]bool{}})
	on := v.(*heldOn)
	on.mu.Lock()
	defer on.mu.Unlock()
	if on.h == nil {
		// Taken as an hour before the site's time: its quiet, which reads
		// say, is long past.
		back := engine.New(a.s.st, nil)
		back.SetClock(func() time.Time { return time.UnixMilli(e.Now()).Add(-time.Hour) })
		h, err := back.TakeHold(context.Background(), engine.HoldOptions{Host: on.host, Quiet: -1})
		if err == nil {
			err = h.Open(context.Background()) // its pass ended
		}
		if err != nil {
			t.Fatal(err)
		}
		on.h = h
	}
	if !on.users[t] {
		on.users[t] = true
		t.Cleanup(func() {
			on.mu.Lock()
			defer on.mu.Unlock()
			if delete(on.users, t); len(on.users) == 0 && on.h != nil {
				runners.Delete(runnerKey{e, on.h})
				on.h.Close()
				on.h = nil
			}
		})
	}
	key := runnerKey{e, on.h}
	r, _ := runners.LoadOrStore(key, &runner{Runner: e.Runner(context.Background(), on.h), fence: seam.Fence(on.h.Fence())})
	return r.(*runner)
}

// claim is the next grant, as the agents get it; nil when there is none.
func (a *agents) claim(t *testing.T) *claimAnswer {
	t.Helper()
	r := a.runner(t)
	g, _, err := r.Grant(r.fence, id.New())
	if err != nil {
		t.Fatal(err)
	}
	if g == nil {
		return nil
	}
	return answerOf(g)
}

// accept says the program of claim c's run was launched and took the
// prompt.
func (a *agents) accept(t *testing.T, c *claimAnswer) {
	t.Helper()
	r := a.runner(t)
	if err := errors.Join(r.Preparing(c.ref), r.Launched(c.ref)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Accept(c.ref, seam.Accepted{ID: id.New(), ProgramSession: id.New(), SessionGen: c.ref.SessionGen}); err != nil {
		t.Fatal(err)
	}
}

// end ends claim c's run as end says and, once that is written, reaps
// its claim, as the runner does once its groups are gone.
func (a *agents) end(t *testing.T, c *claimAnswer, end engine.RunEnd) {
	t.Helper()
	if err := a.endErr(t, c, end); err != nil {
		t.Fatal(err)
	}
}

// endErr is end, its refusal returned.
func (a *agents) endErr(t *testing.T, c *claimAnswer, end engine.RunEnd) error {
	t.Helper()
	raw, err := json.Marshal(end)
	if err != nil {
		return err
	}
	var ended seam.Ended
	if err := json.Unmarshal(raw, &ended); err != nil {
		return err
	}
	ended.ID, ended.SessionGen = id.New(), c.ref.SessionGen
	r := a.runner(t)
	if err := r.End(c.ref, ended); err != nil {
		return err
	}
	return r.Reaped(c.ref.Fence, c.ref.ClaimID)
}

// endWith ends claim c's run as end, given as its JSON, says.
func (a *agents) endWith(t *testing.T, c *claimAnswer, end map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(end)
	var e engine.RunEnd
	if err := json.Unmarshal(raw, &e); err != nil {
		t.Fatal(err)
	}
	a.end(t, c, e)
}

// write writes w, given as its JSON, to the transcript of the run runID
// under claimID, as the runner's Items does, and says how the engine
// answered: the status a refusal stands for, or 200, and as a write once
// answered, the run's rev and whether it was asked to stop, read back.
func (a *agents) write(t *testing.T, runID, claimID string, w map[string]any) (int, transcriptAnswer, error) {
	t.Helper()
	raw, _ := json.Marshal(w)
	var iw seam.ItemsWrite
	if err := json.Unmarshal(raw, &iw); err != nil {
		return http.StatusBadRequest, transcriptAnswer{}, err
	}
	if iw.Batch == "" {
		iw.Batch = id.New()
	}
	r := a.runner(t)
	if err := r.Items(seam.ClaimRef{Run: runID, ClaimID: claimID, Fence: r.fence}, iw); err != nil {
		return statusOf(err), transcriptAnswer{}, err
	}
	var run core.Run
	if err := a.s.st.In(a.ws).Get(t.Context(), &run, store.Eq("id", runID)); err != nil {
		t.Fatal(err)
	}
	var head core.RunTranscript
	if _, err := store.Find(t.Context(), a.s.st.In(a.ws), &head, store.Eq("run_id", runID)); err != nil {
		t.Fatal(err)
	}
	return http.StatusOK, transcriptAnswer{Rev: head.Rev, Stop: run.StopRequestedAt != 0, Force: run.Forced}, nil
}

// claimLost says err is the engine's refusal of a report on a run that is
// no longer the claim's.
func claimLost(err error) bool {
	if r, ok := seam.AsRefused(err); ok {
		return r.Reason == engine.ReasonClaimLost
	}
	var ee *engine.Error
	return errors.As(err, &ee) && ee.Reason == engine.ReasonClaimLost
}

// worktrees has the agents' runs of project key work in worktrees of its
// source, side by side.
func (a *agents) worktrees(t *testing.T, key string) {
	t.Helper()
	n, err := a.s.st.Update(t.Context(), "project_sources", map[string]any{"mode": core.FolderWorktree, "base": "main", "merge_policy": core.MergeAsk,
		"push_policy": core.PushNever, "common_dir": "/src/" + key + "/.git", "common_id": "2:" + key, "base_ref": "refs/heads/main"},
		store.Eq("project_id", a.s.projectID(t, a.s.st, key)), store.Null("retired_at"))
	if err != nil || n != 1 {
		t.Fatalf("the source of %s in worktrees: %d %v", key, n, err)
	}
}

// statusOf is the status a route answers an engine's refusal with.
func statusOf(err error) int {
	var ee *engine.Error
	if r, ok := seam.AsRefused(err); ok {
		ee = &engine.Error{Code: r.Reason}
		if r.Reason == engine.ReasonClaimLost {
			ee.Code = engine.CodeConflict
		}
		err = ee
	}
	switch {
	case err == nil:
		return http.StatusOK
	case !errors.As(err, &ee):
		return http.StatusInternalServerError
	case ee.Code == engine.CodeInvalid:
		return http.StatusBadRequest
	case ee.Code == engine.CodeForbidden:
		return http.StatusForbidden
	case ee.Code == engine.CodeNotFound:
		return http.StatusNotFound
	case ee.Code == engine.CodeConflict:
		return http.StatusConflict
	}
	return http.StatusUnprocessableEntity
}

// openToAnyone are the routes that take no credential by design, with the
// reason.
var openToAnyone = map[string]string{
	"GET /healthz":                                  "monitoring: the process is up",
	"GET /readyz":                                   "monitoring: the database and the file store answer",
	"GET /metrics":                                  "monitoring: counters, guarded by the network, not by a credential",
	"GET /licenses":                                 "the licenses, for anyone",
	"GET /api/v1/version":                           "what this server is, asked before signing in",
	"GET /api/v1/changes":                           "the catalog of changes, the same for everyone",
	"GET /api/v1/events/types":                      "the list of event types, the same for everyone",
	"GET /api/v1/openapi.json":                      "this description",
	"GET /api/v1/auth/config":                       "how to sign in, asked before signing in",
	"POST /api/v1/auth/login":                       "signing in: before any credential",
	"POST /api/v1/auth/logout":                      "signing out: ends the session in the cookie, if any",
	"POST /api/v1/auth/register":                    "making an account: before any credential",
	"POST /api/v1/auth/setup":                       "the first set-up: before any credential",
	"POST /api/v1/auth/reset/request":               "a forgotten password: before any credential",
	"POST /api/v1/auth/reset/confirm":               "a forgotten password: before any credential",
	"GET /api/v1/auth/invite/{token}":               "an invitation, opened by its link",
	"POST /api/v1/auth/invite/{token}":              "an invitation, taken by its link",
	"POST /api/v1/auth/passkeys/login/start":        "signing in with a passkey: before any credential",
	"POST /api/v1/auth/passkeys/login/finish":       "signing in with a passkey: before any credential",
	"GET /api/v1/auth/oauth/{provider}/start":       "signing in with a provider: before any credential",
	"GET /api/v1/auth/oauth/{provider}/callback":    "signing in with a provider: before any credential",
	"GET /api/v1/auth/render-session":               "the picture renderer's one-time link, its own credential",
	"POST /api/v1/auth/app-proof":                   "the desktop app proving it runs this server, with its own key",
	"POST /api/v1/auth/app-session":                 "the desktop app signing its window in, with its own key",
	"GET /api/v1/app/agents":                        "the desktop app asking what is under way, with its own key, from this machine",
	"POST /api/v1/app/agents/pause":                 "the desktop app pausing the agents to quit, with its own key, from this machine",
	"POST /api/v1/app/agents/resume":                "the desktop app resuming the agents, with its own key, from this machine",
	"GET /.well-known/oauth-authorization-server":   "OAuth discovery, for anyone",
	"GET /.well-known/oauth-protected-resource":     "OAuth discovery, for anyone",
	"GET /.well-known/oauth-protected-resource/mcp": "OAuth discovery, for anyone",
	"GET /oauth/authorize":                          "OAuth: a client's request, answered before signing in",
	"POST /oauth/authorize":                         "OAuth: a person's answer, taken from a session alone",
	"POST /oauth/register":                          "OAuth: a client registers itself",
	"POST /oauth/token":                             "OAuth: a code or refresh token traded, its own credential",
	"POST /desktop/connect":                         "the desktop app's sign-in page, from a session alone",
	"GET /desktop/finish":                           "the desktop app's sign-in hand-off, its own credential",
	"POST /hooks/github/{id}":                       "GitHub's deliveries, signed with the integration's secret",
	"GET /mcp":                                      "MCP answers POST only",
	"POST /mcp":                                     "MCP signs in as the token by GET /me, which refuses it: MCP's own 401",
}

// pathPart is a part of an address that is filled in: {id}, {key}.
var pathPart = regexp.MustCompile(`\{[a-z_]+\}`)

// send makes a request with no body, from browser hc (nil for none) with
// token (or none), and gives the status and what came back. An answer that
// does not come or end soon (a stream let open), or a request that cannot
// be sent, is status 0, with the error.
func (s *site) send(t *testing.T, hc *http.Client, token, method, path string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, s.url+path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if hc == nil {
		hc = notFollowing(http.DefaultClient)
	}
	soon := *hc
	soon.Timeout = 10 * time.Second
	resp, err := soon.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, err.Error()
	}
	return resp.StatusCode, string(raw)
}

// post sends body as JSON with a token and gives the status and answer.
func (s *site) post(t *testing.T, token, path string, body any) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, s.url+path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

// projectID is the id of the project with key.
func (s *site) projectID(t *testing.T, st store.Store, key string) string {
	t.Helper()
	var p core.Project
	if err := st.In(siteWorkspaceID(t, st)).Get(t.Context(), &p, store.Eq("key", key)); err != nil {
		t.Fatal(err)
	}
	return p.ID
}
