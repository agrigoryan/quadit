package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/id"
)

func TestClearNamesTheClaimOfARunWithSeveralAndSparesTheOthersEnd(t *testing.T) {
	dir := t.TempDir()
	run := id.New()
	closedOne, pending := runKey{run, id.New()}, runKey{run, id.New()}
	if err := writeJSONFile(closedOne.closed(dir), closedRun{Run: run, Reason: "its record cannot be read"}); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONFile(pending.end(dir), runEnd{Format: recordFormat, Run: run, Claim: pending.claim, End: Ended{ID: id.New(), State: StateDone}}); err != nil {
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

func TestForgettingNeverRemovesALockStillHeld(t *testing.T) {
	dir := t.TempDir()
	held, err := folderLock(dir, "dev:1")
	if err != nil || tryLock(held) != nil {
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
	if _, err := os.Stat(folderState(dir, "dev:2") + ".lock"); !os.IsNotExist(err) {
		t.Fatalf("a free lock was kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "runs")); !os.IsNotExist(err) {
		t.Fatalf("the runs are kept: %v", err)
	}
}

func TestStatusStillSaysSomethingOlderHoldsAFolderOnceARunWaitsForIt(t *testing.T) {
	dir := t.TempDir()
	folder := LocalFolder{Project: "SVA", ProjectID: id.New(), Path: t.TempDir(), Label: "~/sva", Identity: "dev:1"}
	s := Setup{Folders: []LocalFolder{folder}}
	held, err := folderLock(dir, folder.Identity) // what an earlier run started, holding it still
	if err != nil || tryLock(held) != nil {
		t.Fatalf("the lock: %v", err)
	}
	defer held.Close()
	k := runKey{id.New(), id.New()}
	rec := runRecord{Format: recordFormat, Machine: "m1", Host: hostName(), Run: k.run, Claim: k.claim, FolderID: folder.Identity, Label: folder.Label}
	if err := writeJSONFile(k.record(dir), rec); err != nil {
		t.Fatal(err)
	}
	if busy := BusyFolders(dir, s); len(busy) != 1 {
		t.Fatalf("a run waiting hides what holds the folder: %v", busy)
	}
	looks, _ := LookAtRuns(dir, "m1")
	if len(looks) != 1 || !strings.Contains(looks[0].State, "waiting for its folder") {
		t.Fatalf("the run waiting: %+v", looks)
	}
	rec.Holding = true
	if err := writeJSONFile(k.record(dir), rec); err != nil {
		t.Fatal(err)
	}
	if busy := BusyFolders(dir, s); len(busy) != 0 {
		t.Fatalf("the run holding it is taken for something older: %v", busy)
	}
}
