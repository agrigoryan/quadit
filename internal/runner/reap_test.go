//go:build unix

package runner

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/locks"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/seam/seamtest"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// leaveHeld records a group of owner whose leader ended and whose hold
// file this test holds, as a helper that left its group would: it is
// never proven gone until the returned file is closed.
func (w *world) leaveHeld(t *testing.T, owner string) (system.GroupRecord, *os.File) {
	t.Helper()
	gs, err := system.OpenGroups(filepath.Join(w.dir, dirGroups))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sleep", "60")
	cmd.Dir = t.TempDir()
	c, err := gs.Start(cmd, system.GroupSpec{Kind: system.GroupGit, Owner: owner})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	_ = c.Cmd.Process.Kill()
	_ = c.Cmd.Wait()
	c.Group.Release()
	hold, err := os.Open(filepath.Join(w.dir, dirGroups, c.Record.ID+".hold"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { hold.Close() })
	if err := system.TryLockShared(hold); err != nil {
		t.Fatal(err)
	}
	return c.Record, hold
}

// called says whether method was called for op.
func called(e *seamtest.Engine, method, op string) bool {
	return slices.ContainsFunc(e.Of(method), func(c seamtest.Call) bool { return c.Op == op })
}

// R6: a group of the claim's owner that is not one of its own (a git a
// failed call left) is in its final proof: the claim is not reaped, nor
// its place let go, while it holds its hold file.
func TestEveryGroupOfAClaimsOwnerIsInItsFinalProof(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	w.times.goneWithin = 50 * time.Millisecond
	run := w.request(w.grant("SVA-12"))
	w.serve()
	w.waitFor(t, "the accept", func() bool { return w.accepted(run) != nil })
	claim := w.claimOf(run)
	rec, hold := w.leaveHeld(t, "run/"+run+"/"+claim)
	w.askStop(run, false)
	w.waitFor(t, "the quarantine", func() bool { return called(w.eng, "Quarantine", rec.ID) })
	time.Sleep(100 * time.Millisecond)
	_, presence, err := locks.Folder(filepath.Join(w.dir, dirLocks), w.folders["SVA"])
	if err != nil {
		t.Fatal(err)
	}
	if w.reaped(run) || lockFree(t, presence) {
		t.Fatalf("reaped %v with a group of its owner left; place free %v", w.reaped(run), lockFree(t, presence))
	}
	hold.Close()
	w.r.Wake()
	w.waitFor(t, "the claim reaped", func() bool { return w.reaped(run) })
}

// R12: an attempt that ended before it began is started again only once
// what it started is proven gone: one that left its group holding its
// hold file ends the claim, never a second program beside it.
func TestNoAttemptStartsAgainBesideWhatTheLastOneLeft(t *testing.T) {
	t.Parallel()
	one := 1
	w := newWorld(t, "claude", []fakeagent.Step{{Escape: "keep"}, {Err: "boom"}, {Exit: &one}}, working)
	w.times.goneWithin = 300 * time.Millisecond
	run := w.request(w.grant("SVA-12"))
	w.serve()
	w.waitFor(t, "the end", func() bool { return len(w.ends(run)) > 0 })
	end := w.ends(run)[0]
	if n := len(w.starts()); n != 1 {
		t.Fatalf("%d starts beside what the first left", n)
	}
	if end.State != wire.StateFailed || end.Reason != wire.ReasonInterrupted {
		t.Fatalf("the end %+v", end)
	}
}

// R2: a group record that cannot be read keeps everything: nothing is
// granted and no claim reaped until it can be read again.
func TestAnUnreadableGroupRecordAdmitsAndReapsNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	bad := filepath.Join(w.dir, dirGroups, "0123456789abcdef0123456789abcdef.json")
	write(t, bad, "{not a record")
	w.ending = []seam.Ending{{Run: "r-gone", ClaimID: "c-gone", Why: "give_up"}}
	run := w.request(w.grant("SVA-12"))
	w.serve()
	w.waitFor(t, "a few passes", func() bool { return len(w.eng.Of("Settle")) >= 3 })
	if len(w.eng.Of("Grant")) != 0 || called(w.eng, "Reaped", "c-gone") || !slices.ContainsFunc(w.eng.Of("Quarantine"), func(c seamtest.Call) bool {
		return c.Quarantine != nil && c.Quarantine.Why == "unreadable"
	}) {
		t.Fatalf("the calls %v", w.eng.Calls())
	}
	if err := os.Remove(bad); err != nil {
		t.Fatal(err)
	}
	w.waitFor(t, "the claim reaped and the request granted", func() bool { return called(w.eng, "Reaped", "c-gone") && w.accepted(run) != nil })
}

// R7: nothing is reaped, and no record removed, without a Settle that
// committed; a Reaped refused keeps the records too.
func TestNoRecordGoesWithoutItsWritesCommitted(t *testing.T) {
	t.Parallel()
	t.Run("settle refused", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t, "claude", working)
		rec := w.leaveGroup(t, "c-1")
		syscallKill(t, rec)
		w.eng.SetFail(func(c seamtest.Call) error {
			if c.Method == "Settle" {
				return &seam.Refused{Reason: "not_now"}
			}
			return nil
		})
		w.serve()
		select {
		case err := <-w.done:
			w.cancel = nil
			if err == nil {
				t.Fatal("Run went on without its settle")
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the runner did not stop")
		}
		if called(w.eng, "Reaped", "c-1") || len(w.groupRecords()) != 1 {
			t.Fatalf("reaped %v, records %v", called(w.eng, "Reaped", "c-1"), w.groupRecords())
		}
	})
	t.Run("reaped refused", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t, "claude", working)
		rec := w.leaveGroup(t, "c-2")
		syscallKill(t, rec)
		w.eng.SetFail(func(c seamtest.Call) error {
			if c.Method == "Reaped" {
				return &seam.Refused{Reason: "not_now"}
			}
			return nil
		})
		w.serve()
		w.waitFor(t, "the reap tried", func() bool { return called(w.eng, "Reaped", "c-2") })
		time.Sleep(50 * time.Millisecond)
		if !slices.ContainsFunc(w.groupRecords(), func(e system.GroupEntry) bool { return e.ID == rec.ID }) {
			t.Fatalf("a record was removed though its claim's reap was refused: %+v %v", w.groupRecords(), w.eng.Calls())
		}
	})
}

// R11: an operation's group not proven gone is quarantined before its
// Finish, and its locks stay held until a later round proves it gone.
func TestAnOperationsGroupLeftKeepsItsLocksAndIsQuarantinedFirst(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	src, tree, branch, _ := w.doneTree("SVA-12")
	git(t, src.Path, "merge", "-q", "--ff-only", branch)
	var hold atomic.Pointer[os.File]
	var rec atomic.Pointer[system.GroupRecord]
	w.eng.FailStep = func(op string, to seam.StepName) error {
		if hold.Load() == nil {
			r, h := w.leaveHeld(t, "op/"+op)
			rec.Store(&r)
			hold.Store(h)
		}
		return nil
	}
	w.mu.Lock()
	w.due = []seam.DueTree{{Tree: tree, Version: 9, Source: src, Branch: branch}}
	w.mu.Unlock()
	w.serve()
	w.waitFor(t, "the finish", func() bool { return len(w.eng.Of("Finish")) > 0 })
	calls := w.eng.Calls()
	q := slices.IndexFunc(calls, func(c seamtest.Call) bool { return c.Method == "Quarantine" && c.Op == rec.Load().ID })
	f := slices.IndexFunc(calls, func(c seamtest.Call) bool { return c.Method == "Finish" })
	if q < 0 || q > f {
		t.Fatalf("quarantined at %d, finished at %d", q, f)
	}
	repo := locks.Repository(src.Common)
	if lockFree(t, repo) {
		t.Fatal("the operation's locks were let go with its group left")
	}
	hold.Load().Close()
	w.r.Wake()
	w.waitFor(t, "the locks let go", func() bool { return lockFree(t, repo) })
}

// R25: a panic in a claim's reap neither ends the server nor reaps it
// blind: the claim is kept, and reaped once the engine ends it.
func TestAPanicInTheReapKeepsTheClaim(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	var panics atomic.Bool
	var tried atomic.Int32
	panics.Store(true)
	w.eng.SetFail(func(c seamtest.Call) error {
		if c.Method == "Reaped" && panics.Load() {
			tried.Add(1)
			panic("a reap that panics")
		}
		return nil
	})
	run := w.request(w.grant("SVA-12"))
	w.serve()
	w.waitFor(t, "the accept", func() bool { return w.accepted(run) != nil })
	w.askStop(run, false)
	w.waitFor(t, "the reap tried", func() bool { return tried.Load() > 0 })
	time.Sleep(100 * time.Millisecond)
	if !slices.Contains(w.reservedNow(), w.claimOf(run)) {
		t.Fatal("the claim left its place after a panic in its reap")
	}
	panics.Store(false)
	w.r.Wake()
	w.waitFor(t, "the claim reaped", func() bool { return w.reaped(run) })
	if errors.Is(w.stop(), seam.ErrFence) {
		t.Fatal("the hold was taken for lost")
	}
}

// R15: a chat's folder is removed only with no link on the way: a link
// put at chats/ leads the removal nowhere.
func TestAChatFolderIsNotRemovedThroughALink(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	outside := t.TempDir()
	thread := id.New()
	write(t, filepath.Join(outside, thread, "keep.txt"), "keep\n")
	if err := os.MkdirAll(w.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(w.dir, dirChats)); err != nil {
		t.Fatal(err)
	}
	w.serve()
	a := w.ask(t, seam.RequestChatFolder, seam.ChatFolderArgs{Thread: thread})
	if _, err := os.Stat(filepath.Join(outside, thread, "keep.txt")); err != nil {
		t.Fatalf("removed through the link (answer %+v)", a)
	}
}

// R16: a tree's .git that is there and cannot be read leaves its locks
// unknown: no operation on it starts until it reads again.
func TestAnOperationOnATreeWhoseGitFileCannotBeReadDoesNotStart(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	src, tree, branch, head := w.doneTree("SVA-12")
	dotGit := filepath.Join(w.dir, dirWork, tree, ".git")
	if err := os.Chmod(dotGit, 0); err != nil {
		t.Fatal(err)
	}
	w.queue(mergeOf(src, tree, branch, head, "SVA-12"))
	w.serve()
	time.Sleep(time.Second)
	if starts := w.eng.Of("Start"); len(starts) != 0 {
		t.Fatalf("started with its locks unknown: %+v", starts)
	}
	if err := os.Chmod(dotGit, 0o644); err != nil {
		t.Fatal(err)
	}
	w.r.Wake()
	w.waitFor(t, "the start", func() bool { return len(w.eng.Of("Start")) > 0 })
}

// R8: a linked checkout whose .git is pointed at another repository,
// its folder and its pinned repository both still standing, is no
// longer the source pinned: the check under its lock says so.
func TestACheckoutRepointedAtAnotherRepositoryIsNotThePinnedSource(t *testing.T) {
	t.Parallel()
	a := gitRepo(t, map[string]string{"README.md": "a\n"})
	b := gitRepo(t, map[string]string{"README.md": "b\n"})
	linked := filepath.Join(t.TempDir(), "linked")
	git(t, a, "worktree", "add", "-q", "-b", "side", linked)
	ident := func(p string) string {
		id, err := system.FolderIdentity(p)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	common := filepath.Join(a, ".git")
	s := seam.GrantSource{Project: "SVA", Path: linked, FolderID: ident(linked), Common: common, CommonID: ident(common)}
	if err := sourceCheck(s)(); err != nil {
		t.Fatalf("the checkout as made: %v", err)
	}
	write(t, filepath.Join(linked, ".git"), "gitdir: "+filepath.Join(b, ".git")+"\n")
	if err := sourceCheck(s)(); err == nil {
		t.Fatal("a checkout of another repository passed as the source pinned")
	}
	op := seam.OpSource{Path: linked, FolderID: s.FolderID, Common: common, CommonID: s.CommonID}
	if err := opSourceCheck(op)(); err == nil {
		t.Fatal("an operation's check passed it too")
	}
}

// R9: a worktree add that made its branch and then failed (here its
// checkout's filter) is no branch taken before: no other name is asked
// for or made; the tree's making is left unknown, observed.
func TestAWorktreeAddThatFailedAfterItsBranchMakesNoOtherName(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	g, repo := w.treeGrant("SVA-12")
	write(t, filepath.Join(repo, ".gitattributes"), "* filter=broken\n")
	git(t, repo, "add", ".gitattributes")
	git(t, repo, "commit", "-q", "-m", "attributes")
	git(t, repo, "config", "filter.broken.smudge", "false")
	git(t, repo, "config", "filter.broken.required", "true")
	g.Tree.BaseOID = gitOut(t, repo, "rev-parse", "HEAD")
	run := w.request(g)
	w.serve()
	end := w.waitEnd(t, run)
	if len(w.eng.Of("BranchTaken")) != 0 || end.Reason != wire.ReasonTreeUnknown {
		t.Fatalf("names asked %d, the end %+v", len(w.eng.Of("BranchTaken")), end)
	}
	if branches := gitOut(t, repo, "branch", "--list", "quadit/*"); strings.Count(branches, "quadit/") != 1 {
		t.Fatalf("the branches %q", branches)
	}
	if len(w.eng.Of("Observed")) == 0 {
		t.Fatal("what git left was not observed")
	}
}

// R32: an op_close's answer is git's own: a head git cannot answer for
// (not in the repository) is unreadable, never "not contained"; and a
// checkout whose .git names another repository is unreadable too.
func TestAnOpCloseAnswersOnlyWhatGitProved(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	repo := gitRepo(t, map[string]string{"README.md": "a\n"})
	ident := func(p string) string {
		id, err := system.FolderIdentity(p)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	common := filepath.Join(repo, ".git")
	base := gitOut(t, repo, "rev-parse", "--abbrev-ref", "HEAD")
	src := seam.OpSource{ID: "s1", Path: repo, FolderID: ident(repo), Common: common, CommonID: ident(common), Base: base}
	w.serve()
	missing := strings.Repeat("ab", 20)
	if a := w.ask(t, seam.RequestOpClose, seam.OpCloseArgs{Op: id.New(), Source: src, Head: missing}); a.State == "done" {
		t.Fatalf("a head git could not answer for: %+v %s", a, a.Body)
	}
	linked := filepath.Join(t.TempDir(), "linked")
	git(t, repo, "worktree", "add", "-q", "-b", "side", linked)
	other := gitRepo(t, map[string]string{"README.md": "b\n"})
	write(t, filepath.Join(linked, ".git"), "gitdir: "+filepath.Join(other, ".git")+"\n")
	head := gitOut(t, repo, "rev-parse", "HEAD")
	src.Path, src.FolderID = linked, ident(linked)
	if a := w.ask(t, seam.RequestOpClose, seam.OpCloseArgs{Op: id.New(), Source: src, Head: head}); a.State == "done" {
		t.Fatalf("a checkout of another repository: %+v %s", a, a.Body)
	}
}
