//go:build unix

package runner

// End to end, the runner's commands as the desktop app uses them: the
// quadit binary (the test binary as quadit), started as a process of its
// own against the real server in process.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestE2EServeStopsWhenItsStandardInputEndsAsOnSIGTERM(t *testing.T) {
	e := newE2E(t, []string{"SVA"}, map[string]string{"builder": "claude"})
	e.play(working)
	e.computer("Test Mac", "3f9c0a7d5e21b864", "SVA")
	stdin, app := io.Pipe()
	cmd := e.serveCLIWith(e.settings("3f9c"), stdin, "--stop-on-stdin-close")
	key := e.rs.task("SVA", "Add hello to the readme")
	e.rs.assign(key, "builder")
	e.ready(1)
	e.rs.waitFor("the run working", func() bool { return e.rs.runOf(key).State == "running" })

	app.Close() // the app that started it is gone
	if exit := cmd.ended(t); exit != 0 {
		t.Fatalf("serve ended %d:\n%s", exit, cmd.out.String())
	}
	if run := e.rs.runOf(key); run.State != StateFailed || run.Reason != ReasonInterrupted {
		t.Fatalf("the run, as a stop leaves it: %+v", run)
	}
	if running(t, e.starts()) != 0 {
		t.Fatal("the program still runs")
	}
}

func TestE2EServeWithoutTheFlagNeverReadsItsStandardInput(t *testing.T) {
	e := newE2E(t, []string{"SVA"}, map[string]string{"builder": "claude"})
	e.play(steps("Added hello to the readme."))
	e.computer("Test Mac", "3f9c0a7d5e21b864", "SVA")
	e.serveCLIWith(e.settings("3f9c"), nil) // its standard input at its end at once, as under nohup or launchd
	key := e.rs.task("SVA", "Add hello to the readme")
	e.rs.assign(key, "builder")
	e.rs.waitFor("the run done", func() bool { return e.rs.runOf(key).State == StateDone })
}

func TestE2EServeExits3WhileAnotherServesThisComputer(t *testing.T) {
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
