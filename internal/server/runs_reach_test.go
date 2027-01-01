package server_test

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptrace"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/server"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// runRoute is a route a run's token may reach, with an address on it that
// names real things, so that the route answers as it does for the agent.
type runRoute struct{ route, path string }

// runFixture is a workspace with what a run's token is walked against: an
// admin agent (with nothing needing approval) in a run for the owner, an
// admin (the widest a run can be), and in a run for Bea, a member limited
// to SVA; a task, an epic, a cycle, a page and a file in SVA, and a task
// and a file in OPS, which Bea may not read.
type runFixture struct {
	st                   store.Store
	s                    *site
	key, beaKey, opsKey  string
	improved             string // the key of an improvement
	chat                 string // the owner's chat with @alpha, which no run of the fixture's is in
	thread               string // the thread of the task key
	epic, cycle, doc     string
	database, version    string
	file, opsFile        string
	ownerRun, beaRun     *claimAnswer
	agents               *agents
	ownerToken, beaToken string
}

func newRunFixture(t *testing.T) *runFixture {
	t.Helper()
	st := testdb.SQLite(t)
	s := newSite(t, st)
	f := &runFixture{s: s, st: st}
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
	s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Alpha", "handle": "alpha", "role": "admin", "scope": M{"needs_approval": []string{}}})
	bea, _ := s.invitedPerson(t)
	s.change(t, s.owner, "", "member.update", M{"id": "@bea", "scope": M{"projects": []string{"SVA"}}})
	f.key = s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss"})["key"].(string)
	var shown struct {
		Task struct {
			ThreadID string `json:"thread_id"`
		}
	}
	s.call(t, s.owner, "", "GET", w+"/tasks/"+f.key+"?raw=1", nil, 200, &shown)
	f.thread = shown.Task.ThreadID
	f.opsKey = s.change(t, s.owner, "", "task.create", M{"project": "OPS", "title": "Rotate the hidden keys"})["key"].(string)
	f.improved = s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss faster"})["key"].(string)
	improves(t, st, f.improved, time.Now().UnixMilli())
	f.epic = s.change(t, s.owner, "", "epic.create", M{"project": "SVA", "name": "Combat"})["ref"].(string)
	f.cycle = s.change(t, s.owner, "", "cycle.create", M{"project": "SVA", "name": "Sprint", "starts_on": dayOffset(-1), "ends_on": dayOffset(6)})["ref"].(string)
	f.doc = s.change(t, s.owner, "", "doc.create", M{"title": "Brief", "markdown": "# Brief\n\nDraw it.\n"})["ref"].(string)
	s.change(t, s.owner, "", "doc.snapshot", M{"doc": f.doc, "label": "v1"})
	var saved struct{ Versions []struct{ ID string } }
	s.call(t, s.owner, "", "GET", w+"/docs/"+f.doc+"/versions", nil, 200, &saved)
	f.version = saved.Versions[0].ID
	f.database = s.change(t, s.owner, "", "doc.create", M{"title": "Assets", "kind": "database"})["ref"].(string)
	upload := func(name, key string) string {
		var made struct{ ID string }
		s.call(t, s.owner, "", "POST", w+"/files?name="+name, []byte("for "+key), 201, &made)
		s.change(t, s.owner, "", "attachment.add", M{"task": key, "file": made.ID})
		return made.ID
	}
	f.file, f.opsFile = upload("notes.txt", f.key), upload("hidden.txt", f.opsKey)

	f.agents = s.readyAgents(t, "SVA", "OPS")
	f.agents.worktrees(t, "SVA") // the owner's run and Bea's, side by side
	s.change(t, s.owner, "", "task.update", M{"id": f.key, "assignee": "@alpha"})
	f.ownerRun = f.agents.claim(t)
	f.beaKey = s.change(t, bea, "", "task.create", M{"project": "SVA", "title": "Paint the sky", "assignee": "@alpha"})["key"].(string)
	f.beaRun = f.agents.claim(t)
	if f.ownerRun == nil || f.beaRun == nil {
		t.Fatalf("the runs: %+v %+v", f.ownerRun, f.beaRun)
	}
	f.ownerToken, f.beaToken = f.ownerRun.Claim.Token, f.beaRun.Claim.Token
	f.chat, _ = s.ask(t, s.owner, "SVA", "@alpha", "Plan the arena")
	return f
}

// ownChatOnly are the routes of a chat a run's token opens for its own
// chat alone: walked with the fixture's chat, which its runs are not in,
// they answer as if it were not there.
var ownChatOnly = map[string]bool{
	"GET /api/v1/w/{workspace}/chats/{ref}":             true,
	"GET /api/v1/w/{workspace}/chats/{ref}/runs":        true,
	"GET /api/v1/w/{workspace}/chats/{ref}/run-outlook": true,
	// An operation is its chat's to read (a removal, a project admin
	// person's): walked with no operation of its chat.
	"GET /api/v1/w/{workspace}/operations/{id}": true,
}

// opens are the routes a run's token may reach, written out here, apart
// from the server's own list, by why the agent's program needs each.
func (f *runFixture) opens() []runRoute {
	ws := "/api/v1/w/{workspace}"
	return []runRoute{
		// Where it stands: who it is, its work, a project's shape, what
		// addressing another agent would do (on a task: what a task not
		// made yet would start on its person's computers is the person's).
		{"GET " + ws + "/me", w + "/me"},
		{"GET " + ws + "/my-work", w + "/my-work"},
		{"GET " + ws + "/projects/{key}/layout", w + "/projects/SVA/layout"},
		{"GET " + ws + "/tasks/{ref}/run-outlook", w + "/tasks/" + f.key + "/run-outlook?agent=@alpha"},
		// Finding things: tasks, decisions, epics, its inbox, search.
		{"GET " + ws + "/tasks", w + "/tasks"},
		{"GET " + ws + "/tasks/{ref}", w + "/tasks/" + f.key},
		{"GET " + ws + "/tasks/{ref}/context", w + "/tasks/" + f.key + "/context"},
		{"GET " + ws + "/tasks/{ref}/runs", w + "/tasks/" + f.key + "/runs?ids=x"},
		// Whose a thread a row names is, as the owner's own read allows.
		{"GET " + ws + "/threads/{id}", w + "/threads/" + f.thread},
		// A chat's reads, its own chat's alone (ownChatOnly).
		{"GET " + ws + "/schedules", w + "/schedules"},
		{"GET " + ws + "/chats/{ref}", w + "/chats/" + f.chat},
		{"GET " + ws + "/chats/{ref}/runs", w + "/chats/" + f.chat + "/runs?ids=x"},
		{"GET " + ws + "/chats/{ref}/run-outlook", w + "/chats/" + f.chat + "/run-outlook?agent=@alpha"},
		{"GET " + ws + "/improvements", w + "/improvements"},
		{"GET " + ws + "/improvements/{ref}", w + "/improvements/" + f.improved},
		{"GET " + ws + "/decisions", w + "/decisions"},
		{"GET " + ws + "/epics/{ref}", w + "/epics/" + f.epic},
		{"GET " + ws + "/epics/{ref}/activity", w + "/epics/" + f.epic + "/activity"},
		{"GET " + ws + "/epics/{ref}/goal", w + "/epics/" + f.epic + "/goal"},
		{"GET " + ws + "/inbox", w + "/inbox"},
		{"GET " + ws + "/search", w + "/search?q=boss"},
		// How work goes: the dashboard, the agents, an epic's and a
		// cycle's chart.
		{"GET " + ws + "/dashboard", w + "/dashboard"},
		{"GET " + ws + "/agents", w + "/agents"},
		{"GET " + ws + "/agents/models", w + "/agents/models"},
		{"GET " + ws + "/epics/{ref}/chart", w + "/epics/" + f.epic + "/chart"},
		{"GET " + ws + "/cycles/{id}/chart", w + "/cycles/" + f.cycle + "/chart"},
		// The starting copy and the lists of rows (each kind held to the
		// reader's rule: TestARunTokenReadsOnlyAMembersRows).
		{"GET " + ws + "/bootstrap", w + "/bootstrap"},
		{"GET " + ws + "/list/{collection}", w + "/list/labels"},
		// Following what changes, from where it last read.
		{"GET " + ws + "/events", w + "/events"},
		{"GET " + ws + "/events/stream", w + "/events/stream"},
		{"GET " + ws + "/cursors/{name}", w + "/cursors/main"},
		{"PUT " + ws + "/cursors/{name}", w + "/cursors/main"},
		// Pages: reading them, saying it is on one, its own notes, and the
		// repository sources pages come from (syncing one is an admin's).
		{"GET " + ws + "/docs", w + "/docs"},
		{"GET " + ws + "/docs/{id}", w + "/docs/" + f.doc},
		{"GET " + ws + "/docs/{id}/comments", w + "/docs/" + f.doc + "/comments"},
		{"GET " + ws + "/docs/{id}/rows", w + "/docs/" + f.database + "/rows"},
		{"GET " + ws + "/docs/{id}/versions", w + "/docs/" + f.doc + "/versions"},
		{"GET " + ws + "/docs/{id}/versions/{version}", w + "/docs/" + f.doc + "/versions/" + f.version},
		{"POST " + ws + "/docs/{id}/presence", w + "/docs/" + f.doc + "/presence"},
		{"GET " + ws + "/memory", w + "/memory"},
		{"POST " + ws + "/memory", w + "/memory"},
		{"GET " + ws + "/sources", w + "/sources"},
		// Files: uploading them and reading them.
		{"POST " + ws + "/files", w + "/files"},
		{"PATCH " + ws + "/files/{id}", w + "/files/" + f.file},
		{"GET " + ws + "/files/{id}", w + "/files/" + f.file},
		{"GET /f/{id}/{name}", "/f/" + f.file + "/notes.txt"},
		// Secrets it may send but never read.
		{"GET " + ws + "/secrets", w + "/secrets"},
		{"POST " + ws + "/secrets/{name}/request", w + "/secrets/NONE/request"},
		// The merge its chat's task asks (quadit task merge), held to its
		// end, and the operation it reads after.
		{"POST " + ws + "/tasks/{key}/merge", w + "/tasks/" + f.key + "/merge"},
		{"GET " + ws + "/operations/{id}", w + "/operations/x"},
		// Its changes, and MCP, whose every call is one of these routes.
		{"POST " + ws + "/changes", w + "/changes"},
		{"POST /mcp", "/mcp"},
	}
}

// runRefusal says whether an answer is the run token's own refusal.
func runRefusal(status int, body string) bool {
	var refusal struct {
		Error struct{ Code, Message string }
	}
	_ = json.Unmarshal([]byte(body), &refusal)
	return status == 403 && refusal.Error.Code == "forbidden" && refusal.Error.Message == "a run's token works only on the routes an agent works on"
}

// TestARunTokenOpensOnlyAnAgentsRoutes walks every route the server
// answers with the token of a run for an admin by an admin agent. Each
// route not in opens answers with the run token's own refusal, but those
// open to anyone; each in it answers as for the agent, never 401 or a
// server error. A route added later is closed to a run's token unless it
// is written into opens.
func TestARunTokenOpensOnlyAnAgentsRoutes(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	s := f.s
	opens := map[string]string{}
	for _, r := range f.opens() {
		opens[r.route] = r.path
	}
	var spec struct {
		Paths map[string]map[string]any
	}
	s.call(t, nil, "", "GET", "/api/v1/openapi.json", nil, 200, &spec)
	walked := map[string]bool{}
	for _, path := range slices.Sorted(maps.Keys(spec.Paths)) {
		for method := range spec.Paths[path] {
			route := strings.ToUpper(method) + " " + path
			walked[route] = true
			address, open := opens[route]
			if !open {
				address = pathPart.ReplaceAllString(strings.ReplaceAll(path, "{workspace}", "games"), "x")
			}
			if route == "GET /api/v1/w/{workspace}/events/stream" {
				status := f.streamStatus(t, address)
				if status != 200 {
					t.Errorf("%s answers a run's token %d", route, status)
				}
				continue
			}
			status, body := s.send(t, nil, f.ownerToken, strings.ToUpper(method), address)
			switch {
			case status == 0:
				t.Errorf("%s did not answer: %s", route, body)
			case ownChatOnly[route]:
				if status != 404 {
					t.Errorf("%s, read with the token of a run not in the chat, answers %d: %.300s", route, status, body)
				}
			case open && (status == 401 || status >= 500 || runRefusal(status, body)):
				t.Errorf("%s, a run's route, answers its token %d: %.300s", route, status, body)
			case open && method == "get" && status != 200:
				t.Errorf("%s, a run's read, answers its token %d: %.300s", route, status, body)
			case !open && openToAnyone[route] == "" && !runRefusal(status, body):
				t.Errorf("%s does not refuse a run's token as one: %d %.300s", route, status, body)
			}
		}
	}
	for route := range opens {
		if !walked[route] {
			t.Errorf("%s is no route of the server's", route)
		}
	}
	// The walk changed nothing of the run: its token still works.
	s.call(t, nil, f.ownerToken, "GET", w+"/me", nil, 200, nil)
}

// streamStatus is the status the feed's stream answers a run's token,
// read without waiting for the stream to end.
func (f *runFixture) streamStatus(t *testing.T, address string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, f.s.url+address, nil)
	req.Header.Set("Authorization", "Bearer "+f.ownerToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

// TestARunTokenReadsOnlyAMembersRows: on the routes a run's token opens,
// it reads and does what a member within its person's reach may. An admin
// agent's run for an admin lists none of the admins' rows and makes no
// admin's change, through the API, through MCP, or with a person's cookie
// beside it; a run for Bea, limited to SVA, finds nothing of OPS (a task,
// the feed, a file); and a claim's token stops when another claim took the
// run.
func TestARunTokenReadsOnlyAMembersRows(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	s := f.s
	for _, collection := range []string{"rules", "webhooks", "deliveries", "integrations"} {
		if status, body := s.send(t, nil, f.ownerToken, "GET", w+"/list/"+collection); status != 403 {
			t.Errorf("an admin's run lists %s: %d %.200s", collection, status, body)
		}
		// A person's session beside the token changes nothing: the token
		// is who asks.
		if status, body := s.send(t, s.owner, f.ownerToken, "GET", w+"/list/"+collection); status != 403 {
			t.Errorf("with the owner's cookie beside it, an admin's run lists %s: %d %.200s", collection, status, body)
		}
	}
	if status, body := s.send(t, nil, f.ownerToken, "POST", w+"/sources/"+id.New()+"/sync"); status != 403 {
		t.Errorf("an admin's run may sync a source: %d %.200s", status, body)
	}
	refused := func(token, typ string, args M) {
		t.Helper()
		status, body := f.post(t, token, w+"/changes", M{"id": id.New(), "type": typ, "args": args})
		if status != 403 {
			t.Errorf("%s in a run: %d %.200s", typ, status, body)
		}
	}
	refused(f.ownerToken, "workspace.update", M{"name": "Renamed"})
	refused(f.ownerToken, "project.create", M{"key": "NEW", "name": "New"})
	mcp := func(token string, call M) string {
		t.Helper()
		_, body := f.post(t, token, "/mcp", M{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": call})
		return body
	}
	if out := mcp(f.ownerToken, M{"name": "whoami"}); !strings.Contains(out, "@alpha (agent, member)") {
		t.Errorf("an admin's run, through MCP, is: %.300s", out)
	}
	if out := mcp(f.ownerToken, M{"name": "change", "arguments": M{"type": "workspace.update", "args": M{"name": "Renamed"}}}); !strings.Contains(out, "role") {
		t.Errorf("an admin's run changed the workspace through MCP: %.300s", out)
	}

	// Bea's run reads nothing of OPS.
	s.call(t, nil, f.beaToken, "GET", w+"/tasks/"+f.opsKey, nil, 404, nil)
	s.call(t, nil, f.beaToken, "GET", "/f/"+f.opsFile+"/hidden.txt", nil, 404, nil)
	s.call(t, nil, f.beaToken, "GET", "/f/"+f.file+"/notes.txt", nil, 200, nil)
	for _, read := range []string{w + "/events", w + "/search?q=hidden", w + "/bootstrap", w + "/tasks?project=OPS"} {
		if _, body := s.send(t, nil, f.beaToken, "GET", read); strings.Contains(body, f.opsKey) || strings.Contains(body, "Rotate the hidden keys") {
			t.Errorf("%s shows OPS to Bea's run: %.300s", read, body)
		}
	}
	refused(f.beaToken, "message.create", M{"task": f.opsKey, "body": "into OPS"})
}

// TestARunReadsOnlyTheMemoryPagesItMaySee: an agent's memory, read in a
// run for Bea, holds only the pages she may see.
func TestARunReadsOnlyTheMemoryPagesItMaySee(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	s := f.s
	root := s.change(t, s.owner, "", "doc.create", M{"title": "Alpha's memory", "memory_of": "@alpha"})["ref"].(string)
	s.change(t, s.owner, "", "doc.create", M{"title": "Rotating the hidden keys", "parent": root, "project": "OPS", "markdown": "Rotate them monthly.\n"})
	s.change(t, s.owner, "", "doc.create", M{"title": "Drawing bosses", "parent": root, "markdown": "Big shapes first.\n"})
	_, body := s.send(t, nil, f.beaToken, "GET", w+"/memory?agent=@alpha")
	if strings.Contains(body, "hidden keys") || strings.Contains(body, "monthly") || !strings.Contains(body, "Drawing bosses") {
		t.Fatalf("an agent's memory read in Bea's run: %.400s", body)
	}
}

// post sends body as JSON with a token and gives the status and answer.
func (f *runFixture) post(t *testing.T, token, path string, body any) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, f.s.url+path, strings.NewReader(string(raw)))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

// TestAnUploadThatOutlivesItsRunIsRefused: a run's token starts an upload,
// and its run ends while the bytes still come: the file is not made ready,
// and the request is refused once they have come.
func TestAnUploadThatOutlivesItsRunIsRefused(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	s := f.s
	pr, pw := io.Pipe()
	req, _ := http.NewRequest(http.MethodPost, s.url+w+"/files?name=late.txt", pr)
	req.Header.Set("Authorization", "Bearer "+f.ownerToken)
	// The server says to go on only once the route reads the body, which
	// is after it took the token: the run ends after that, not before.
	req.Header.Set("Expect", "100-continue")
	taken := make(chan struct{})
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{Got100Continue: func() { close(taken) }}))
	client := &http.Client{Transport: &http.Transport{ExpectContinueTimeout: time.Minute}}
	defer client.CloseIdleConnections()
	answered := make(chan int, 1)
	go func() {
		resp, err := client.Do(req)
		if err != nil {
			answered <- 0
			return
		}
		resp.Body.Close()
		answered <- resp.StatusCode
	}()
	select {
	case <-taken:
	case status := <-answered:
		t.Fatalf("the upload was answered %d before its bytes were asked for", status)
	case <-time.After(30 * time.Second):
		t.Fatal("the server did not ask for the upload's bytes")
	}
	if _, err := pw.Write([]byte("the first bytes, ")); err != nil {
		t.Fatal(err)
	}
	f.agents.end(t, f.ownerRun, engine.RunEnd{State: core.RunFailed, Reason: core.RunProgramError})
	if _, err := pw.Write([]byte("and the last")); err != nil {
		t.Fatal(err)
	}
	pw.Close()
	if status := <-answered; status != 403 {
		t.Fatalf("an upload that outlived its run answered %d", status)
	}
}

// TestARunFindsNothingOfAProjectOutOfItsReach: a file the agent uploaded
// and attached to a task of OPS in one run is not Bea's run's to download,
// though the same agent uploaded it; and a wrong project in a filter names
// no project of OPS among those it suggests.
func TestARunFindsNothingOfAProjectOutOfItsReach(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	s := f.s
	var made struct{ ID string }
	s.call(t, nil, f.ownerToken, "POST", w+"/files?name=plan.txt", []byte("the OPS plan"), 201, &made)
	s.change(t, nil, f.ownerToken, "attachment.add", M{"task": f.opsKey, "file": made.ID})
	s.call(t, nil, f.beaToken, "GET", "/f/"+made.ID+"/plan.txt", nil, 404, nil)
	s.call(t, nil, f.beaToken, "GET", w+"/files/"+made.ID, nil, 404, nil)
	if _, body := s.send(t, nil, f.beaToken, "GET", w+"/tasks?project=OPZ"); strings.Contains(body, "OPS") {
		t.Errorf("a wrong project in Bea's run suggests OPS: %.300s", body)
	}
}

// TestAHeldFeedEndsWhenTheRunsPersonLosesAProject: a run's request to the
// feed held open ends once the person the run is for may read less than
// when it was opened, as it would for the agent itself.
func TestAHeldFeedEndsWhenTheRunsPersonLosesAProject(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	s := f.s
	s.change(t, s.owner, "", "member.update", M{"id": "@bea", "scope": M{"projects": []string{"SVA", "OPS"}}})
	var seq struct{ Seq int64 }
	s.call(t, nil, f.beaToken, "GET", w+"/events?limit=500", nil, 200, &seq)
	answered := make(chan int, 1)
	go func() {
		status, _ := s.send(t, nil, f.beaToken, "GET", w+"/events?wait=8&after="+strconv.FormatInt(seq.Seq, 10))
		answered <- status
	}()
	time.Sleep(300 * time.Millisecond)
	s.change(t, s.owner, "", "member.update", M{"id": "@bea", "scope": M{"projects": []string{"SVA"}}})
	s.change(t, s.owner, "", "message.create", M{"task": f.opsKey, "body": "said in OPS after Bea lost it"})
	if status := <-answered; status != 409 {
		t.Fatalf("a held feed of a run whose person lost a project answered %d", status)
	}
}

// TestARunsTokenIsNoTokenOfTheList: a run's token is its run's, made and
// ended with it: it is in no one's list of tokens, no one revokes it there,
// and its name says no task.
func TestARunsTokenIsNoTokenOfTheList(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	s := f.s
	var listed struct {
		Tokens []struct{ ID, Kind, Name string }
	}
	s.call(t, s.owner, "", "GET", w+"/tokens", nil, 200, &listed)
	for _, tok := range listed.Tokens {
		if tok.Kind == core.TokenRun {
			t.Errorf("a run's token is listed: %+v", tok)
		}
	}
	var stored core.APIToken
	if err := f.st.In(siteWorkspaceID(t, f.st)).Get(t.Context(), &stored, store.Eq("run_id", f.ownerRun.Claim.Run.ID)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored.Name, f.key) || strings.Contains(stored.Name, "SVA") {
		t.Errorf("a run's token is named after its task: %q", stored.Name)
	}
	s.call(t, s.owner, "", "DELETE", w+"/tokens/"+stored.ID, nil, 403, nil)
	s.call(t, nil, f.ownerToken, "GET", w+"/me", nil, 200, nil)
}

// TestARunsTokenIsTheHoldersOnly: a server that may never hold the agents
// answers a run's token agents_elsewhere, on every route; the holder's
// own server serves it.
func TestARunsTokenIsTheHoldersOnly(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	other := startSite(t, f.st, nil, func(cfg *server.Config) { cfg.Agents = server.NoAgents() })
	status, body := other.send(t, nil, f.ownerToken, "GET", w+"/me")
	if status != 409 || !strings.Contains(body, "agents_elsewhere") {
		t.Fatalf("a run's token on a server that does not hold the agents: %d %s", status, body)
	}
	f.s.call(t, nil, f.ownerToken, "GET", w+"/me", nil, 200, nil)
}

// TestAnUploadsPartIsItsUploadersOnly: the next part of an upload is
// refused to anyone but who started it, before anything of the file is
// answered, a ready file's details too.
func TestAnUploadsPartIsItsUploadersOnly(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	status, body := f.s.send(t, nil, f.beaToken, "PATCH", w+"/files/"+f.opsFile+"?offset=0")
	if status != 403 || strings.Contains(body, "hidden.txt") {
		t.Fatalf("another's ready file, through the next part of an upload: %d %.300s", status, body)
	}
}

// TestACursorMoveThatOutlivesItsRunIsRefused: a run's token moves a
// cursor, and its run ends while the body still comes: the cursor stays
// where it was.
func TestACursorMoveThatOutlivesItsRunIsRefused(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	s := f.s
	pr, pw := io.Pipe()
	req, _ := http.NewRequest(http.MethodPut, s.url+w+"/cursors/late", pr)
	req.Header.Set("Authorization", "Bearer "+f.ownerToken)
	req.Header.Set("Content-Type", "application/json")
	// The server says to go on only once the route reads the body, which
	// is after it took the token: the run ends after that, not before
	// (a token of a run already ended is refused 401, with nothing read).
	req.Header.Set("Expect", "100-continue")
	taken := make(chan struct{})
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{Got100Continue: func() { close(taken) }}))
	client := &http.Client{Transport: &http.Transport{ExpectContinueTimeout: time.Minute}}
	defer client.CloseIdleConnections()
	answered := make(chan int, 1)
	go func() {
		resp, err := client.Do(req)
		if err != nil {
			answered <- 0
			return
		}
		resp.Body.Close()
		answered <- resp.StatusCode
	}()
	select {
	case <-taken:
	case status := <-answered:
		t.Fatalf("the cursor move was answered %d before its body was asked for", status)
	case <-time.After(30 * time.Second):
		t.Fatal("the server did not ask for the cursor move's body")
	}
	if _, err := pw.Write([]byte(`{"seq":`)); err != nil {
		t.Fatal(err)
	}
	f.agents.end(t, f.ownerRun, engine.RunEnd{State: core.RunFailed, Reason: core.RunProgramError})
	if _, err := pw.Write([]byte(`1}`)); err != nil {
		t.Fatal(err)
	}
	pw.Close()
	if status := <-answered; status != 403 {
		t.Fatalf("a cursor move that outlived its run answered %d", status)
	}
	var cursors []core.Cursor
	if err := f.st.In(siteWorkspaceID(t, f.st)).List(context.Background(), &cursors, store.Where(store.Eq("name", "late"))); err != nil || len(cursors) != 0 {
		t.Fatalf("the cursor was moved: %+v %v", cursors, err)
	}
}

// TestAnUploadShownWhereARunCannotReadIsNotItsToGoOn: a file the agent
// uploaded in a run for the owner and put on a task of OPS is not told of
// to the same agent's run for Bea, who may not read OPS: neither starting
// it again under its id nor sending its next part answers its details.
func TestAnUploadShownWhereARunCannotReadIsNotItsToGoOn(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	s := f.s
	fid := id.New()
	s.call(t, nil, f.ownerToken, "POST", w+"/files?name=keys.txt&size=4&id="+fid, []byte("keys"), 201, nil)
	s.change(t, nil, f.ownerToken, "attachment.add", M{"task": f.opsKey, "file": fid})
	again := s.call(t, nil, f.beaToken, "POST", w+"/files?name=other.txt&size=4&id="+fid, []byte("more"), 409, nil)
	if strings.Contains(again, "keys.txt") {
		t.Fatalf("the file's details, to a run starting it again: %.300s", again)
	}
	status, body := s.send(t, nil, f.beaToken, "PATCH", w+"/files/"+fid+"?offset=4")
	if status != 403 || strings.Contains(body, "keys.txt") {
		t.Fatalf("the file's details, to a run sending its next part: %d %.300s", status, body)
	}
}

// TestAnUploadARunSendsOnAfterItEndedIsNotReset: a run's request that
// finishes an upload whose parts are gone, stalled while its run ends,
// does not reset the upload: the reset is made in the write that checks
// the token is still its run's.
func TestAnUploadARunSendsOnAfterItEndedIsNotReset(t *testing.T) {
	t.Parallel()
	st := newFaultyStore(testdb.SQLite(t))
	s := newSite(t, st)
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	alpha := s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Alpha", "handle": "alpha", "scope": M{"needs_approval": []string{}}})["ref"].(string)
	computer := s.readyAgents(t, "SVA")
	s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
	run := computer.claim(t)
	ws := siteWorkspaceID(t, st)
	f := core.File{ID: id.New(), WorkspaceID: ws, Name: "late.txt", ContentType: "text/plain", Size: 4, Received: 4, State: core.FileUploading,
		Parts: []string{ws + "/gone"}, UploadedBy: alpha, CreatedAt: time.Now().UnixMilli()}
	f.StorageKey = ws + "/" + f.ID
	if err := st.In(ws).Insert(context.Background(), f); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	held := st.faults.arm(fault{op: "get", table: "files", times: 1, hold: release,
		match: func(_ map[string]any, where []store.Cond) bool { return whereHas(where, "id", f.ID) }})
	answered := make(chan int, 1)
	go func() {
		req, _ := http.NewRequest(http.MethodPatch, s.url+w+"/files/"+f.ID+"?offset=4", nil)
		req.Header.Set("Authorization", "Bearer "+run.Claim.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			answered <- 0
			return
		}
		resp.Body.Close()
		answered <- resp.StatusCode
	}()
	eventually(t, "the request to be under way", func() bool { return held() == 1 })
	computer.end(t, run, engine.RunEnd{State: core.RunFailed, Reason: core.RunProgramError})
	close(release)
	if status := <-answered; status != 403 {
		t.Fatalf("a request of a run that ended, finishing an upload, answered %d", status)
	}
	var after core.File
	if err := st.In(ws).Get(context.Background(), &after, store.Eq("id", f.ID)); err != nil || after.Received != 4 || after.StorageKey != f.StorageKey {
		t.Fatalf("the upload after a run that ended sent on: %+v %v", after, err)
	}
}

// TestARunReachesNoChatButItsOwn: a run's token sees and writes in its own
// run's chat alone. The owner's run on a task finds the owner's chat with
// @alpha in no row of the starting copy and no event of the feed, cannot
// write in it, and is refused it in the words of a chat that is not there.
func TestARunReachesNoChatButItsOwn(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	s := f.s
	s.change(t, s.owner, "", "decision.open", M{"chat": f.chat, "question": "Which arena?", "ask": "@alpha", "options": []M{{"label": "Old"}, {"label": "New"}}})
	s.change(t, s.owner, "", "watch.set", M{"type": "chat", "subject": f.chat, "watching": true})
	var copied map[string]json.RawMessage
	s.call(t, s.owner, "", "GET", w+"/bootstrap", nil, 200, &copied)
	if !strings.Contains(string(copied["chats"]), `"key":"`+f.chat+`"`) || !strings.Contains(string(copied["decisions"]), "Which arena?") ||
		!strings.Contains(string(copied["watchers"]), `"chat"`) {
		t.Fatalf("the owner's own copy: chats %s, watchers %s", copied["chats"], copied["watchers"])
	}
	copied = nil
	s.call(t, nil, f.ownerToken, "GET", w+"/bootstrap", nil, 200, &copied)
	if strings.Contains(string(copied["chats"]), `"key":"`+f.chat+`"`) || strings.Contains(string(copied["decisions"]), "Which arena?") ||
		strings.Contains(string(copied["watchers"]), `"chat"`) {
		t.Errorf("a run's copy shows another chat: chats %s, watchers %s", copied["chats"], copied["watchers"])
	}
	var feed struct {
		Events []core.Event `json:"events"`
	}
	s.call(t, nil, f.ownerToken, "GET", w+"/events?after=0&limit=1000", nil, 200, &feed)
	for _, ev := range feed.Events {
		if ev.ScopeType == core.ThreadChat {
			t.Errorf("a run's feed has an event of another chat: %s %s", ev.Type, ev.ScopeID)
		}
	}
	refusal := func(token, chat string) (int, string) {
		t.Helper()
		var out struct {
			Error struct{ Code, Field, Message string }
		}
		status, raw := s.post(t, token, w+"/changes", M{"id": id.New(), "type": "message.create", "args": M{"chat": chat, "body": "hello"}})
		json.Unmarshal([]byte(raw), &out)
		return status, out.Error.Field + ": " + strings.Replace(out.Error.Message, chat, "C-?", 1)
	}
	if status, said := refusal(f.ownerToken, f.chat); status != 404 {
		t.Errorf("a run wrote in another chat: %d %s", status, said)
	} else if _, missing := refusal(f.ownerToken, "C-999"); said != missing {
		t.Errorf("another chat is refused as %q, a missing one as %q", said, missing)
	}
}
