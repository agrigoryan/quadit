//go:build unix

package runner

// End to end: the real server in process on SQLite, the real Serve over
// HTTP, fakeagent as Claude Code and Codex, the test binary as quadit
// (e2e_world_test.go).

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
)

func TestE2EAnAssignedTaskIsWorkedAndRepliedTo(t *testing.T) {
	t.Parallel()
	e := newE2E(t, []string{"SVA"}, map[string]string{"builder": "claude"})
	e.play(steps("Added hello to the readme."))
	mac := e.computer("Test Mac", "3f9c0a7d5e21b864", "SVA")
	mac.serve()
	key := e.rs.task("SVA", "Add hello to the readme")
	e.rs.assign(key, "builder")

	e.rs.waitFor("the run done", func() bool { return e.rs.runOf(key).State == StateDone })
	run := e.rs.runOf(key)
	page := e.rs.page(key)
	if len(page.Runs) != 1 || run.Reason != "" || run.Summary != "Added hello to the readme." {
		t.Fatalf("the run: %+v", page.Runs)
	}
	if got := e.rs.items(run.ID); len(got.Items) != 2 || got.Stage != StageWorking || !got.Ended {
		t.Fatalf("the run's transcript: %+v", got)
	}
	if n := len(page.Comments); n != 1 || page.Comments[0].Body != run.Summary || page.Comments[0].RunID != run.ID || page.Comments[0].AuthorID != page.Task.AssigneeID {
		t.Fatalf("the reply: %+v (the agent %s)", page.Comments, page.Task.AssigneeID)
	}
	starts := e.starts()
	if len(starts) != 1 || starts[0].Dir != e.folders["SVA"] || !strings.Contains(starts[0].Stdin, key) {
		t.Fatalf("the program's starts: %+v", starts)
	}
}

func TestE2EAQuaditCallFromTheProgramIsTheAgentsAndEndsWithTheRun(t *testing.T) {
	t.Parallel()
	e := newE2E(t, []string{"SVA"}, map[string]string{"builder": "claude"})
	work := steps("Commented.")
	e.play(slices.Insert(work, 2, fakeagent.Step{Quadit: []string{"comment", "{key}", "A comment from the run."}}))
	mac := e.computer("Test Mac", "3f9c0a7d5e21b864", "SVA")
	mac.serve()
	key := e.rs.task("SVA", "Say something")
	e.rs.assign(key, "builder")

	e.rs.waitFor("the run done", func() bool { return e.rs.runOf(key).State == StateDone })
	var calls []fakeagent.Record
	for _, r := range e.records() {
		if r.Ran != nil {
			calls = append(calls, r)
		}
	}
	if len(calls) != 1 || !slices.Equal(calls[0].Ran, []string{"comment", "{key}", "A comment from the run."}) || calls[0].Exit != 0 {
		t.Fatalf("the calls: %+v", calls)
	}
	page := e.rs.page(key)
	run := e.rs.runOf(key)
	if len(page.Comments) != 2 || page.Comments[0].Body != "A comment from the run." || page.Comments[0].AuthorID != page.Task.AssigneeID || run.Changes < 1 {
		t.Fatalf("after the run (%d changes): %+v", run.Changes, page.Comments)
	}
	// The same call, with the run's environment, once the run has ended.
	var env []string
	for name, value := range e.starts()[0].Env {
		env = append(env, name+"="+value)
	}
	out, exit := e.quadit(env, "comment", key, "A comment after the run.")
	if exit == 0 || len(e.rs.page(key).Comments) != 2 {
		t.Fatalf("after the run, the call was taken (%d): %s", exit, out)
	}
	if !strings.Contains(out, "revoked") { // the run's token ends with it
		t.Fatalf("refused, but not for the run's end: %s", out)
	}
}

func TestE2EACommentWhileTheRunWorksStartsOneNextRunInItsSession(t *testing.T) {
	t.Parallel()
	e := newE2E(t, []string{"SVA"}, map[string]string{"builder": "claude"})
	barrier := filepath.Join(e.root, "go")
	e.play(waiting(barrier, "Added hello."), steps("Added goodbye too."))
	mac := e.computer("Test Mac", "3f9c0a7d5e21b864", "SVA")
	mac.serve()
	key := e.rs.task("SVA", "Add hello to the readme")
	e.rs.assign(key, "builder")
	e.rs.waitFor("the run working", func() bool { return e.rs.runOf(key).State == "running" })
	e.rs.comment(key, "And goodbye, please.")
	touch(t, barrier)

	e.rs.waitFor("two runs done", func() bool {
		runs := e.rs.page(key).Runs
		return len(runs) == 2 && runs[0].State == StateDone && runs[1].State == StateDone
	})
	e.claimCycle() // no third run comes: a whole claim since handed out none
	page := e.rs.page(key)
	starts := e.starts()
	if len(page.Runs) != 2 || len(starts) != 2 || len(page.Comments) != 3 {
		t.Fatalf("%d runs, %d starts, %d comments", len(page.Runs), len(starts), len(page.Comments))
	}
	session := starts[0].Argv[slices.Index(starts[0].Argv, "--session-id")+1]
	if i := slices.Index(starts[1].Argv, "--resume"); i < 0 || starts[1].Argv[i+1] != session {
		t.Fatalf("the next start, not in session %s: %v", session, starts[1].Argv)
	}
	if !strings.Contains(starts[1].Stdin, "And goodbye, please.") || strings.Contains(starts[0].Stdin, "And goodbye, please.") {
		t.Fatalf("the prompts:\n%s\n---\n%s", starts[0].Stdin, starts[1].Stdin)
	}
}

func TestE2EAStopEndsTheRunStoppedWithNoReplyAndFreesTheFolder(t *testing.T) {
	t.Parallel()
	e := newE2E(t, []string{"SVA"}, map[string]string{"builder": "claude", "tester": "codex"})
	e.play(working, steps("Tested."))
	mac := e.computer("Test Mac", "3f9c0a7d5e21b864", "SVA")
	mac.serve()
	key := e.rs.task("SVA", "Add hello to the readme")
	e.rs.assign(key, "builder")
	e.ready(1)
	e.rs.waitFor("the run working", func() bool { return e.rs.runOf(key).State == "running" })
	e.rs.change("run.stop", map[string]any{"id": e.rs.runOf(key).ID})

	e.rs.waitFor("the run stopped", func() bool { return e.rs.runOf(key).State == StateStopped })
	if page := e.rs.page(key); len(page.Comments) != 0 || len(page.Runs) != 1 {
		t.Fatalf("after the stop: %+v", page)
	}
	if running(t, e.starts()) != 0 {
		t.Fatal("the program still runs")
	}
	other := e.rs.task("SVA", "Test it")
	e.rs.assign(other, "tester")
	e.rs.waitFor("the next run in the folder done", func() bool { return e.rs.runOf(other).State == StateDone })
}

func TestE2EAUsageLimitEndsTheRunUntilItsResetAndTheContinuationGoesOn(t *testing.T) {
	t.Parallel()
	e := newE2E(t, []string{"SVA"}, map[string]string{"builder": "claude"})
	resets := e.rs.now().Add(time.Hour).Truncate(time.Second)
	limit := []fakeagent.Step{
		{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"Looking at the code."}]}}`},
		{Out: fmt.Sprintf(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":%d,"rateLimitType":"five_hour"}}`, resets.Unix())},
		{Out: `{"type":"assistant","error":"rate_limit","message":{"content":[{"type":"text","text":"You've hit your limit"}]}}`},
		{Out: `{"type":"result","subtype":"success","is_error":true,"result":"You've hit your limit"}`},
		{Exit: new(1)},
	}
	e.play(limit, steps("Added hello after the wait."))
	mac := e.computer("Test Mac", "3f9c0a7d5e21b864", "SVA")
	mac.serve()
	key := e.rs.task("SVA", "Add hello to the readme")
	e.rs.assign(key, "builder")

	e.rs.waitFor("the run ended", func() bool { return len(e.rs.page(key).Runs) == 2 })
	first := e.rs.page(key).Runs[0]
	if first.State != StateFailed || first.Reason != ReasonUsageLimit || first.ResetsAt != resets.UnixMilli() {
		t.Fatalf("the first run: %+v (resets %d)", first, resets.UnixMilli())
	}
	time.Sleep(3 * time.Second) // two claims: the account is held
	if next := e.rs.page(key).Runs[1]; next.State != "requested" || next.ContinuesRun != first.ID || len(e.starts()) != 1 {
		t.Fatalf("before the reset: %+v, %d starts", next, len(e.starts()))
	}
	e.rs.advance(time.Hour + time.Minute)
	e.rs.waitFor("the continuation done", func() bool { return e.rs.page(key).Runs[1].State == StateDone })
	starts := e.starts()
	session := starts[0].Argv[slices.Index(starts[0].Argv, "--session-id")+1]
	if i := slices.Index(starts[1].Argv, "--resume"); len(starts) != 2 || i < 0 || starts[1].Argv[i+1] != session {
		t.Fatalf("the continuation, not in session %s: %v", session, starts[1].Argv)
	}
	if page := e.rs.page(key); len(page.Comments) != 1 || page.Comments[0].Body != "Added hello after the wait." {
		t.Fatalf("the replies: %+v", page.Comments)
	}
}

func TestE2ETwoRunsShareNoFolderButTwoFoldersWorkAtOnce(t *testing.T) {
	t.Parallel()
	e := newE2E(t, []string{"SVA", "GAM", "TOY"}, map[string]string{"builder": "claude", "tester": "codex"})
	barrier := filepath.Join(e.root, "go")
	e.play(waiting(barrier, "One."), waiting(barrier, "Two."), waiting(barrier, "Three."), waiting(barrier, "Four."))
	// One folder under two labels (~/sva, ~/toy): the server, which keeps
	// one run to a label, hands out both; this computer's lock keeps them
	// apart.
	e.folders["TOY"] = e.folders["SVA"]
	mac := e.computer("Test Mac", "3f9c0a7d5e21b864", "SVA", "GAM", "TOY")
	mac.serve()
	a, b := e.rs.task("SVA", "One"), e.rs.task("TOY", "Two")
	e.rs.assign(a, "builder")
	e.rs.assign(b, "tester")
	e.rs.waitFor("one program, the other waiting for its folder", func() bool {
		return len(e.starts()) == 1 && strings.Contains(mac.out.String(), "waiting for the folder: run ")
	})
	if n := running(t, e.starts()); n != 1 {
		t.Fatalf("%d programs in one folder at once", n)
	}
	touch(t, barrier)
	e.rs.waitFor("both done", func() bool { return e.rs.runOf(a).State == StateDone && e.rs.runOf(b).State == StateDone })
	if starts := e.starts(); len(starts) != 2 || starts[0].Dir != e.folders["SVA"] || starts[1].Dir != e.folders["SVA"] {
		t.Fatalf("the starts: %+v", starts)
	}
	// Two folders: both at once.
	if err := os.Remove(barrier); err != nil {
		t.Fatal(err)
	}
	c, d := e.rs.task("SVA", "Three"), e.rs.task("GAM", "Four")
	e.rs.assign(c, "builder")
	e.rs.assign(d, "tester")
	e.rs.waitFor("two programs at once", func() bool { return running(t, e.starts()) == 2 })
	if starts := e.starts()[2:]; starts[0].Dir == starts[1].Dir {
		t.Fatalf("two programs in %s", starts[0].Dir)
	}
	touch(t, barrier)
	e.rs.waitFor("both done", func() bool { return e.rs.runOf(c).State == StateDone && e.rs.runOf(d).State == StateDone })
}

func TestE2EAComputerRemovedWhileARunWorksStopsItAndServe(t *testing.T) {
	t.Parallel()
	e := newE2E(t, []string{"SVA"}, map[string]string{"builder": "claude"})
	e.play(working)
	mac := e.computer("Test Mac", "3f9c0a7d5e21b864", "SVA")
	mac.serve()
	key := e.rs.task("SVA", "Add hello to the readme")
	e.rs.assign(key, "builder")
	e.ready(1)
	e.rs.do(nil, e.rs.owner, "DELETE", ws+"/runners/"+mac.id, nil, 200, nil)

	if err := mac.ended(); !errors.Is(err, ErrComputerGone) {
		t.Fatalf("serve ended with %v", err)
	}
	if n := running(t, e.starts()); n != 0 {
		t.Fatal("the program still runs")
	}
	// The command says what to do.
	cmd := e.serveCLI(e.settings("3f9c"), "Test Mac")
	if exit := cmd.ended(t); exit == 0 || !strings.Contains(cmd.out.String(), "no longer set up") {
		t.Fatalf("quadit runner serve (%d):\n%s", exit, cmd.out.String())
	}
}

func TestE2EATaskMovedWhileItsRunWorksIsTakenAgainOnlyWithAFolderForItsProject(t *testing.T) {
	t.Parallel()
	e := newE2E(t, []string{"SVA", "GAM"}, map[string]string{"builder": "claude"})
	e.play(working, steps("Done in GAM."))
	sva := e.computer("SVA Mac", "3f9c0a7d5e21b864", "SVA")
	sva.serve()
	key := e.rs.task("SVA", "Add hello to the readme")
	e.rs.assign(key, "builder")
	e.ready(1)
	e.rs.waitFor("the run working", func() bool { return e.rs.runOf(key).State == "running" })
	moved := e.rs.change("task.move", map[string]any{"id": key, "project": "GAM"})
	newKey, _ := moved["key"].(string)
	if !strings.HasPrefix(newKey, "GAM-") {
		t.Fatalf("moved: %v", moved)
	}

	e.rs.waitFor("the run stopped", func() bool { return e.rs.page(newKey).Runs[0].State == StateStopped })
	if n := running(t, e.starts()); n != 0 {
		t.Fatal("the program still runs")
	}
	e.claimCycle() // the SVA computer has no folder for GAM: a whole claim since took nothing
	runs := e.rs.page(newKey).Runs
	if len(runs) != 2 || runs[1].State != "requested" || len(e.starts()) != 1 {
		t.Fatalf("after the move: %+v, %d starts", runs, len(e.starts()))
	}
	gam := e.computer("GAM Mac", "9a8b7c6d5e4f3021", "GAM")
	gam.serve()
	e.rs.waitFor("the run in GAM done", func() bool { return e.rs.page(newKey).Runs[1].State == StateDone })
	if run := e.rs.page(newKey).Runs[1]; run.RunnerID != gam.id || e.starts()[1].Dir != e.folders["GAM"] {
		t.Fatalf("the run in GAM: %+v in %s", run, e.starts()[1].Dir)
	}
}

func TestE2EARunnerKilledWhileAProgramRunsStopsTheSurvivorOnRestart(t *testing.T) {
	t.Parallel()
	e := newE2E(t, []string{"SVA"}, map[string]string{"builder": "claude"})
	e.play(working, steps("Served after the restart."))
	e.computer("Test Mac", "3f9c0a7d5e21b864", "SVA")
	config := e.settings("3f9c")
	first := e.serveCLI(config, "Test Mac")
	key := e.rs.task("SVA", "Add hello to the readme")
	e.rs.assign(key, "builder")
	e.ready(1)
	e.rs.waitFor("the run working", func() bool { return e.rs.runOf(key).State == "running" })
	if err := first.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	first.ended(t)
	if running(t, e.starts()) != 1 {
		t.Fatal("the program did not outlive its runner")
	}

	e.serveCLI(config, "Test Mac")
	e.rs.waitFor("the run interrupted", func() bool {
		run := e.rs.runOf(key)
		return run.State == StateFailed && run.Reason == ReasonInterrupted
	})
	if running(t, e.starts()[:1]) != 0 {
		t.Fatal("the survivor still runs")
	}
	next := e.rs.task("SVA", "Add goodbye to the readme")
	e.rs.assign(next, "builder")
	e.rs.waitFor("the next run done", func() bool { return e.rs.runOf(next).State == StateDone })
	if page := e.rs.page(key); len(page.Comments) != 0 {
		t.Fatalf("a reply to the interrupted run: %+v", page.Comments)
	}
}

// The same, with the server's limits and the runner's times as they come:
// nothing raised, nothing shortened.
func TestE2EAnAssignedTaskIsWorkedAndRepliedToWithEverythingAsItComes(t *testing.T) {
	t.Parallel()
	e := newE2EOn(t, startServer(t, false), []string{"SVA"}, map[string]string{"builder": "claude"})
	e.play(steps("Added hello to the readme."))
	mac := e.computer("Test Mac", "3f9c0a7d5e21b864", "SVA")
	defaults := defaultTimings()
	mac.times = &defaults
	mac.serve()
	key := e.rs.task("SVA", "Add hello to the readme")
	e.rs.assign(key, "builder")
	e.rs.waitFor("the run done", func() bool { return e.rs.runOf(key).State == StateDone })
	page := e.rs.page(key)
	if len(page.Runs) != 1 || len(page.Comments) != 1 || page.Comments[0].Body != "Added hello to the readme." || page.Comments[0].AuthorID != page.Task.AssigneeID {
		t.Fatalf("the run %+v, the reply %+v", page.Runs, page.Comments)
	}
	if err := mac.stop(); err != nil {
		t.Fatal(err)
	}
}
