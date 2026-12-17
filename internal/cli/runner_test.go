package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	agentrunner "github.com/agrigoryan/quadit/internal/runner"
)

// computerServer is a server with a person's routes for computers and a
// computer's own, as far as the runner commands use them.
type computerServer struct {
	url string

	mu       sync.Mutex
	requests []string
	bodies   map[string]map[string]any
	removed  bool
	paused   bool
	// slow makes the calls that set up take a while, as a far server's do.
	slow time.Duration
	// onFolder, when set, runs as a folder is set, before the answer.
	onFolder func()
	// removal, when set, is how the computer's removal of itself is
	// answered: a status, its body a refusal's (garbled: not JSON).
	removal int
	garbled bool
}

const (
	personToken   = "qd_person"
	computerToken = "qrunner_computer"
)

func newComputerServer(t *testing.T) *computerServer {
	t.Helper()
	s := &computerServer{bodies: map[string]map[string]any{}}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

// set changes the server as it answers.
func (s *computerServer) set(change func(*computerServer)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(s)
}

func (s *computerServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	route := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v1/w/-")
	if r.Method != http.MethodGet {
		time.Sleep(s.slowness())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	s.requests = append(s.requests, route+" as "+map[string]string{personToken: "person", computerToken: "computer"}[auth])
	s.bodies[route] = body
	w.Header().Set("Content-Type", "application/json")
	answer := func(status int, v any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	computer := map[string]any{"id": "0199cccc-0000-7000-8000-000000000001", "name": "Test Mac", "parallel": 2, "paused": s.paused, "online": true,
		"folders": []any{map[string]any{"project_id": "0199bbbb-0000-7000-8000-000000000001", "project_key": "SVA", "label": "~/elsewhere"}}}
	switch {
	case s.removed && auth == computerToken:
		answer(401, map[string]any{"error": map[string]any{"code": "unauthorized", "reason": "computer_gone", "message": "this computer was removed"}})
	case route == "GET /me" && auth == personToken:
		answer(200, map[string]any{"handle": "bea", "kind": "human", "workspace": acme})
	case route == "POST /runners" && auth == personToken:
		answer(201, map[string]any{"runner": computer, "token": computerToken})
	case route == "GET /runners" && auth == personToken:
		list := []any{computer}
		if s.removed {
			list = nil
		}
		answer(200, map[string]any{"runners": list})
	case strings.HasPrefix(route, "PATCH /runners/") && auth == personToken:
		s.paused = body["paused"] == true
		answer(200, map[string]any{"runner": computer})
	case route == "DELETE /runner" && auth == computerToken && s.garbled:
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "<html>a proxy's page</html>")
	case route == "DELETE /runner" && auth == computerToken && s.removal != 0:
		answer(s.removal, map[string]any{"error": map[string]any{"code": "forbidden", "message": "not this one"}})
	case route == "DELETE /runner" && auth == computerToken:
		s.removed = true
		answer(200, map[string]any{"ok": true})
	case strings.HasPrefix(route, "DELETE /runners/") && auth == personToken:
		s.removed = true
		answer(200, map[string]any{"ok": true})
	case route == "PUT /runner" && auth == computerToken:
		answer(200, map[string]any{"runner": computer, "workspace": acme}) // as the real route answers
	case route == "PUT /runner/folders/sva" && auth == computerToken:
		if s.onFolder != nil {
			s.onFolder()
		}
		answer(200, map[string]any{"folder": map[string]any{"project_id": "0199bbbb-0000-7000-8000-000000000001", "project_key": "SVA", "label": body["label"], "mode": "in_place"}})
	case route == "PUT /runner/folders/gam" && auth == computerToken:
		answer(200, map[string]any{"folder": map[string]any{"project_id": "0199bbbb-0000-7000-8000-000000000002", "project_key": "GAM", "label": body["label"], "mode": "in_place"}})
	case route == "DELETE /runner/folders/0199bbbb-0000-7000-8000-000000000001" && auth == computerToken:
		answer(200, map[string]any{"ok": true})
	default:
		answer(404, map[string]any{"error": map[string]any{"code": "not_found", "message": route + " is not here"}})
	}
}

func (s *computerServer) slowness() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.slow
}

func (s *computerServer) sent() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

func (s *computerServer) body(route string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bodies[route]
}

// quadit runs the command, giving its exit code and what it printed.
func quadit(args ...string) (int, string) {
	var out bytes.Buffer
	code := Run(args, &out, &out)
	return code, out.String()
}

func TestAComputerIsSetUpByItsFirstFolderAndForgotten(t *testing.T) {
	w := newToolWorld(t)
	srv := newComputerServer(t)
	writeJSON(t, w.base, map[string]string{"url": srv.url, "token": personToken})
	home := filepath.Dir(w.work)
	game := filepath.Join(w.work, "game")
	if err := os.MkdirAll(game, 0o700); err != nil {
		t.Fatal(err)
	}
	var added bytes.Buffer
	rc := &runnerCommand{ctx: t.Context(), dir: testRunnerDir(t), out: &added}
	if err := rc.addWith(folderRules{home: home}, adding{project: "sva", folder: game}); err != nil {
		t.Fatal(err)
	}
	// Its registration taken, never passed over: what it says when it is
	// not ("it registers when it serves") is not said.
	if strings.Contains(added.String(), "registers when it serves") || !strings.Contains(added.String(), "this computer is now Test Mac in Acme") {
		t.Fatalf("add said: %s", added.String())
	}
	if got, want := srv.sent(), []string{"GET /me as person", "POST /runners as person", "PUT /runner as computer", "PUT /runner/folders/sva as computer"}; !slices.Equal(got, want) {
		t.Fatalf("sent %v, want %v", got, want)
	}
	if b := srv.body("PUT /runner/folders/sva"); b["label"] != filepath.Join("~", "work", "game") || b["mode"] != "in_place" {
		t.Fatalf("the folder sent: %v", b)
	}
	if b := srv.body("PUT /runner"); len(b["machine_id"].(string)) != 16 || b["programs"] == nil {
		t.Fatalf("the registration: %v", b)
	}
	setup, err := agentrunner.ReadSetup(testRunnerDir(t))
	if err != nil {
		t.Fatal(err)
	}
	if setup.Token != computerToken || setup.Workspace.ID != acme.ID || setup.Server != srv.url ||
		len(setup.Folders) != 1 || setup.Folders[0].Project != "SVA" || setup.Folders[0].Path != game ||
		setup.Folders[0].ProjectID != "0199bbbb-0000-7000-8000-000000000001" || setup.Folders[0].Identity == "" {
		t.Fatalf("the setup %+v", setup)
	}
	if st, err := os.Stat(filepath.Join(testRunnerDir(t), "runner.json")); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("the setup file: %v, %v", st, err)
	}

	code, out := quadit("runner", "status")
	for _, want := range []string{"Test Mac, in Acme", "online, taking work, 2 runs at once", "no runner serves it now", "SVA", "runs open  none",
		"(the server has ~/elsewhere: runs there fail to start until quadit runner add SVA sets it again)"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Fatalf("status (exit %d) does not say %q:\n%s", code, want, out)
		}
	}
	if strings.Contains(out, computerToken) {
		t.Fatalf("status shows the computer's token:\n%s", out)
	}
	if code, out := quadit("runner", "pause"); code != 0 || !strings.Contains(out, "paused") || srv.body("PATCH /runners/0199cccc-0000-7000-8000-000000000001")["paused"] != true {
		t.Fatalf("pause (exit %d): %s", code, out)
	}

	held, err := agentrunner.HoldServe(testRunnerDir(t))
	if err != nil {
		t.Fatal(err)
	}
	if code, out := quadit("runner", "serve"); code != exitAnotherServes || !strings.Contains(out, "another quadit runner serves this computer") {
		t.Fatalf("a second serve (exit %d): %s", code, out)
	}
	if code, out := quadit("runner", "forget"); code != exitAnotherServes || !strings.Contains(out, "another") {
		t.Fatalf("forget while served (exit %d): %s", code, out)
	}
	// join neither: the runner serving holds the setup it would change.
	var said bytes.Buffer
	given := strings.NewReader(`{"computer":"0199cccc-0000-7000-8000-000000000001","name":"Test Mac","token":"qd_abcdefgh_0123456789abcdefghij0123456789abcdefghij"}`)
	sentBefore := len(srv.sent())
	if code := runnerCmd(context.Background(), []string{"join", srv.url, "--workspace", "acme"}, switches{}, given, &said, &said); code != exitAnotherServes ||
		!strings.Contains(said.String(), "stop it first") || len(srv.sent()) != sentBefore {
		t.Fatalf("join while served (exit %d): %s\n%v", code, said.String(), srv.sent()[sentBefore:])
	}
	held.Close()

	// Removed by the project's id on both sides: a key renamed and reused
	// cannot make them two projects.
	if code, out := quadit("runner", "remove", "sva"); code != 0 || !strings.Contains(out, "no folder for SVA") ||
		!slices.Contains(srv.sent(), "DELETE /runner/folders/0199bbbb-0000-7000-8000-000000000001 as computer") {
		t.Fatalf("remove (exit %d): %s\n%v", code, out, srv.sent())
	}
	// A key this computer does not know removes nothing, on the server
	// neither.
	before := len(srv.sent())
	if code, out := quadit("runner", "remove", "gam"); code != 1 || !strings.Contains(out, "nothing was removed") || len(srv.sent()) != before {
		t.Fatalf("remove of an unknown key (exit %d): %s\n%v", code, out, srv.sent()[before:])
	}
	// A folder kept closed, with no run's files left: not forgotten
	// without --force.
	stuck := filepath.Join(testRunnerDir(t), "locks", "dev-1.stuck")
	if err := os.MkdirAll(filepath.Dir(stuck), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stuck, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := quadit("runner", "forget"); code != 1 || !strings.Contains(out, "--force forgets it") {
		t.Fatalf("forget with a folder kept closed (exit %d): %s", code, out)
	}
	if err := os.Remove(stuck); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(testRunnerDir(t), "runs", "0199dddd-0000-7000-8000-000000000001_0199dddd-0000-7000-8000-000000000002"), 0o700); err != nil {
		t.Fatal(err)
	}
	if code, out := quadit("runner", "forget"); code != 1 || !strings.Contains(out, "1 runs are open") {
		t.Fatalf("forget with a run open (exit %d): %s", code, out)
	}
	// A record that cannot be read: whether its program runs cannot be
	// told, so nothing is forgotten.
	record := filepath.Join(testRunnerDir(t), "runs", "0199dddd-0000-7000-8000-000000000001_0199dddd-0000-7000-8000-000000000002", "record.json")
	if err := os.WriteFile(record, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := quadit("runner", "forget", "--force"); code != 1 || !strings.Contains(out, "nothing was forgotten") || !strings.Contains(out, "cannot be told") {
		t.Fatalf("forget --force with a record unreadable (exit %d): %s", code, out)
	}
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if code, out := quadit("runner", "forget", "--force"); code != 0 || !strings.Contains(out, "forgotten here") {
		t.Fatalf("forget --force (exit %d): %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(testRunnerDir(t), "runner.json")); !os.IsNotExist(err) {
		t.Fatalf("the setup is still there: %v", err)
	}
	if code, out := quadit("runner", "status"); code != 1 || !strings.Contains(out, "not set up") {
		t.Fatalf("status once forgotten (exit %d): %s", code, out)
	}
}

func TestStatusSaysAComputerRemovedOnTheServer(t *testing.T) {
	w := newToolWorld(t)
	srv := newComputerServer(t)
	writeJSON(t, w.base, map[string]string{"url": srv.url, "token": personToken})
	srv.removed = true
	if err := agentrunner.WriteSetup(testRunnerDir(t), agentrunner.Setup{Server: srv.url, Workspace: agentrunner.SetupWorkspace{ID: acme.ID, Name: "Acme"},
		Computer: "0199cccc-0000-7000-8000-000000000001", Name: "Test Mac", MachineID: "3f9c0a7d5e21b864", Token: computerToken,
		Folders: []agentrunner.LocalFolder{{ProjectID: "0199bbbb-0000-7000-8000-000000000001", Project: "SVA", Path: w.work, Label: "~/work", Identity: "x"}}}); err != nil {
		t.Fatal(err)
	}
	if code, out := quadit("runner", "status"); code != 0 || !strings.Contains(out, "no longer set up on the server") {
		t.Fatalf("status (exit %d): %s", code, out)
	}
	if code, out := quadit("runner", "remove", "SVA"); code != 1 || !strings.Contains(out, "no longer set up on the server") {
		t.Fatalf("remove (exit %d): %s", code, out)
	}
}

func TestAClosedRunIsShownAndClearedOnceThePersonLooked(t *testing.T) {
	w := newToolWorld(t)
	srv := newComputerServer(t)
	writeJSON(t, w.base, map[string]string{"url": srv.url, "token": personToken})
	if err := agentrunner.WriteSetup(testRunnerDir(t), agentrunner.Setup{Server: srv.url, Workspace: agentrunner.SetupWorkspace{ID: acme.ID, Name: "Acme"},
		Computer: "0199cccc-0000-7000-8000-000000000001", Name: "Test Mac", MachineID: "3f9c0a7d5e21b864", Token: computerToken}); err != nil {
		t.Fatal(err)
	}
	const run = "0199dddd-0000-7000-8000-000000000001"
	files := filepath.Join(testRunnerDir(t), "runs", run+"_0199dddd-0000-7000-8000-000000000002")
	if err := os.MkdirAll(files, 0o700); err != nil {
		t.Fatal(err)
	}
	writeJSON(t, filepath.Join(files, "record.json"), map[string]any{"format": 1, "machine": "3f9c0a7d5e21b864", "run": run,
		"claim": "0199dddd-0000-7000-8000-000000000002", "task": "SVA-12", "label": "~/sva", "pid": 1, "start": "x"})
	writeJSON(t, filepath.Join(files, "closed"), map[string]any{"run": run, "reason": "whether its program (pid 1) still runs cannot be told"})
	code, out := quadit("runner", "status")
	if code != 0 || !strings.Contains(out, run+" (SVA-12 ~/sva): closed: whether its program (pid 1) still runs cannot be told") ||
		!strings.Contains(out, "quadit runner clear "+run) {
		t.Fatalf("status (exit %d): %s", code, out)
	}
	if code, out := quadit("runner", "clear", "0199dddd-0000-7000-8000-00000000000f"); code != 1 || !strings.Contains(out, "no run") {
		t.Fatalf("clear of no run (exit %d): %s", code, out)
	}
	if code, out := quadit("runner", "clear", run); code != 0 || !strings.Contains(out, "cleared") {
		t.Fatalf("clear (exit %d): %s", code, out)
	}
	if code, out := quadit("runner", "status"); code != 0 || !strings.Contains(out, "runs open  none") {
		t.Fatalf("status once cleared (exit %d): %s", code, out)
	}
}

// The folder kept is the one the rules approved: one swapped for another
// while it is added is not saved.
func TestAFolderSwappedWhileItIsAddedIsNotSaved(t *testing.T) {
	w := newToolWorld(t)
	srv := newComputerServer(t)
	writeJSON(t, w.base, map[string]string{"url": srv.url, "token": personToken})
	game := filepath.Join(w.work, "game")
	if err := os.MkdirAll(game, 0o700); err != nil {
		t.Fatal(err)
	}
	srv.onFolder = func() {
		if err := os.Rename(game, game+"-old"); err != nil {
			t.Error(err)
		}
		if err := os.Mkdir(game, 0o700); err != nil {
			t.Error(err)
		}
	}
	rc := &runnerCommand{ctx: t.Context(), dir: testRunnerDir(t), out: io.Discard}
	if err := rc.addWith(folderRules{home: filepath.Dir(w.work)}, adding{project: "sva", folder: game}); err == nil || !strings.Contains(err.Error(), "changed while it was added") {
		t.Fatalf("a folder swapped: %v", err)
	}
	if setup, err := agentrunner.ReadSetup(testRunnerDir(t)); err != nil || len(setup.Folders) != 0 {
		t.Fatalf("the setup %+v, %v", setup, err)
	}
}

func TestTwoFirstAddsMakeOneComputerAndKeepBothFolders(t *testing.T) {
	w := newToolWorld(t)
	srv := newComputerServer(t)
	srv.slow = 100 * time.Millisecond
	writeJSON(t, w.base, map[string]string{"url": srv.url, "token": personToken})
	home := filepath.Dir(w.work)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	dir := testRunnerDir(t)
	for i, project := range []string{"sva", "gam"} {
		folder := filepath.Join(w.work, project)
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			rc := &runnerCommand{ctx: t.Context(), dir: dir, out: io.Discard}
			errs[i] = rc.addWith(folderRules{home: home}, adding{project: project, folder: folder})
		})
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatal(errs)
	}
	made := slices.DeleteFunc(srv.sent(), func(r string) bool { return r != "POST /runners as person" })
	setup, err := agentrunner.ReadSetup(testRunnerDir(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(made) != 1 || len(setup.Folders) != 2 {
		t.Fatalf("%d computers made, %d folders kept: %+v", len(made), len(setup.Folders), setup.Folders)
	}
}

func TestARunnerCommandThatChangesSomethingRefusesADryRun(t *testing.T) {
	w := newToolWorld(t)
	writeJSON(t, w.base, map[string]string{"url": "http://127.0.0.1:1", "token": personToken})
	for _, args := range [][]string{{"runner", "serve"}, {"runner", "add", "SVA", "."}, {"runner", "remove", "SVA"}, {"runner", "pause"},
		{"runner", "resume"}, {"runner", "clear", "0199dddd-0000-7000-8000-000000000001"}, {"runner", "forget"}} {
		if code, out := quadit(append([]string{"--dry-run"}, args...)...); code != 2 || !strings.Contains(out, "--dry-run") {
			t.Fatalf("quadit --dry-run %v (exit %d): %s", args, code, out)
		}
	}
	if _, err := os.Stat(testRunnerDir(t)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the runner's folder: %v", err)
	}
}

func TestTheRunnersLimitsAreSaidInItsHelpAndAtTheFirstAdd(t *testing.T) {
	w := newToolWorld(t)
	srv := newComputerServer(t)
	writeJSON(t, w.base, map[string]string{"url": srv.url, "token": personToken})
	_, help := quadit("help", "runner")
	game := filepath.Join(w.work, "game")
	if err := os.MkdirAll(game, 0o700); err != nil {
		t.Fatal(err)
	}
	var first, second strings.Builder
	for _, out := range []*strings.Builder{&first, &second} {
		rc := &runnerCommand{ctx: t.Context(), dir: testRunnerDir(t), out: out}
		if err := rc.addWith(folderRules{home: filepath.Dir(w.work)}, adding{project: "sva", folder: game}); err != nil {
			t.Fatal(err)
		}
	}
	for _, said := range []string{help, first.String()} {
		if !strings.Contains(said, "your own rights") || !strings.Contains(said, "folders you trust") || !strings.Contains(said, "can outlive a stop") {
			t.Fatalf("the limits are not said:\n%s", said)
		}
	}
	if strings.Contains(second.String(), "your own rights") || !strings.Contains(help, "clear RUN") {
		t.Fatalf("said again, or clear not in the help:\n%s\n%s", second.String(), help)
	}
}

func TestNothingOfThePersonsOwnRunsInsideARun(t *testing.T) {
	for _, inside := range []map[string]string{
		{"QUADIT_RUN": "0199dddd-0000-7000-8000-000000000001"},
		{"QUADIT_RUN": "0199dddd-0000-7000-8000-000000000001", "QUADIT_URL": "https://quadit.test", "QUADIT_TOKEN": "qrun_x"},
	} {
		w := newToolWorld(t)
		for k, v := range inside {
			t.Setenv(k, v)
		}
		for _, args := range [][]string{{"login", "https://quadit.test", "qt_x"}, {"logout"}, {"use", "acme"}, {"runner", "add", "SVA", "."},
			{"runner", "serve"}, {"runner", "status"}, {"runner", "forget", "--force"}, {"skill", "install"}} {
			if code, out := quadit(args...); code != 2 || !strings.Contains(out, "not available inside a run") {
				t.Fatalf("quadit %v inside a run (exit %d): %s", args, code, out)
			}
		}
		if entries, err := os.ReadDir(w.dir); err != nil || len(entries) != 0 {
			t.Fatalf("files written: %v %v", entries, err)
		}
	}
}

// quadit runner merge is the one runner command made for inside a run, a
// chat's; outside one, or without the runner's folder Quadit gives the
// run, it refuses and changes nothing.
func TestRunnerMergeWorksOnlyInsideAChatsRun(t *testing.T) {
	w := newToolWorld(t)
	if code, out := quadit("runner", "merge", "SVA-1"); code != 1 || !strings.Contains(out, "refused: it works only inside a chat's run") {
		t.Fatalf("outside a run (exit %d): %s", code, out)
	}
	t.Setenv("QUADIT_RUN", "0199dddd-0000-7000-8000-000000000001")
	for _, args := range [][]string{{"runner", "merge"}, {"runner", "merge", "SVA-1", "--force"}, {"runner", "merge", "SVA-1", "SVA-2"}} {
		if code, out := quadit(args...); code != 2 || !strings.Contains(out, "usage: quadit runner merge KEY [--ask]") {
			t.Fatalf("%v (exit %d): %s", args, code, out)
		}
	}
	t.Setenv("QUADIT_RUNNER_DIR", "relative")
	if code, out := quadit("runner", "merge", "SVA-1", "--ask"); code != 1 || !strings.Contains(out, "refused") || strings.Contains(out, "not available inside a run") {
		t.Fatalf("inside a run, no runner's folder (exit %d): %s", code, out)
	}
	t.Setenv("QUADIT_RUNNER_DIR", w.dir)
	t.Setenv("QUADIT_URL", "https://quadit.test")
	t.Setenv("QUADIT_TOKEN", "qrun_x")
	if code, out := quadit("runner", "merge", "SVA-1"); code != 1 || !strings.Contains(out, "refused: this computer's setup cannot be read") || !strings.Contains(out, "nothing was changed") {
		t.Fatalf("inside a run, no setup (exit %d): %s", code, out)
	}
	if entries, err := os.ReadDir(w.dir); err != nil || len(entries) != 0 {
		t.Fatalf("files written: %v %v", entries, err)
	}
}

func TestRunnerCommandsSayHowTheyAreUsed(t *testing.T) {
	newToolWorld(t)
	for _, args := range [][]string{{"runner"}, {"runner", "add", "SVA"}, {"runner", "serve", "--nam"}, {"runner", "forget", "--now"}} {
		if code, out := quadit(args...); code != 2 || !strings.Contains(out, "usage: quadit runner") {
			t.Fatalf("%v (exit %d): %s", args, code, out)
		}
	}
	if code, out := quadit("runner", "status"); code != 1 || !strings.Contains(out, "not set up to run agents") {
		t.Fatalf("status (exit %d): %s", code, out)
	}
}

func TestWithNoFolderForItsSettingsNothingIsWrittenHere(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows finds the folder in AppData")
	}
	newToolWorld(t)
	srv := newComputerServer(t)
	t.Setenv("QUADIT_CONFIG", "")
	t.Setenv("HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	for _, args := range [][]string{{"runner", "status"}, {"runner", "add", "SVA", "."}, {"login", srv.url, personToken}, {"login", "--path"}} {
		if code, out := quadit(args...); code == 0 || !strings.Contains(out, "no folder to keep") {
			t.Fatalf("quadit %v (exit %d): %s", args, code, out)
		}
	}
	if entries, _ := os.ReadDir("."); len(entries) != 0 {
		t.Fatalf("written here: %v", entries)
	}
}

// testRunnerDir is the runner's folder of the test's world.
func testRunnerDir(t *testing.T) string {
	t.Helper()
	dir, err := runnerDir()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestInsideARunNoSavedLoginIsEverRead(t *testing.T) {
	w := newToolWorld(t)
	saved := newWorkspaceServer(t, acme, "qt_saved")
	w.login(w.base, saved)
	t.Setenv("QUADIT_RUN", "0199dddd-0000-7000-8000-000000000001")
	for _, missing := range []string{"QUADIT_TOKEN", "QUADIT_URL"} {
		t.Setenv("QUADIT_URL", saved.url)
		t.Setenv("QUADIT_TOKEN", "qrun_x")
		t.Setenv(missing, "")
		if code, out := quadit("me"); code != 2 || !strings.Contains(out, "QUADIT_URL and QUADIT_TOKEN") || !strings.Contains(out, missing+" is not set") {
			t.Fatalf("without %s (exit %d): %s", missing, code, out)
		}
	}
	if got := saved.sent(); len(got) != 0 {
		t.Fatalf("the saved login was used: %v", got)
	}
}

func TestAPersonsShellWithALoginInItsEnvironmentKeepsEveryCommand(t *testing.T) {
	newToolWorld(t)
	t.Setenv("QUADIT_URL", "https://quadit.test")
	t.Setenv("QUADIT_TOKEN", "qt_person")
	for _, args := range [][]string{{"runner", "status"}, {"logout"}, {"use"}} {
		if _, out := quadit(args...); strings.Contains(out, "inside a run") {
			t.Fatalf("quadit %v in a person's shell: %s", args, out)
		}
	}
}

func TestTheRunnersSettingsMustBeOfAnAbsolutePath(t *testing.T) {
	newToolWorld(t)
	t.Setenv("QUADIT_CONFIG", filepath.Join("quadit", "config.json"))
	if code, out := quadit("runner", "status"); code != 1 || !strings.Contains(out, "absolute") {
		t.Fatalf("status (exit %d): %s", code, out)
	}
}

// pause and resume act with the person's login only when it is of the
// computer's very server and workspace: a login of another install never
// acts for this computer.
func TestPauseActsOnlyWithALoginOfTheComputersServerAndWorkspace(t *testing.T) {
	w := newToolWorld(t)
	srv := newComputerServer(t)
	writeJSON(t, w.base, map[string]string{"url": srv.url, "token": personToken})
	setup := agentrunner.Setup{Server: "https://elsewhere.example", Workspace: agentrunner.SetupWorkspace{ID: acme.ID, Name: "Acme"},
		Computer: "0199cccc-0000-7000-8000-000000000001", Name: "Test Mac", MachineID: "3f9c0a7d5e21b864", Token: computerToken}
	if err := agentrunner.WriteSetup(testRunnerDir(t), setup); err != nil {
		t.Fatal(err)
	}
	if code, out := quadit("runner", "pause"); code != 1 || !strings.Contains(out, "this computer is set up on elsewhere.example") ||
		slices.ContainsFunc(srv.sent(), func(s string) bool { return strings.HasPrefix(s, "PATCH") }) {
		t.Fatalf("pause with a login of another server (exit %d): %s\n%v", code, out, srv.sent())
	}
	setup.Server, setup.Workspace = srv.url, agentrunner.SetupWorkspace{ID: "0199eeee-0000-7000-8000-000000000001", Name: "Other"}
	if err := agentrunner.WriteSetup(testRunnerDir(t), setup); err != nil {
		t.Fatal(err)
	}
	if code, out := quadit("runner", "pause"); code != 1 || !strings.Contains(out, "0199eeee-0000-7000-8000-000000000001") ||
		slices.ContainsFunc(srv.sent(), func(s string) bool { return strings.HasPrefix(s, "PATCH") }) {
		t.Fatalf("pause with a login of another workspace (exit %d): %s\n%v", code, out, srv.sent())
	}
	setup.Workspace = agentrunner.SetupWorkspace{ID: acme.ID, Name: "Acme"}
	if err := agentrunner.WriteSetup(testRunnerDir(t), setup); err != nil {
		t.Fatal(err)
	}
	if code, out := quadit("runner", "pause"); code != 0 || !strings.Contains(out, "paused") {
		t.Fatalf("pause (exit %d): %s", code, out)
	}
}

// A rejoin keeps its workspace: a workspace made again under the same
// slug is another one, and the setup is not moved to it.
func TestJoinAgainRefusesAnotherWorkspaceUnderTheSameSlug(t *testing.T) {
	newToolWorld(t)
	const computer = "0199cccc-0000-7000-8000-000000000001"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/api/v1/w/acme/runner" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"runner": map[string]any{"id": computer, "name": "Test Mac"},
			"workspace": map[string]string{"id": "0199ffff-0000-7000-8000-000000000002", "slug": "acme", "name": "Acme"}})
	}))
	t.Cleanup(srv.Close)
	before := agentrunner.Setup{Server: srv.URL, Workspace: agentrunner.SetupWorkspace{ID: acme.ID, Slug: "acme", Name: "Acme"},
		Computer: computer, Name: "Test Mac", MachineID: "3f9c0a7d5e21b864", Token: computerToken}
	if err := agentrunner.WriteSetup(testRunnerDir(t), before); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	const token = "qd_abcdefgh_0123456789abcdefghij0123456789abcdefghij"
	in := strings.NewReader(`{"computer":"` + computer + `","name":"Test Mac","token":"` + token + `"}`)
	if code := runnerCmd(context.Background(), []string{"join", srv.URL, "--workspace", "acme"}, switches{}, in, &out, &out); code != 1 || !strings.Contains(out.String(), "another workspace") {
		t.Fatalf("join again in another workspace (exit %d): %s", code, out.String())
	}
	if after, err := agentrunner.ReadSetup(testRunnerDir(t)); err != nil || after.Workspace != before.Workspace {
		t.Fatalf("the setup changed: %+v %v", after, err)
	}
}

// The stop is listened for from the start: standard input ended while
// serve still waits to set the computer up ends it then, with nothing
// made.
func TestServeStopsWhileItWaitsToSetTheComputerUp(t *testing.T) {
	w := newToolWorld(t)
	srv := newComputerServer(t)
	writeJSON(t, w.base, map[string]string{"url": srv.url, "token": personToken})
	if err := os.MkdirAll(testRunnerDir(t), 0o700); err != nil {
		t.Fatal(err)
	}
	held, err := agentrunner.HoldSetup(testRunnerDir(t))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	done := make(chan int, 1)
	var said bytes.Buffer
	go func() {
		done <- runnerCmd(context.Background(), []string{"serve", "--stop-on-stdin-close"}, switches{}, strings.NewReader(""), &said, &said)
	}()
	select {
	case code := <-done:
		if code != 0 || len(srv.sent()) != 0 {
			t.Fatalf("serve stopped while it waited (exit %d): %s\n%v", code, said.String(), srv.sent())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("serve did not stop while it waited for the setup")
	}
}

// A setup without what it must have (here, its token) is no setup: every
// command says so (exit 1, a sentence), and forget --local removes it.
func TestASetupNotWholeIsAnErrorThatForgetLocalRemoves(t *testing.T) {
	newToolWorld(t)
	for _, raw := range []string{"{}\n", "null\n", `{"server":"https://q.example","workspace":{"id":"w1"},"computer":"c1","machine_id":"3f9c0a7d5e21b864"}` + "\n"} {
		if err := os.MkdirAll(testRunnerDir(t), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(testRunnerDir(t), "runner.json"), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"runner", "status"}, {"runner", "status", "--json"}, {"runner", "serve"}, {"runner", "forget"}} {
			if code, out := quadit(args...); code != 1 || !strings.Contains(out, "not whole") || !strings.Contains(out, "forget --local") {
				t.Fatalf("%v with the setup %q (exit %d): %s", args, raw, code, out)
			}
		}
		if code, out := quadit("runner", "forget", "--local"); code != 0 || !strings.Contains(out, "forgotten here") {
			t.Fatalf("forget --local with the setup %q (exit %d): %s", raw, code, out)
		}
		if _, err := os.Stat(filepath.Join(testRunnerDir(t), "runner.json")); !os.IsNotExist(err) {
			t.Fatalf("the setup %q is still there: %v", raw, err)
		}
	}
}

// --computer ID: a command acts only on a computer set up as that one,
// and never makes a setup, a person's login there or not. serve exits 4
// otherwise, the others 1.
func TestACommandForAComputerActsOnlyOnThatOne(t *testing.T) {
	w := newToolWorld(t)
	srv := newComputerServer(t)
	writeJSON(t, w.base, map[string]string{"url": srv.url, "token": personToken}) // a login, which must not be used to make one
	const mine, other = "0199cccc-0000-7000-8000-000000000001", "0199cccc-0000-7000-8000-000000000009"
	game := filepath.Join(w.work, "game")
	if err := os.MkdirAll(game, 0o700); err != nil {
		t.Fatal(err)
	}
	savedRules := runnerFolderRules
	runnerFolderRules = func() (folderRules, error) { return folderRules{home: filepath.Dir(w.work)}, nil } // the test's folders are in the system's temporary folder
	t.Cleanup(func() { runnerFolderRules = savedRules })
	commands := [][]string{{"serve"}, {"add", "SVA", game}, {"remove", "SVA"}, {"forget"}, {"status"}, {"status", "--json"}, {"clear", "0199dddd-0000-7000-8000-000000000001"}, {"pause"}}
	refused := func(why string) {
		t.Helper()
		for _, args := range commands {
			code, out := quadit(append([]string{"runner", "--computer", mine}, args...)...)
			want := 1
			if args[0] == "serve" {
				want = exitComputerGone
			}
			if code != want || !strings.Contains(out, "not set up as the computer given") || len(srv.sent()) != 0 {
				t.Fatalf("%v %s (exit %d): %s\n%v", args, why, code, out, srv.sent())
			}
		}
	}
	refused("with no setup")
	if _, err := os.Stat(filepath.Join(testRunnerDir(t), "runner.json")); !os.IsNotExist(err) {
		t.Fatalf("a setup was made: %v", err)
	}
	setup := agentrunner.Setup{Server: srv.url, Workspace: agentrunner.SetupWorkspace{ID: acme.ID, Name: "Acme"},
		Computer: other, Name: "Another Mac", MachineID: "3f9c0a7d5e21b864", Token: computerToken}
	if err := agentrunner.WriteSetup(testRunnerDir(t), setup); err != nil {
		t.Fatal(err)
	}
	refused("with another computer's setup")
	if now, err := agentrunner.ReadSetup(testRunnerDir(t)); err != nil || now.Computer != other {
		t.Fatalf("the setup changed: %+v %v", now, err)
	}
	setup.Computer = mine
	if err := agentrunner.WriteSetup(testRunnerDir(t), setup); err != nil {
		t.Fatal(err)
	}
	if code, out := quadit("runner", "--computer", mine, "status", "--json"); code != 0 || !strings.Contains(out, mine) {
		t.Fatalf("status --json of the computer given (exit %d): %s", code, out)
	}
	if code, out := quadit("runner", "--computer="+mine, "pause"); code != 0 || !strings.Contains(out, "paused") {
		t.Fatalf("pause of the computer given (exit %d): %s", code, out)
	}
	for _, args := range [][]string{{"runner", "--computer"}, {"runner", "--computer", "serve"}, {"runner", "--computer", mine}, {"runner", "--computer", mine, "join", srv.url, "--workspace", "acme"}} {
		if code, out := quadit(args...); code != 2 {
			t.Fatalf("%v (exit %d): %s", args, code, out)
		}
	}
}

// forget's exits, as the desktop app reads them: 5 when the server was
// not reached or its answer not read (only then does it offer --local),
// 1 when it refused, 0 removed; nothing is forgotten but on 0.
func TestForgetSaysTheServerNotReachedApart(t *testing.T) {
	newToolWorld(t)
	srv := newComputerServer(t)
	setup := agentrunner.Setup{Server: srv.url, Workspace: agentrunner.SetupWorkspace{ID: acme.ID, Name: "Acme"},
		Computer: "0199cccc-0000-7000-8000-000000000001", Name: "Test Mac", MachineID: "3f9c0a7d5e21b864", Token: computerToken}
	if err := agentrunner.WriteSetup(testRunnerDir(t), setup); err != nil {
		t.Fatal(err)
	}
	there := func() bool {
		_, err := os.Stat(filepath.Join(testRunnerDir(t), "runner.json"))
		return err == nil
	}
	srv.set(func(s *computerServer) { s.garbled = true })
	if code, out := quadit("runner", "forget"); code != exitNotReached || !strings.Contains(out, "forget --local") || !there() {
		t.Fatalf("forget with an answer not read (exit %d): %s", code, out)
	}
	srv.set(func(s *computerServer) { s.garbled, s.removal = false, 403 })
	if code, out := quadit("runner", "forget"); code != 1 || !strings.Contains(out, "refused") || !there() {
		t.Fatalf("forget refused (exit %d): %s", code, out)
	}
	srv.set(func(s *computerServer) { s.removal = 0 })
	if code, out := quadit("runner", "forget"); code != 0 || there() {
		t.Fatalf("forget (exit %d): %s", code, out)
	}
}
