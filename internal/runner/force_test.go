package runner

import (
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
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
	if end.State != wire.StateStopped || end.Final != "Working." {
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
	if runtime.GOOS == "windows" {
		// Every signal ends the whole job at once: the stop is a force.
		forced(t, w, run, time.Now())
		return
	}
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
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	run := w.srv.request(w.claim("SVA-12"))
	w.srv.set(func(f *fakeServer) {
		for ordinal := 1; ordinal <= 6; ordinal++ { // an earlier claim's
			f.runs[run].items[ordinal] = wire.RunItem{Ordinal: ordinal, Kind: wire.ItemText, State: wire.ItemOK, Body: "earlier", StartedAt: 1}
		}
	})
	w.serve()
	w.srv.waitEnd(t, run)
	items := w.srv.transcript(run)
	if len(items) != 9 || items[5].Body != "earlier" || items[6].Ordinal != 7 || items[6].Body != "I'll add the line." {
		t.Fatalf("the transcript %q", itemsSaid(items))
	}
}

// slowInfra makes the runner's own ladder, and the drain, take far longer
// than any force stop may: a test that ends soon proves the force cut
// them.
func slowInfra(w *world) {
	w.times.ladders.Infra = []system.LadderStep{{Sig: system.SigTerminate, Within: 30 * time.Second}, {Sig: system.SigKill, Within: time.Second}}
	w.times.drain = 30 * time.Second
}

// A run forced before its accept is ended by the server at once: the
// watch hears it ended and forced, and the force wins (no TERM and a
// wait).
func TestARunForcedAndEndedByTheServerIsKilledAtOnce(t *testing.T) {
	w := newWorld(t, "claude", []fakeagent.Step{{Child: true, Stubborn: true}, {SleepMS: 60_000}})
	slowInfra(w)
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the program's child", func() bool { return child(w.record) != 0 })
	at := time.Now()
	w.srv.set(func(f *fakeServer) {
		r := f.runs[run]
		r.stop, r.force, r.state = true, true, wire.StateStopped
	})
	eventually(t, "the program's group ended", func() bool { return !alive(w.starts()[0].PID) && !alive(child(w.record)) })
	if took := time.Since(at); took > 10*time.Second {
		t.Fatalf("the group ended %s after the force", took)
	}
}

// A force stop asked while the program's output is drained (its leader
// ended, a child holds the pipes) ends what is left at once.
func TestAForceStopCutsTheDrain(t *testing.T) {
	w := newWorld(t, "claude", []fakeagent.Step{
		{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"Working."}]}}`},
		{Child: true, Stubborn: true},
	})
	slowInfra(w)
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitFor(t, "the accept", func(f *fakeServer) bool { return f.runs[run].accepted != nil })
	eventually(t, "the leader's end", func() bool { return child(w.record) != 0 && !alive(w.starts()[0].PID) })
	at := time.Now()
	w.srv.askForce(run)
	w.srv.waitEnd(t, run)
	if took := time.Since(at); took > 10*time.Second || alive(child(w.record)) {
		t.Fatalf("the run ended %s after the force, its child alive: %v", took, alive(child(w.record)))
	}
}

// A force stop that cuts the idle watchdog's ladder ends the run stopped,
// not idle.
func TestAForceDuringTheIdleLadderEndsTheRunStopped(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("every signal ends the whole job at once: there is no ladder to cut")
	}
	w := newWorld(t, "claude", stubborn(fakeagent.Step{SleepMS: 60_000}))
	w.times.ladders.Stop = []system.LadderStep{{Sig: system.SigInterrupt, Within: 30 * time.Second}, {Sig: system.SigKill, Within: time.Second}}
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitFor(t, "the accept", func(f *fakeServer) bool { return f.runs[run].accepted != nil })
	eventually(t, "the program's child", func() bool { return child(w.record) != 0 })
	w.clock.holdAwake()
	for range 62 {
		w.clock.advance(30 * time.Second)
		time.Sleep(3 * w.times.renew)
		if slices.ContainsFunc(fakeagent.Records(w.record), func(r fakeagent.Record) bool { return r.Signal != "" }) {
			break // the idle ladder's SIGINT
		}
	}
	w.srv.askForce(run)
	if end := w.srv.waitEnd(t, run); end.State != wire.StateStopped {
		t.Fatalf("the end: %+v", end)
	}
}
