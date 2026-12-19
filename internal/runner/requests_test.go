package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/locks"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/seam/seamtest"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// ask lists a request of kind with args in Pending, wakes the runner,
// and gives its answer once it is written.
func (w *world) ask(t *testing.T, kind string, args any) seam.Answer {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	q := seam.Request{ID: id.New(), Kind: kind, Args: raw, AskedBy: "a-person"}
	w.mu.Lock()
	w.requests = append(w.requests, q)
	w.mu.Unlock()
	if r := w.runner(); r != nil {
		r.Wake()
	}
	w.waitFor(t, kind+"'s answer", func() bool { return len(w.eng.Answers(q.ID)) > 0 })
	if !slices.ContainsFunc(w.eng.Of("Take"), func(c seamtest.Call) bool { return c.Op == q.ID }) {
		t.Fatalf("%s answered without a take", kind)
	}
	return w.eng.Answers(q.ID)[0]
}

// bodyOf reads an answer's body into v.
func bodyOf(t *testing.T, a seam.Answer, v any) {
	t.Helper()
	if err := json.Unmarshal(a.Body, v); err != nil {
		t.Fatalf("the body %s: %v", a.Body, err)
	}
}

// serving starts the runner and waits for its first round.
func (w *world) serving(t *testing.T) {
	t.Helper()
	w.serve()
	w.waitFor(t, "the first round", func() bool { return len(w.eng.Of("Pending")) > 1 })
}

// The probe, the leftovers and arguments that cannot be read: each one
// taken, acted on and answered.
func TestAProbeLeftoversAndBadArgumentsAreAnswered(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	w.serving(t)
	probes := len(w.eng.Of("ProbeBegin"))
	if a := w.ask(t, seam.RequestProbe, struct{}{}); a.State != seam.AnswerDone || len(w.eng.Of("ProbeBegin")) != probes+1 {
		t.Fatalf("the probe %+v", a)
	}
	thread := id.New()
	write(t, filepath.Join(w.dir, dirWork, "w1", "a.txt"), "hello")
	write(t, filepath.Join(w.dir, dirChats, thread, "notes", "b.txt"), "hi!")
	outside := filepath.Join(w.root, "outside")
	write(t, filepath.Join(outside, "big.txt"), "not counted")
	if err := os.Symlink(outside, filepath.Join(w.dir, dirChats, thread, "link")); err != nil && runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	var left seam.Leftovers
	bodyOf(t, w.ask(t, seam.RequestLeftovers, struct{}{}), &left)
	sizes := map[string]int64{}
	for _, e := range left.Entries {
		sizes[e.Path] = e.Size
		if e.MTime == 0 {
			t.Fatalf("an entry with no time %+v", e)
		}
	}
	if sizes[filepath.Join(w.dir, dirWork, "w1")] != 5 || sizes[filepath.Join(w.dir, dirChats, thread)] != 3 || len(sizes) != 2 {
		t.Fatalf("the leftovers %+v", left.Entries)
	}
	if a := w.ask(t, seam.RequestOpClose, map[string]string{"head": "not an id"}); a.State != seam.AnswerRefused || a.Reason != seam.AnswerBadArgs {
		t.Fatalf("bad args %+v", a)
	}
	if a := w.ask(t, "a_kind_not_known", struct{}{}); a.State != seam.AnswerRefused || a.Reason != seam.AnswerBadArgs {
		t.Fatalf("a kind not known %+v", a)
	}
}

// A purged thread's chat folder is removed under an exclusive try of its
// lock, links not followed; with the lock busy it stays.
func TestAChatFolderIsRemovedUnderItsLockAndStaysWhenBusy(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	outside := filepath.Join(w.root, "outside")
	write(t, filepath.Join(outside, "kept.txt"), "kept")
	busy, free := id.New(), id.New()
	for _, th := range []string{busy, free} {
		write(t, filepath.Join(w.dir, dirChats, th, "a.txt"), "a")
		if err := os.Symlink(outside, filepath.Join(w.dir, dirChats, th, "out")); err != nil && runtime.GOOS != "windows" {
			t.Fatal(err)
		}
	}
	w.serving(t)
	other := locks.NewTable()
	h, err := other.Acquire(t.Context(), 0, locks.Want{Path: locks.Chat(filepath.Join(w.dir, dirLocks), busy), Mode: locks.Exclusive})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	if a := w.ask(t, seam.RequestChatFolder, seam.ChatFolderArgs{Thread: busy}); a.State != seam.AnswerRefused || a.Reason != seam.AnswerBusy || !dirThere(filepath.Join(w.dir, dirChats, busy)) {
		t.Fatalf("busy %+v", a)
	}
	if a := w.ask(t, seam.RequestChatFolder, seam.ChatFolderArgs{Thread: free}); a.State != seam.AnswerDone || dirThere(filepath.Join(w.dir, dirChats, free)) {
		t.Fatalf("free %+v", a)
	}
	if _, err := os.Stat(filepath.Join(outside, "kept.txt")); err != nil {
		t.Fatal("a link was followed: ", err)
	}
}

// A source change probes the new place, then takes the exclusive
// presence tries and holds them through its answer; a busy one is
// refused in_use.
func TestASourceChangeHoldsItsPresenceTriesThroughItsAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	_, presence, err := locks.Folder(filepath.Join(w.dir, dirLocks), w.folders["GAM"])
	if err != nil {
		t.Fatal(err)
	}
	heldInAnswer := make(chan bool, 4)
	w.eng.AnswerErr = func(string, seam.Answer) error {
		heldInAnswer <- !lockFree(t, presence)
		return nil
	}
	w.serving(t)
	a := w.ask(t, seam.RequestSourceSet, seam.SourceArgs{Source: "s-GAM", Path: w.folders["SVA"], Mode: wire.ModeInPlace, Main: w.folders["GAM"]})
	var facts seam.SourceFacts
	bodyOf(t, a, &facts)
	if a.State != seam.AnswerDone || facts.State != "ready" || !<-heldInAnswer {
		t.Fatalf("the change %s %+v", a.State, facts)
	}
	w.waitFor(t, "the tries released after the answer", func() bool { return lockFree(t, presence) })
	other := locks.NewTable()
	h, err := other.Acquire(t.Context(), 0, locks.Want{Path: presence, Mode: locks.Shared})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	if a := w.ask(t, seam.RequestSourceClear, seam.SourceArgs{Source: "s-GAM", Main: w.folders["GAM"]}); a.State != seam.AnswerRefused || a.Reason != seam.AnswerInUse {
		t.Fatalf("busy %+v", a)
	}
}

// A quarantine is cleared only on both proofs: still held, it is refused
// with what remains; gone, it is answered and then its record removed;
// with stop, its members are signaled first.
func TestAQuarantineClearsOnlyOnBothProofs(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	w.times.goneWithin = 0
	w.serving(t)
	held := w.leaveGroup(t, "c-1")
	w.killGroup(t, held)
	hold, err := system.OpenLockFile(filepath.Join(w.dir, dirGroups, held.ID+".hold"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	if err := system.TryLockShared(hold); err != nil {
		t.Fatal(err)
	}
	if a := w.ask(t, seam.RequestQuarantineClear, seam.QuarantineArgs{Record: held.ID}); a.State != seam.AnswerRefused || a.Reason != seam.AnswerStillHeld {
		t.Fatalf("still held %+v", a)
	}
	if err := hold.Close(); err != nil {
		t.Fatal(err)
	}
	// Asked again until done, as a person would: a child another test of
	// this process forks keeps a copy of the hold's descriptor (and its
	// lock) until it execs, so the first ask may still find it held.
	w.waitFor(t, "the clear done", func() bool {
		return w.ask(t, seam.RequestQuarantineClear, seam.QuarantineArgs{Record: held.ID}).State == seam.AnswerDone
	})
	running := w.leaveGroup(t, "c-2")
	if a := w.ask(t, seam.RequestQuarantineClear, seam.QuarantineArgs{Record: running.ID}); a.State != seam.AnswerRefused || a.Reason != seam.AnswerStillHeld {
		t.Fatalf("running %+v", a)
	} else if runtime.GOOS != "windows" {
		var still seam.StillHeld
		bodyOf(t, a, &still)
		if len(still.Processes) == 0 || still.Processes[0].PID != running.Pgid {
			t.Fatalf("what remains %+v", still)
		}
	}
	w.waitFor(t, "the stopped clear done", func() bool {
		return w.ask(t, seam.RequestQuarantineClear, seam.QuarantineArgs{Record: running.ID, Stop: true}).State == seam.AnswerDone
	})
	w.waitFor(t, "the records removed", func() bool { return len(w.groupRecords()) == 0 })
}

// An inspection again observes the tree, nobody's, and answers its
// facts; an op_close reads the base tip and whether it holds the head.
func TestATreeInspectAndAnOpCloseReadTheirTree(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	src, tree, branch, head := w.doneTree("SVA-12")
	w.serving(t)
	var seen seam.TreeSeen
	a := w.ask(t, seam.RequestTreeInspect, seam.TreeArgs{Tree: tree, Version: 3, Source: src, Branch: branch})
	bodyOf(t, a, &seen)
	if a.State != seam.AnswerDone || seen.Disk != seam.DiskUnknown || seen.Facts.BranchOID != head || seen.Facts.HeadOnBranch != place.Present {
		t.Fatalf("the inspection %+v %+v", a, seen)
	}
	if o := w.eng.Of("Observed"); len(o) != 1 || o[0].Name != "" {
		t.Fatalf("observed %+v", o)
	}
	var tip seam.TipRead
	bodyOf(t, w.ask(t, seam.RequestOpClose, seam.OpCloseArgs{Op: "op-1", Source: src, Head: head}), &tip)
	if tip.Contains || tip.Tip != gitOut(t, src.Path, "rev-parse", "main") {
		t.Fatalf("before the merge %+v", tip)
	}
	git(t, src.Path, "merge", "-q", "--ff-only", branch)
	bodyOf(t, w.ask(t, seam.RequestOpClose, seam.OpCloseArgs{Op: "op-1", Source: src, Head: head}), &tip)
	if !tip.Contains || tip.Tip != head {
		t.Fatalf("after the merge %+v", tip)
	}
}

// A source's check says the base one that names none takes: origin's
// default branch when origin says one, else the branch the checkout is
// on, else main.
func TestASourceCheckSaysItsDefaultBranch(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	w.serving(t)
	check := func(repo string) seam.SourceFacts {
		t.Helper()
		a := w.ask(t, seam.RequestSourceSet, seam.SourceArgs{Source: "s-" + filepath.Base(repo), Path: repo, Mode: wire.ModeWorktree})
		var f seam.SourceFacts
		bodyOf(t, a, &f)
		return f
	}
	repo := func() string {
		t.Helper()
		dir, err := filepath.EvalSymlinks(gitRepo(t, map[string]string{"README.md": "# game\n"}))
		if err != nil {
			t.Fatal(err)
		}
		return dir
	}

	origin := repo()
	git(t, origin, "branch", "-M", "work")
	git(t, origin, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	git(t, origin, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	if f := check(origin); f.DefaultBranch != "trunk" || f.HeadBranch != "work" {
		t.Fatalf("origin's %+v", f)
	}
	checkout := repo()
	git(t, checkout, "branch", "-M", "work")
	if f := check(checkout); f.DefaultBranch != "work" {
		t.Fatalf("the checkout's %+v", f)
	}
	detached := repo()
	git(t, detached, "branch", "-M", "work")
	git(t, detached, "checkout", "-q", "--detach")
	if f := check(detached); f.DefaultBranch != "main" || f.HeadBranch != "" {
		t.Fatalf("detached %+v", f)
	}
}

// A record that cannot be read keeps everything: a clear reads the whole
// groups folder again, and is still_held naming the file (never what is
// in it) until a person fixed or removed it; then the proofs clear it.
func TestAnUnreadableRecordsQuarantineClearsOnceItIsReadOrGone(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	w.times.goneWithin = 0
	w.serving(t)
	held := w.leaveGroup(t, "c-1")
	w.killGroup(t, held)
	path := filepath.Join(w.dir, dirGroups, held.ID+".json")
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"secret-looking": "not shown"`), 0o600); err != nil {
		t.Fatal(err)
	}
	a := w.ask(t, seam.RequestQuarantineClear, seam.QuarantineArgs{Record: held.ID})
	var still seam.StillHeld
	bodyOf(t, a, &still)
	if a.State != seam.AnswerRefused || a.Reason != seam.AnswerStillHeld || !slices.Equal(still.Unreadable, []string{held.ID + ".json"}) ||
		strings.Contains(string(a.Body), "not shown") {
		t.Fatalf("unreadable %+v %s", a, a.Body)
	}
	// Fixed: read again, and cleared on both proofs (asked again until
	// done, as a forked child's copy of the hold may linger).
	if err := os.WriteFile(path, good, 0o600); err != nil {
		t.Fatal(err)
	}
	w.waitFor(t, "the fixed record cleared", func() bool {
		return w.ask(t, seam.RequestQuarantineClear, seam.QuarantineArgs{Record: held.ID}).State == seam.AnswerDone
	})
	// Removed by a person: nothing of it is left.
	bad := filepath.Join(w.dir, dirGroups, id.New()+".json")
	if err := os.WriteFile(bad, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if a := w.ask(t, seam.RequestQuarantineClear, seam.QuarantineArgs{Record: strings.TrimSuffix(filepath.Base(bad), ".json")}); a.Reason != seam.AnswerStillHeld {
		t.Fatalf("bad %+v", a)
	}
	if err := os.Remove(bad); err != nil {
		t.Fatal(err)
	}
	if a := w.ask(t, seam.RequestQuarantineClear, seam.QuarantineArgs{Record: strings.TrimSuffix(filepath.Base(bad), ".json")}); a.State != seam.AnswerDone {
		t.Fatalf("removed %+v", a)
	}
}

// A folder inside Quadit's own data folder, or one that holds it, is
// inside_data.
func TestASourceInsideTheDataFolderIsInsideData(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	w.serving(t)
	for _, path := range []string{w.dir, filepath.Dir(filepath.Dir(w.dir))} {
		a := w.ask(t, seam.RequestSourceSet, seam.SourceArgs{Source: "s-data", Path: path, Mode: wire.ModeInPlace})
		var f seam.SourceFacts
		bodyOf(t, a, &f)
		if f.State != "inside_data" {
			t.Fatalf("%s: %+v", path, f)
		}
	}
}

// C19an: a source's check says whose a merge commit there would be: the
// repository's own identity when git has one for it, else Quadit's (the
// tests' git has none: gitWithoutIdentity).
func TestASourceCheckSaysWhoseItsMergeCommitsAre(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	w.serving(t)
	repo, err := filepath.EvalSymlinks(gitRepo(t, map[string]string{"README.md": "# game\n"}))
	if err != nil {
		t.Fatal(err)
	}
	git(t, repo, "branch", "-M", "main")
	check := func() seam.SourceFacts {
		t.Helper()
		var f seam.SourceFacts
		bodyOf(t, w.ask(t, seam.RequestSourceSet, seam.SourceArgs{Source: "s-repo", Path: repo, Mode: wire.ModeWorktree, Base: "main"}), &f)
		return f
	}
	if f := check(); f.State != "ready" || f.MergeIdentity != place.IdentityQuadit {
		t.Fatalf("no identity: %+v", f)
	}
	git(t, repo, "config", "user.name", "Pat")
	git(t, repo, "config", "user.email", "pat@example.com")
	if f := check(); f.MergeIdentity != place.IdentityRepository {
		t.Fatalf("the repository's: %+v", f)
	}
}
