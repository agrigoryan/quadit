package runner

import (
	"slices"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
)

// stubborn is a program's work that a stop's ladder takes seconds over:
// it passes SIGINT over, and its child passes SIGINT and SIGTERM over.
func stubborn(more ...fakeagent.Step) []fakeagent.Step {
	return append([]fakeagent.Step{
		{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"Working."}]}}`},
		{Ignore: "SIGINT"},
		{Child: true, Stubborn: true},
	}, more...)
}

// forced checks a run ended stopped soon after its force stop, with the
// agent's last words and nothing of its program left.
func forced(t *testing.T, w *world, run string, at time.Time) {
	t.Helper()
	end := w.srv.waitEnd(t, run)
	if took := time.Since(at); took > 2*time.Second {
		t.Fatalf("the run ended %s after its force stop", took)
	}
	if end.State != StateStopped || end.Final != "Working." {
		t.Fatalf("the end: %+v", end)
	}
	if pid := w.starts()[0].PID; alive(pid) || alive(child(w.record)) {
		t.Fatal("something of the program still runs")
	}
}

func TestAForceStopKillsTheProgramsWholeGroupAtOnce(t *testing.T) {
	w := newWorld(t, "claude", stubborn(fakeagent.Step{SleepMS: 60_000}))
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitFor(t, "the accept", func(f *fakeServer) bool { return f.runs[run].accepted != nil })
	eventually(t, "the program's child", func() bool { return child(w.record) != 0 })
	at := time.Now()
	w.srv.askForce(run)
	forced(t, w, run, at)
}

func TestAForceStopCutsAStopUnderWay(t *testing.T) {
	w := newWorld(t, "claude", stubborn(fakeagent.Step{SleepMS: 60_000}))
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitFor(t, "the accept", func(f *fakeServer) bool { return f.runs[run].accepted != nil })
	eventually(t, "the program's child", func() bool { return child(w.record) != 0 })
	w.srv.askStop(run)
	eventually(t, "the stop's SIGINT", func() bool {
		return slices.ContainsFunc(fakeagent.Records(w.record), func(r fakeagent.Record) bool { return r.Signal != "" })
	})
	at := time.Now()
	w.srv.askForce(run) // the stop's ladder waits two seconds before its next signal
	forced(t, w, run, at)
}

func TestAForceStopIsHeardInTheItemsAnswerToo(t *testing.T) {
	var talk []fakeagent.Step
	for range 200 {
		talk = append(talk, fakeagent.Step{SleepMS: 30}, fakeagent.Step{Out: `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":""}]}}`})
	}
	w := newWorld(t, "claude", stubborn(talk...))
	w.srv.set(func(f *fakeServer) { f.awayFor["watch"] = true }) // only the items answer tells
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitFor(t, "the accept", func(f *fakeServer) bool { return f.runs[run].accepted != nil })
	eventually(t, "the program's child", func() bool { return child(w.record) != 0 })
	at := time.Now()
	w.srv.askForce(run)
	forced(t, w, run, at)
}

func TestARunClaimedAgainGoesOnFromTheOrdinalTheServerHasUpTo(t *testing.T) {
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	run := w.srv.request(w.claim("SVA-12"))
	w.srv.set(func(f *fakeServer) {
		for ordinal := 1; ordinal <= 6; ordinal++ { // an earlier claim's
			f.runs[run].items[ordinal] = RunItem{Ordinal: ordinal, Kind: ItemText, State: ItemOK, Body: "earlier", StartedAt: 1}
		}
	})
	w.serve()
	w.srv.waitEnd(t, run)
	items := w.srv.transcript(run)
	if len(items) != 9 || items[5].Body != "earlier" || items[6].Ordinal != 7 || items[6].Body != "I'll add the line." {
		t.Fatalf("the transcript %q", itemsSaid(items))
	}
}
