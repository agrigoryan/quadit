package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// leave writes a run's record as a runner that stopped would have left it.
func (w *world) leave(c wire.Claim, pid int, started string) {
	w.t.Helper()
	identity, err := system.FolderIdentity(w.folders[c.Task.ProjectKey])
	if err != nil {
		w.t.Fatal(err)
	}
	rec := runRecord{Format: recordFormat, Machine: "3f9c0a7d5e21b864", Host: hostName(), Run: c.Run.ID, Claim: c.Run.ClaimID, Key: c.Task.Key, Program: w.program,
		Folder: w.folders[c.Task.ProjectKey], FolderID: identity, Label: c.FolderLabel, Attempt: 1, PID: pid, Started: started}
	if err := system.WriteJSONFile(w.key(c).record(w.dir), rec); err != nil {
		w.t.Fatal(err)
	}
}

// key is the key of a claim's files.
func (w *world) key(c wire.Claim) runKey {
	w.t.Helper()
	k, err := newRunKey(c.Run.ID, c.Run.ClaimID)
	if err != nil {
		w.t.Fatal(err)
	}
	return k
}

// open are the runs whose files are in the runner's folder.
func (w *world) open() []string {
	w.t.Helper()
	runs, err := OpenRuns(w.dir)
	if err != nil {
		w.t.Fatal(err)
	}
	return runs
}

func TestRecoveryStopsEveryProgramLeftAndWritesEveryEndBeforeSendingOrClaiming(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	var left []wire.Claim
	var cmds []*exec.Cmd
	for _, key := range []string{"SVA-12", "GAM-3"} {
		group, cmd, _, _ := fakeInGroup(t, []fakeagent.Step{{SleepMS: 60_000}})
		c := w.claim(key)
		c.Run.ClaimID = id.New()
		w.srv.claimed(c)
		w.leave(c, group.ID(), group.Started())
		left, cmds = append(left, c), append(cmds, cmd)
	}
	w.srv.request(w.claim("SVA-13"))
	// At the first look at the server of any run left, both programs are
	// stopped already.
	var aliveAtFirstLook atomic.Int32
	aliveAtFirstLook.Store(-1)
	w.srv.onCall = func(name string) {
		if strings.HasPrefix(name, "watch ") && aliveAtFirstLook.Load() < 0 {
			n := int32(0)
			for _, cmd := range cmds {
				if alive(cmd.Process.Pid) {
					n++
				}
			}
			aliveAtFirstLook.Store(n)
		}
	}
	w.serve()
	for _, c := range left {
		if end := w.srv.waitEnd(t, c.Run.ID); end.State != wire.StateFailed || end.Reason != wire.ReasonInterrupted {
			t.Fatalf("the end: %+v", end)
		}
	}
	for _, cmd := range cmds {
		eventually(t, "the program left stopped", func() bool { return !alive(cmd.Process.Pid) })
	}
	// Each run's one look at the server comes after every program was
	// stopped, and before any end is sent or anything claimed.
	if n := aliveAtFirstLook.Load(); n != 0 {
		t.Fatalf("%d programs left still ran at the first look at the server", n)
	}
	calls := w.srv.callsSoFar()
	look0, look1 := slices.Index(calls, "watch "+left[0].Run.ID), slices.Index(calls, "watch "+left[1].Run.ID)
	lastLook := max(look0, look1)
	firstSend := min(slices.Index(calls, "end "+left[0].Run.ID), slices.Index(calls, "end "+left[1].Run.ID))
	if look0 < 0 || look1 < 0 || lastLook > firstSend {
		t.Fatalf("an end sent before every run was looked at: %v", calls)
	}
	if first := slices.Index(calls, "claim"); first >= 0 && first < lastLook {
		t.Fatalf("claimed before the left runs were ended: %v", calls)
	}
}

func TestAStopAskedWhileNoRunnerServedEndsTheRunStopped(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	c := w.claim("SVA-12")
	c.Run.ClaimID = id.New()
	w.srv.claimed(c)
	w.srv.set(func(f *fakeServer) { f.runs[c.Run.ID].state = "running" }) // accepted before the runner stopped
	w.srv.askStop(c.Run.ID)
	w.leave(c, 0, "")
	w.serve()
	if end := w.srv.waitEnd(t, c.Run.ID); end.State != wire.StateStopped {
		t.Fatalf("the end: %+v", end)
	}
}

func TestARunThatCannotBeToldAboutIsLeftAsItIsWithItsFolderClosed(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"record unreadable", "program not told", "end unreadable"} {
		t.Run(how, func(t *testing.T) {
			w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
			c := w.claim("SVA-12")
			c.Run.ClaimID = id.New()
			w.srv.claimed(c)
			k := w.key(c)
			switch how {
			case "record unreadable":
				w.leave(c, 0, "")
				identity, err := system.FolderIdentity(w.folders["SVA"])
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(k.folder(w.dir), []byte(identity+"\n"+w.folders["SVA"]), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(k.record(w.dir), []byte(`{"format":1,"machine":`), 0o600); err != nil {
					t.Fatal(err)
				}
			case "program not told":
				w.leave(c, 1, "darwin:1.000000") // pid 1 is never a program's
			case "end unreadable":
				w.leave(c, 0, "")
				if err := os.WriteFile(k.end(w.dir), []byte("{}"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			sva := w.srv.request(w.claim("SVA-13"))
			gam := w.srv.request(w.claim("GAM-1"))
			w.srv.anyFolder = true
			w.serve()
			// Other folders keep working.
			if end := w.srv.waitEnd(t, gam); end.State != wire.StateDone {
				t.Fatalf("the run in another folder: %+v", end)
			}
			eventually(t, "the closed folder said", func() bool {
				return strings.Contains(w.out.String(), "quadit runner clear "+c.Run.ID)
			})
			if _, err := os.Stat(k.dir(w.dir)); err != nil || w.srv.run(c.Run.ID).end != nil {
				t.Fatalf("the run left was removed, or reported: %v", err)
			}
			looks, err := LookAtRuns(w.dir, "3f9c0a7d5e21b864")
			if err != nil || !slices.ContainsFunc(looks, func(l RunLook) bool { return l.Run == c.Run.ID && l.Closed }) {
				t.Fatalf("status: %+v %v", looks, err)
			}
			if st, err := ReadStatus(t.Context(), w.config(), false); err != nil || !slices.ContainsFunc(st.Closed, func(cl StatusClosed) bool {
				return cl.Why == ClosedCannotTell && cl.Run == c.Run.ID && cl.Words != ""
			}) || !slices.ContainsFunc(st.Runs, func(r StatusRun) bool { return r.Run == c.Run.ID && r.State == RunClosed }) {
				t.Fatalf("status --json says %+v, %v", st, err)
			}
			if err := ClearRun(w.dir, gam, ""); err == nil {
				t.Fatal("a run not closed was cleared while a runner serves")
			}
			if len(w.starts()) != 1 {
				t.Fatal("a run started in the closed folder")
			}
			if err := ClearRun(w.dir, c.Run.ID, ""); err != nil {
				t.Fatal(err)
			}
			if end := w.srv.waitEnd(t, sva); end.State != wire.StateDone {
				t.Fatalf("the run in the folder cleared: %+v", end)
			}
		})
	}
}

func TestARunOfAnotherComputerIsLeftAloneAndSaid(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	c := w.claim("SVA-12")
	c.Run.ClaimID = id.New()
	w.srv.claimed(c)
	w.leave(c, os.Getpid(), "darwin:1.000000")
	k := w.key(c)
	var rec runRecord
	if err := system.ReadJSONFile(k.record(w.dir), &rec); err != nil {
		t.Fatal(err)
	}
	rec.Machine = "0000000000000000"
	if err := system.WriteJSONFile(k.record(w.dir), rec); err != nil {
		t.Fatal(err)
	}
	// Its end, written there too, is neither renewed nor sent from here.
	other := runEnd{Format: recordFormat, Machine: rec.Machine, Host: hostName(), Run: c.Run.ID, Claim: c.Run.ClaimID, End: wire.Ended{ID: id.New(), State: wire.StateDone}}
	if err := system.WriteJSONFile(k.end(w.dir), other); err != nil {
		t.Fatal(err)
	}
	run := w.srv.request(w.claim("SVA-13"))
	w.srv.anyFolder = true
	w.serve()
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone {
		t.Fatalf("the end: %+v", end)
	}
	if !strings.Contains(w.out.String(), "written on another computer (") {
		t.Fatalf("not said:\n%s", w.out.String())
	}
	if _, err := os.Stat(k.record(w.dir)); err != nil || w.srv.run(c.Run.ID).end != nil {
		t.Fatalf("another computer's run was touched: %v", err)
	}
	if calls := w.srv.callsSoFar(); slices.ContainsFunc(calls, func(call string) bool { return strings.HasSuffix(call, " "+c.Run.ID) }) {
		t.Fatalf("a call for another computer's run: %v", calls)
	}
}

func TestNothingButARunsOwnFolderIsEverRemoved(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	keep := filepath.Join(dir, "runs", "keep")
	if err := os.MkdirAll(keep, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, k := range []runKey{{}, {"..", ".."}, {id.New(), ""}, {"{}", id.New()}, {strings.ToUpper(id.New()), id.New()}} {
		if err := dropRunFiles(dir, k); err == nil {
			t.Fatalf("%+v was taken as a run", k)
		}
		if err := keepRefused(dir, k); err == nil {
			t.Fatalf("%+v was taken as a run", k)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("something but a run's folder was removed")
	}
	if _, err := newRunKey("../x", id.New()); err == nil {
		t.Fatal("a path was taken as a run")
	}
}

func TestRecoveryKillsNothingButTheVeryProcessItRecorded(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	c := w.claim("SVA-12")
	c.Run.ClaimID = id.New()
	w.srv.claimed(c)
	// This test's own process, with another start: not the program left.
	w.leave(c, os.Getpid(), "darwin:0.000000")
	w.serve()
	if end := w.srv.waitEnd(t, c.Run.ID); end.Reason != wire.ReasonInterrupted {
		t.Fatalf("the end: %+v", end)
	}
	eventually(t, "the run forgotten", func() bool { return len(w.open()) == 0 })
}

func TestRecoveryDeliversAnEndAlreadyWrittenAsItIs(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	c := w.claim("SVA-12")
	c.Run.ClaimID = id.New()
	w.srv.claimed(c)
	accept := &wire.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true}
	stored := runEnd{Format: recordFormat, Machine: "3f9c0a7d5e21b864", Host: hostName(), Run: c.Run.ID, Claim: c.Run.ClaimID, Accept: accept,
		End: wire.Ended{ID: id.New(), State: wire.StateDone, Final: "All done.", SessionState: wire.SessionOK}}
	w.leave(c, 0, "")
	if err := system.WriteJSONFile(w.key(c).end(w.dir), stored); err != nil {
		t.Fatal(err)
	}
	w.serve()
	if end := w.srv.waitEnd(t, c.Run.ID); !reflect.DeepEqual(end, stored.End) {
		t.Fatalf("delivered %+v, stored %+v", end, stored.End)
	}
	if r := w.srv.run(c.Run.ID); r.accepted == nil || *r.accepted != *accept {
		t.Fatalf("accepted %+v", r.accepted)
	}
}

func TestARunLeftThatIsNoLongerTheComputersIsDropped(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	c := w.claim("SVA-12")
	c.Run.ClaimID = id.New() // the server never gave this claim: it is not the run's
	w.srv.claimed(wire.Claim{Run: c.Run, Task: c.Task})
	w.srv.runs[c.Run.ID].claim.Run.ClaimID = id.New()
	w.leave(c, 0, "")
	w.serve()
	w.srv.waitFor(t, "a claim", func(f *fakeServer) bool { return slices.Contains(f.calls, "claim") })
	if len(w.open()) != 0 || w.srv.run(c.Run.ID).end != nil {
		t.Fatal("the run left was kept, or reported")
	}
}

func TestARunsFolderThatCannotBeReadMeansNoServing(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a folder that cannot be listed is a Unix mode, and root lists any")
	}
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	runs := filepath.Join(w.dir, "runs")
	if err := os.MkdirAll(runs, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(runs, 0o300); err != nil { // written into, not listed
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(runs, 0o700) })
	w.srv.request(w.claim("SVA-12"))
	err := Serve(t.Context(), w.config())
	if err == nil || !strings.Contains(err.Error(), "cannot be read") || !strings.Contains(err.Error(), runs) {
		t.Fatalf("serve: %v", err)
	}
	if slices.Contains(w.srv.callsSoFar(), "claim") {
		t.Fatal("a run was claimed")
	}
}

func TestAnEndWrittenDoesNotSpareTheProgramLeftItsCheck(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	group, cmd, _, _ := fakeInGroup(t, []fakeagent.Step{{SleepMS: 60_000}})
	c := w.claim("SVA-12")
	c.Run.ClaimID = id.New()
	w.srv.claimed(c)
	w.leave(c, group.ID(), group.Started())
	stored := runEnd{Format: recordFormat, Machine: "3f9c0a7d5e21b864", Host: hostName(), Run: c.Run.ID, Claim: c.Run.ClaimID,
		End: wire.Ended{ID: id.New(), State: wire.StateDone, Final: "All done."}, Accept: &wire.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true}} // its accept not sent yet
	if err := system.WriteJSONFile(w.key(c).end(w.dir), stored); err != nil {
		t.Fatal(err)
	}
	w.serve()
	w.srv.waitEnd(t, c.Run.ID)
	eventually(t, "the program left stopped", func() bool { return !alive(cmd.Process.Pid) })
}

func TestARecordThatDoesNotSayWhoseItIsClosesItsRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	c := w.claim("SVA-12")
	c.Run.ClaimID = id.New()
	w.srv.claimed(c)
	identity, err := system.FolderIdentity(w.folders["SVA"])
	if err != nil {
		t.Fatal(err)
	}
	// It parses, and names its folder, but no computer.
	if err := system.WriteJSONFile(w.key(c).record(w.dir), runRecord{Format: recordFormat, FolderID: identity, Run: c.Run.ID, Claim: c.Run.ClaimID}); err != nil {
		t.Fatal(err)
	}
	w.serve()
	eventually(t, "the run closed", func() bool {
		looks, _ := LookAtRuns(w.dir, "3f9c0a7d5e21b864")
		return len(looks) == 1 && looks[0].Closed
	})
}

func TestARecordOfAnotherHostSharingTheHomeIsLeftAlone(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	group, cmd, _, _ := fakeInGroup(t, []fakeagent.Step{{SleepMS: 60_000}})
	c := w.claim("SVA-12")
	c.Run.ClaimID = id.New()
	w.srv.claimed(c)
	w.leave(c, group.ID(), group.Started())
	var rec runRecord
	if err := system.ReadJSONFile(w.key(c).record(w.dir), &rec); err != nil {
		t.Fatal(err)
	}
	rec.Host = "another-host"
	if err := system.WriteJSONFile(w.key(c).record(w.dir), rec); err != nil {
		t.Fatal(err)
	}
	w.serve()
	eventually(t, "it said", func() bool { return strings.Contains(w.out.String(), "another-host") })
	time.Sleep(100 * time.Millisecond)
	if !alive(cmd.Process.Pid) || w.srv.run(c.Run.ID).end != nil || len(w.open()) != 1 {
		t.Fatal("another host's run was stopped, reported or removed")
	}
	if looks, _ := LookAtRuns(w.dir, "3f9c0a7d5e21b864"); len(looks) != 1 || !strings.Contains(looks[0].State, "another computer's") {
		t.Fatalf("status: %+v", looks)
	}
}

func TestTheRunnersFolderMustBeAbsolute(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	cfg := w.config()
	cfg.Dir = filepath.Join("config", "runner")
	if err := Serve(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("serve: %v", err)
	}
}

// A stop asked while serving starts, recovering what an earlier runner
// left, is a stop as asked: no error.
func TestAStopWhileRecoveringIsAStopAsAsked(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	c := w.claim("SVA-12")
	c.Run.ClaimID = id.New()
	w.srv.claimed(c)
	w.leave(c, 0, "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Serve(ctx, w.config()); err != nil {
		t.Fatalf("serve stopped while recovering: %v", err)
	}
}
