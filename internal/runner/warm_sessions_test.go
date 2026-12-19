package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

func warmTurnScriptWithUsage(reply string, inputTokens, outputTokens int64, cost float64) []fakeagent.Step {
	res := fmt.Sprintf(`{"type":"result","subtype":"success","is_error":false,"result":%q,"num_turns":1,"total_cost_usd":%.4f,"modelUsage":{"claude-sonnet-4-6":{"inputTokens":%d,"outputTokens":%d,"contextWindow":200000}}}`,
		reply, cost, inputTokens, outputTokens)
	return []fakeagent.Step{
		{Out: `{"type":"system","subtype":"init","session_id":"{session}","model":"claude-sonnet-4-6"}`},
		{Out: `{"type":"assistant","message":{"id":"m1","model":"claude-sonnet-4-6","content":[{"type":"text","text":` + fmt.Sprintf("%q", reply) + `}]}}`},
		{Out: res},
	}
}

func warmTurnScript(reply string) []fakeagent.Step {
	return warmTurnScriptWithUsage(reply, 100, 50, 0.01)
}

func TestPhase5EWarmSessionReusesProcessRotatesRunFileAndReportsUsageDeltas(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude",
		warmTurnScriptWithUsage("First turn done.", 100, 40, 0.01),
		// Cumulative process totals on Turn #2: 260 input (+160), 95 output (+55), $0.03 (+$0.02).
		warmTurnScriptWithUsage("Second turn done.", 260, 95, 0.03),
		warmTurnScript("Third turn fresh model."),
	)
	w.serve()

	// 1. Run #1 starts a warm Claude process (--input-format stream-json) and parks it idle.
	g1 := w.grant("SVA-1")
	g1.WarmSession = true
	run1 := w.request(g1)
	end1 := w.waitEnd(t, run1)
	if end1.State != wire.StateDone || end1.Final != "First turn done." {
		t.Fatalf("run1 end = %+v", end1)
	}
	if end1.Usage == nil || end1.Usage.InputTokens != 100 || end1.Usage.OutputTokens != 40 {
		t.Fatalf("run1 usage = %+v, want input=100 output=40", end1.Usage)
	}
	w.waitFor(t, "run1 reservation dropped", func() bool { return len(w.reservedNow()) == 0 })

	starts := w.starts()
	if len(starts) != 1 {
		t.Fatalf("expected 1 start after run1, got %d", len(starts))
	}
	if !slices.Contains(starts[0].Argv, "--input-format") || !slices.Contains(starts[0].Argv, "stream-json") {
		t.Fatalf("expected --input-format stream-json in argv: %v", starts[0].Argv)
	}
	runFile := starts[0].Env["QUADIT_RUN_FILE"]
	if runFile == "" {
		t.Fatalf("expected QUADIT_RUN_FILE set in warm process env: %v", starts[0].Env)
	}
	if starts[0].Env["QUADIT_TOKEN"] != g1.Token || starts[0].Env["QUADIT_RUN"] != run1 {
		t.Fatalf("expected run1 token/id from QUADIT_RUN_FILE, got env=%v", starts[0].Env)
	}
	// While idle between runs, QUADIT_RUN_FILE MUST be wiped (no active token left on disk).
	rawIdle, err := os.ReadFile(runFile)
	if err != nil {
		t.Fatalf("read idle run file: %v", err)
	}
	if strings.Contains(string(rawIdle), g1.Token) || strings.Contains(string(rawIdle), run1) {
		t.Fatalf("idle QUADIT_RUN_FILE still contains run1 credentials: %s", string(rawIdle))
	}

	sess := w.accepted(run1).ProgramSession
	if sess == "" {
		t.Fatal("expected run1 to report a native session")
	}

	// 2. Run #2 resumes the same session with the same key -> MUST reuse the EXACT SAME PID,
	//    swap QUADIT_RUN_FILE to Run #2's token, and report only Turn #2's usage delta!
	g2 := w.grant("SVA-1")
	g2.Workspace = g1.Workspace
	g2.WarmSession = true
	g2.Session = seam.GrantSession{Generation: 1, Resume: true, NativeSession: sess}
	run2 := w.request(g2)
	end2 := w.waitEnd(t, run2)
	if end2.State != wire.StateDone || end2.Final != "Second turn done." {
		t.Fatalf("run2 end = %+v", end2)
	}
	if end2.Usage == nil || end2.Usage.InputTokens != 160 || end2.Usage.OutputTokens != 55 {
		t.Fatalf("run2 delta usage = %+v, want input=160 output=55", end2.Usage)
	}
	w.waitFor(t, "run2 reservation dropped", func() bool { return len(w.reservedNow()) == 0 })

	starts = w.starts()
	if len(starts) != 2 {
		t.Fatalf("expected 2 turn records after run2, got %d", len(starts))
	}
	if starts[1].PID != starts[0].PID {
		t.Fatalf("expected warm reuse of PID %d, got new PID %d", starts[0].PID, starts[1].PID)
	}
	if starts[1].Env["QUADIT_TOKEN"] != g2.Token || starts[1].Env["QUADIT_RUN"] != run2 {
		t.Fatalf("expected run2 token/id swapped into QUADIT_RUN_FILE, got %v", starts[1].Env)
	}

	// 3. Run #3 changes model -> key mismatch -> evicts old warm process and spawns a new PID!
	g3 := w.grant("SVA-1")
	g3.Workspace = g1.Workspace
	g3.WarmSession = true
	g3.Agent.Model = "claude-opus-4-6"
	g3.Session = seam.GrantSession{Generation: 1, Resume: true, NativeSession: sess}
	run3 := w.request(g3)
	end3 := w.waitEnd(t, run3)
	if end3.State != wire.StateDone || end3.Final != "Third turn fresh model." {
		t.Fatalf("run3 end = %+v", end3)
	}
	w.waitFor(t, "run3 reservation dropped", func() bool { return len(w.reservedNow()) == 0 })

	starts = w.starts()
	if len(starts) != 3 {
		t.Fatalf("expected 3 turn records after run3, got %d", len(starts))
	}
	if starts[2].PID == starts[0].PID {
		t.Fatalf("expected model change to start a new process, but reused PID %d", starts[2].PID)
	}

	// 4. Evicting the place cleanly terminates all idle warm processes and removes group records.
	if !w.r.warm.evictPlace("", "", "", w.folders["SVA"]) {
		t.Fatal("expected evictPlace to return true")
	}
	w.waitFor(t, "all warm group records removed", func() bool { return len(w.groupRecords()) == 0 })
}

func TestPhase5EWarmSessionIdleExpiryAndShutdownCleanup(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", warmTurnScript("Quick reply."))
	w.times.warmIdle = 120 * time.Millisecond
	w.serve()

	g := w.grant("SVA-2")
	g.WarmSession = true
	run := w.request(g)
	end := w.waitEnd(t, run)
	if end.State != wire.StateDone {
		t.Fatalf("run end = %+v", end)
	}
	starts := w.starts()
	if len(starts) != 1 {
		t.Fatalf("expected 1 start, got %d", len(starts))
	}
	runFile := starts[0].Env["QUADIT_RUN_FILE"]

	// Idle TTL expires and tears down the warm process, removes its group record,
	// and deletes its run file automatically.
	w.waitFor(t, "idle warm session expired and group settled", func() bool {
		if len(w.groupRecords()) != 0 {
			return false
		}
		_, err := os.Stat(runFile)
		return os.IsNotExist(err)
	})
}

func TestPhase5EWarmSessionEvictedWhenDisabled(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude",
		warmTurnScript("Warm turn."),
		warmTurnScript("Cold turn."),
	)
	w.serve()

	// Run #1 warm.
	g1 := w.grant("SVA-3")
	g1.WarmSession = true
	run1 := w.request(g1)
	if end := w.waitEnd(t, run1); end.State != wire.StateDone {
		t.Fatalf("run1 end = %+v", end)
	}
	sess := w.accepted(run1).ProgramSession
	w.waitFor(t, "run1 dropped", func() bool { return len(w.reservedNow()) == 0 })

	// Run #2 with WarmSession=false evicts the idle warm process and starts cold (no --input-format).
	g2 := w.grant("SVA-3")
	g2.Workspace = g1.Workspace
	g2.WarmSession = false
	g2.Session = seam.GrantSession{Generation: 1, Resume: true, NativeSession: sess}
	run2 := w.request(g2)
	if end := w.waitEnd(t, run2); end.State != wire.StateDone {
		t.Fatalf("run2 end = %+v", end)
	}
	w.waitFor(t, "run2 dropped and no group records left", func() bool {
		return len(w.reservedNow()) == 0 && len(w.groupRecords()) == 0
	})
	starts := w.starts()
	if len(starts) != 2 {
		t.Fatalf("expected 2 starts, got %d", len(starts))
	}
	if starts[1].PID == starts[0].PID {
		t.Fatalf("expected cold run after WarmSession=false, but reused PID %d", starts[1].PID)
	}
	if slices.Contains(starts[1].Argv, "--input-format") {
		t.Fatalf("cold run should not pass --input-format: %v", starts[1].Argv)
	}
}

func TestPhase5EWarmSessionBackgroundSubagentDrainsToFinalResultAndCloses(t *testing.T) {
	t.Parallel()
	bgScript := []fakeagent.Step{
		{Out: `{"type":"system","subtype":"init","session_id":"{session}","model":"claude-sonnet-4-6"}`},
		{Out: `{"type":"assistant","message":{"id":"m1","model":"claude-sonnet-4-6","content":[{"type":"tool_use","id":"call-bg","name":"Agent","input":{"description":"background worker"}}]}}`},
		{Out: `{"type":"system","subtype":"task_started","tool_use_id":"call-bg","is_backgrounded":true}`},
		{Out: `{"type":"result","subtype":"success","is_error":false,"result":"Intermediate reply before background completes.","num_turns":1}`},
		{SleepMS: 30},
		{Out: `{"type":"system","subtype":"task_notification","tool_use_id":"call-bg","status":"completed","summary":"worker done"}`},
		{Out: `{"type":"assistant","message":{"id":"m2","model":"claude-sonnet-4-6","content":[{"type":"text","text":"Final reply after background subagent."}]}}`},
		{Out: `{"type":"result","subtype":"success","is_error":false,"result":"Final reply after background subagent.","num_turns":2}`},
	}
	w := newWorld(t, "claude", bgScript)
	w.serve()

	g := w.grant("SVA-4")
	g.WarmSession = true
	run := w.request(g)
	end := w.waitEnd(t, run)
	if end.State != wire.StateDone || end.Final != "Final reply after background subagent." {
		t.Fatalf("expected final post-background result, got %+v", end)
	}
	// Process using background subagent must NOT remain parked, and its run file must be deleted.
	w.waitFor(t, "background warm process closed and group removed", func() bool {
		return len(w.reservedNow()) == 0 && len(w.groupRecords()) == 0
	})
	runFile := w.starts()[0].Env["QUADIT_RUN_FILE"]
	if _, err := os.Stat(runFile); !os.IsNotExist(err) {
		t.Fatalf("expected closed warm run file %s deleted, stat err=%v", runFile, err)
	}
}

func TestPhase5ECleanupWarmRunFilesOnRecovery(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stale1 := filepath.Join(dir, "warm-stale.json")
	stale2 := filepath.Join(dir, ".warm-run-12345")
	keep := filepath.Join(dir, "wt-keep.turn")
	for _, p := range []string{stale1, stale2, keep} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cleanupWarmRunFiles(dir)
	for _, p := range []string{stale1, stale2} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("expected %s cleaned up, err=%v", p, err)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("expected non-warm lock file %s preserved, err=%v", keep, err)
	}
}
