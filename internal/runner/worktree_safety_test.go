package runner

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// What the runner's git does to the person's repository, and what it
// never loses: each test here fails without the rule it names.

// closeAndSweep closes the tasks of keys on the server, then serves: the
// sweep at the start tells the worktrees, then keeps or removes each, and
// tells what it removed. It waits for all of that, stops the runner, and
// gives what the runner said.
func closeAndSweep(t *testing.T, w *world, keys ...string) string {
	t.Helper()
	w.srv.set(func(f *fakeServer) {
		for _, key := range keys {
			f.closed[taskID(key)] = true
		}
	})
	w.serve()
	eventuallyWithin(t, longWait, "the sweep's word on each", func() bool {
		said := w.out.String()
		return strings.Count(said, "its task closed") >= len(keys)
	})
	if strings.Contains(w.out.String(), "was removed, its task closed") {
		w.srv.waitWithin(t, longWait, "the removals told", func(f *fakeServer) bool { return len(f.sweeps) >= 2 })
	}
	if err := w.stop(); err != nil {
		t.Fatal(err)
	}
	return w.out.String()
}

// heldKept is what the sweep's first report said keeps the task's
// worktree.
func heldKept(t *testing.T, w *world, key string) string {
	t.Helper()
	kept := "(not told)"
	w.srv.set(func(f *fakeServer) {
		for _, h := range f.sweeps[0].Held {
			if h.Key == key {
				kept = h.Kept
			}
		}
	})
	return kept
}

// A6: the runner never prunes: a worktree of the person's whose folder is
// away (a disk not mounted) keeps its registration whatever the runner
// makes; the runner's own worktree deleted by hand is made again at its
// path, git forgetting nothing else.
func TestTheRunnerForgetsNoWorktreeOfThePersons(t *testing.T) {
	t.Parallel()
	w, repo := worktreeWorld(t, false)
	disk := filepath.Join(t.TempDir(), "disk")
	gitT(t, repo, "worktree", "add", "-q", "-b", "mine", filepath.Join(disk, "mine"))
	if err := os.Rename(disk, disk+".away"); err != nil {
		t.Fatal(err)
	}
	w.play(fresh(), fresh())
	w.serve()
	w.srv.waitEnd(t, w.srv.request(w.claim("SVA-1")))
	if err := os.RemoveAll(w.worktree("SVA-1")); err != nil { // deleted by hand
		t.Fatal(err)
	}
	if end := w.srv.waitEnd(t, w.srv.request(w.claim("SVA-1"))); end.State != wire.StateDone {
		t.Fatalf("the run in the worktree made again: %+v", end)
	}
	list := gitT(t, repo, "worktree", "list", "--porcelain") // in / on Windows too
	if !strings.Contains(list, "disk/mine") || !strings.Contains(list, "branch refs/heads/mine") {
		t.Fatalf("the person's worktree was forgotten:\n%s", list)
	}
	if n := strings.Count(list, "work/"+taskID("SVA-1")+"\n"); n != 1 {
		t.Fatalf("the task's worktree is registered %d times:\n%s", n, list)
	}
}

// A6: a worktree that cannot be looked at (its folder's parent closed to
// the runner) is not read, never taken as gone.
func TestAWorktreeThatCannotBeLookedAtIsNotGone(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("folder rights as on macOS and Linux, not as root")
	}
	w, _ := worktreeWorld(t, false)
	w.play(fresh())
	w.serve()
	w.srv.waitEnd(t, w.srv.request(w.claim("SVA-1")))
	if err := w.stop(); err != nil {
		t.Fatal(err)
	}
	rec, err := place.ReadWorktree(w.worktree("SVA-1"))
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Dir(rec.Path)
	if err := os.Chmod(parent, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })
	if l := place.LookAt(t.Context(), w.env, rec, false); l.Gone || l.Unread == nil || l.Kept() == "" {
		t.Fatalf("the look: gone %v, unread %v, kept %q", l.Gone, l.Unread, l.Kept())
	}
	if _, err := removeWorktree(t.Context(), w.env, "", w.dir, rec, true, ""); err == nil || !strings.Contains(err.Error(), "cannot be looked at") {
		t.Fatalf("removed: %v", err)
	}
}

// A5: pushed counts for a removal only when origin has it now: a branch
// deleted on origin keeps its worktree, though its remote-tracking branch
// here still says pushed.
func TestAWorktreeWhoseBranchOriginNoLongerHasIsKept(t *testing.T) {
	t.Parallel()
	w, repo := worktreeWorld(t, true)
	w.play(fresh(commitOf("SVA-1"), fakeagent.Step{Git: []string{"push", "-q", "origin", "HEAD:refs/heads/quadit/SVA-1-a-task"}}))
	w.serve()
	w.srv.waitEnd(t, w.srv.request(w.claim("SVA-1")))
	if err := w.stop(); err != nil {
		t.Fatal(err)
	}
	gitT(t, filepath.Join(filepath.Dir(repo), "origin.git"), "branch", "-D", "quadit/SVA-1-a-task")
	said := closeAndSweep(t, w, "SVA-1")
	if !strings.Contains(said, "is kept, its task closed: 1 commit, pushed as last fetched, not confirmed pushed now: no branch of origin holds it now") {
		t.Fatalf("the runner said:%s", said)
	}
	if _, err := os.Stat(w.worktree("SVA-1")); err != nil {
		t.Fatalf("the worktree was removed: %v", err)
	}
	if err := RemoveWorktree(t.Context(), w.dir, "3f9c0a7d5e21b864", "SVA-1", false, func(string) {}); !errors.Is(err, ErrWorktreeHolds) || !strings.Contains(err.Error(), "not confirmed pushed now") {
		t.Fatalf("a person's removal: %v", err)
	}
}

// A4: a worktree whose HEAD left its branch, or with a merge in progress,
// is kept however clean it looks; --discard does not remove one off its
// branch, and says what the branch holds of one mid-merge.
func TestAWorktreeOffItsBranchOrMidMergeIsKept(t *testing.T) {
	t.Parallel()
	w, repo := worktreeWorld(t, false)
	w.play(
		fresh(commitOf("SVA-1"), fakeagent.Step{Git: []string{"checkout", "-q", "--detach", "HEAD~1"}}),
		fresh(),
	)
	w.serve()
	w.srv.waitEnd(t, w.srv.request(w.claim("SVA-1")))
	w.srv.waitEnd(t, w.srv.request(w.claim("SVA-2")))
	if err := w.stop(); err != nil {
		t.Fatal(err)
	}
	mergeHead := gitT(t, w.worktree("SVA-2"), "rev-parse", "--git-path", "MERGE_HEAD")
	if !filepath.IsAbs(mergeHead) {
		mergeHead = filepath.Join(w.worktree("SVA-2"), mergeHead)
	}
	write(t, mergeHead, gitT(t, repo, "rev-parse", "HEAD")+"\n")
	said := closeAndSweep(t, w, "SVA-1", "SVA-2")
	if heldKept(t, w, "SVA-1") != wire.KeptNotCommitted || heldKept(t, w, "SVA-2") != wire.KeptNotCommitted {
		t.Fatalf("told kept %q and %q", heldKept(t, w, "SVA-1"), heldKept(t, w, "SVA-2"))
	}
	for _, words := range []string{"git has it on no branch (a detached HEAD), not on its branch quadit/SVA-1-a-task", "a merge is in progress in it"} {
		if !strings.Contains(said, words) {
			t.Fatalf("the runner did not say %q:%s", words, said)
		}
	}
	for _, key := range []string{"SVA-1", "SVA-2"} {
		if _, err := os.Stat(w.worktree(key)); err != nil {
			t.Fatalf("%s removed: %v", key, err)
		}
	}
	var lines []string
	say := func(s string) { lines = append(lines, s) }
	if err := RemoveWorktree(t.Context(), w.dir, "3f9c0a7d5e21b864", "SVA-1", false, say); errors.Is(err, ErrWorktreeHolds) || err == nil || !strings.Contains(err.Error(), "also with --discard") {
		t.Fatalf("SVA-1 off its branch, refused as if --discard removed it: %v", err)
	}
	if err := RemoveWorktree(t.Context(), w.dir, "3f9c0a7d5e21b864", "SVA-1", true, say); err == nil || !strings.Contains(err.Error(), "no branch") {
		t.Fatalf("SVA-1 discarded off its branch: %v", err)
	}
	if !strings.Contains(gitT(t, repo, "branch"), "quadit/SVA-1-a-task") {
		t.Fatal("the branch of SVA-1 was deleted")
	}
	if err := RemoveWorktree(t.Context(), w.dir, "3f9c0a7d5e21b864", "SVA-2", false, say); !errors.Is(err, ErrWorktreeHolds) {
		t.Fatalf("SVA-2 removed mid-merge without --discard: %v", err)
	}
	if err := RemoveWorktree(t.Context(), w.dir, "3f9c0a7d5e21b864", "SVA-2", true, say); err != nil {
		t.Fatal(err)
	}
	if len(lines) == 0 || !strings.Contains(lines[0], "a merge is in progress in it") || !strings.Contains(lines[0], "its branch quadit/SVA-2-a-task, all of it in its base") {
		t.Fatalf("said %q", lines)
	}
}

// A3: another worktree put at a task's recorded path is the person's: no
// run enters it, the sweep keeps it, and --discard does not remove it.
func TestAnotherWorktreeAtARecordedPathIsLeftAlone(t *testing.T) {
	t.Parallel()
	w, repo := worktreeWorld(t, false)
	w.play(fresh(), fresh())
	w.serve()
	w.srv.waitEnd(t, w.srv.request(w.claim("SVA-1")))
	path := w.worktree("SVA-1")
	gitT(t, repo, "worktree", "unlock", path)
	gitT(t, repo, "worktree", "remove", path)
	gitT(t, repo, "worktree", "add", "-q", "-b", "mine", path)
	write(t, filepath.Join(path, "mine.txt"), "the person's\n")
	gitT(t, path, "add", "-A")
	gitT(t, path, "commit", "-q", "-m", "mine")
	run := w.srv.request(w.claim("SVA-1"))
	if end := w.srv.waitEnd(t, run); end.Reason != wire.ReasonStartFailed || !strings.Contains(end.Final, "git has it on the branch mine, not on its branch quadit/SVA-1-a-task") {
		t.Fatalf("the run: %+v", end)
	}
	if n := len(w.starts()); n != 1 {
		t.Fatalf("%d programs started", n)
	}
	if err := w.stop(); err != nil {
		t.Fatal(err)
	}
	said := closeAndSweep(t, w, "SVA-1")
	if heldKept(t, w, "SVA-1") != wire.KeptNotCommitted || !strings.Contains(said, "is kept, its task closed: git has it on the branch mine") {
		t.Fatalf("told kept %q:%s", heldKept(t, w, "SVA-1"), said)
	}
	if err := RemoveWorktree(t.Context(), w.dir, "3f9c0a7d5e21b864", "SVA-1", true, func(string) {}); err == nil || !strings.Contains(err.Error(), "also with --discard") {
		t.Fatalf("discarded: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(path, "mine.txt")); err != nil || string(b) != "the person's\n" {
		t.Fatalf("the person's worktree: %q %v", b, err)
	}
}

// D2: a worktree removed leaves its lock file: one removed would split
// the lock between a waiter on the old file and a taker of a new one.
func TestARemovedWorktreeLeavesItsLockFile(t *testing.T) {
	t.Parallel()
	w, _ := worktreeWorld(t, false)
	w.play(fresh())
	w.serve()
	w.srv.waitEnd(t, w.srv.request(w.claim("SVA-1")))
	if err := w.stop(); err != nil {
		t.Fatal(err)
	}
	closeAndSweep(t, w, "SVA-1")
	if _, err := os.Stat(w.worktree("SVA-1")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("not removed: %v", err)
	}
	if _, err := os.Stat(folderState(w.dir, place.WorktreeLockKey(w.worktree("SVA-1"))) + ".lock"); err != nil {
		t.Fatalf("its lock file: %v", err)
	}
}

// B5: the include copies only what git ignores in the worktree too: a
// file ignored in the main checkout by a change not committed would be a
// plain new file in the worktree, where the agent commits what it sees.
func TestTheIncludeLeavesOutWhatGitWouldSeeInTheWorktree(t *testing.T) {
	t.Parallel()
	w, repo := worktreeWorld(t, false)
	write(t, filepath.Join(repo, ".gitignore"), ".env\nnode_modules/\nsecret.txt\n") // not committed
	write(t, filepath.Join(repo, "secret.txt"), "TOKEN=1\n")
	write(t, filepath.Join(repo, ".env"), "A=1\n")
	write(t, filepath.Join(repo, ".worktreeinclude"), ".env\nsecret.txt\n")
	w.play(fresh())
	w.serve()
	run := w.srv.request(w.claim("SVA-1"))
	w.srv.waitEnd(t, run)
	if _, err := os.Stat(filepath.Join(w.worktree("SVA-1"), "secret.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("copied where git sees it: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(w.worktree("SVA-1"), ".env")); string(b) != "A=1\n" {
		t.Fatalf(".env: %q", b)
	}
	if !w.hasNotice(run, "secret.txt (git would see it in the worktree)") {
		t.Fatalf("the notices: %q", w.notices(run))
	}
}

// B4: the include stops at its bound of files, says so, and leaves no
// file half copied.
func TestTheIncludeIsBounded(t *testing.T) {
	t.Parallel()
	repo, tree := t.TempDir(), t.TempDir()
	gitT(t, repo, "init", "-q")
	write(t, filepath.Join(repo, ".gitignore"), "cache/\n")
	for i := range 12 {
		write(t, filepath.Join(repo, "cache", "f"+strconv.Itoa(i)), "x")
	}
	write(t, filepath.Join(repo, ".worktreeinclude"), "cache\n")
	gitT(t, tree, "init", "-q")
	write(t, filepath.Join(tree, ".gitignore"), "cache/\n")
	inc, err := copyIncludedWithin(t, repo, tree, 10)
	if err != nil {
		t.Fatal(err)
	}
	if inc.Copied != 10 || len(inc.LeftOut) != 1 || !strings.Contains(inc.LeftOut[0], "2 files past the bounds") {
		t.Fatalf("copied %d, left out %q", inc.Copied, inc.LeftOut)
	}
	parts, _ := filepath.Glob(filepath.Join(tree, "cache", "*.quadit-copy"))
	if len(parts) != 0 {
		t.Fatalf("half copies left: %v", parts)
	}
}

// copyIncludedWithin is CopyIncluded with a bound of files of its own.
func copyIncludedWithin(t *testing.T, repo, tree string, files int) (place.Included, error) {
	t.Helper()
	return place.CopyIncluded(t.Context(), place.GitEnv(os.Environ()), repo, tree, files)
}

// C3: the fetch brings the base branch alone, into its remote-tracking
// branch: the repository's own refspecs (one that writes a local branch)
// are not followed, no other branch comes, FETCH_HEAD is not written.
func TestTheFetchBringsTheBaseBranchAlone(t *testing.T) {
	t.Parallel()
	w, repo := worktreeWorld(t, true)
	origin := filepath.Join(filepath.Dir(repo), "origin.git")
	other := filepath.Join(t.TempDir(), "other")
	gitT(t, filepath.Dir(other), "clone", "-q", origin, other)
	gitT(t, other, "commit", "-q", "--allow-empty", "-m", "newer")
	gitT(t, other, "push", "-q", "origin", "main", "main:refs/heads/theirs")
	newer := gitT(t, other, "rev-parse", "HEAD")
	gitT(t, repo, "branch", "theirs")
	gitT(t, repo, "checkout", "-q", "theirs")
	gitT(t, repo, "commit", "-q", "--allow-empty", "-m", "the person's own")
	own := gitT(t, repo, "rev-parse", "HEAD")
	gitT(t, repo, "checkout", "-q", "main")
	gitT(t, repo, "config", "--add", "remote.origin.fetch", "+refs/heads/theirs:refs/heads/theirs")
	w.play(fresh())
	w.serve()
	run := w.srv.request(w.claim("SVA-1"))
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone {
		t.Fatalf("the end: %+v, notices %q", end, w.notices(run))
	}
	if got := gitT(t, repo, "rev-parse", "refs/heads/theirs"); got != own {
		t.Fatalf("the person's branch was moved to %s", got)
	}
	if got := gitT(t, repo, "rev-parse", "refs/remotes/origin/main"); got != newer {
		t.Fatalf("origin/main is %s, not %s", got, newer)
	}
	if refs := gitT(t, repo, "for-each-ref", "--format=%(refname)", "refs/remotes/origin/"); strings.Contains(refs, "theirs") {
		t.Fatalf("another branch came: %s", refs)
	}
	if _, err := os.Stat(filepath.Join(repo, ".git", "FETCH_HEAD")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("FETCH_HEAD: %v", err)
	}
}

// D1: the setup is started as the agent is: written down in the run's
// record while it runs, and what it left running is stopped with it.
func TestASetupIsRecordedAndTakesWhatItStartedWithIt(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the setup scripts are sh")
	}
	w, repo := worktreeWorld(t, false)
	marks := t.TempDir()
	script := "#!/bin/sh\nsleep 60 &\necho $! > " + filepath.Join(marks, "child") + "\necho $$ > " + filepath.Join(marks, "setup") + ".tmp\nmv " +
		filepath.Join(marks, "setup") + ".tmp " + filepath.Join(marks, "setup") + "\nwhile [ ! -e " + filepath.Join(marks, "go") + " ]; do sleep 0.05; done\n"
	write(t, filepath.Join(repo, ".quadit", "setup"), script)
	if err := os.Chmod(filepath.Join(repo, ".quadit", "setup"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "a setup")
	w.play(fresh())
	w.serve()
	c := w.claim("SVA-1")
	run := w.srv.request(c)
	var pid int
	eventuallyWithin(t, longWait, "the setup running", func() bool {
		b, err := os.ReadFile(filepath.Join(marks, "setup"))
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		return err == nil && pid != 0
	})
	eventually(t, "the setup written down", func() bool {
		var rec runRecord
		keys, _ := openRuns(w.dir)
		for _, k := range keys {
			if system.ReadJSONFile(k.record(w.dir), &rec) == nil && rec.Run == run && rec.PID == pid {
				return true
			}
		}
		return false
	})
	write(t, filepath.Join(marks, "go"), "")
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone {
		t.Fatalf("the end: %+v", end)
	}
	b, _ := os.ReadFile(filepath.Join(marks, "child"))
	child, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	eventually(t, "what the setup left running stopped", func() bool { return child != 0 && !alive(child) })
}

// B2: the setup is the worktree's own file, and a symlink is not run.
func TestASetupThatIsASymlinkIsNotRun(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need rights on Windows")
	}
	w, repo := worktreeWorld(t, false)
	write(t, filepath.Join(repo, "tools", "setup.sh"), "#!/bin/sh\ntouch \"$QUADIT_WORKTREE/ran\"\n")
	if err := os.Chmod(filepath.Join(repo, "tools", "setup.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".quadit"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../tools/setup.sh", filepath.Join(repo, ".quadit", "setup")); err != nil {
		t.Fatal(err)
	}
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "a setup by a symlink")
	w.play(fresh())
	w.serve()
	run := w.srv.request(w.claim("SVA-1"))
	if end := w.srv.waitEnd(t, run); end.Reason != wire.ReasonStartFailed || !strings.Contains(end.Final, "a symlink is not run") {
		t.Fatalf("the end: %+v", end)
	}
	if _, err := os.Stat(filepath.Join(w.worktree("SVA-1"), "ran")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the symlink ran")
	}
}

// F1, F2: a claim without the task's id makes no worktree; a task whose
// project's key changed works where its worktree is, found by its id.
func TestAWorktreeIsKeptByItsTasksId(t *testing.T) {
	t.Parallel()
	w, _ := worktreeWorld(t, false)
	w.play(fresh(fakeagent.Step{Touch: "work.txt"}), fresh())
	w.serve()
	w.srv.waitEnd(t, w.srv.request(w.claim("SVA-1")))
	renamed := w.claim("SVA-1")
	renamed.Task.Key, renamed.Task.ProjectKey = "SVB-1", "SVB"
	run := w.srv.request(renamed)
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone || w.startOf(t, run).Dir != w.worktree("SVA-1") || end.Tree == nil || end.Tree.Dirty != 1 {
		t.Fatalf("the run after the key changed: %+v in %s", end, w.startOf(t, run).Dir)
	}
	noID := w.claim("SVA-2")
	noID.Task.ID = ""
	none := w.srv.request(noID)
	if end := w.srv.waitEnd(t, none); end.Reason != wire.ReasonStartFailed || !strings.Contains(end.Final, "did not say the id of SVA-2") {
		t.Fatalf("the run without a task id: %+v", end)
	}
	if _, err := os.Stat(w.worktree("SVA-2")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a worktree was made: %v", err)
	}
}

// D4: a worktree an earlier start left half made (its record says so) is
// removed and made again from its branch before anything runs in it.
func TestAWorktreeLeftHalfMadeIsMadeAgain(t *testing.T) {
	t.Parallel()
	w, _ := worktreeWorld(t, false)
	w.play(fresh(), fresh())
	w.serve()
	w.srv.waitEnd(t, w.srv.request(w.claim("SVA-1")))
	rec, err := place.ReadWorktree(w.worktree("SVA-1"))
	if err != nil {
		t.Fatal(err)
	}
	rec.Making = true
	if err := system.WriteJSONFile(place.RecordOf(rec.Path), rec); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(rec.Path, "half.txt"), "a checkout cut short\n")
	run := w.srv.request(w.claim("SVA-1"))
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone || end.Tree == nil || end.Tree.Dirty != 0 || !w.hasNotice(run, "left half made") {
		t.Fatalf("the end: %+v, notices %q", end, w.notices(run))
	}
	if now, _ := place.ReadWorktree(rec.Path); now.Making {
		t.Fatal("still being made")
	}
}

// C1: no program the runner starts inherits what points git elsewhere.
func TestAProgramInheritsNoGitRepositoryOfTheRunners(t *testing.T) {
	t.Parallel()
	env := agent.ProgramEnv([]string{"GIT_DIR=/elsewhere/.git", "GIT_WORK_TREE=/elsewhere", "GIT_INDEX_FILE=/x", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.hooksPath",
		"GIT_CONFIG_VALUE_0=/x", "GIT_CONFIG_PARAMETERS='a.b'='c'", "GIT_CONFIG_GLOBAL=/mine", "GIT_AUTHOR_NAME=Bea", "PATH=/bin"}, nil, "", nil)
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if place.GitRepoVar(name) {
			t.Fatalf("inherited %s", kv)
		}
	}
	for _, kept := range []string{"GIT_CONFIG_GLOBAL=/mine", "GIT_AUTHOR_NAME=Bea"} {
		if !strings.Contains(strings.Join(env, "\n"), kept) {
			t.Fatalf("%s not kept: %q", kept, env)
		}
	}
}

// A git call past its time stops what git started too: its whole group.
func TestAGitCallPastItsTimeStopsWhatItStarted(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("process groups as on macOS and Linux")
	}
	repo, marks := t.TempDir(), t.TempDir()
	gitT(t, repo, "init", "-q")
	alias := "!sh -c 'sleep 60 & echo $! > " + filepath.Join(marks, "child") + "; wait'"
	gitT(t, repo, "config", "alias.slow", alias)
	began := time.Now()
	_, err := place.GitCall{Dir: repo, Env: os.Environ(), Within: 500 * time.Millisecond}.Run(t.Context(), "slow")
	if err == nil || time.Since(began) > 10*time.Second {
		t.Fatalf("the call: %v after %s", err, time.Since(began))
	}
	b, _ := os.ReadFile(filepath.Join(marks, "child"))
	child, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	eventually(t, "what git started stopped", func() bool { return child != 0 && !alive(child) })
}

// A1: the folder the program starts in must resolve inside its worktree:
// a subfolder the branch made a symlink to the main checkout is refused.
func TestASubfolderThatLeadsOutOfTheWorktreeIsRefused(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need rights on Windows")
	}
	w, repo := worktreeWorld(t, false)
	if err := os.Symlink(repo, filepath.Join(repo, "web")); err != nil {
		t.Fatal(err)
	}
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "web leads to the main checkout")
	setup, err := ReadSetup(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range setup.Folders {
		if f.Project == "SVA" {
			setup.Folders[i].Sub = "web"
		}
	}
	if err := WriteSetup(w.dir, setup); err != nil {
		t.Fatal(err)
	}
	w.play(fresh())
	w.serve()
	run := w.srv.request(w.claim("SVA-1"))
	if end := w.srv.waitEnd(t, run); end.Reason != wire.ReasonStartFailed || !strings.Contains(end.Final, "is not in the worktree") || len(w.starts()) != 0 {
		t.Fatalf("the end: %+v", end)
	}
}

// H1: the setup runs on every system: on Windows by the sh of the Git
// for Windows whose git the runner runs. Its line endings stay LF by
// .gitattributes, as docs/agents.md asks of a setup on Windows.
func TestASetupRunsOnEverySystem(t *testing.T) {
	t.Parallel()
	w, repo := worktreeWorld(t, false)
	write(t, filepath.Join(repo, ".gitattributes"), ".quadit/setup text eol=lf\n")
	write(t, filepath.Join(repo, ".quadit", "setup"), "#!/bin/sh\nmkdir -p node_modules\necho \"$QUADIT_TASK\" > node_modules/ran\n")
	if err := os.Chmod(filepath.Join(repo, ".quadit", "setup"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "a setup")
	w.play(fresh())
	w.serve()
	run := w.srv.request(w.claim("SVA-1"))
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone || !w.hasNotice(run, "Ran .quadit/setup in") {
		t.Fatalf("the end %+v, notices %q", end, w.notices(run))
	}
	if b, err := os.ReadFile(filepath.Join(w.worktree("SVA-1"), "node_modules", "ran")); err != nil || string(b) != "SVA-1\n" {
		t.Fatalf("what the setup wrote: %q %v", b, err)
	}
}
