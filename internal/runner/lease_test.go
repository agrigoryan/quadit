package runner

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

func TestAClaimThatLapsesBeforeTheAcceptIsDroppedHere(t *testing.T) {
	t.Parallel()
	// The program works but has said nothing that accepts the run.
	w := newWorld(t, "claude", []fakeagent.Step{working[0], working[2]})
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the program's start", func() bool { return len(w.starts()) == 1 })
	// No renewal taken from now on; not handed out again here.
	w.srv.set(func(f *fakeServer) {
		f.awayFor["renew"], f.awayFor["watch"], f.awayFor["items"] = true, true, true
		f.computer.Paused = true
	})
	w.clock.jump(time.Minute) // a sleep: the lease passed with no renewal taken
	eventually(t, "the run dropped", func() bool { return len(w.open()) == 0 })
	if alive(w.starts()[0].PID) || w.srv.run(run).end != nil {
		t.Fatal("the program runs on, or the run was reported")
	}
	if !strings.Contains(w.out.String(), "its claim lapsed") {
		t.Fatalf("not said:\n%s", w.out.String())
	}
}

func TestARunningRunTheServerTookNoRenewalOfIsStopped(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitFor(t, "the accept", func(f *fakeServer) bool { return f.runs[run].accepted != nil })
	k := w.key(w.srv.run(run).claim)
	eventually(t, "the accept taken, as the runner knows it", func() bool {
		var rec runRecord
		return system.ReadJSONFile(k.record(w.dir), &rec) == nil && rec.AcceptSent
	})
	// The server away for every report of the run's: one that got through
	// after the jump (a write of its transcript, say) would be answered
	// claim lost, the server's lease being past by then, and the run lost
	// here instead of stopped for want of a renewal.
	w.srv.set(func(f *fakeServer) { f.awayFor["renew"], f.awayFor["watch"], f.awayFor["items"] = true, true, true })
	w.clock.jump(4 * time.Minute)
	time.Sleep(100 * time.Millisecond)
	if !alive(w.starts()[0].PID) {
		t.Fatalf("stopped before five minutes without a renewal:\n%s", w.out.String())
	}
	w.clock.jump(2 * time.Minute)
	eventually(t, "the program stopped", func() bool { return !alive(w.starts()[0].PID) })
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(w.out.String(), "no renewal taken for 5m0s"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			log, _ := os.ReadFile(filepath.Join(w.dir, "logs", run+".log"))
			t.Fatalf("not said that no renewal was taken; the runner said:\n%s\n%s", w.out.String(), log)
		}
	}
	// The server, whose claim lapsed long ago, refuses the end as a claim
	// lost: the runner drops it, and the server ends the run itself.
	eventually(t, "the run dropped", func() bool { return len(w.open()) == 0 })
}

func TestAClaimIsCountedByThisComputersClockAlone(t *testing.T) {
	t.Parallel()
	// The server's clock is a minute behind: its claimed_until is past by
	// this computer's clock as soon as it is given.
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	w.srv.now = func() time.Time { return w.clock.Now().Add(-time.Minute) }
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone {
		t.Fatalf("the end: %+v", end)
	}
}

func TestAClockSetBackDoesNotHideTheTimeAClaimWentUnrenewed(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", []fakeagent.Step{working[0], working[2]}) // never accepts
	w.srv.set(func(f *fakeServer) { f.computer.Paused = true })
	run := w.srv.request(w.claim("SVA-12"))
	w.srv.set(func(f *fakeServer) { f.computer.Paused = false })
	w.serve()
	eventually(t, "the program's start", func() bool { return len(w.starts()) == 1 })
	w.srv.set(func(f *fakeServer) {
		f.awayFor["renew"], f.awayFor["watch"], f.awayFor["items"] = true, true, true
		f.computer.Paused = true
	})
	w.clock.holdAwake()
	w.clock.jump(-10 * time.Minute) // the clock set back
	w.clock.advance(50 * time.Second)
	eventually(t, "the run dropped", func() bool { return len(w.open()) == 0 })
	if alive(w.starts()[0].PID) || w.srv.run(run).end != nil {
		t.Fatal("the program runs on, or the run was reported")
	}
}

func TestTheLeaseIsTheOneTheServerSays(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", []fakeagent.Step{working[0], working[2]}) // never accepts
	w.srv.lease = 2 * time.Minute
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the program's start", func() bool { return len(w.starts()) == 1 })
	w.srv.set(func(f *fakeServer) {
		f.awayFor["renew"], f.awayFor["watch"], f.awayFor["items"] = true, true, true
		f.computer.Paused = true
	})
	w.clock.jump(time.Minute)
	time.Sleep(100 * time.Millisecond)
	if !alive(w.starts()[0].PID) {
		t.Fatal("dropped within the lease")
	}
	w.clock.jump(90 * time.Second)
	eventually(t, "the run dropped", func() bool { return len(w.open()) == 0 })
	if w.srv.run(run).end != nil {
		t.Fatal("the run was reported")
	}
}

func TestARenewalOnItsWayIsWaitedForBeforeAClaimIsTakenForLapsed(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", []fakeagent.Step{working[0], working[2]}) // never accepts
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the program's start", func() bool { return len(w.starts()) == 1 })
	w.srv.set(func(f *fakeServer) {
		f.awayFor["renew"], f.awayFor["watch"], f.awayFor["items"] = true, true, true
		f.computer.Paused = true
	})
	w.clock.jump(30 * time.Second) // no renewal taken for 30 s
	gate := make(chan struct{})
	renewals := func() int {
		return len(slices.DeleteFunc(w.srv.callsSoFar(), func(c string) bool { return c != "renew "+run }))
	}
	before := renewals()
	w.srv.set(func(f *fakeServer) { f.awayFor["renew"] = false; f.renewGate = gate })
	eventually(t, "a renewal on its way", func() bool { return renewals() > before })
	w.clock.jump(25 * time.Second) // 55 s since the last taken, 25 since the one on its way was asked
	time.Sleep(100 * time.Millisecond)
	if !alive(w.starts()[0].PID) {
		t.Fatal("dropped while a renewal was on its way")
	}
	w.srv.set(func(f *fakeServer) { f.renewGate = nil })
	close(gate)
	time.Sleep(100 * time.Millisecond)
	if !alive(w.starts()[0].PID) || len(w.open()) != 1 {
		t.Fatal("dropped though the renewal was taken")
	}
}

// While the watchdog waits for a renewal on its way, a stop (or the claim
// lost) still stops the program: the wait holds nothing else back.
func TestAStopIsSeenWhileARenewalOnItsWayIsWaitedFor(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", []fakeagent.Step{working[0], working[2]}) // never accepts
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the program's start", func() bool { return len(w.starts()) == 1 })
	gate := make(chan struct{})
	renewals := func() int {
		return len(slices.DeleteFunc(w.srv.callsSoFar(), func(c string) bool { return c != "renew "+run }))
	}
	before := renewals()
	w.srv.set(func(f *fakeServer) { f.renewGate = gate; f.computer.Paused = true })
	eventually(t, "a renewal on its way", func() bool { return renewals() > before })
	w.clock.jump(time.Minute) // past the lease: the watchdog waits for the renewal
	time.Sleep(50 * time.Millisecond)
	w.srv.askStop(run)
	eventually(t, "the program stopped while the renewal is held", func() bool { return !alive(w.starts()[0].PID) })
	// (The server, its claim lapsed too, says it is no longer this
	// computer's: either is seen while the renewal is held.)
	w.srv.set(func(f *fakeServer) { f.renewGate = nil })
	close(gate)
	eventually(t, "the run let go of", func() bool { return len(w.open()) == 0 })
}

func TestAProgramIsNotStartedNineMinutesAfterItsClaim(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	w.srv.lease = time.Hour // renewed all along, as the folder is waited for
	setup, err := ReadSetup(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	folder, _ := setup.FolderFor("SVA")
	held, err := folderLock(w.dir, folder.Identity)
	if err != nil || system.TryLock(held) != nil {
		t.Fatalf("the folder's lock: %v", err)
	}
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the wait said", func() bool { return strings.Contains(w.out.String(), "waiting for the folder") })
	w.srv.set(func(f *fakeServer) { f.computer.Paused = true })
	w.clock.jump(9*time.Minute + time.Second)
	held.Close()
	eventually(t, "the run dropped", func() bool { return len(w.open()) == 0 })
	if len(w.starts()) != 0 || w.srv.run(run).end != nil {
		t.Fatalf("%d starts; the end %+v", len(w.starts()), w.srv.run(run).end)
	}
	if !strings.Contains(w.out.String(), "not started, or its accept not taken, within 9m0s of its claim") {
		t.Fatalf("not said:\n%s", w.out.String())
	}
}

func TestAServerThatAnswersNothingAtOnceIsNotAskedInASpin(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	w.srv.atOnce = true
	w.serve()
	count := func() int {
		n := 0
		for _, c := range w.srv.callsSoFar() {
			if c == "claim" {
				n++
			}
		}
		return n
	}
	// From the first claim on (a start probes the programs first, slowly
	// under the race detector).
	eventually(t, "a first claim", func() bool { return count() > 0 })
	before := count()
	time.Sleep(300 * time.Millisecond)
	// The wait grows from 5 ms to 20 ms (testTimings): some tens at most.
	if claims := count() - before; claims > 60 || claims == 0 {
		t.Fatalf("%d claims in 300 ms", claims)
	}
}

func TestAClaimGrantedLateInItsWaitIsCountedFromItsAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	w.srv.set(func(f *fakeServer) {
		// The first renewal, which confirms the claim, taken; none after:
		// the lease counted from that one alone.
		renewed := false
		f.awayFor["watch"] = true
		f.onCall = func(name string) {
			if strings.HasPrefix(name, "renew ") {
				f.awayFor["renew"] = renewed
				renewed = true
			}
		}
		f.grantLate = func() { w.clock.jump(50 * time.Second) }
	})
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone {
		t.Fatalf("the end: %+v\n%s", end, w.out.String())
	}
}

func TestARunRenewsItsClaimFirstAndIsDroppedWhenThatIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	w.srv.set(func(f *fakeServer) { f.refuse["renew"] = true })
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the drop said", func() bool { return strings.Contains(w.out.String(), "lost before it started") })
	time.Sleep(100 * time.Millisecond)
	if len(w.starts()) != 0 || w.srv.run(run).end != nil || len(w.open()) != 0 {
		t.Fatalf("%d starts, end %+v, open %v", len(w.starts()), w.srv.run(run).end, w.open())
	}
	calls := w.srv.callsSoFar()
	at := slices.Index(calls, "claim")
	if at < 0 || !slices.ContainsFunc(calls[at+1:], func(c string) bool { return strings.HasPrefix(c, "renew ") }) ||
		slices.ContainsFunc(calls[at+1:], func(c string) bool { return !strings.HasPrefix(c, "renew ") && !strings.HasPrefix(c, "claim") }) {
		t.Fatalf("calls: %v", calls)
	}
}

// No program is let go of without a renewal the server took: failures
// that pass are tried again within the time to start.
func TestAProgramStartsOnlyOnceARenewalOfItsClaimWasTaken(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	w.srv.set(func(f *fakeServer) { f.failAs["renew"] = http.StatusBadGateway })
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	renewals := func() int {
		return len(slices.DeleteFunc(w.srv.callsSoFar(), func(c string) bool { return c != "renew "+run }))
	}
	eventually(t, "renewals that failed", func() bool { return renewals() > 5 })
	if len(w.starts()) != 0 {
		t.Fatal("started on a claim no renewal of was taken")
	}
	w.srv.set(func(f *fakeServer) { delete(f.failAs, "renew") })
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone || len(w.starts()) != 1 {
		t.Fatalf("the end %+v, %d starts\n%s", end, len(w.starts()), w.out.String())
	}
}

// After a long wait for its folder, a program starts only once a renewal
// of its claim was taken again.
func TestAfterALongWaitForTheFolderTheClaimIsConfirmedAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	setup, err := ReadSetup(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	folder, _ := setup.FolderFor("SVA")
	held, err := folderLock(w.dir, folder.Identity)
	if err != nil || system.TryLock(held) != nil {
		t.Fatalf("the folder's lock: %v", err)
	}
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the wait said", func() bool { return strings.Contains(w.out.String(), "waiting for the folder") })
	w.srv.set(func(f *fakeServer) { f.failAs["renew"] = http.StatusServiceUnavailable })
	w.clock.jump(20 * time.Second) // a third of the lease past the last renewal taken
	held.Close()
	eventually(t, "the renewal before the start failed", func() bool { return strings.Contains(w.out.String(), "before its program starts failed") })
	if len(w.starts()) != 0 {
		t.Fatal("started after a long wait on a claim not confirmed again")
	}
	w.srv.set(func(f *fakeServer) { delete(f.failAs, "renew") })
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone || len(w.starts()) != 1 {
		t.Fatalf("the end %+v, %d starts", end, len(w.starts()))
	}
}

func TestAClaimNoRenewalOfIsTakenWithinTheTimeToStartIsDroppedUnstarted(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	w.srv.set(func(f *fakeServer) { f.failAs["renew"] = http.StatusServiceUnavailable })
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "a renewal that failed", func() bool { return strings.Contains(w.out.String(), "503") })
	w.srv.set(func(f *fakeServer) { f.computer.Paused = true })
	w.clock.jump(9*time.Minute + time.Second)
	eventually(t, "the drop said", func() bool { return strings.Contains(w.out.String(), "within the time to start") })
	if len(w.starts()) != 0 || w.srv.run(run).end != nil || len(w.open()) != 0 {
		t.Fatalf("%d starts, end %+v, open %v", len(w.starts()), w.srv.run(run).end, w.open())
	}
}

// The time for the accept holds while the program runs too: one that
// did not take the task on in time is stopped and the run dropped.
func TestAProgramThatDoesNotAcceptInTimeIsStoppedWhileItRuns(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", []fakeagent.Step{working[0], working[2]}) // never accepts
	run := w.srv.request(w.claim("SVA-12"))
	w.srv.lease = time.Hour
	w.serve()
	eventually(t, "the program's start", func() bool { return len(w.starts()) == 1 })
	w.srv.set(func(f *fakeServer) { f.computer.Paused = true })
	w.clock.jump(9*time.Minute + time.Second)
	eventually(t, "the program stopped", func() bool { return !alive(w.starts()[0].PID) })
	eventually(t, "the run dropped", func() bool { return len(w.open()) == 0 })
	if w.srv.run(run).end != nil || !strings.Contains(w.out.String(), "its accept not taken, within 9m0s") {
		t.Fatalf("the end %+v\n%s", w.srv.run(run).end, w.out.String())
	}
}

// A renewal that keeps failing is said, with the answer's status, at most
// once a minute.
func TestARenewalThatKeepsFailingIsSaidOnceAMinuteWithItsStatus(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitFor(t, "the accept", func(f *fakeServer) bool { return f.runs[run].accepted != nil })
	w.srv.set(func(f *fakeServer) { f.failAs["renew"] = http.StatusServiceUnavailable })
	renewals := func() int {
		return len(slices.DeleteFunc(w.srv.callsSoFar(), func(c string) bool { return c != "renew "+run }))
	}
	before := renewals()
	eventually(t, "renewals that failed", func() bool { return renewals() > before+10 })
	said := strings.Count(w.out.String(), "renewing run "+run+" failed")
	if said != 1 || !strings.Contains(w.out.String(), "503") {
		t.Fatalf("said %d times:\n%s", said, w.out.String())
	}
	w.srv.askStop(run)
	w.srv.waitStopped(t, run)
}
