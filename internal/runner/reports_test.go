package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// working is a program that says it started and works until stopped.
var working = []fakeagent.Step{
	{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
	{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"Working."}]}}`},
	{UntilSignal: []string{"{}"}},
}

func TestAnEndTheServerRefusesIsKeptAsideAndSaid(t *testing.T) {
	t.Parallel()
	// A done refused 400 is an ordinary refusal, not a stop: kept as it
	// is. A run not found, or gone, keeps its end too, as does a 409 whose
	// reason could not be read.
	for _, status := range []int{400, 404, 409, 410, 422} {
		w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
		w.srv.refuseHard["end"] = status
		run := w.srv.request(w.claim("SVA-12"))
		w.serve()
		eventually(t, "the refusal said", func() bool { return strings.Contains(w.out.String(), "THE SERVER REFUSED ITS END") })
		kept, err := filepath.Glob(filepath.Join(w.dir, "refused", run+"_*", "end.json"))
		if err != nil || len(kept) != 1 || len(w.open()) != 0 || w.srv.run(run).end != nil {
			t.Fatalf("%d: kept %v (%v), open %v", status, kept, err, w.open())
		}
		var e runEnd
		if err := system.ReadJSONFile(kept[0], &e); err != nil || e.End.State != wire.StateDone || w.srv.run(run).ends != 0 {
			t.Fatalf("%d: the end kept %+v (%v)", status, e, err)
		}
		_ = w.stop()
	}
}

// A run the server no longer knows (404) while it works is stopped, and
// its files kept aside, not deleted: only a claim_lost lets them go.
func TestARunNotFoundWhileItWorksIsKeptAsideNotDeleted(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitFor(t, "the accept", func(f *fakeServer) bool { return f.runs[run].accepted != nil })
	w.srv.set(func(f *fakeServer) { f.refuseHard["watch"] = http.StatusNotFound })
	eventually(t, "the program stopped", func() bool { return !alive(w.starts()[0].PID) })
	eventually(t, "kept aside", func() bool {
		kept, _ := filepath.Glob(filepath.Join(w.dir, "refused", run+"_*", "record.json"))
		return len(kept) == 1
	})
	// The runner says so after it has moved them: its words are waited for too.
	eventually(t, "said kept", func() bool { return strings.Contains(w.out.String(), "its files are kept in") })
	if len(w.open()) != 0 {
		t.Fatalf("open %v\n%s", w.open(), w.out.String())
	}
}

// An end waiting when the server says the computer is gone is kept aside.
func TestAnEndWaitingWhenTheComputerIsGoneIsKeptAside(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	w.srv.awayFor["end"] = true
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the end written", func() bool {
		ends, _ := filepath.Glob(filepath.Join(w.dir, "runs", run+"_*", "end.json"))
		return len(ends) == 1
	})
	w.srv.set(func(f *fakeServer) { delete(f.awayFor, "end"); f.gone = true })
	eventually(t, "kept aside", func() bool {
		kept, _ := filepath.Glob(filepath.Join(w.dir, "refused", run+"_*", "end.json"))
		return len(kept) == 1
	})
	if w.srv.run(run).end != nil {
		t.Fatal("reported")
	}
}

func TestStepsAnsweredStopRequestedStopTheProgramAtOnce(t *testing.T) {
	t.Parallel()
	step := func(what string) fakeagent.Step {
		return fakeagent.Step{Out: `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"description":"` + what + `"}}]}}`}
	}
	w := newWorld(t, "claude", []fakeagent.Step{working[0], step("one"), {SleepMS: 300}, step("two"), {SleepMS: 300}, step("three"), {UntilSignal: []string{"{}"}}})
	w.srv.awayFor["watch"] = true // the stop is not heard by the watch
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitFor(t, "the accept", func(f *fakeServer) bool { return f.runs[run].accepted != nil })
	w.srv.askStop(run)
	if end := w.srv.waitEnd(t, run); end.State != wire.StateStopped {
		t.Fatalf("the end: %+v", end)
	}
	if alive(w.starts()[0].PID) {
		t.Fatal("the program runs on")
	}
}

func TestAnEndNotWrittenDownIsNeverSentAndKeepsItsFolderClosed(t *testing.T) {
	w := newWorld(t, "claude", append([]fakeagent.Step{{SleepMS: 300}}, fixture("claude-fresh", 0, "")...), fixture("claude-fresh", 0, ""))
	w.srv.anyFolder = true
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the program's start", func() bool { return len(w.starts()) == 1 })
	failWrites(t, func(path string) bool { return filepath.Base(path) == endName }) // a full disk, as the end is written
	eventually(t, "the end not written said", func() bool { return strings.Contains(w.out.String(), "its end could not be written down") })
	next := w.srv.request(w.claim("SVA-13"))
	eventually(t, "the next run claimed", func() bool { return w.srv.run(next).state == "claimed" })
	if r := w.srv.run(run); r.end != nil || len(w.starts()) != 1 {
		t.Fatalf("an end sent from memory (%+v), or a start in the folder kept closed (%d)", r.end, len(w.starts()))
	}
}

// A stop during which a run's end could not be written down is no clean
// stop: Serve says so (quadit runner serve exits 1 with it), though the
// stop was asked.
func TestAStopThatCouldNotWriteAnEndIsNoCleanStop(t *testing.T) {
	w := newWorld(t, "claude", working)
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitFor(t, "the accept", func(f *fakeServer) bool { return f.runs[run].accepted != nil })
	failWrites(t, func(path string) bool { return filepath.Base(path) == endName }) // a full disk, as the end is written
	err := w.stop()
	if !errors.Is(err, ErrNotKept) || !strings.Contains(err.Error(), run) || !strings.Contains(err.Error(), "its end") {
		t.Fatalf("the stop returned %v", err)
	}
	if w.srv.run(run).end != nil {
		t.Fatal("an end sent from memory")
	}
}

func TestAnAcceptRefusedOnceIsSentAgainOnlyWithTheEnd(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", append([]fakeagent.Step{working[0], working[1], {SleepMS: 300}}, fixture("claude-fresh", 0, "")...))
	w.srv.refuseHard["accept"] = 400
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	accepts := func(f *fakeServer) int {
		return len(slices.DeleteFunc(slices.Clone(f.calls), func(c string) bool { return c != "accept "+run }))
	}
	w.srv.waitFor(t, "the accept", func(f *fakeServer) bool { return slices.Contains(f.calls, "accept "+run) })
	time.Sleep(20 * w.times.items) // not sent again while the run works
	w.srv.set(func(f *fakeServer) {
		if n := accepts(f); n != 1 {
			t.Errorf("the accept was sent %d times", n)
		}
	})
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone || w.srv.run(run).accepted == nil {
		t.Fatalf("the end: %+v, accepted %v", end, w.srv.run(run).accepted)
	}
}

// An accept the server refuses for good makes the run fail, never done.
func TestAnAcceptRefusedForGoodEndsTheRunFailed(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	w.srv.failAs["accept"] = http.StatusBadRequest
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	end := w.srv.waitEnd(t, run)
	if end.State != wire.StateFailed || end.Reason != wire.ReasonProgramError || !strings.Contains(end.Final, "refused the report that the program took the task on") {
		t.Fatalf("the end: %+v", end)
	}
}

// Codex's accept names its session: one it takes the task on before it
// says its thread waits for it; never said, the run fails.
func TestCodexsAcceptWaitsForItsSession(t *testing.T) {
	t.Parallel()
	const thread = "55555555-5555-4555-8555-555555555555"
	late := []fakeagent.Step{
		{Out: `{"type":"turn.started"}`},
		{Out: `{"type":"item.completed","item":{"id":"item_0","type":"reasoning","text":"Reading."}}`},
		{Out: `{"type":"thread.started","thread_id":"` + thread + `"}`},
		{Out: `{"type":"item.completed","item":{"id":"item_1","type":"agent_message","text":"Done."}}`},
		{Out: `{"type":"turn.completed"}`},
	}
	never := []fakeagent.Step{late[0], late[1], late[3], late[4]}
	w := newWorld(t, "codex", late, never)
	w.srv.anyFolder = true
	first := w.srv.request(w.claim("SVA-12"))
	w.serve()
	if end := w.srv.waitEnd(t, first); end.State != wire.StateDone || w.srv.run(first).accepted == nil || w.srv.run(first).accepted.ProgramSession != thread {
		t.Fatalf("the end %+v, accepted %+v", end, w.srv.run(first).accepted)
	}
	second := w.srv.request(w.claim("SVA-13"))
	end := w.srv.waitEnd(t, second)
	if end.State != wire.StateFailed || end.Reason != wire.ReasonProgramError || w.srv.run(second).accepted != nil || len(w.starts()) != 2 {
		t.Fatalf("the end %+v, accepted %+v, %d starts", end, w.srv.run(second).accepted, len(w.starts()))
	}
}

// lostNotice is the notice a transcript's items let go of make, and how
// many it says; -1 for none.
func lostNotice(items []wire.RunItem) (wire.RunItem, int) {
	for _, it := range items {
		var n int
		if _, err := fmt.Sscanf(it.Title, "%d items of this run could not be sent", &n); err == nil && it.Kind == wire.ItemNotice {
			return it, n
		}
	}
	return wire.RunItem{}, -1
}

// An item the server refuses is let go of alone: its neighbors in the
// write are sent, and a notice says one was not.
func TestAnItemRefusedIsSaidAndItsNeighborsAreSent(t *testing.T) {
	t.Parallel()
	steps := []fakeagent.Step{{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`}}
	for i := range 3 {
		steps = append(steps, fakeagent.Step{Out: fmt.Sprintf(`{"type":"assistant","message":{"content":[{"type":"text","text":"Saying %d."}]}}`, i)})
	}
	steps = append(steps, fakeagent.Step{SleepMS: 200},
		fakeagent.Step{Out: `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t9","name":"Bash","input":{"command":"make last"}}]}}`},
		fakeagent.Step{Out: `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t9","content":"ok"}]}}`},
		fakeagent.Step{Out: `{"type":"result","subtype":"success","is_error":false,"result":"ok"}`})
	w := newWorld(t, "claude", steps)
	w.srv.set(func(f *fakeServer) { f.refuseItem = func(it wire.RunItem) bool { return it.Body == "Saying 1." } })
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitEnd(t, run)
	items := w.srv.transcript(run)
	texts := itemsSaid(slices.DeleteFunc(slices.Clone(items), func(it wire.RunItem) bool { return it.Kind != wire.ItemText }))
	_, lost := lostNotice(items)
	if lost != 1 || !slices.Equal(texts, []string{"text ok Saying 0.", "text ok Saying 2."}) || !slices.ContainsFunc(items, func(it wire.RunItem) bool { return it.Title == "make last" && it.State == wire.ItemOK }) {
		t.Fatalf("the transcript %q", itemsSaid(items))
	}
}

func TestAnEndBeingSentHoldsNeitherASlotNorAFolder(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	w.srv.computer.Parallel = 1
	w.srv.anyFolder = true
	w.srv.awayFor["end"] = true
	first := w.srv.request(w.claim("SVA-12"))
	second := w.srv.request(w.claim("SVA-13"))
	w.serve()
	eventually(t, "the second run's start", func() bool { return len(w.starts()) == 2 })
	w.srv.set(func(f *fakeServer) { delete(f.awayFor, "end") })
	for _, run := range []string{first, second} {
		if end := w.srv.waitEnd(t, run); end.State != wire.StateDone {
			t.Fatalf("the end: %+v", end)
		}
	}
}

// The computer gone, heard while renewing the claim of a run whose end
// waits, stops serving as it does anywhere else.
func TestTheComputerGoneHeardWhileAnEndWaitsStopsServing(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	w.srv.awayFor["end"] = true
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the end written and waiting", func() bool {
		ends, _ := filepath.Glob(filepath.Join(w.dir, "runs", run+"_*", endName))
		return len(ends) == 1 && len(w.starts()) == 1 && !alive(w.starts()[0].PID)
	})
	w.srv.set(func(f *fakeServer) { f.goneFor["renew"] = true })
	select {
	case err := <-w.done:
		w.cancel = nil
		if !errors.Is(err, wire.ErrComputerGone) {
			t.Fatalf("serving ended with %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("serving goes on with the computer gone")
	}
}

// The first claim's program says nothing, so it is never accepted: the
// server hands a run out again only while it was not (a lapse of an
// accepted run cannot happen, and the fake refuses to make one).
func TestARunClaimedAgainIsWorkedByItsNewClaimAlone(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", []fakeagent.Step{{UntilSignal: []string{"{}"}}}, fixture("claude-fresh", 0, ""))
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the program's start", func() bool { return len(w.starts()) == 1 })
	w.srv.lapse(run) // handed out again: to this computer, as the next claim
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone {
		t.Fatalf("the end: %+v", end)
	}
	if len(w.starts()) != 2 || alive(w.starts()[0].PID) {
		t.Fatal("the first claim's program still runs")
	}
	eventually(t, "the run's files dropped", func() bool { return len(w.open()) == 0 })
}

func TestAClaimWhoseIDsAreNotIDsIsPassedOverAndNothingIsWritten(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	w.srv.claimID = "../../escape"
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the run passed over", func() bool { return strings.Contains(w.out.String(), "a run passed over") })
	if len(w.starts()) != 0 || w.srv.run(run).end != nil {
		t.Fatal("a run of ids not ids was worked")
	}
	if _, err := os.Stat(filepath.Join(w.dir, "escape")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("written outside the runs: %v", err)
	}
	if left, err := OpenRuns(w.dir); err != nil || len(left) != 0 {
		t.Fatalf("runs left: %v %v", left, err)
	}
}

func TestAnEndDoneThatRacedAStopIsSentAgainStoppedAndItsTranscriptIsStillTaken(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	w.srv.set(func(f *fakeServer) { f.awayFor["end"], f.awayFor["items"] = true, true })
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the program's end", func() bool {
		raw, _ := os.ReadFile(filepath.Join(w.dir, "logs", run+".log"))
		return strings.Contains(string(raw), "1 ended")
	})
	w.srv.waitFor(t, "the accept", func(f *fakeServer) bool { return f.runs[run].accepted != nil })
	w.srv.askStop(run) // after the program ended done, before its end got through
	w.srv.set(func(f *fakeServer) { f.awayFor["end"], f.awayFor["items"] = false, false })
	end := w.srv.waitEnd(t, run)
	eventually(t, "the end known taken", func() bool {
		left, err := OpenRuns(w.dir)
		return err == nil && len(left) == 0
	})
	r := w.srv.run(run)
	if end.State != wire.StateStopped || end.Final != "Added a line saying hello to README." || r.ends != 1 || r.writesAfterStop == 0 || len(r.items) == 0 {
		t.Fatalf("the end %+v, %d ends, %d writes after the stop, %d items", end, r.ends, r.writesAfterStop, len(r.items))
	}
	if _, err := os.Stat(filepath.Join(w.dir, "refused")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("kept aside: %v", err)
	}
}

// failWrites makes the runner's writes of files fail while fail says so.
func failWrites(t *testing.T, fail func(path string) bool) {
	t.Helper()
	failWritesOf(t, func(path string, _ []byte) bool { return fail(path) })
}

// failWritesOf is failWrites, told what is written too.
func failWritesOf(t *testing.T, fail func(path string, data []byte) bool) {
	t.Helper()
	system.WriteFault.Store(&fail)
	t.Cleanup(func() { system.WriteFault.Store(nil) })
}

// heldRecord is whether data is a run's record naming its program, held
// (a positive pid and its start): the write a held launcher waits on.
func heldRecord(path string, data []byte) bool {
	var rec runRecord
	return filepath.Base(path) == recordName && json.Unmarshal(data, &rec) == nil && rec.PID > 1 && rec.Started != ""
}

func TestAnAcceptNotWrittenDownIsNotSent(t *testing.T) {
	w := newWorld(t, "claude", []fakeagent.Step{working[0], {SleepMS: 300}, working[1], working[2]})
	var failing atomic.Bool
	failWrites(t, func(path string) bool { return failing.Load() && filepath.Base(path) == recordName })
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the program's start", func() bool { return len(w.starts()) == 1 })
	failing.Store(true)
	time.Sleep(600 * time.Millisecond)
	if slices.Contains(w.srv.callsSoFar(), "accept "+run) {
		t.Fatal("an accept not written down was sent")
	}
	failing.Store(false)
	w.srv.waitFor(t, "the accept", func(f *fakeServer) bool { return f.runs[run].accepted != nil })
}

// Items refused in the last writes, at the run's end, are said too: the
// server refuses the writes that hold them, and the notice comes after.
func TestTheLastItemsRefusedAreSaidToo(t *testing.T) {
	t.Parallel()
	text := `{"type":"assistant","message":{"content":[{"type":"text","text":"Done."}]}}`
	w := newWorld(t, "claude", []fakeagent.Step{working[0], {SleepMS: 200}, {Out: text}, {Out: text}, {Out: `{"type":"result","subtype":"success","is_error":false,"result":"ok"}`}})
	w.times.items = time.Hour
	w.srv.set(func(f *fakeServer) { f.refuseItem = func(it wire.RunItem) bool { return it.Body == "Done." } })
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitEnd(t, run)
	items := w.srv.transcript(run)
	var refused []string
	w.srv.set(func(f *fakeServer) {
		for _, write := range f.refused {
			refused = append(refused, itemsSaid(write)...)
		}
	})
	lost, last := 0, 0
	for _, it := range items {
		if _, n := lostNotice([]wire.RunItem{it}); n > 0 {
			lost, last = lost+n, it.Ordinal
		}
	}
	if lost != 2 || !slices.Contains(refused, "text ok Done.") || slices.ContainsFunc(items, func(it wire.RunItem) bool { return it.Body == "Done." || it.Ordinal > last }) {
		t.Fatalf("the transcript %+v, refused %q", items, refused)
	}
}

func TestATranscriptThatCannotBeSentDoesNotHoldTheEndBackAndTheClaimIsRenewedUntilTheEndIsTaken(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	w.srv.awayFor["items"], w.srv.awayFor["end"] = true, true
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitFor(t, "the claim", func(f *fakeServer) bool { return f.runs[run].claim.Run.ClaimID != "" })
	k := w.key(w.srv.run(run).claim)
	eventually(t, "the end written down", func() bool { _, err := os.Stat(k.end(w.dir)); return err == nil })
	renewals := func() int {
		return len(slices.DeleteFunc(w.srv.callsSoFar(), func(c string) bool { return c != "renew "+run }))
	}
	before := renewals()
	time.Sleep(20 * w.times.renew)
	if renewals() <= before {
		t.Fatal("the claim was not renewed while its end waited")
	}
	w.srv.set(func(f *fakeServer) { f.awayFor["end"] = false }) // the items stay away
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone {
		t.Fatalf("the end: %+v", end)
	}
}

func TestEndsWaitingToBeSentHoldNoGoroutineEach(t *testing.T) {
	var scripts [][]fakeagent.Step
	for range 6 {
		scripts = append(scripts, fixture("claude-fresh", 0, ""))
	}
	w := newWorld(t, "claude", scripts...)
	w.srv.anyFolder, w.srv.computer.Parallel = true, 6
	w.srv.awayFor["end"] = true
	var runs []string
	for i := range 6 { // three to each folder: the runs of one folder go one after another
		runs = append(runs, w.srv.request(w.claim(fmt.Sprintf("%s-%d", []string{"SVA", "GAM"}[i%2], 12+i))))
	}
	w.serve()
	ended := func() bool {
		for _, run := range runs {
			if w.srv.run(run).claim.Run.ClaimID == "" {
				return false
			}
			if _, err := os.Stat(w.key(w.srv.run(run).claim).end(w.dir)); err != nil {
				return false
			}
		}
		return true
	}
	eventually(t, "the ends written down", ended)
	time.Sleep(200 * time.Millisecond)
	waiting := runtime.NumGoroutine()
	w.srv.set(func(f *fakeServer) { f.awayFor["end"] = false })
	for _, run := range runs {
		w.srv.waitEnd(t, run)
	}
	eventually(t, "the runs' files gone", func() bool { return len(w.open()) == 0 })
	time.Sleep(200 * time.Millisecond)
	if delivered := runtime.NumGoroutine(); waiting-delivered >= 4 {
		t.Fatalf("%d goroutines while 6 ends waited, %d once sent", waiting, delivered)
	}
}

func TestTheSameClaimHandedOutTwiceIsWorkedOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working, working)
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the program's start", func() bool { return len(w.starts()) == 1 })
	w.srv.set(func(f *fakeServer) { f.again = append(f.again, f.runs[run].claim) }) // handed out again, the very same claim
	eventually(t, "the claim passed over said", func() bool { return strings.Contains(w.out.String(), "already works here") })
	time.Sleep(100 * time.Millisecond)
	if len(w.starts()) != 1 || !alive(w.starts()[0].PID) {
		t.Fatalf("%d starts; the first runs: %v", len(w.starts()), alive(w.starts()[0].PID))
	}
}

func TestAStopWhileTheProgramIsWrittenDownLetsNothingRun(t *testing.T) {
	w := newWorld(t, "claude", working)
	run := w.srv.request(w.claim("SVA-12"))
	var once sync.Once
	failWritesOf(t, func(path string, data []byte) bool {
		if heldRecord(path, data) { // the program's pid, held: its launcher exists
			once.Do(func() {
				w.srv.askStop(run)
				eventually(t, "the stop answered", func() bool { return slices.Contains(w.srv.callsSoFar(), "stop answered "+run) })
				time.Sleep(100 * time.Millisecond) // from the answer to the run's stop asked
			})
		}
		return false
	})
	w.serve()
	// Not accepted yet, the run ends stopped on the server at once: the
	// runner drops it.
	w.srv.waitStopped(t, run)
	eventually(t, "the run let go of", func() bool { return len(w.open()) == 0 })
	log, _ := os.ReadFile(filepath.Join(w.dir, "logs", run+".log"))
	if len(w.starts()) != 0 || strings.Contains(string(log), "ended: exit") {
		t.Fatalf("the program was let go: %d starts\n%s", len(w.starts()), log)
	}
}

func TestAProgramThatCannotBeWrittenDownIsLetGoOfUnrun(t *testing.T) {
	w := newWorld(t, "claude", working)
	run := w.srv.request(w.claim("SVA-12"))
	var held atomic.Bool
	failWritesOf(t, func(path string, data []byte) bool { return heldRecord(path, data) && !held.Swap(true) })
	w.serve()
	end := w.srv.waitEnd(t, run)
	if end.State != wire.StateFailed || end.Reason != wire.ReasonStartFailed || len(w.starts()) != 0 {
		t.Fatalf("the end: %+v; %d starts", end, len(w.starts()))
	}
}

// The claims of ends waiting are renewed while a delivery hangs: the
// renewals never wait on the deliveries.
func TestTheClaimsOfWaitingEndsAreRenewedWhileADeliveryHangs(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	gate := make(chan struct{})
	w.srv.endGate = gate
	sva := w.srv.request(w.claim("SVA-12"))
	gam := w.srv.request(w.claim("GAM-1"))
	w.serve()
	w.srv.waitFor(t, "a delivery held", func(f *fakeServer) bool {
		return slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, "end held ") })
	})
	eventually(t, "both ends written", func() bool {
		ends, _ := filepath.Glob(filepath.Join(w.dir, "runs", "*", "end.json"))
		return len(ends) == 2
	})
	renewals := func(run string) int {
		return len(slices.DeleteFunc(w.srv.callsSoFar(), func(c string) bool { return c != "renew "+run }))
	}
	a, b := renewals(sva), renewals(gam)
	eventually(t, "both claims renewed while the delivery hangs", func() bool { return renewals(sva) > a+3 && renewals(gam) > b+3 })
	w.srv.set(func(f *fakeServer) { f.endGate = nil })
	close(gate)
	w.srv.waitEnd(t, sva)
	w.srv.waitEnd(t, gam)
}

// A run that ended holds its folder no more, and its record says so.
func TestARunThatEndedSaysItHoldsItsFolderNoMore(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	gate := make(chan struct{})
	defer close(gate)
	w.srv.endGate = gate
	w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the end written", func() bool {
		ends, _ := filepath.Glob(filepath.Join(w.dir, "runs", "*", "end.json"))
		return len(ends) == 1
	})
	var rec runRecord
	eventually(t, "the record let the folder go", func() bool {
		rec = runRecord{}
		paths, _ := filepath.Glob(filepath.Join(w.dir, "runs", "*", "record.json"))
		return len(paths) == 1 && system.ReadJSONFile(paths[0], &rec) == nil && !rec.Holding && rec.FolderID != ""
	})
	lock, err := folderLock(w.dir, rec.FolderID)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := system.TryLock(lock); err != nil { // nothing of the run holds it
		t.Fatal(err)
	}
}

// The runner stopping tries each end once, all within one time, not one
// time for each.
func TestStoppingTriesTheEndsWithinOneTimeInAll(t *testing.T) {
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	w.times.endOnStop = 2 * time.Second
	gate := make(chan struct{})
	defer close(gate)
	w.srv.endGate = gate
	w.srv.request(w.claim("SVA-12"))
	w.srv.request(w.claim("GAM-1"))
	w.serve()
	eventually(t, "both ends written", func() bool {
		ends, _ := filepath.Glob(filepath.Join(w.dir, "runs", "*", "end.json"))
		return len(ends) == 2
	})
	began := time.Now()
	_ = w.stop()
	if took := time.Since(began); took > 3500*time.Millisecond {
		t.Fatalf("stopping took %s", took)
	}
	if left, err := OpenRuns(w.dir); err != nil || len(left) != 2 {
		t.Fatalf("the ends left for the next start: %v, %v", left, err)
	}
}

// A runs folder that cannot be read for a while is read again soon, not
// in an hour.
func TestARunsFolderThatCannotBeReadIsReadAgainSoon(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("a folder's mode does not keep its owner out on Windows")
	}
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	w.srv.awayFor["end"] = true
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	runs := filepath.Join(w.dir, "runs")
	eventually(t, "the end written", func() bool {
		ends, _ := filepath.Glob(filepath.Join(runs, "*", "end.json"))
		return len(ends) == 1
	})
	if err := os.Chmod(runs, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(runs, 0o700) })
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(w.out.String())
		}
	})
	eventually(t, "the failure said", func() bool { return strings.Contains(w.out.String(), "reading the runs folder failed") })
	if err := os.Chmod(runs, 0o700); err != nil {
		t.Fatal(err)
	}
	w.srv.set(func(f *fakeServer) { delete(f.awayFor, "end") })
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone {
		t.Fatalf("the end %+v", end)
	}
}

// A run the server no longer takes as this claim's, said in answer to its
// last items, sends nothing more: no other write, and not its end.
func TestARunLostInItsLastItemsSendsNothingMore(t *testing.T) {
	t.Parallel()
	text := `{"type":"assistant","message":{"content":[{"type":"text","text":"Done."}]}}`
	w := newWorld(t, "claude", []fakeagent.Step{working[0], {SleepMS: 300}, {Out: text}, {Out: `{"type":"result","subtype":"success","is_error":false,"result":"ok"}`}})
	w.times.items = time.Hour // the words go in the last writes
	w.srv.set(func(f *fakeServer) {
		f.refuseItem, f.itemLoses = func(it wire.RunItem) bool { return it.Body == "Done." }, true
	})
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitFor(t, "the refused write", func(f *fakeServer) bool { return len(f.refused) > 0 })
	time.Sleep(500 * time.Millisecond)
	calls := w.srv.callsSoFar()
	var after []string
	w.srv.set(func(f *fakeServer) {
		if len(f.refused) != 1 {
			after = append(after, fmt.Sprint(len(f.refused), " refused writes"))
		}
	})
	if slices.Contains(calls, "end "+run) || len(after) > 0 {
		t.Fatalf("the calls %q %q", calls, after)
	}
}
