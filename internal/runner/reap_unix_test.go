//go:build unix

package runner

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// R12: an attempt that ended before it began is started again only once
// what it started is proven gone: one that left its group holding its
// hold file ends the claim, never a second program beside it.
// Unix only: Windows jobs disallow breakaway, so no process can escape its group.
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

// R16: a tree's .git that is there and cannot be read leaves its locks
// unknown: no operation on it starts until it reads again.
// Unix only: os.Chmod(path, 0) does not remove read permissions on Windows.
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
