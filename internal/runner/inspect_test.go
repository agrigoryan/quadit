package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

func TestClearNamesTheClaimOfARunWithSeveralAndSparesTheOthersEnd(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	run := id.New()
	closedOne, pending := runKey{run, id.New()}, runKey{run, id.New()}
	if err := system.WriteJSONFile(closedOne.closed(dir), closedRun{Run: run, Reason: "its record cannot be read"}); err != nil {
		t.Fatal(err)
	}
	if err := system.WriteJSONFile(pending.end(dir), runEnd{Format: recordFormat, Run: run, Claim: pending.claim, End: wire.Ended{ID: id.New(), State: wire.StateDone}}); err != nil {
		t.Fatal(err)
	}
	err := ClearRun(dir, run, "")
	if err == nil || !strings.Contains(err.Error(), closedOne.claim) || !strings.Contains(err.Error(), pending.claim) {
		t.Fatalf("clear with no claim named: %v", err)
	}
	if err := ClearRun(dir, run, closedOne.claim); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(closedOne.dir(dir)); !os.IsNotExist(err) {
		t.Fatalf("the claim named is still there: %v", err)
	}
	if _, err := os.Stat(pending.end(dir)); err != nil {
		t.Fatalf("the other claim's end is gone: %v", err)
	}
}

func TestForgettingNeverRemovesALock(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	held, err := folderLock(dir, "dev:1")
	if err != nil || system.TryLock(held) != nil {
		t.Fatalf("the lock: %v", err)
	}
	defer held.Close()
	free, err := folderLock(dir, "dev:2")
	if err != nil {
		t.Fatal(err)
	}
	free.Close()
	if err := ForgetSetup(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(folderState(dir, "dev:1") + ".lock"); err != nil {
		t.Fatalf("a lock still held was removed: %v", err)
	}
	if _, err := os.Stat(folderState(dir, "dev:2") + ".lock"); err != nil {
		t.Fatalf("a free lock was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "runs")); !os.IsNotExist(err) {
		t.Fatalf("the runs are kept: %v", err)
	}
}

func TestStatusSaysARunWaitsForItsFolder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	folder := LocalFolder{Project: "SVA", ProjectID: id.New(), Path: t.TempDir(), Label: "~/sva", Identity: "dev:1"}
	k := runKey{id.New(), id.New()}
	rec := runRecord{Format: recordFormat, Machine: "m1", Host: hostName(), Run: k.run, Claim: k.claim, FolderID: folder.Identity, Label: folder.Label}
	if err := system.WriteJSONFile(k.record(dir), rec); err != nil {
		t.Fatal(err)
	}
	looks, _ := LookAtRuns(dir, "m1")
	if len(looks) != 1 || !strings.Contains(looks[0].State, "waiting for its folder") || looks[0].Is != RunWaiting {
		t.Fatalf("the run waiting: %+v", looks)
	}
	rec.Holding = true
	if err := system.WriteJSONFile(k.record(dir), rec); err != nil {
		t.Fatal(err)
	}
	if looks, _ := LookAtRuns(dir, "m1"); len(looks) != 1 || looks[0].Is != RunWorking {
		t.Fatalf("the run holding it: %+v", looks)
	}
}

// What another host sharing this home wrote is its own: clear refuses it,
// and forgetting leaves it.
func TestAnotherHostsStateIsLeftAlone(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	theirs, ours := runKey{id.New(), id.New()}, runKey{id.New(), id.New()}
	for _, k := range []runKey{theirs, ours} {
		if err := os.MkdirAll(k.dir(dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	host := map[runKey]string{theirs: "elsewhere", ours: hostName()}
	for k, h := range host {
		if err := system.WriteJSONFile(k.record(dir), runRecord{Format: recordFormat, Machine: "m1", Host: h, Run: k.run, Claim: k.claim}); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeStuck(dir, stuckRun{Host: "elsewhere", Folder: "dev:9", Run: theirs.run, Claim: theirs.claim, PID: 12345, Started: "x"}); err != nil {
		t.Fatal(err)
	}
	// Status shows what keeps a folder closed here alone (stuckOver):
	// another host's record blocks nothing here.
	if words := StuckFolders(dir); len(words) != 0 {
		t.Fatalf("status shows another host's record: %q", words)
	}
	if _, closed, err := stuckOver(dir, "dev:9"); closed || err != nil {
		t.Fatalf("another host's record keeps the folder closed here: %v %v", closed, err)
	}
	if err := ClearRun(dir, theirs.run, ""); err == nil || !strings.Contains(err.Error(), "another computer") {
		t.Fatalf("clear of another host's run: %v", err)
	}
	if err := ForgetSetup(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(theirs.dir(dir)); err != nil {
		t.Fatalf("another host's run was removed: %v", err)
	}
	if _, err := os.Stat(ours.dir(dir)); !os.IsNotExist(err) {
		t.Fatalf("our run was left: %v", err)
	}
	if all, _ := stuckRuns(dir); len(all) != 1 {
		t.Fatalf("another host's stuck record: %+v", all)
	}
}
