package locks

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// repo makes a repository with one commit and a linked worktree, and
// gives the git directories of both checkouts and the common directory.
func repo(t *testing.T) (mainGit, wtGit, common string) {
	t.Helper()
	dir := t.TempDir()
	git := func(in string, args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = in
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	main := filepath.Join(dir, "main")
	git(dir, "init", "-q", "-b", "main", main)
	git(main, "commit", "-q", "--allow-empty", "-m", "one")
	wt := filepath.Join(dir, "wt")
	git(main, "worktree", "add", "-q", "-b", "quadit/t1", wt)
	return git(main, "rev-parse", "--absolute-git-dir"), git(wt, "rev-parse", "--absolute-git-dir"),
		git(wt, "rev-parse", "--path-format=absolute", "--git-common-dir")
}

// A worktree's locks are in its admin dir, which `git worktree remove`
// deletes while the removal holds them: held, they keep nothing from
// going, on Windows as on Unix (OpenLockFile).
func TestAWorktreeIsRemovedWhileItsLocksAreHeld(t *testing.T) {
	t.Parallel()
	mainGit, wtGit, _ := repo(t)
	h, err := NewTable().Acquire(context.Background(), 0, Want{Path: Turn(wtGit), Mode: Exclusive}, Want{Path: Presence(wtGit), Mode: Exclusive})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	cmd := exec.Command("git", "worktree", "remove", "--force", filepath.Join(filepath.Dir(filepath.Dir(mainGit)), "wt"))
	cmd.Dir, cmd.Env = filepath.Dir(mainGit), append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git worktree remove: %v\n%s", err, out)
	}
	if _, err := os.Lstat(wtGit); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the admin dir is still there: %v", err)
	}
}

// Two tables are two installs, each with its own data folder, on one
// repository: they meet the same lock files beside git.
func TestTwoInstallsMeetTheSameLocksBesideGit(t *testing.T) {
	t.Parallel()
	mainGit, wtGit, common := repo(t)
	if Turn(mainGit) == Turn(wtGit) {
		t.Fatal("the main checkout and the worktree have one turn")
	}
	if filepath.Dir(Repository(common)) != filepath.Clean(mainGit) { // git says D:/… on Windows
		t.Fatalf("the repository's lock %s is not in the common directory %s", Repository(common), mainGit)
	}
	a, b := NewTable(), NewTable()
	ctx := context.Background()

	ha, err := a.Acquire(ctx, 0, Want{Path: Repository(common), Mode: Exclusive})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Acquire(ctx, 0, Want{Path: Repository(common), Mode: Exclusive}); !errors.Is(err, ErrBusy) {
		t.Fatalf("the other install took the repository: %v", err)
	}
	if _, err := b.Acquire(ctx, 0, Want{Path: Repository(common), Mode: Shared}); !errors.Is(err, ErrBusy) {
		t.Fatalf("the other install shared an exclusive lock: %v", err)
	}
	ha.Release()
	hb, err := b.Acquire(ctx, time.Second, Want{Path: Repository(common), Mode: Exclusive})
	if err != nil {
		t.Fatalf("let go, the repository is still busy: %v", err)
	}
	hb.Release()

	// Presence is shared by runs of both installs, and keeps out an act
	// that takes the folder away.
	pa, err := a.Acquire(ctx, 0, Want{Path: Presence(wtGit), Mode: Shared})
	if err != nil {
		t.Fatal(err)
	}
	pb, err := b.Acquire(ctx, 0, Want{Path: Presence(wtGit), Mode: Shared})
	if err != nil {
		t.Fatalf("presence is not shared across installs: %v", err)
	}
	if _, err := a.Acquire(ctx, 0, Want{Path: Presence(wtGit), Mode: Exclusive}); !errors.Is(err, ErrBusy) {
		t.Fatalf("an exclusive presence was taken while runs hold it: %v", err)
	}
	pa.Release()
	pb.Release()
	px, err := a.Acquire(ctx, time.Second, Want{Path: Presence(wtGit), Mode: Exclusive})
	if err != nil {
		t.Fatalf("an exclusive presence with no run: %v", err)
	}
	px.Release()
	for _, p := range []string{Repository(common), Presence(wtGit)} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("a lock file beside git was deleted: %v", err)
		}
	}
}

// Only the first lock waits; every later one is a try, and a busy try
// lets go of everything taken.
func TestOnlyTheFirstLockWaitsAndABusyTryLetsGoOfAll(t *testing.T) {
	t.Parallel()
	mainGit, wtGit, common := repo(t)
	a, b := NewTable(), NewTable()
	ctx := context.Background()

	ha, err := a.Acquire(ctx, 0, Want{Path: Repository(common), Mode: Exclusive})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(150 * time.Millisecond)
		ha.Release()
	}()
	began := time.Now()
	hb, err := b.Acquire(ctx, 5*time.Second, Want{Path: Repository(common), Mode: Exclusive})
	if err != nil {
		t.Fatalf("the first lock did not wait: %v", err)
	}
	if time.Since(began) < 100*time.Millisecond {
		t.Fatal("the first lock did not wait for its holder")
	}
	hb.Release()

	// A busy later lock: nothing waits, and the first is let go.
	busy, err := a.Acquire(ctx, 0, Want{Path: Turn(mainGit), Mode: Exclusive})
	if err != nil {
		t.Fatal(err)
	}
	began = time.Now()
	_, err = b.Acquire(ctx, 5*time.Second, Want{Path: Turn(wtGit), Mode: Exclusive}, Want{Path: Turn(mainGit), Mode: Exclusive})
	var be *BusyError
	if !errors.As(err, &be) || be.Path != Turn(mainGit) {
		t.Fatalf("a busy try: %v", err)
	}
	if time.Since(began) > time.Second {
		t.Fatal("a later lock waited")
	}
	if _, _, held := b.Held(Turn(wtGit)); held {
		t.Fatal("the first lock was kept after a busy try")
	}
	free, err := a.Acquire(ctx, time.Second, Want{Path: Turn(wtGit), Mode: Exclusive})
	if err != nil {
		t.Fatalf("the lock let go is still held: %v", err)
	}
	free.Release()
	busy.Release()

	// A wait that ends with its context.
	held, err := a.Acquire(ctx, 0, Want{Path: Repository(common), Mode: Exclusive})
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := b.Acquire(short, time.Minute, Want{Path: Repository(common), Mode: Exclusive}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a wait past its context: %v", err)
	}
}

// Holds are counted by the lock file's identity: shared again in one
// process, never exclusive twice, lent to another act, and let go only
// with the last reference.
func TestHoldsAreCountedByTheFilesIdentity(t *testing.T) {
	t.Parallel()
	mainGit, _, _ := repo(t)
	a, other := NewTable(), NewTable()
	ctx := context.Background()

	r1, err := a.Acquire(ctx, 0, Want{Path: Presence(mainGit), Mode: Shared})
	if err != nil {
		t.Fatal(err)
	}
	// The same file by another spelling of its path.
	r2, err := a.Acquire(ctx, 0, Want{Path: filepath.Join(mainGit, ".", PresenceName), Mode: Shared})
	if err != nil {
		t.Fatal(err)
	}
	if _, refs, _ := a.Held(Presence(mainGit)); refs != 2 {
		t.Fatalf("references %d, not 2", refs)
	}
	r1.Release()
	if _, err := other.Acquire(ctx, 0, Want{Path: Presence(mainGit), Mode: Exclusive}); !errors.Is(err, ErrBusy) {
		t.Fatal("the presence was let go with a reference left")
	}
	r2.Release()
	if _, _, held := a.Held(Presence(mainGit)); held {
		t.Fatal("held after the last reference")
	}

	chat, err := a.Acquire(ctx, 0, Want{Path: Turn(mainGit), Mode: Exclusive})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Acquire(ctx, 0, Want{Path: Turn(mainGit), Mode: Exclusive}); !errors.Is(err, ErrBusy) {
		t.Fatal("one process took an exclusive lock twice")
	}
	op, err := chat.Lend(Turn(mainGit))
	if err != nil {
		t.Fatal(err)
	}
	chat.Release() // the chat ends under the merge
	if _, err := other.Acquire(ctx, 0, Want{Path: Turn(mainGit), Mode: Exclusive}); !errors.Is(err, ErrBusy) {
		t.Fatal("the checkout was let go under the merge that borrowed it")
	}
	op.Release()
	if h, err := other.Acquire(ctx, time.Second, Want{Path: Turn(mainGit), Mode: Exclusive}); err != nil {
		t.Fatalf("the checkout is still held after both let go: %v", err)
	} else {
		h.Release()
	}
}

// The identities are read again under the lock; a change lets go of all.
func TestACheckUnderTheLockLetsGoOfAllWhenItFails(t *testing.T) {
	t.Parallel()
	mainGit, _, common := repo(t)
	a := NewTable()
	moved := errors.New("the checkout is not the one pinned")
	_, err := a.Acquire(context.Background(), 0,
		Want{Path: Repository(common), Mode: Exclusive},
		Want{Path: Turn(mainGit), Mode: Exclusive, Check: func() error { return moved }})
	if !errors.Is(err, moved) {
		t.Fatalf("%v", err)
	}
	for _, p := range []string{Repository(common), Turn(mainGit)} {
		if _, _, held := a.Held(p); held {
			t.Fatalf("%s kept after a failed check", p)
		}
	}
}

// A folder in no repository has its locks under the agents folder, by
// its identity.
func TestAFolderInNoRepositoryIsLockedByItsIdentity(t *testing.T) {
	t.Parallel()
	locksDir, folder := t.TempDir(), t.TempDir()
	turn, presence, err := Folder(locksDir, folder)
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(folder, link); err != nil {
		t.Skip(err)
	}
	turn2, presence2, err := Folder(locksDir, link)
	if err != nil || turn2 != turn || presence2 != presence {
		t.Fatalf("another spelling has other locks: %s %s, %v", turn2, presence2, err)
	}
	if !strings.HasPrefix(filepath.Base(turn), "c-") || !strings.HasPrefix(filepath.Base(presence), "p-") {
		t.Fatalf("%s %s", turn, presence)
	}
	a, b := NewTable(), NewTable()
	h, err := a.Acquire(context.Background(), 0, Want{Path: presence, Mode: Shared})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	if _, err := b.Acquire(context.Background(), 0, Want{Path: presence, Mode: Exclusive}); !errors.Is(err, ErrBusy) {
		t.Fatalf("%v", err)
	}
}

// R28: a hold asked by another spelling of a lock file's path than the
// one this process first took it by gives its file, and lends it, by the
// path it was asked by.
func TestAHoldGivesItsFilesByThePathItAskedBy(t *testing.T) {
	t.Parallel()
	mainGit, _, _ := repo(t)
	a := NewTable()
	ctx := context.Background()
	first, err := a.Acquire(ctx, 0, Want{Path: Presence(mainGit), Mode: Shared})
	if err != nil {
		t.Fatal(err)
	}
	defer first.Release()
	link := filepath.Join(t.TempDir(), "git")
	if err := os.Symlink(mainGit, link); err != nil {
		t.Skip("no link here:", err)
	}
	alias := filepath.Join(link, PresenceName)
	second, err := a.Acquire(ctx, 0, Want{Path: alias, Mode: Shared})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Release()
	if files := second.Files(alias); len(files) != 1 {
		t.Fatalf("files by the path asked by: %d", len(files))
	}
	lent, err := second.Lend(alias)
	if err != nil {
		t.Fatal(err)
	}
	lent.Release()
}
