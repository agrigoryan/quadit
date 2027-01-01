package runner

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runfiles"
	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/locks"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/seam/seamtest"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// inOrder says whether each method comes after the one before it in calls,
// each at its first.
func inOrder(calls []string, methods ...string) bool {
	at := -1
	for _, m := range methods {
		i := slices.Index(calls[at+1:], m)
		if i < 0 {
			return false
		}
		at += i + 1
	}
	return true
}

func count(calls []string, method string) int {
	n := 0
	for _, c := range calls {
		if c == method {
			n++
		}
	}
	return n
}

// reservedNow is the claim ids the runner holds reserved.
func (w *world) reservedNow() []string {
	w.r.mu.Lock()
	defer w.r.mu.Unlock()
	var out []string
	for k := range w.r.reserved {
		out = append(out, k)
	}
	return out
}

// groupRecords are the group records under <data>/agents/groups.
func (w *world) groupRecords() []system.GroupEntry {
	w.t.Helper()
	gs, err := system.OpenGroups(filepath.Join(w.dir, dirGroups))
	if err != nil {
		w.t.Fatal(err)
	}
	entries, _, err := gs.List()
	if err != nil {
		w.t.Fatal(err)
	}
	return entries
}

// A claim's life is written on the seam in its order (§3): the grant
// under the claim id reserved, Preparing, Launched before the program is
// let go of, the accept, the transcript, one End, then Reaped once its
// groups are proven gone; then the reservation is dropped and no record
// of its groups is left.
func TestAClaimsLifeIsWrittenOnTheSeamInItsOrder(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	var startedAtLaunch atomic.Int32
	startedAtLaunch.Store(-1)
	w.eng.SetFail(func(c seamtest.Call) error {
		if c.Method == "Launched" {
			startedAtLaunch.Store(int32(len(w.starts())))
		}
		return nil
	})
	g := w.grant("SVA-12")
	run := w.request(g)
	w.serve()
	end := w.waitEnd(t, run)
	calls := w.eng.Methods(w.claimOf(run))
	if end.State != wire.StateDone || end.SessionState != wire.SessionOK || end.Final != "Added a line saying hello to README." {
		t.Fatalf("the end %+v", end)
	}
	if !inOrder(calls, "Grant", "Preparing", "Launched", "Accept", "Items", "End", "Reaped") || count(calls, "Launched") != 1 || count(calls, "End") != 1 || count(calls, "Reaped") != 1 {
		t.Fatalf("the claim's calls %q", calls)
	}
	if last := slices.Index(calls, "End"); slices.Contains(calls[last:], "Items") {
		t.Fatalf("items after the end: %q", calls)
	}
	// Abandon settles a grant of unknown result alone, never a claim
	// started (and newWorld's clean-up holds every test to that).
	if slices.ContainsFunc(w.eng.Calls(), func(c seamtest.Call) bool { return c.Method == "Abandon" }) {
		t.Fatalf("a launched claim abandoned: %q", calls)
	}
	// Each stage as it changed, or the one after it when both came
	// between two writes; working last.
	all := []string{wire.StagePreparing, wire.StageStarting, wire.StageWorking}
	if stages := w.stages(run); len(stages) == 0 || stages[len(stages)-1] != wire.StageWorking ||
		!slices.Equal(stages, slices.DeleteFunc(slices.Clone(all), func(s string) bool { return !slices.Contains(stages, s) })) {
		t.Fatalf("the stages %q", stages)
	}
	if n := startedAtLaunch.Load(); n != 0 {
		t.Fatalf("%d starts recorded as Launched was written", n)
	}
	if a := w.accepted(run); a == nil || a.ProgramSession == "" || !a.Fresh || a.Place != nil {
		t.Fatalf("the accept %+v", a)
	}
	if got := itemsSaid(w.transcript(run)); !slices.Contains(got, "tool:Bash ok cat README.md") {
		t.Fatalf("the transcript %q", got)
	}
	start := w.starts()[0]
	if start.Dir != w.folders["SVA"] || start.Env["QUADIT_TOKEN"] != g.Token || start.Env["QUADIT_RUN"] != run || start.Env["QUADIT_WORKSPACE"] != g.Workspace {
		t.Fatalf("started in %s with %v", start.Dir, start.Env)
	}
	w.waitFor(t, "the reservation dropped", func() bool { return len(w.reservedNow()) == 0 })
	if left := w.groupRecords(); len(left) != 0 {
		t.Fatalf("group records left: %+v", left)
	}
	if strings.Contains(w.masker.Text(g.Token), "[") {
		t.Fatal("the run's token is still masked after its claim ended")
	}
}

// A grant whose result is not known is never started and never asked
// again under another id while its own is reserved: it is abandoned,
// again until Abandon commits; only then is the id let go of.
func TestAGrantOfUnknownResultIsAbandonedUnderItsOwnID(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	var abandons atomic.Int32
	w.eng.GrantFor = func(string) (*seam.Grant, seam.Wait, error) {
		return nil, seam.Wait{}, errors.New("the connection broke")
	}
	w.eng.SetFail(func(c seamtest.Call) error {
		if c.Method == "Abandon" && abandons.Add(1) < 3 {
			return errors.New("the connection broke")
		}
		return nil
	})
	w.serve()
	w.waitFor(t, "abandon committed", func() bool {
		return slices.ContainsFunc(w.eng.Of("Abandon"), func(c seamtest.Call) bool { return c.Err == nil })
	})
	grants := w.eng.Of("Grant")
	if got := methodsOf(slices.DeleteFunc(w.eng.Calls(), func(c seamtest.Call) bool { return c.Op != grants[0].Op })); !slices.Equal(got, []string{"Grant", "Abandon", "Abandon", "Abandon"}) {
		t.Fatalf("the first claim id's calls %q", got)
	}
	// While its abandon did not commit, no other grant was asked (one
	// claim at most here).
	firstCommit := slices.IndexFunc(w.eng.Calls(), func(c seamtest.Call) bool { return c.Method == "Abandon" && c.Err == nil })
	if n := count(methodsOf(w.eng.Calls()[:firstCommit]), "Grant"); n != 1 {
		t.Fatalf("%d grants asked while the first was not abandoned", n)
	}
	w.waitFor(t, "the id let go of", func() bool { return !slices.Contains(w.reservedNow(), grants[0].Op) })
	if len(w.starts()) != 0 {
		t.Fatal("a program started")
	}
}

func methodsOf(calls []seamtest.Call) []string {
	var out []string
	for _, c := range calls {
		out = append(out, c.Method)
	}
	return out
}

// The stopped set is read at the gate after Launched commits: a claim
// stopped while Launched was written never lets its program go, and ends
// stopped; one stopped before the gate never writes Launched.
func TestAClaimStoppedAtTheGateStartsNothing(t *testing.T) {
	t.Parallel()
	for _, at := range []string{"Launched", "Preparing"} {
		t.Run(at, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
			w.eng.SetFail(func(c seamtest.Call) error {
				if c.Method == at {
					w.r.mu.Lock()
					w.r.stopped[c.Op] = false // Pending said it must end, as this was written
					w.r.mu.Unlock()
				}
				return nil
			})
			run := w.request(w.grant("SVA-12"))
			w.serve()
			end := w.waitEnd(t, run)
			calls := w.eng.Methods(w.claimOf(run))
			if end.State != wire.StateStopped || len(w.starts()) != 0 || slices.Contains(calls, "Accept") {
				t.Fatalf("the end %+v, %d starts, the calls %q", end, len(w.starts()), calls)
			}
			if launched := slices.Contains(calls, "Launched"); launched != (at == "Launched") {
				t.Fatalf("the calls %q", calls)
			}
			if left := w.groupRecords(); len(left) != 0 {
				t.Fatalf("group records left: %+v", left)
			}
		})
	}
}

// Pending's endings stop a claim at work: its program is stopped by its
// ladder, the run ends stopped and is reaped.
func TestAnEndingPendingStopsTheProgram(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	run := w.request(w.grant("SVA-12"))
	w.serve()
	w.waitFor(t, "the accept", func() bool { return w.accepted(run) != nil })
	w.ready(t)
	w.askStop(run, false)
	if end := w.waitEnd(t, run); end.State != wire.StateStopped || end.Final != "Working." {
		t.Fatalf("the end %+v", end)
	}
	if alive(w.starts()[0].PID) {
		t.Fatal("the program runs on")
	}
}

// An accept answered superseded is the engine's end of the run: the
// program is stopped, no End is written, and the claim is reaped.
func TestAnAcceptSupersededStopsTheProgramAndWritesNoEnd(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	w.eng.SetFail(func(c seamtest.Call) error {
		if c.Method == "Accept" {
			return seam.ErrSuperseded
		}
		return nil
	})
	run := w.request(w.grant("SVA-12"))
	w.serve()
	w.waitReaped(t, run)
	if calls := w.eng.Methods(w.claimOf(run)); slices.Contains(calls, "End") || !inOrder(calls, "Launched", "Accept", "Reaped") {
		t.Fatalf("the calls %q", calls)
	}
	if alive(w.starts()[0].PID) {
		t.Fatal("the program runs on")
	}
}

// The transcript has one writer, one batch in flight at a time; a batch
// that did not commit is written again as it was, under its batch id, and
// what came since goes in the next.
func TestTheTranscriptHasOneBatchInFlightAndOneNotCommittedIsWrittenAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-recorded-tools", 0, ""))
	var inFlight, most, items atomic.Int32
	w.eng.SetFail(func(c seamtest.Call) error {
		if c.Method != "Items" {
			return nil
		}
		n := inFlight.Add(1)
		defer inFlight.Add(-1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		time.Sleep(3 * time.Millisecond)
		if items.Add(1) <= 2 {
			return errors.New("the connection broke")
		}
		return nil
	})
	run := w.request(w.grant("SVA-12"))
	w.serve()
	end := w.waitEnd(t, run)
	if end.State != wire.StateDone || most.Load() != 1 {
		t.Fatalf("the end %+v; %d batches in flight at once", end, most.Load())
	}
	var tried []seamtest.Call
	for _, c := range w.eng.Of("Items") {
		if c.Op == w.claimOf(run) {
			tried = append(tried, c)
		}
	}
	if len(tried) < 3 || tried[0].Err == nil || tried[1].Err == nil || tried[2].Err != nil {
		t.Fatalf("the writes %+v", tried)
	}
	// Written again as it was, under its batch id; the next batch has an
	// id of its own.
	for _, again := range tried[1:3] {
		if again.Items.Batch != tried[0].Items.Batch || !id.Valid(again.Items.Batch) || !reflect.DeepEqual(again.Items, tried[0].Items) {
			t.Fatalf("written again as another batch: %+v, then %+v", tried[0].Items, again.Items)
		}
	}
	if len(tried) > 3 && tried[3].Items.Batch == tried[0].Items.Batch {
		t.Fatal("a batch id used for another batch")
	}
	ordinals := map[int]bool{}
	for _, it := range w.transcript(run) {
		ordinals[it.Ordinal] = true
	}
	for o := 1; o <= len(ordinals); o++ {
		if !ordinals[o] {
			t.Fatalf("ordinal %d not written: %v", o, ordinals)
		}
	}
}

// Past the cap, what the program says waits: the lines are read no
// further until what is held was written, or the transcript closed.
func TestPastTheCapTheProgramsLinesWaitForTheWriter(t *testing.T) {
	t.Parallel()
	tr := newTestTranscript()
	text := strings.Repeat("x", wire.MaxTextBody)
	for range maxBuffered/wire.MaxTextBody + 2 {
		tr.said([]agent.Event{agent.TextSaid{Text: text}})
	}
	waited := make(chan struct{})
	go func() {
		tr.waitRoom()
		close(waited)
	}()
	select {
	case <-waited:
		t.Fatal("the lines went on past the cap")
	case <-time.After(50 * time.Millisecond):
	}
	for {
		batch, ok := tr.take()
		if !ok {
			break
		}
		tr.sent(batch)
	}
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("the lines still wait once everything was written")
	}
	for range maxBuffered/wire.MaxTextBody + 2 {
		tr.said([]agent.Event{agent.TextSaid{Text: text}})
	}
	closed := make(chan struct{})
	go func() {
		tr.waitRoom()
		close(closed)
	}()
	tr.close()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the lines still wait once the transcript closed")
	}
}

// A group not proven gone keeps its claim: it is quarantined, its record
// stays, nothing is Reaped and the claim id stays reserved.
func TestAGroupNotProvenGoneIsQuarantinedAndTheClaimNotReaped(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the hold file is held by flock here")
	}
	w := newWorld(t, "claude", working)
	w.times.goneWithin = 250 * time.Millisecond
	run := w.request(w.grant("SVA-12"))
	w.serve()
	w.waitFor(t, "the accept", func() bool { return w.accepted(run) != nil })
	w.ready(t)
	entries := w.groupRecords()
	if len(entries) != 1 {
		t.Fatalf("records %+v", entries)
	}
	rec := entries[0].Record
	hold, err := os.Open(filepath.Join(w.dir, dirGroups, rec.ID+".hold"))
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	held := make(chan error, 1)
	w.eng.SetFail(func(c seamtest.Call) error {
		if c.Method == "End" {
			held <- system.TryLockShared(hold) // as a process the program left would, once its group was stopped
		}
		return nil
	})
	w.askStop(run, false)
	w.waitFor(t, "the quarantine", func() bool {
		return slices.ContainsFunc(w.eng.Of("Quarantine"), func(c seamtest.Call) bool { return c.Op == rec.ID && c.Err == nil })
	})
	if err := <-held; err != nil {
		t.Fatal(err)
	}
	if ends := w.ends(run); len(ends) != 1 || ends[0].State != wire.StateStopped {
		t.Fatalf("the ends %+v", ends)
	}
	time.Sleep(100 * time.Millisecond)
	if w.reaped(run) || !slices.Contains(w.reservedNow(), w.claimOf(run)) || len(w.groupRecords()) != 1 {
		t.Fatalf("reaped %v, reserved %v, records %+v", w.reaped(run), w.reservedNow(), w.groupRecords())
	}
	// R11: its place stays held while something of it may run.
	_, presence, err := locks.Folder(filepath.Join(w.dir, dirLocks), w.folders["SVA"])
	if err != nil {
		t.Fatal(err)
	}
	if lockFree(t, presence) {
		t.Fatal("the place of a claim quarantined was let go")
	}
	// R10: once it is gone, a later round closes its quarantine, reaps
	// it and lets its place go: the next request is granted.
	next := w.request(w.grant("SVA-13"))
	time.Sleep(100 * time.Millisecond)
	if w.accepted(next) != nil {
		t.Fatal("a claim quarantined did not keep its place among the reservations")
	}
	if err := hold.Close(); err != nil {
		t.Fatal(err)
	}
	w.r.Wake()
	w.waitFor(t, "the claim reaped", func() bool { return w.reaped(run) })
	if !slices.ContainsFunc(w.eng.Of("Unquarantined"), func(c seamtest.Call) bool { return c.Op == rec.ID }) {
		t.Fatal("its quarantine was not closed")
	}
	w.waitFor(t, "the next request's accept", func() bool { return w.accepted(next) != nil })
}

// A panic in one of a claim's goroutines is recovered: the claim's
// program is stopped, its run ends failed internal, and it is reaped.
func TestAPanicInAClaimEndsItFailedInternal(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	var once sync.Once
	w.eng.SetFail(func(c seamtest.Call) error {
		if c.Method == "Accept" {
			once.Do(func() { panic("a fault of the runner's") })
		}
		return nil
	})
	run := w.request(w.grant("SVA-12"))
	w.serve()
	end := w.waitEnd(t, run)
	if end.State != wire.StateFailed || end.Reason != wire.ReasonInternal {
		t.Fatalf("the end %+v", end)
	}
	if alive(w.starts()[0].PID) {
		t.Fatal("the program runs on")
	}
}

// A run in a folder another holds its turn of is no failure: its claim
// says Unprepared source_busy at once, writes no end, and is reaped, for
// the engine to offer its run again (§6.2, ruling d). It waits on no lock
// and its program never starts.
func TestARunInABusyFolderIsUnpreparedSourceBusy(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	w.parallel = 2
	first := w.request(w.grant("SVA-12"))
	w.serve()
	w.waitFor(t, "the accept", func() bool { return w.accepted(first) != nil })
	second := w.request(w.grant("SVA-13"))
	w.waitReaped(t, second)
	claim := w.claimOf(second)
	got := w.eng.Methods(claim)
	var unprepared []seamtest.Call
	for _, c := range w.eng.Of("Unprepared") {
		if c.Op == claim {
			unprepared = append(unprepared, c)
		}
	}
	if len(unprepared) != 1 || unprepared[0].Name != wire.ReasonSourceBusy || len(w.ends(second)) != 0 || slices.Contains(got, "Launched") ||
		!inOrder(got, "Unprepared", "Reaped") || len(w.starts()) != 1 {
		t.Fatalf("its calls %v, %d starts", got, len(w.starts()))
	}
}

// A source whose identity is not the one the grant pins is not started
// in: the run ends source_not_ready.
func TestASourceNotThePinnedOneIsNotStartedIn(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	g := w.grant("SVA-12")
	g.Sources[0].FolderID = "dev:0:ino:0"
	run := w.request(g)
	w.serve()
	if end := w.waitEnd(t, run); end.State != wire.StateFailed || end.Reason != wire.ReasonSourceNotReady || len(w.starts()) != 0 {
		t.Fatalf("the end %+v, %d starts", end, len(w.starts()))
	}
}

// A chat of no project works in its own folder, made 0700 under chats/,
// the sources attached open to it.
func TestAChatOfNoProjectWorksInItsOwnFolder(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	g := w.chat("C-3")
	run := w.request(g)
	w.serve()
	if end := w.waitEnd(t, run); end.State != wire.StateDone {
		t.Fatalf("the end %+v", end)
	}
	folder := filepath.Join(w.dir, dirChats, g.Chat.ThreadID)
	st, err := os.Stat(folder)
	if err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o700) {
		t.Fatalf("its folder: %v %v", st, err)
	}
	start := w.starts()[0]
	if start.Dir != folder || !slices.Contains(start.Argv, w.folders["GAM"]) || !strings.Contains(start.Stdin, "GAM") {
		t.Fatalf("started in %s with %q", start.Dir, start.Argv)
	}
}

// gitOut is what git printed in dir.
func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = dir, testGitEnv()
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s: %v", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out))
}

// treeGrant is a run of task key in a worktree of a repository made for
// it, the tree none on disk yet.
func (w *world) treeGrant(key string) (*seam.Grant, string) {
	w.t.Helper()
	repo, err := filepath.EvalSymlinks(gitRepo(w.t, map[string]string{"README.md": "# game\n"}))
	if err != nil {
		w.t.Fatal(err)
	}
	common := filepath.Join(repo, ".git")
	folderID, err := system.FolderIdentity(repo)
	if err != nil {
		w.t.Fatal(err)
	}
	commonID, err := system.FolderIdentity(common)
	if err != nil {
		w.t.Fatal(err)
	}
	g := w.grant(key)
	g.Sources = []seam.GrantSource{{ID: "s-repo", Project: "SVA", Path: repo, FolderID: folderID, Common: common, CommonID: commonID, Mode: wire.ModeWorktree, Main: true}}
	g.Tree = &seam.GrantTree{ID: id.New(), Source: "s-repo", Branch: "quadit/" + key + "-a-task", Base: gitOut(w.t, repo, "rev-parse", "--abbrev-ref", "HEAD"),
		BaseOID: gitOut(w.t, repo, "rev-parse", "HEAD"), Disk: seam.DiskNone, Version: 1, Slot: 1}
	return g, repo
}

// A task's tree is made between its two steps, none → making → made, on
// a branch git did not have: one it had is taken back for another name;
// its setup's state is written; the program starts in it; and a tree the
// engine has made is observed, with the claim as owner, before it is
// used again.
func TestATreeIsMadeBetweenItsStepsAndObservedBeforeItIsUsedAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	g, repo := w.treeGrant("SVA-12")
	git(t, repo, "branch", g.Tree.Branch) // the name is git's already
	run := w.request(g)
	w.serve()
	if end := w.waitEnd(t, run); end.State != wire.StateDone || end.Tree == nil || end.Tree.Head != g.Tree.BaseOID {
		t.Fatalf("the end %+v", end)
	}
	steps := w.eng.Of("WorktreeStep")
	var said []string
	for _, s := range steps {
		said = append(said, string(s.DiskFrom)+">"+string(s.DiskTo)+" "+s.Tree.Branch+" "+s.Tree.Setup)
	}
	branch := g.Tree.Branch + "-2"
	want := []string{"none>making " + branch + " ", "making>made " + branch + " ", "made>made " + branch + " running", "made>made " + branch + " done"}
	if !slices.Equal(said, want) || len(w.eng.Of("BranchTaken")) != 1 {
		t.Fatalf("the steps %q", said)
	}
	path := filepath.Join(w.dir, dirWork, g.Tree.ID)
	if start := w.starts()[0]; start.Dir != path || start.Env["QUADIT_SLOT"] != "1" {
		t.Fatalf("started in %s, %v", start.Dir, start.Env)
	}
	if got := gitOut(t, path, "rev-parse", "--abbrev-ref", "HEAD"); got != branch {
		t.Fatalf("the worktree is on %s", got)
	}
	if a := w.accepted(run); a == nil || a.Place == nil || a.Place.Mode != wire.ModeWorktree || a.Place.Branch != branch {
		t.Fatalf("the accept %+v", a)
	}
	// Again, the tree made: observed, then used.
	w.eng.Disk = func(string, seam.WorktreeFacts) seam.Disk { return seam.DiskMade }
	again := w.grant("SVA-12")
	again.Sources, again.Tree = g.Sources, &seam.GrantTree{ID: g.Tree.ID, Source: "s-repo", Branch: branch, Base: g.Tree.Base, BaseOID: g.Tree.BaseOID, Disk: seam.DiskMade, Version: 2, Setup: seam.SetupDone}
	run2 := w.request(again)
	if end := w.waitEnd(t, run2); end.State != wire.StateDone {
		t.Fatalf("the second end %+v", end)
	}
	if calls := w.eng.Calls(); !slices.ContainsFunc(calls, func(c seamtest.Call) bool { return c.Method == "Observed" && c.Op == g.Tree.ID }) || len(w.eng.Of("WorktreeStep")) != len(steps) {
		t.Fatalf("observed: %v; steps again: %d", slices.ContainsFunc(calls, func(c seamtest.Call) bool { return c.Method == "Observed" }), len(w.eng.Of("WorktreeStep"))-len(steps))
	}
}

// A task that is to be merged into a branch of its own starts from there: one
// that is no branch yet is made from the project's, and one that is, is
// taken as it is.
func TestATaskStartsFromTheBranchItMergesInto(t *testing.T) {
	t.Parallel()
	for _, there := range []bool{false, true} {
		w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
		g, repo := w.treeGrant("SVA-12")
		want := g.Tree.BaseOID
		if there {
			git(t, repo, "checkout", "-q", "-b", "faster")
			git(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "ahead")
			want = gitOut(t, repo, "rev-parse", "HEAD")
			git(t, repo, "checkout", "-q", g.Tree.Base)
		}
		g.Sources[0].Base, g.Tree.Base, g.Tree.BaseOID = g.Tree.Base, "faster", ""
		run := w.request(g)
		w.serve()
		if end := w.waitEnd(t, run); end.State != wire.StateDone || end.Tree == nil || end.Tree.Head != want {
			t.Fatalf("there %v: the end %+v", there, end)
		}
		if at := gitOut(t, repo, "rev-parse", "refs/heads/faster"); at != want {
			t.Fatalf("there %v: the branch is at %s, want %s", there, at, want)
		}
	}
}

// A tree whose facts are not those of a made one is not started in.
func TestATreeObservedNotMadeIsNotStartedIn(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	g, _ := w.treeGrant("SVA-12")
	g.Tree.Disk = seam.DiskMade // the engine says made, and nothing is there
	run := w.request(g)
	w.serve()
	if end := w.waitEnd(t, run); end.State != wire.StateFailed || end.Reason != wire.ReasonTreeUnknown || len(w.starts()) != 0 {
		t.Fatalf("the end %+v, %d starts", end, len(w.starts()))
	}
}

// A refused fence stops everything at once: the claim's program is
// stopped, nothing more is written, and Run answers ErrFence.
func TestARefusedFenceStopsEveryClaimAndWritesNothingMore(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	run := w.request(w.grant("SVA-12"))
	w.serve()
	w.waitFor(t, "the accept", func() bool { return w.accepted(run) != nil })
	w.ready(t)
	before := len(w.eng.Calls())
	w.eng.SetFail(func(seamtest.Call) error { return seam.ErrFence })
	w.askStop(run, false) // the next write is refused
	select {
	case err := <-w.done:
		w.cancel = nil
		if !errors.Is(err, seam.ErrFence) {
			t.Fatalf("Run answered %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the runner did not stop")
	}
	// R41: the first refused write is the last one tried: none is tried
	// again, nor any other, once the fence was refused.
	refused := false
	for _, c := range w.eng.Calls()[before:] {
		switch {
		case c.Method == "Pending":
		case refused:
			t.Fatalf("a write tried after the fence was refused: %+v", c)
		case c.Err == nil:
			t.Fatalf("written after the fence was refused: %+v", c)
		default:
			refused = true
		}
	}
	if !refused {
		t.Fatal("no write was refused")
	}
	if alive(w.starts()[0].PID) {
		t.Fatal("the program runs on")
	}
}

// A program that prints nothing for the idle limit, in time awake, is
// stopped: the run ends failed idle.
func TestAProgramSilentPastTheIdleLimitIsStopped(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	run := w.request(w.grant("SVA-12"))
	w.serve()
	w.waitFor(t, "the accept", func() bool { return w.accepted(run) != nil })
	w.ready(t)
	w.clock.holdAwake()
	w.clock.advance(w.times.idle)
	if end := w.waitEnd(t, run); end.State != wire.StateFailed || end.Reason != wire.ReasonIdle {
		t.Fatalf("the end %+v", end)
	}
	if alive(w.starts()[0].PID) {
		t.Fatal("the program runs on")
	}
}

// One that never begins on what it was given is stopped much sooner: a
// person waits on it, and no work is lost.
func TestAProgramSilentBeforeItBeganIsStoppedSooner(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", []fakeagent.Step{working[0], working[2]})
	run := w.request(w.grant("SVA-12"))
	w.serve()
	w.ready(t)
	// Heard first: what is read after the clock moved counts from then.
	w.waitFor(t, "its first line read", func() bool { return strings.Contains(w.said(), "out {") })
	w.clock.holdAwake()
	w.clock.advance(w.times.idleStart)
	if end := w.waitEnd(t, run); end.State != wire.StateFailed || end.Reason != wire.ReasonIdle {
		t.Fatalf("the end %+v", end)
	}
	if alive(w.starts()[0].PID) || len(w.starts()) != 1 {
		t.Fatalf("the program runs on, or was started again: %d starts", len(w.starts()))
	}
}

// A session is given each prompt under an id of its own: Claude Code
// passes over one whose id its session has, and the run would wait for
// good. A first run, a second in its session, and the second's attempt
// tried again.
func TestEachPromptOfASessionIsTaken(t *testing.T) {
	t.Parallel()
	zero, one := 0, 1
	done := slices.Concat(working[:2], []fakeagent.Step{{Out: `{"type":"result","subtype":"success","is_error":false,"result":"Done."}`}, {Closed: true}, {Exit: &zero}})
	w := newWorld(t, "claude", done, []fakeagent.Step{{Exit: &one}}, done)
	first := w.request(w.grant("SVA-12"))
	w.serve()
	if end := w.waitEnd(t, first); end.State != wire.StateDone {
		t.Fatalf("the first run ended %+v", end)
	}
	argv := w.starts()[0].Argv
	c := w.grant("SVA-12")
	c.Session.NativeSession, c.Session.Resume = argv[slices.Index(argv, "--session-id")+1], true
	second := w.request(c)
	if end := w.waitEnd(t, second); end.State != wire.StateDone {
		t.Fatalf("the second run ended %+v", end)
	}
	starts := w.starts()
	if len(starts) != 3 || !slices.Contains(starts[1].Argv, "--resume") || !slices.Contains(starts[2].Argv, "--resume") {
		t.Fatalf("not two attempts in the first run's session: %+v", starts)
	}
}

// What a run's quadit saved for its agent to look at goes when the run
// ends, and only that run's.
func TestTheFilesARunLookedAtGoWithIt(t *testing.T) {
	t.Parallel()
	zero := 0
	w := newWorld(t, "claude", slices.Concat(working[:2], []fakeagent.Step{{Out: `{"type":"result","subtype":"success","is_error":false,"result":"Done."}`}, {Closed: true}, {Exit: &zero}}))
	other := id.New()
	run := w.request(w.grant("SVA-12"))
	for _, of := range []string{run, other} {
		write(t, filepath.Join(runfiles.Dir(of), "boss.png"), "a picture")
	}
	t.Cleanup(func() { _ = runfiles.Remove(other) })
	w.serve()
	w.waitReaped(t, run)
	if _, err := os.Stat(runfiles.Dir(run)); !os.IsNotExist(err) {
		t.Fatalf("the run's files are still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runfiles.Dir(other), "boss.png")); err != nil {
		t.Fatalf("another run's file went too: %v", err)
	}
}

// A program that prints nothing while a command it started runs is given
// longer: past the idle limit it works on, and is stopped only at the
// limit of an open call. Once the command ended the idle limit holds again.
func TestAProgramSilentWhileItsCommandRunsIsGivenLonger(t *testing.T) {
	t.Parallel()
	call := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"make all"}}]}}`
	ended := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]}}`
	start := func(t *testing.T, steps ...fakeagent.Step) (*world, string) {
		t.Helper()
		w := newWorld(t, "claude", slices.Concat(working[:2], steps, working[2:]))
		run := w.request(w.grant("SVA-12"))
		w.serve()
		w.waitFor(t, "the accept", func() bool { return w.accepted(run) != nil })
		w.ready(t)
		w.clock.holdAwake()
		return w, run
	}
	t.Run("open", func(t *testing.T) {
		t.Parallel()
		w, run := start(t, fakeagent.Step{Out: call})
		w.clock.advance(w.times.idle)
		time.Sleep(20 * w.times.watchdogTick)
		if len(w.ends(run)) > 0 {
			t.Fatalf("stopped while its command ran: %+v", w.ends(run))
		}
		w.clock.advance(w.times.idleInCall - w.times.idle)
		if end := w.waitEnd(t, run); end.Reason != wire.ReasonIdle {
			t.Fatalf("the end %+v", end)
		}
	})
	t.Run("ended", func(t *testing.T) {
		t.Parallel()
		w, run := start(t, fakeagent.Step{Out: call}, fakeagent.Step{Out: ended})
		w.clock.advance(w.times.idle)
		if end := w.waitEnd(t, run); end.Reason != wire.ReasonIdle {
			t.Fatalf("the end %+v", end)
		}
	})
}

// A run handed out again (its attempt above 1) says so in its prompt; a
// chat in the main checkout says its project's merge policy, and with ask
// that a yes merges by itself; a task's
// worktree ends with what the engine and the pages read of it, read from
// its inventory and its base (rulings b, c, e).
func TestTheGrantSaysTheAttemptTheMergePolicyAndTheTreeEndsRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working, fixture("claude-fresh", 0, ""), fixture("claude-fresh", 0, ""))
	src, _, _, _ := w.doneTree("SVA-12")
	g := w.grant("SVA-1")
	g.Task, g.Chat = wire.ClaimOwner{}, wire.ClaimOwner{ID: id.New(), Key: "C-3", Title: "Plan", ProjectKey: "SVA", ProjectID: "p-SVA", ThreadID: id.New()}
	g.Sources = []seam.GrantSource{{ID: src.ID, Project: "SVA", Path: src.Path, FolderID: src.FolderID, Common: src.Common, CommonID: src.CommonID,
		Base: "main", Mode: wire.ModeWorktree, Main: true, Merge: wire.MergeAsk}}
	g.Attempt = 2
	chat := w.request(g)
	w.serve()
	w.waitFor(t, "the chat's accept", func() bool { return w.accepted(chat) != nil })
	prompt := w.starts()[0].Stdin
	// A yes merges by itself (the approval's own merge): the agent is told
	// to wait for its outcome, never to merge again.
	if !strings.Contains(prompt, "An earlier start of this same request") || !strings.Contains(prompt, "quadit task merge KEY --ask") ||
		!strings.Contains(prompt, "A yes has Quadit merge it by itself") || !strings.Contains(prompt, "never run `quadit task merge KEY` for it again") {
		t.Fatalf("the prompt:\n%s", prompt)
	}
	w.askStop(chat, true)
	w.waitReaped(t, chat)
	tg, _ := w.treeGrant("SVA-13")
	first := w.request(tg)
	if end := w.waitEnd(t, first); end.Tree == nil || end.Tree.Head != tg.Tree.BaseOID || end.Tree.Ahead != 0 || !end.Tree.Merged || end.Tree.Dirty != 0 {
		t.Fatalf("the tree's end %+v", end.Tree)
	}
	if strings.Contains(w.starts()[1].Stdin, "An earlier start of this same request") {
		t.Fatal("a first attempt said it was handed out again")
	}
}

// What a run says of its session (the accept, its items and their list,
// its end with its list and mark) names the session generation the grant
// gave: the engine applies it to that generation alone.
func TestEveryWriteOfTheSessionNamesTheGenerationGranted(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	g := w.grant("SVA-12")
	g.Session.Generation = 7
	run := w.request(g)
	w.serve()
	w.waitEnd(t, run)
	claim := w.claimOf(run)
	n := 0
	for _, c := range w.eng.Calls() {
		if c.Op != claim {
			continue
		}
		switch {
		case c.Accept != nil:
			n++
			if c.Accept.SessionGen != 7 {
				t.Fatalf("the accept names generation %d", c.Accept.SessionGen)
			}
		case c.Items != nil:
			n++
			if c.Items.SessionGen != 7 {
				t.Fatalf("items name generation %d", c.Items.SessionGen)
			}
		case c.End != nil:
			n++
			if c.End.SessionGen != 7 {
				t.Fatalf("the end names generation %d", c.End.SessionGen)
			}
		}
	}
	if n < 3 {
		t.Fatalf("%d writes of the session", n)
	}
}

// A program that never starts fails the run with its own words of why, and
// with none when it said none: that it did not start is the reason's to say.
func TestAProgramThatDoesNotStartSaysOnlyItsOwnWords(t *testing.T) {
	t.Parallel()
	one := 1
	for name, c := range map[string]struct {
		steps []fakeagent.Step
		want  string
	}{
		"words": {[]fakeagent.Step{{Err: "No such model."}, {Exit: &one}}, "No such model."},
		"none":  {[]fakeagent.Step{{Exit: &one}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "claude", c.steps, c.steps, c.steps)
			run := w.request(w.grant("SVA-12"))
			w.serve()
			end := w.waitEnd(t, run)
			if end.State != wire.StateFailed || end.Reason != wire.ReasonStartFailed || end.Final != c.want {
				t.Fatalf("ended %+v, want start_failed saying %q", end, c.want)
			}
		})
	}
}
