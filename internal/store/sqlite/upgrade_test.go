package sqlite

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// TestADatabaseFromBeforeTheOldestSchemaIsRefused: this binary does not
// upgrade a database of Quadit 0.12 or earlier. It says so and leaves the
// database as it was, with no copy made beside it.
func TestADatabaseFromBeforeTheOldestSchemaIsRefused(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "quadit.sqlite")
	old, err := OpenAt(ctx, path, store.ReleasedSchema)
	if err != nil {
		t.Fatal(err)
	}
	_, latest, _ := old.Pending(ctx)
	if err := insertWorkspace(ctx, old); err != nil {
		t.Fatal(err)
	}
	old.Close()
	// A working file of a copy that a stop left: an install this binary
	// refuses keeps it as it is.
	stale := Before(path, latest) + ".tmp"
	if err := os.WriteFile(stale, []byte("cut short"), 0o600); err != nil {
		t.Fatal(err)
	}

	if st, err := Open(ctx, path); !errors.Is(err, store.ErrOldDatabase) {
		if st != nil {
			st.Close()
		}
		t.Fatalf("opened it: %v", err)
	}
	if _, err := os.Stat(Before(path, latest)); !os.IsNotExist(err) {
		t.Fatalf("a copy was made: %v", err)
	}
	if _, err := os.Stat(stale); err != nil {
		t.Fatalf("the refusal cleared the folder first: %v", err)
	}
	old, err = OpenAt(ctx, path, store.ReleasedSchema)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if v, _ := old.SchemaVersion(ctx); v != store.ReleasedSchema {
		t.Fatalf("the database is at version %d, want %d", v, store.ReleasedSchema)
	}
	if n, err := old.Count(ctx, "workspaces"); err != nil || n != 1 {
		t.Fatalf("its data: %d workspaces, %v", n, err)
	}

	// The migration itself refuses it, from the version it starts from:
	// an opener that read the version wrong does not get past it.
	if err := old.Upgrade(ctx); !errors.Is(err, store.ErrOldDatabase) {
		t.Fatalf("upgrading it: %v", err)
	}
	if v, _ := old.SchemaVersion(ctx); v != store.ReleasedSchema {
		t.Fatalf("the upgrade moved it to version %d", v)
	}
}

// TestAVersionThatCannotBeReadIsNoUpgrade: a database whose schema version
// cannot be read is refused, not upgraded.
func TestAVersionThatCannotBeReadIsNoUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quadit.sqlite")
	if err := os.WriteFile(path, []byte("this is not a database, though named as one"), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, err := Open(context.Background(), path); err == nil {
		st.Close()
		t.Fatal("opened it")
	}
	if raw, _ := os.ReadFile(path); string(raw) != "this is not a database, though named as one" {
		t.Fatalf("it was written: %q", raw)
	}
}

// TestADatabaseAndItsCopyAreTheirOwnersAlone: a new database, the files
// SQLite keeps beside it, and the copy made before an upgrade can be read
// by their owner only: each holds everything the install does. A database
// already there keeps the mode it was given.
func TestADatabaseAndItsCopyAreTheirOwnersAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps no such mode")
	}
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "quadit.sqlite")
	old, err := OpenAt(ctx, path, store.OldestSchema)
	if err != nil {
		t.Fatal(err)
	}
	_, latest, _ := old.Pending(ctx)
	skipWithoutAnUpgrade(t, latest)
	if err := insertWorkspace(ctx, old); err != nil {
		t.Fatal(err)
	}
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		info, err := f.Info()
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s is %v, want 0600", f.Name(), info.Mode().Perm())
		}
	}
	old.Close()

	st, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	if info, err := os.Stat(Before(path, latest)); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the copy before the upgrade: %v %v, want 0600", info, err)
	}

	shared := filepath.Join(dir, "shared.sqlite")
	if err := os.WriteFile(shared, nil, 0o640); err != nil { //nolint:gosec // the mode under test
		t.Fatal(err)
	}
	st, err = Open(ctx, shared)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	if info, _ := os.Stat(shared); info.Mode().Perm() != 0o640 {
		t.Fatalf("a database already there was given %v", info.Mode().Perm())
	}
}

// TestUpgradeAndBack upgrades a database made by an "older binary" (one
// that stops a schema version short), checks that a copy of it as it was
// is left beside it, and goes back to that copy. It does so in a plain data
// folder and in one whose name has the characters a file pattern gives
// meaning to, and in one whose name looks like a copy's.
func TestUpgradeAndBack(t *testing.T) {
	pattern := "data [1] *?"
	if runtime.GOOS == "windows" {
		pattern = "data [1]" // no name on Windows holds * or ?
	}
	for _, folder := range []string{"data", pattern, "data.before-v2"} {
		t.Run(folder, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), folder)
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			upgradeAndBack(t, filepath.Join(dir, "quadit.sqlite"))
		})
	}
}

func upgradeAndBack(t *testing.T, path string) {
	t.Helper()
	ctx := context.Background()
	old, err := OpenAt(ctx, path, 1)
	if err != nil {
		t.Fatal(err)
	}
	_, latest, _ := old.Pending(ctx)
	old.Close()
	skipWithoutAnUpgrade(t, latest)
	if old, err = OpenAt(ctx, path, latest-1); err != nil {
		t.Fatal(err)
	}
	if err := insertWorkspace(ctx, old); err != nil {
		t.Fatal(err)
	}
	old.Close()
	os.Remove(Before(path, latest)) // the stand-in for the older binary made one on its way up

	st, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := st.SchemaVersion(ctx); v != latest {
		t.Fatalf("after the upgrade: version %d, want %d", v, latest)
	}
	st.Close()
	if _, err := os.Stat(Before(path, latest)); err != nil {
		t.Fatalf("no copy from before the upgrade: %v", err)
	}

	if _, aside, err := UndoUpgrade(ctx, path); err != nil {
		t.Fatal(err)
	} else if _, err := os.Stat(aside); err != nil {
		t.Fatalf("the upgraded database was not kept: %v", err)
	} else if want := fmt.Sprintf("%s.after-v%d", path, latest); aside != want {
		t.Fatalf("the upgraded database was kept as %s, want %s", aside, want)
	}
	back, err := OpenAt(ctx, path, latest-1)
	if err != nil {
		t.Fatal(err)
	}
	defer back.Close()
	if v, _ := back.SchemaVersion(ctx); v != latest-1 {
		t.Fatalf("after going back: version %d, want %d", v, latest-1)
	}
	var got core.Workspace
	if err := back.Get(ctx, &got, store.Eq("slug", "games")); err != nil {
		t.Fatalf("the data after going back: %v", err)
	}
}

// TestACopyCutShortIsMadeAgain: a copy from before an upgrade that was cut
// short (the machine stopped while it was written) does not count as one.
// The next start makes it again, and the copy is never seen half made: it
// is written beside its place and moved there whole.
func TestACopyCutShortIsMadeAgain(t *testing.T) {
	ctx := context.Background()
	for name, cutShort := range map[string][]byte{"empty": nil, "half written": []byte("SQLite format 3\x00 and then nothing")} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "quadit.sqlite")
			old, err := OpenAt(ctx, path, store.OldestSchema)
			if err != nil {
				t.Fatal(err)
			}
			_, latest, _ := old.Pending(ctx)
			skipWithoutAnUpgrade(t, latest)
			if err := insertWorkspace(ctx, old); err != nil {
				t.Fatal(err)
			}
			old.Close()
			snapshot := Before(path, latest)
			if err := os.WriteFile(snapshot, cutShort, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(snapshot+".tmp", []byte("left by the stop"), 0o600); err != nil {
				t.Fatal(err)
			}

			st, err := Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			st.Close()
			if err := looksLikeOurs(ctx, snapshot); err != nil {
				t.Fatalf("the copy was not made again: %v", err)
			}
			if _, err := os.Stat(snapshot + ".tmp"); !os.IsNotExist(err) {
				t.Fatalf("the copy's working file is left: %v", err)
			}
		})
	}
}

// TestACopysWorkingFileIsNoCopy: undoing an upgrade never puts back the
// file a copy was being written to.
func TestACopysWorkingFileIsNoCopy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quadit.sqlite")
	for _, name := range []string{path, Before(path, 30) + ".tmp"} {
		if err := os.WriteFile(name, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := UndoUpgrade(context.Background(), path); err == nil || !strings.Contains(err.Error(), "there is no copy") {
		t.Fatalf("got %v, want: there is no copy", err)
	}
}

// TestCopiesMadeTogetherEachGetTheirOwnWorkingFile: two processes opening
// one database to upgrade it (a command beside a starting server) each
// write their copy to a file of their own, and neither fails for the
// other's.
func TestCopiesMadeTogetherEachGetTheirOwnWorkingFile(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "quadit.sqlite")
	st, err := OpenAt(ctx, path, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cur, latest, _ := st.Pending(ctx)
	snapshot := Before(path, latest)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := copyBeforeUpgrade(ctx, st, path, cur, latest); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if err := looksLikeOurs(ctx, snapshot); err != nil {
		t.Fatalf("no copy: %v", err)
	}
	if left, _ := filepath.Glob(snapshot + "*.tmp"); len(left) > 0 {
		t.Fatalf("left behind: %v", left)
	}
}

// TestAStoppedCopysWorkingFileIsRemovedAtAnyStart: a working file a stop
// left is removed at the next start once it is stale, though no upgrade
// is due to make a copy; one that may be being written is left.
func TestAStoppedCopysWorkingFileIsRemovedAtAnyStart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "quadit.sqlite")
	st, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	stale, fresh := Before(path, 30)+".1234.tmp", Before(path, 30)+".5678.tmp"
	for _, name := range []string{stale, fresh} {
		if err := os.WriteFile(name, []byte("left by a stop"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	long := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(stale, long, long); err != nil {
		t.Fatal(err)
	}
	st, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("the stale working file is left: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("a working file that may be being written was removed: %v", err)
	}
}

// TestALateCopyDoesNotReplaceAGoodOne: of two processes copying before
// the same upgrade, the one that publishes second (whose copy may be of
// the database already upgraded) keeps the first's good copy and throws
// its own away.
func TestALateCopyDoesNotReplaceAGoodOne(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "quadit.sqlite")
	st, err := OpenAt(ctx, path, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	snapshot, late := Before(path, 30), filepath.Join(dir, "late.tmp")
	if err := st.Exec(ctx, "VACUUM INTO '"+snapshot+"'"); err != nil {
		t.Fatal(err)
	}
	if err := insertWorkspace(ctx, st); err != nil {
		t.Fatal(err)
	}
	if err := st.Exec(ctx, "VACUUM INTO '"+late+"'"); err != nil {
		t.Fatal(err)
	}
	if err := publishCopy(ctx, late, snapshot); err != nil {
		t.Fatal(err)
	}
	kept, err := OpenAt(ctx, snapshot, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer kept.Close()
	if n, err := kept.Count(ctx, "workspaces"); err != nil || n != 0 {
		t.Fatalf("the good copy was replaced by the late one (%d workspaces, %v)", n, err)
	}
	if _, err := os.Stat(late); !os.IsNotExist(err) {
		t.Fatalf("the late copy is left: %v", err)
	}
}

// insertWorkspace writes a workspace in the columns every schema version
// has, to a database at a version older than today's rows.
func insertWorkspace(ctx context.Context, db interface {
	Exec(context.Context, string) error
}) error {
	return db.Exec(ctx, "INSERT INTO workspaces (id, slug, name, created_at, updated_at) VALUES ('"+id.New()+"', 'games', 'Games', 1, 1)")
}

// skipWithoutAnUpgrade skips a test of an upgrade until this binary
// upgrades from a version older than its newest: version 51 recreated what
// is said on a task, and the versions before it were never released.
func skipWithoutAnUpgrade(t *testing.T, latest int) {
	t.Helper()
	if latest-1 < store.OldestSchema {
		t.Skipf("no version this Quadit upgrades from is older than the newest (%d): it upgrades from %d on", latest, store.OldestSchema)
	}
}
