//go:build unix

package runner

// End to end, the runner's commands as the desktop app uses them: the
// quadit binary (the test binary as quadit), started as a process of its
// own against the real server in process.

import (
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
