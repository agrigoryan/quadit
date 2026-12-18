//go:build unix

package runner

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

func TestE2EServeStopsWhenItsStandardInputEndsAsOnSIGTERM(t *testing.T) {
	t.Parallel()
	e := newE2E(t, []string{"SVA"}, map[string]string{"builder": "claude"})
	e.play(working)
	e.computer("Test Mac", "3f9c0a7d5e21b864", "SVA")
	stdin, app := appPipe(t)
	cmd := e.serveCLIWith(e.settings("3f9c"), stdin, "--stop-on-stdin-close")
	key := e.rs.task("SVA", "Add hello to the readme")
	e.rs.assign(key, "builder")
	e.ready(1)
	e.rs.waitFor("the run working", func() bool { return e.rs.runOf(key).State == "running" })

	app.Close() // the app that started it is gone
	if exit := cmd.ended(t); exit != 0 {
		t.Fatalf("serve ended %d:\n%s", exit, cmd.out.String())
	}
	if run := e.rs.runOf(key); run.State != wire.StateFailed || run.Reason != wire.ReasonInterrupted {
		t.Fatalf("the run, as a stop leaves it: %+v", run)
	}
	if running(t, e.starts()) != 0 {
		t.Fatal("the program still runs")
	}
}

func TestE2EServeWithoutTheFlagNeverReadsItsStandardInput(t *testing.T) {
	t.Parallel()
	e := newE2E(t, []string{"SVA"}, map[string]string{"builder": "claude"})
	e.play(steps("Added hello to the readme."))
	e.computer("Test Mac", "3f9c0a7d5e21b864", "SVA")
	first := e.serveCLIWith(e.settings("3f9c"), nil) // its standard input at its end at once, as under nohup or launchd
	key := e.rs.task("SVA", "Add hello to the readme")
	e.rs.assign(key, "builder")
	e.rs.waitFor("the run done", func() bool { return e.rs.runOf(key).State == wire.StateDone })
	_ = first.cmd.Process.Signal(os.Interrupt)
	if exit := first.ended(t); exit != 0 {
		t.Fatalf("serve ended %d:\n%s", exit, first.out.String())
	}

	// Something written to it stays there, unread: serve does not read and
	// drop it either. The run is worked by this serve, the only one.
	stdin, app := appPipe(t)
	e.serveCLIWith(e.settings("3f9c"), stdin)
	const said = "not for serve\n"
	if _, err := app.WriteString(said); err != nil {
		t.Fatal(err)
	}
	e.play(steps("Added it again."))
	again := e.rs.task("SVA", "Add hello again")
	e.rs.assign(again, "builder")
	e.rs.waitFor("the second run done", func() bool { return e.rs.runOf(again).State == wire.StateDone })
	if err := stdin.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	n, err := stdin.Read(buf)
	if err != nil || string(buf[:n]) != said {
		t.Fatalf("what was written to serve's standard input: %q, %v (read by serve)", buf[:n], err)
	}
}

func TestE2EServeExits3WhileAnotherServesThisComputer(t *testing.T) {
	t.Parallel()
	e := newE2E(t, nil, nil)
	mac := e.computer("Test Mac", "3f9c0a7d5e21b864")
	held, err := HoldServe(mac.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	out, exit := e.quadit([]string{"QUADIT_CONFIG=" + e.settings("3f9c")}, "runner", "serve")
	if exit != 3 || !strings.Contains(out, "another quadit runner serves this computer") {
		t.Fatalf("serve (%d): %s", exit, out)
	}
}

func TestE2EServeExits4OnceTheServerRemovedTheComputer(t *testing.T) {
	t.Parallel()
	e := newE2E(t, nil, nil)
	mac := e.computer("Test Mac", "3f9c0a7d5e21b864")
	config := e.settings("3f9c")
	cmd := e.serveCLI(config, "Test Mac")
	e.rs.waitFor("the computer online", func() bool { return e.rs.online(mac.id) })
	e.rs.do(nil, e.rs.owner, "DELETE", ws+"/runners/"+mac.id, nil, 200, nil)
	if exit := cmd.ended(t); exit != 4 || !strings.Contains(cmd.out.String(), "no longer set up") {
		t.Fatalf("serve (%d):\n%s", exit, cmd.out.String())
	}
	// Started again, it says so at once.
	if out, exit := e.quadit([]string{"QUADIT_CONFIG=" + config}, "runner", "serve"); exit != 4 {
		t.Fatalf("serve again (%d): %s", exit, out)
	}
	if _, err := os.Stat(filepath.Join(mac.dir, "runner.json")); err != nil {
		t.Fatalf("the setup: %v", err)
	}
}

// online is whether the server holds the computer of id online.
func (rs *realServer) online(id string) bool {
	rs.t.Helper()
	var list struct {
		Runners []struct {
			ID     string
			Online bool
		}
	}
	rs.do(nil, rs.owner, "GET", ws+"/runners", nil, 200, &list)
	for _, r := range list.Runners {
		if r.ID == id {
			return r.Online
		}
	}
	return false
}

// joined is the computer quadit runner join is given on standard input.
func joined(computer, name, token string) string {
	return fmt.Sprintf(`{"computer":%q,"name":%q,"token":%q}`, computer, name, token)
}

// runnerDirOf is the runner's folder beside a settings file.
func runnerDirOf(config string) string { return filepath.Join(filepath.Dir(config), "runner") }

func TestE2EJoinSetsUpAComputerMadeForItWithNoLoginAndReplacesNoOtherSetup(t *testing.T) {
	t.Parallel()
	e := newE2E(t, nil, nil)
	desk, token := e.rs.computer("Desk")
	config := e.settings("desk")
	env := []string{"QUADIT_CONFIG=" + config}
	out, exit := e.quaditIn(joined(desk, "Desk", token), env, "runner", "join", e.rs.url, "--workspace", "games")
	if exit != 0 || !strings.Contains(out, "this computer is now Desk in Games") || strings.Contains(out, token) {
		t.Fatalf("join (%d): %s", exit, out)
	}
	s, err := ReadSetup(runnerDirOf(config))
	if err != nil || s.Server != e.rs.url || s.Workspace.Slug != "games" || s.Workspace.Name != "Games" || s.Workspace.ID != e.rs.workspaceID() ||
		s.Computer != desk || s.Name != "Desk" || s.Token != token || len(s.MachineID) != 16 {
		t.Fatalf("the setup: %+v, %v", s, err)
	}
	if !e.rs.online(desk) {
		t.Fatal("the computer did not register")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(config), "config.json")); !os.IsNotExist(err) {
		t.Fatalf("a login was written: %v", err)
	}

	// The same computer again is no error: its machine kept.
	if out, exit := e.quaditIn(joined(desk, "Desk", token), env, "runner", "join", e.rs.url, "--workspace=games"); exit != 0 {
		t.Fatalf("join again (%d): %s", exit, out)
	}
	if again, _ := ReadSetup(runnerDirOf(config)); again.MachineID != s.MachineID {
		t.Fatalf("joined again as another machine: %+v", again)
	}

	// Another computer over it is refused, and nothing changes.
	other, otherToken := e.rs.computer("Other")
	out, exit = e.quaditIn(joined(other, "Other", otherToken), env, "runner", "join", e.rs.url, "--workspace", "games")
	if exit != 1 || !strings.Contains(out, "set up already as Desk in Games") || !strings.Contains(out, "quadit runner forget") || strings.Contains(out, otherToken) {
		t.Fatalf("join over another setup (%d): %s", exit, out)
	}
	if now, _ := ReadSetup(runnerDirOf(config)); now.Computer != desk || now.Token != token {
		t.Fatalf("the setup changed: %+v", now)
	}

	// In a workspace its token is not of, nothing is written, nor bound
	// on the server: it joins where it belongs after.
	fresh := []string{"QUADIT_CONFIG=" + e.settings("other")}
	out, exit = e.quaditIn(joined(other, "Other", otherToken), fresh, "runner", "join", e.rs.url, "--workspace", "elsewhere")
	if exit != 1 || !strings.Contains(out, "nothing was saved") || strings.Contains(out, otherToken) {
		t.Fatalf("join in another workspace (%d): %s", exit, out)
	}
	if _, err := os.Stat(filepath.Join(runnerDirOf(e.settings("other")), "runner.json")); !os.IsNotExist(err) {
		t.Fatalf("a setup was written: %v", err)
	}
	if out, exit := e.quaditIn(joined(other, "Other", otherToken), fresh, "runner", "join", e.rs.url, "--workspace", "games"); exit != 0 {
		t.Fatalf("join where it belongs (%d): %s", exit, out)
	}

	// A token of another computer than the one named: the server refuses
	// it before anything is written (the computer does not register).
	third, thirdToken := e.rs.computer("Third")
	mixed := []string{"QUADIT_CONFIG=" + e.settings("mixed")}
	out, exit = e.quaditIn(joined(desk, "Desk", thirdToken), mixed, "runner", "join", e.rs.url, "--workspace", "games")
	if exit != 1 || !strings.Contains(out, "another computer") || !strings.Contains(out, "nothing was saved") || e.rs.online(third) {
		t.Fatalf("join with another computer's token (%d): %s", exit, out)
	}
	if _, err := os.Stat(filepath.Join(runnerDirOf(e.settings("mixed")), "runner.json")); !os.IsNotExist(err) {
		t.Fatalf("a setup was written: %v", err)
	}
	// "-" is no workspace for join: a usage error.
	if out, exit := e.quaditIn(joined(third, "Third", thirdToken), mixed, "runner", "join", e.rs.url, "--workspace", "-"); exit != 2 || e.rs.online(third) {
		t.Fatalf("join in workspace - (%d): %s", exit, out)
	}

	// A token the server refuses: nothing written.
	refused := []string{"QUADIT_CONFIG=" + e.settings("refused")}
	e.rs.do(nil, e.rs.owner, "DELETE", ws+"/runners/"+other, nil, 200, nil)
	out, exit = e.quaditIn(joined(other, "Other", otherToken), refused, "runner", "join", e.rs.url, "--workspace", "games")
	if exit != 1 || !strings.Contains(out, "nothing was saved") {
		t.Fatalf("join with a refused token (%d): %s", exit, out)
	}
	if _, err := os.Stat(filepath.Join(runnerDirOf(e.settings("refused")), "runner.json")); !os.IsNotExist(err) {
		t.Fatalf("a setup was written: %v", err)
	}
	// What is not one JSON object of the three is refused before anything.
	for _, in := range []string{"", "{}", joined(desk, "Desk", "not-a-token"), joined(desk, "Desk", token) + "{}", `{"computer":"x","name":"y","token":"z","extra":1}`} {
		if out, exit := e.quaditIn(in, refused, "runner", "join", e.rs.url, "--workspace", "games"); exit != 1 || strings.Contains(out, token) {
			t.Fatalf("join given %q (%d): %s", in, exit, out)
		}
	}
}

// As the desktop app sets up and runs a computer: join with the token on
// standard input, serve under it, read status --json; no person's login
// anywhere, and the computer's token in no output and no log.
func TestE2EJoinThenServeThenStatusWithNoLoginAnywhere(t *testing.T) {
	t.Parallel()
	e := newE2E(t, []string{"SVA"}, map[string]string{"builder": "claude"})
	e.play(working)
	desk, token := e.rs.computer("Desk")
	config := e.settings("desk")
	env := []string{"QUADIT_CONFIG=" + config}
	said := &strings.Builder{}
	out, exit := e.quaditIn(joined(desk, "Desk", token), env, "runner", "join", e.rs.url, "--workspace", "games")
	said.WriteString(out)
	if exit != 0 {
		t.Fatalf("join (%d): %s", exit, out)
	}
	// Its folder, as quadit runner add leaves it (add itself after a join,
	// with no login, is internal/cli's TestE2EAddAfterJoinNeedsNoLogin:
	// the quadit binary refuses a folder in the system's temporary folder).
	dir := runnerDirOf(config)
	s, err := ReadSetup(dir)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := system.FolderIdentity(e.folders["SVA"])
	if err != nil {
		t.Fatal(err)
	}
	s.Folders = []LocalFolder{{ProjectID: e.ids["SVA"], Project: "SVA", Path: e.folders["SVA"], Label: "~/sva", Identity: identity}}
	if err := WriteSetup(dir, s); err != nil {
		t.Fatal(err)
	}
	// Joined again, renamed: its folders kept, its new name on the server.
	out, exit = e.quaditIn(joined(desk, "Desk upstairs", token), env, "runner", "join", e.rs.url, "--workspace", "games")
	said.WriteString(out)
	if again, err := ReadSetup(dir); exit != 0 || err != nil || again.Name != "Desk upstairs" || again.MachineID != s.MachineID || !slices.Equal(again.Folders, s.Folders) {
		t.Fatalf("joined again, renamed (%d): %+v %v\n%s", exit, again, err, out)
	}
	var listed struct{ Runners []struct{ ID, Name string } }
	e.rs.do(nil, e.rs.owner, "GET", ws+"/runners", nil, 200, &listed)
	if !slices.ContainsFunc(listed.Runners, func(r struct{ ID, Name string }) bool { return r.ID == desk && r.Name == "Desk upstairs" }) {
		t.Fatalf("the server's name of the computer: %+v", listed.Runners)
	}
	stdin, app := appPipe(t)
	cmd := e.serveCLIWith(config, stdin, "--stop-on-stdin-close")
	key := e.rs.task("SVA", "Add hello to the readme")
	e.rs.assign(key, "builder")
	e.ready(1)

	status := func() Status {
		t.Helper()
		out, exit := e.quadit(env, "runner", "status", "--json")
		said.WriteString(out)
		var st Status
		if err := json.Unmarshal([]byte(out), &st); exit != 0 || err != nil {
			t.Fatalf("status --json (%d, %v): %s", exit, err, out)
		}
		return st
	}
	st := status()
	if st.Setup == nil || *st.Setup != (StatusSetup{Server: e.rs.url, Workspace: StatusWorkspace{ID: e.rs.workspaceID(), Slug: "games", Name: "Games"}, Computer: StatusComputer{ID: desk, Name: "Desk upstairs"}}) ||
		!st.Serving || st.Version == "" {
		t.Fatalf("status: %+v", st)
	}
	if len(st.Folders) != 1 || st.Folders[0] != (StatusFolder{ProjectID: e.ids["SVA"], Project: "SVA", Path: e.folders["SVA"], Label: "~/sva", Tied: true, Mode: wire.ModeInPlace}) {
		t.Fatalf("the folders: %+v", st.Folders)
	}
	if len(st.Programs) != 2 || !st.Programs[0].Found || !st.Programs[0].SignedIn || st.Programs[0].SignIn != agent.SignInSubscription || st.Programs[1].SignIn != agent.SignInSubscription {
		t.Fatalf("the programs: %+v", st.Programs)
	}
	if len(st.Runs) != 1 || st.Runs[0].Key != key || st.Runs[0].Agent != "@builder" || st.Runs[0].State != RunWorking || st.Runs[0].Since == "" || len(st.Closed) != 0 {
		t.Fatalf("the runs: %+v %+v", st.Runs, st.Closed)
	}

	app.Close()
	if exit := cmd.ended(t); exit != 0 {
		t.Fatalf("serve ended %d:\n%s", exit, cmd.out.String())
	}
	said.WriteString(cmd.out.String())
	if st := status(); st.Serving || len(st.Runs) != 0 {
		t.Fatalf("after serve ended: %+v", st)
	}
	if _, err := os.Stat(config); !os.IsNotExist(err) {
		t.Fatalf("a login was written: %v", err)
	}
	// The token: in runner.json, kept to its owner, and nowhere else.
	_ = filepath.WalkDir(filepath.Dir(config), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path == filepath.Join(dir, "runner.json") {
			return err
		}
		raw, _ := os.ReadFile(path)
		said.WriteString(string(raw))
		return nil
	})
	if strings.Contains(said.String(), token) || !strings.Contains(said.String(), "starting Claude Code") {
		t.Fatalf("the token is said, or the logs were not read:\n%s", said.String())
	}
}

// snapshot is every file under root with what it holds, and every folder.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			files[path] = "folder " + info.Mode().String()
			return nil
		}
		raw, err := os.ReadFile(path)
		files[path] = info.Mode().String() + " " + info.ModTime().String() + " " + string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// The app polls status while it starts serve, again and again: status
// takes nothing serve needs and writes nothing, and a runner killed hard
// is not said to serve.
func TestE2EStatusTakesNothingAndWritesNothingBesideServe(t *testing.T) {
	t.Parallel()
	e := newE2E(t, []string{"SVA"}, nil)
	e.computer("Test Mac", "3f9c0a7d5e21b864", "SVA")
	config := e.settings("3f9c")
	env := []string{"QUADIT_CONFIG=" + config}
	serving := func(args ...string) bool {
		t.Helper()
		out, exit := e.quadit(env, append([]string{"runner", "status", "--json"}, args...)...)
		var st Status
		if err := json.Unmarshal([]byte(out), &st); exit != 0 || err != nil {
			t.Fatalf("status --json (%d, %v): %s", exit, err, out)
		}
		return st.Serving
	}

	// Nothing serves: status, both forms, leaves the settings folder as it
	// was, and status --json starts no program.
	probed := filepath.Join(e.root, "probed")
	before := snapshot(t, filepath.Dir(config))
	if out, exit := e.quadit(append(env, "FAKEAGENT_PROBED="+probed), "runner", "status", "--json"); exit != 0 || !strings.Contains(out, `"probed_at": null`) {
		t.Fatalf("status --json (%d): %s", exit, out)
	}
	if _, err := os.Stat(probed); !os.IsNotExist(err) {
		t.Fatalf("status --json started a program: %v", err)
	}
	if out, exit := e.quadit(env, "runner", "status"); exit != 0 || !strings.Contains(out, "no runner serves it now") {
		t.Fatalf("status (%d): %s", exit, out)
	}
	if after := snapshot(t, filepath.Dir(config)); !maps.Equal(before, after) {
		t.Fatalf("status changed the settings folder:\nbefore %v\nafter  %v", before, after)
	}
	// --probe probes them, and the next status says them as probed.
	if out, exit := e.quadit(append(env, "FAKEAGENT_PROBED="+probed), "runner", "status", "--json", "--probe"); exit != 0 || !strings.Contains(out, `"found": true`) {
		t.Fatalf("status --json --probe (%d): %s", exit, out)
	}
	if raw, _ := os.ReadFile(probed); !strings.Contains(string(raw), "claude auth status") || !strings.Contains(string(raw), "codex login status") {
		t.Fatalf("probed: %q", raw)
	}
	if out, _ := e.quadit(env, "runner", "status", "--json"); strings.Contains(out, `"probed_at": null`) || !strings.Contains(out, `"found": true`) {
		t.Fatalf("status --json after a probe: %s", out)
	}

	stop := make(chan struct{})
	polled := make(chan int)
	go func() {
		n := 0
		defer func() { polled <- n }()
		for {
			select {
			case <-stop:
				return
			default:
			}
			out, _ := e.quadit(env, "runner", "status", "--json")
			if !strings.Contains(out, `"serving"`) {
				return
			}
			n++
		}
	}()
	for i := range 5 {
		stdin, app := appPipe(t)
		cmd := e.serveCLIWith(config, stdin, "--stop-on-stdin-close")
		e.rs.waitFor("serving said", func() bool { return serving() })
		if i == 4 {
			// Killed hard, its record left: no runner serves.
			_ = cmd.cmd.Process.Kill()
			cmd.ended(t)
			if serving() {
				t.Fatal("a runner killed hard is said to serve")
			}
			break
		}
		app.Close()
		if exit := cmd.ended(t); exit != 0 {
			t.Fatalf("serve %d beside status ended %d:\n%s", i, exit, cmd.out.String())
		}
		if serving() {
			t.Fatal("a runner that stopped is said to serve")
		}
	}
	close(stop)
	if n := <-polled; n < 5 {
		t.Fatalf("status ran %d times only", n)
	}
}

// appPipe is the pipe an app holds the write end of, as serve's standard
// input: a file of the system's (no copying goroutine to outlive a test
// that failed early), both ends closed when the test ends, whatever
// happened.
func appPipe(t *testing.T) (stdin, app *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		r.Close()
		w.Close()
	})
	return r, w
}

// The app killed hard while a run works: its end of all three of the
// runner's pipes goes with it. The runner stops as on SIGTERM, though
// what it prints then goes nowhere: the program stopped by the ladder,
// the run's end written and delivered, the runner gone.
func TestE2EServeStopsWholeWhenTheAppHoldingItsPipesIsKilledHard(t *testing.T) {
	t.Parallel()
	e := newE2E(t, []string{"SVA"}, map[string]string{"builder": "claude"})
	e.play(working)
	e.computer("Test Mac", "3f9c0a7d5e21b864", "SVA")
	pidFile, said := filepath.Join(e.root, "runner.pid"), filepath.Join(e.root, "said")
	app := exec.Command(filepath.Join(e.bin, "quadit-app"), "runner", "serve", "--stop-on-stdin-close")
	app.Env = append(e.env(), "QUADIT_CONFIG="+e.settings("3f9c"), "QUADIT_TEST_APP_PID="+pidFile, "QUADIT_TEST_APP_SAID="+said)
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	appDone := make(chan struct{})
	go func() {
		_ = app.Wait()
		close(appDone)
	}()
	t.Cleanup(func() {
		_ = app.Process.Kill()
		<-appDone
	})
	key := e.rs.task("SVA", "Add hello to the readme")
	e.rs.assign(key, "builder")
	e.ready(1)
	e.rs.waitFor("the run working", func() bool { return e.rs.runOf(key).State == "running" })
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(raw))
	if err != nil {
		t.Fatal(err)
	}

	_ = app.Process.Kill() // SIGKILL: the app has no word in it
	<-appDone
	e.rs.waitFor("the runner gone", func() bool { return syscall.Kill(pid, 0) == syscall.ESRCH })
	saidRaw, _ := os.ReadFile(said)
	if run := e.rs.runOf(key); run.State != wire.StateFailed || run.Reason != wire.ReasonInterrupted {
		t.Fatalf("the run, as a stop leaves it: %+v\nthe runner said, while the app lived:\n%s", run, saidRaw)
	}
	if n := running(t, e.starts()); n != 0 {
		t.Fatalf("%d programs outlived the runner", n)
	}
	logs, _ := filepath.Glob(filepath.Join(runnerDirOf(e.settings("3f9c")), "logs", "*.log"))
	for _, l := range logs {
		raw, _ := os.ReadFile(l)
		saidRaw = append(saidRaw, raw...)
	}
	if !strings.Contains(string(saidRaw), "attempt 1 ended") {
		t.Fatalf("the program's end is not in its run's log:\n%s", saidRaw)
	}
}

// A computer set up by join forgets itself with its own token: no login
// anywhere. Removed already, it is forgotten here all the same; a server
// not reached forgets nothing, unless asked to forget it here alone.
func TestE2EForgetRemovesTheComputerWithItsOwnToken(t *testing.T) {
	t.Parallel()
	e := newE2E(t, nil, nil)
	join := func(name string) (string, []string) {
		t.Helper()
		computer, token := e.rs.computer(name)
		env := []string{"QUADIT_CONFIG=" + e.settings(strings.ToLower(name))}
		if out, exit := e.quaditIn(joined(computer, name, token), env, "runner", "join", e.rs.url, "--workspace", "games"); exit != 0 {
			t.Fatalf("join (%d): %s", exit, out)
		}
		return computer, env
	}
	gone := func(env []string) bool {
		_, err := os.Stat(filepath.Join(runnerDirOf(strings.TrimPrefix(env[0], "QUADIT_CONFIG=")), "runner.json"))
		return os.IsNotExist(err)
	}
	listed := func(id string) bool {
		var list struct{ Runners []struct{ ID string } }
		e.rs.do(nil, e.rs.owner, "GET", ws+"/runners", nil, 200, &list)
		return slices.ContainsFunc(list.Runners, func(r struct{ ID string }) bool { return r.ID == id })
	}

	desk, env := join("Desk")
	if out, exit := e.quadit(env, "runner", "forget"); exit != 0 || !strings.Contains(out, "removed from Games and forgotten here") || !gone(env) || listed(desk) {
		t.Fatalf("forget (%d): %s", exit, out)
	}

	studio, env := join("Studio")
	e.rs.do(nil, e.rs.owner, "DELETE", ws+"/runners/"+studio, nil, 200, nil)
	if out, exit := e.quadit(env, "runner", "forget"); exit != 0 || !strings.Contains(out, "removed already") || !gone(env) {
		t.Fatalf("forget once removed (%d): %s", exit, out)
	}

	attic, env := join("Attic")
	dir := runnerDirOf(strings.TrimPrefix(env[0], "QUADIT_CONFIG="))
	s, err := ReadSetup(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Server = "http://127.0.0.1:1" // a server not reached
	if err := WriteSetup(dir, s); err != nil {
		t.Fatal(err)
	}
	if out, exit := e.quadit(env, "runner", "forget"); exit != 5 || !strings.Contains(out, "nothing was forgotten") || !strings.Contains(out, "forget --local") || gone(env) {
		t.Fatalf("forget with the server not reached (%d): %s", exit, out)
	}
	if out, exit := e.quadit(env, "runner", "forget", "--local"); exit != 0 || !strings.Contains(out, "forgotten here; it stays in Games") || !gone(env) || !listed(attic) {
		t.Fatalf("forget --local (%d): %s", exit, out)
	}
}

// A join whose answer is lost after the server took it joins again as the
// same machine: the machine id was written down before it was sent, so
// the computer bound to it on the server is set up here on the next try.
func TestE2EJoinAgainAfterALostAnswerIsTheSameMachine(t *testing.T) {
	t.Parallel()
	e := newE2E(t, nil, nil)
	target, err := url.Parse(e.rs.url)
	if err != nil {
		t.Fatal(err)
	}
	var lose atomic.Bool
	lose.Store(true)
	forward := httputil.NewSingleHostReverseProxy(target)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/runner") && lose.Load() {
			// The server takes it; its answer never comes back.
			rec := httptest.NewRecorder()
			forward.ServeHTTP(rec, r)
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				conn.Close()
			}
			return
		}
		forward.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)

	desk, token := e.rs.computer("Desk")
	config := e.settings("desk")
	env := []string{"QUADIT_CONFIG=" + config}
	out, exit := e.quaditIn(joined(desk, "Desk", token), env, "runner", "join", proxy.URL, "--workspace", "games")
	if exit != 1 || !strings.Contains(out, "may have taken this computer") || !strings.Contains(out, "the same join again finishes it") || strings.Contains(out, token) {
		t.Fatalf("join with its answer lost (%d): %s", exit, out)
	}
	if !e.rs.online(desk) {
		t.Fatal("the server did not take the first join")
	}
	if _, err := os.Stat(filepath.Join(runnerDirOf(config), "runner.json")); !os.IsNotExist(err) {
		t.Fatalf("a setup was written: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(runnerDirOf(config), "joining.json"))
	if err != nil || strings.Contains(string(raw), token) {
		t.Fatalf("the machine id written down: %s %v", raw, err)
	}
	var first struct {
		MachineID string `json:"machine_id"`
	}
	if err := json.Unmarshal(raw, &first); err != nil || len(first.MachineID) != 16 {
		t.Fatalf("the machine id written down: %s %v", raw, err)
	}

	lose.Store(false)
	if out, exit := e.quaditIn(joined(desk, "Desk", token), env, "runner", "join", proxy.URL, "--workspace", "games"); exit != 0 {
		t.Fatalf("join again (%d): %s", exit, out)
	}
	s, err := ReadSetup(runnerDirOf(config))
	if err != nil || s.MachineID != first.MachineID || s.Computer != desk {
		t.Fatalf("joined again as %+v (%v), the first time as %s", s, err, first.MachineID)
	}
	if _, err := os.Stat(filepath.Join(runnerDirOf(config), "joining.json")); !os.IsNotExist(err) {
		t.Fatalf("what the join wrote down is still there: %v", err)
	}
}
