package ops

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/seam/seamtest"
)

// R19: a replacement of the base's tip that names the recorded parents
// and this operation's trailer is no merge: recovery reads the commit.
func TestAReplacementIsNoProofOfAMerge(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.commitIn(r.tree, "task.txt", "task\n")
	head := r.tip(r.tree, "HEAD")
	before := r.tip(r.main, "main")
	fake := r.git(r.main, "commit-tree", head+"^{tree}", "-p", before, "-p", head, "-m", "made up\n\n"+mergeTrailer+": op1")
	r.git(r.main, "replace", before, fake)
	steps := []Step{
		{Name: seam.StepChecked, Facts: seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: before, Head: head}}},
		{Name: seam.StepMergingBefore},
	}
	wantClass(t, Classify(context.Background(), r.recovering(seam.OpMerge, steps)), seam.OpUnresolved, "", false)
}

// R19: a grafts file rewrites what git reads of the history: no merge
// stands on it.
func TestAMergeIsRefusedOverGrafts(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.commitIn(r.tree, "task.txt", "task\n")
	r.write(filepath.Join(r.in.Common, "info"), "grafts", r.tip(r.main, "main")+"\n")
	out := r.runMerge(r.merge(&seamtest.Engine{}, false))
	if out.State != seam.OpFailed || out.Reason != ReasonUnreadable || !strings.Contains(out.Words, "grafts") {
		t.Fatalf("%+v", out)
	}
}

// R20: of what ls-remote lists, only the base's own ref is its tip: a
// ref that merely ends so proves nothing pushed.
func TestOnlyTheBasesOwnRefProvesAPush(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	origin := r.withOrigin()
	r.commitIn(r.tree, "task.txt", "task\n")
	e := failingAt(seam.StepPushingBefore)
	r.runMerge(r.merge(e, true))
	result := r.tip(r.main, "main")
	r.git(r.main, "push", "-q", "origin", result+":refs/heads/archive/refs/heads/main")
	r.git(origin, "update-ref", "-d", "refs/heads/main")
	steps := append(recorded(e, "op1"), Step{Name: seam.StepPushingBefore, Facts: seam.StepFacts{Push: &seam.PushIntent{
		URL: origin, Base: "main", Expected: result, Result: result}}})
	wantClass(t, Classify(context.Background(), r.recovering(seam.OpMerge, steps)), seam.OpDone, seam.MergedPushUnknown, false)
}

// R21: a merge that puts a file where a folder of tracked files is
// refuses when that folder holds an ignored file git would take away.
func TestAFolderTheMergeReplacesWithAFileIsInTheWayOfItsIgnoredFiles(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.write(r.main, "d/file", "tracked\n")
	r.write(r.main, ".gitignore", "local\n")
	r.git(r.main, "add", "-A")
	r.git(r.main, "commit", "-q", "-m", "d")
	r.git(r.tree, "merge", "-q", "main")
	r.git(r.tree, "rm", "-q", "-r", "d")
	r.write(r.tree, "d", "now a file\n")
	r.git(r.tree, "add", "-A")
	r.git(r.tree, "commit", "-q", "-m", "d a file")
	r.write(r.main, "d/local", "the person's\n")
	m := r.merge(&seamtest.Engine{}, false)
	m.Head = r.tip(r.tree, "HEAD")
	out := r.runMerge(m)
	if out.Reason != ReasonInTheWay || !slices.Contains(out.Paths, "d") {
		t.Fatalf("%+v", out)
	}
	if b, err := os.ReadFile(filepath.Join(r.main, "d", "local")); err != nil || string(b) != "the person's\n" {
		t.Fatal("the ignored file went")
	}
}

// R22: a push setting that cannot be read, or a mirror set with no value,
// stops the push: only a proven absence lets it go.
func TestAValuelessMirrorStopsThePush(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.withOrigin()
	r.commitIn(r.tree, "task.txt", "task\n")
	f, err := os.OpenFile(filepath.Join(r.in.Common, "config"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("[remote \"origin\"]\n\tmirror\n")
	f.Close()
	e := &seamtest.Engine{}
	out := r.runMerge(r.merge(e, true))
	if out.Outcome != seam.MergedNotPushed || out.Reason != seam.NotPushedDestination || !strings.Contains(out.Words, "mirror") || slices.Contains(e.Steps("op1"), seam.StepPushingBefore) {
		t.Fatalf("%+v", out)
	}
}

// R33: origin holding the result itself already (another pushed it): no
// push is made again (its hooks not run), the merge is said pushed,
// already.
func TestAResultOriginHoldsItselfIsNotPushedAgain(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.withOrigin()
	r.commitIn(r.tree, "task.txt", "task\n")
	marker := filepath.Join(t.TempDir(), "pushed")
	r.write(filepath.Join(r.in.Common, "hooks"), "pre-push", "#!/bin/sh\ntouch '"+filepath.ToSlash(marker)+"'\n")
	if err := os.Chmod(filepath.Join(r.in.Common, "hooks", "pre-push"), 0o755); err != nil {
		t.Fatal(err)
	}
	e := &seamtest.Engine{}
	e.FailStep = func(_ string, to seam.StepName) error {
		if to == seam.StepMerged {
			r.git(r.main, "push", "-q", "--no-verify", "origin", "main") // the result, by another, before the push's fetch
		}
		return nil
	}
	out := r.runMerge(r.merge(e, true))
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("git push ran again")
	}
	pushed, _ := e.StepFacts("op1", seam.StepPushed)
	if out.Outcome != seam.MergedPushed || pushed.Pushed == nil || !pushed.Pushed.Already {
		t.Fatalf("%+v %+v", out, pushed.Pushed)
	}
}

// R34: the merge's time spent while the push's fetch ran: no intent is
// written after it.
func TestNoIntentIsWrittenOnceTheTimeIsSpent(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.withOrigin()
	r.commitIn(r.tree, "task.txt", "task\n")
	tracking := filepath.Join(r.in.Common, "refs", "remotes", "origin", "main")
	var merged atomic.Bool
	e := &seamtest.Engine{FailStep: func(_ string, to seam.StepName) error {
		if to == seam.StepMerged {
			r.git(r.main, "update-ref", "-d", "refs/remotes/origin/main")
			merged.Store(true)
		}
		return nil
	}}
	m := r.merge(e, true)
	start := time.Now()
	m.Started = start
	m.Now = func() time.Time {
		if _, err := os.Stat(tracking); err == nil && merged.Load() {
			return start.Add(MergeTotal) // spent while the fetch ran
		}
		return start
	}
	out := r.runMerge(m)
	if slices.Contains(e.Steps("op1"), seam.StepPushingBefore) || out.Outcome != seam.MergedNotPushed || out.Reason != seam.NotPushedOutOfTime {
		t.Fatalf("%+v %v", out, e.Steps("op1"))
	}
}
