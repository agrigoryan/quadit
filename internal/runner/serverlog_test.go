//go:build unix

package runner

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/seam/seamtest"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

// logLines are the server's log lines that hold every one of words.
func (w *world) logLines(words ...string) []string {
	var out []string
	for l := range strings.Lines(w.logs.String()) {
		if !slices.ContainsFunc(words, func(s string) bool { return !strings.Contains(l, s) }) {
			out = append(out, l)
		}
	}
	return out
}

// The server's log says when a run's program starts and when its claim
// is reaped, with its run, program, attempt and how it ended; never its
// prompt.
func TestTheServersLogSaysARunsStartAndReap(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	g := w.grant("SVA-12")
	run := w.request(g)
	w.serve()
	w.waitEnd(t, run)
	w.waitFor(t, "the reap", func() bool { return w.reaped(run) })
	w.waitFor(t, "the reap said", func() bool { return len(w.logLines("a run's claim is reaped", "run="+run)) == 1 })
	if started := w.logLines("level=INFO", "a run's program started", "run="+run, "program=claude", "attempt=1"); len(started) != 1 {
		t.Fatalf("the start said %q\n%s", started, w.logs.String())
	}
	if reaped := w.logLines("level=INFO", "a run's claim is reaped", "run="+run, "program=claude", "attempt=1", "ended=done"); len(reaped) != 1 {
		t.Fatalf("the reap said\n%s", w.logs.String())
	}
	if strings.Contains(w.logs.String(), "Please add hello") {
		t.Fatal("the prompt is in the server's log")
	}
}

// A recovery pass that found anything says so in one line, as counts; a
// group not proven gone is said once (WARN), however many rounds keep it.
func TestTheServersLogSaysWhatThePassFoundAndAQuarantineOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	w.times.goneWithin = 50 * time.Millisecond
	rec := w.leaveGroup(t, "c-held")
	syscallKill(t, rec)
	hold, err := os.Open(filepath.Join(w.dir, dirGroups, rec.ID+".hold"))
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	if err := system.TryLockShared(hold); err != nil {
		t.Fatal(err)
	}
	w.ending = []seam.Ending{{Run: "r-c-held", ClaimID: "c-held", Why: "give_up"}}
	w.serve()
	w.waitFor(t, "a few rounds", func() bool { return len(w.eng.Of("Pending")) >= 4 })
	if said := w.logLines("level=WARN", "a group not proven gone is quarantined", "record="+rec.ID); len(said) != 1 {
		t.Fatalf("the quarantine said %d times\n%s", len(said), w.logs.String())
	}
	if said := w.logLines("level=INFO", "the recovery pass found", "groups_stopped=1", "records_quarantined=1"); len(said) != 1 {
		t.Fatalf("the pass said\n%s", w.logs.String())
	}
}

// A refusal of the engine's is said once (WARN), what refused and why,
// however often the same call is refused so.
func TestTheServersLogSaysARefusalOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	w.eng.SetFail(func(c seamtest.Call) error {
		if c.Method == "Items" {
			return &seam.Refused{Reason: "too_big", Words: "no"}
		}
		return nil
	})
	run := w.request(w.grant("SVA-12"))
	w.serve()
	w.waitEnd(t, run)
	if n := len(w.eng.Of("Items")); n < 2 {
		t.Fatalf("%d items writes", n)
	}
	if said := w.logLines("level=WARN", "the engine refused a call", "call=Items", "reason=too_big"); len(said) != 1 {
		t.Fatalf("the refusal said %d times\n%s", len(said), w.logs.String())
	}
}

// A probe that fails is told to the runner, for its log.
func TestAFailedProbeIsTold(t *testing.T) {
	t.Parallel()
	groups, err := system.OpenGroups(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var told []string
	agent.FindPrograms(t.Context(), map[string]string{"claude": filepath.Join(t.TempDir(), "claude")}, agent.Prober{
		Env: func(agent.Program) []string { return nil }, Dir: t.TempDir(), Within: time.Second, Groups: groups, Owner: "probe",
		Failed: func(program string, err error) { told = append(told, program) }})
	if !slices.Contains(told, "claude") {
		t.Fatalf("told %q", told)
	}
}
