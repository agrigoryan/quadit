package ops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/seam/seamtest"
)

var fullMerge = []seam.StepName{seam.StepChecked, seam.StepMergingBefore, seam.StepMerged, seam.StepPushingBefore, seam.StepPushed}

// withOrigin gives the repository a bare origin that main follows, and
// gives the tree one commit.
func (r *repo) withOrigin() string {
	r.t.Helper()
	origin := filepath.Join(r.dir, "origin.git")
	r.git(r.dir, "clone", "-q", "--bare", r.main, origin)
	r.git(r.main, "remote", "add", "origin", origin)
	r.git(r.main, "fetch", "-q", "origin")
	r.git(r.main, "branch", "-q", "-u", "origin/main", "main")
	return origin
}

func (r *repo) commitIn(dir, name, content string) string {
	r.t.Helper()
	r.write(dir, name, content)
	r.git(dir, "add", "-A")
	r.git(dir, "commit", "-q", "-m", "change "+name)
	return r.git(dir, "rev-parse", "HEAD")
}

func (r *repo) merge(e *seamtest.Engine, push bool) *Merge {
	return &Merge{
		Engine: e, Fence: 1, Op: "op1", Git: place.Ungrouped(place.GitRun{Exe: r.exe}), Env: r.env, HooksEnv: r.env,
		Dir: r.main, Apart: func() string { return filepath.Join(r.dir, "apart") }, FolderID: r.id(r.main), CommonID: r.in.CommonID, Base: "main",
		Key: "T-1", Branch: r.branch, Head: r.git(r.tree, "rev-parse", "HEAD"),
		BaseCommit: r.git(r.main, "merge-base", "main", r.branch), Tree: r.tree, Push: push,
	}
}

func (r *repo) runMerge(m *Merge) seam.Outcome {
	r.t.Helper()
	out, err := m.Run(context.Background())
	if err != nil {
		r.t.Fatal(err)
	}
	if e, ok := m.Engine.(*seamtest.Engine); ok {
		if why := mergeRefused(e, m, out); why != "" {
			r.t.Fatalf("the engine would refuse it: %s: %+v", why, out)
		}
	}
	return out
}

func (r *repo) tip(dir, ref string) string {
	r.t.Helper()
	return r.git(dir, "rev-parse", ref)
}

// The whole merge: checked, merged with its trailer read back (#25),
// pushed to the verified URL under the lease (#26), origin/main fetched
// after; the commits it brought in counted, and those the push carried.
func TestAMergeIsCheckedMergedAndPushed(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	origin := r.withOrigin()
	r.commitIn(r.tree, "first.txt", "first\n")
	head := r.commitIn(r.tree, "task.txt", "task\n")
	before := r.tip(r.main, "main")
	e := &seamtest.Engine{}
	out := r.runMerge(r.merge(e, true))
	if out.State != seam.OpDone || out.Outcome != seam.MergedPushed || out.Merged == nil {
		t.Fatalf("%+v", out)
	}
	if got := e.Steps("op1"); !slices.Equal(got, fullMerge) {
		t.Fatalf("steps %v", got)
	}
	result := r.tip(r.main, "main")
	if out.Merged.OID != result || !slices.Equal(out.Merged.Parents, []string{before, head}) || out.Merged.Trailer != "op1" {
		t.Fatalf("merged %+v", out.Merged)
	}
	if r.tip(origin, "main") != result || r.tip(r.main, "origin/main") != result {
		t.Fatal("origin or origin/main is not at the result")
	}
	p, _ := e.StepFacts("op1", seam.StepPushingBefore)
	if p.Push == nil || p.Push.URL != origin || p.Push.Expected != before || p.Push.Result != result || p.Push.Commits != 3 {
		t.Fatalf("push intent %+v", p.Push)
	}
	// Two of the task's, and the push carried the merge commit too.
	merged, _ := e.StepFacts("op1", seam.StepMerged)
	if out.Merged.Commits != 2 || merged.Merged == nil || merged.Merged.Commits != 2 || out.PushedCommits == nil || *out.PushedCommits != 3 {
		t.Fatalf("counted %d, %+v, pushed %v", out.Merged.Commits, merged.Merged, out.PushedCommits)
	}

	// Not pushed: the count of the merge alone.
	r2 := newRepo(t)
	r2.commitIn(r2.tree, "task.txt", "task\n")
	if out := r2.runMerge(r2.merge(&seamtest.Engine{}, false)); out.Outcome != seam.MergedNotPushed || out.Reason != seam.NotPushedNever || out.Merged.Commits != 1 || out.PushedCommits != nil {
		t.Fatalf("%+v %+v", out, out.Merged)
	}
}

// #22: a head already in the base makes no commit: already_in, its
// checked step alone written.
func TestAHeadAlreadyInTheBaseIsAlreadyIn(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.withOrigin()
	before := r.tip(r.main, "main")
	e := &seamtest.Engine{}
	if out := r.runMerge(r.merge(e, true)); out.State != seam.OpDone || out.Outcome != seam.AlreadyIn {
		t.Fatalf("%+v", out)
	}
	if r.tip(r.main, "main") != before {
		t.Fatal("something was done")
	}
	// The evidence the engine ends it by: checked, of the merge's head, the
	// base's own tree its preview.
	f, _ := e.StepFacts("op1", seam.StepChecked)
	if got := e.Steps("op1"); !slices.Equal(got, []seam.StepName{seam.StepChecked}) || f.Checked == nil || f.Checked.Head != before ||
		f.Checked.BaseBefore != before || f.Checked.PreviewTree != r.git(r.main, "rev-parse", "main^{tree}") {
		t.Fatalf("steps %v, %+v", got, f.Checked)
	}
}

// #23, #24: an ignored or untracked file where the merge writes refuses
// it before anything is written; the file is untouched.
func TestAFileInTheWayOfTheMergeRefusesIt(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.commitIn(r.main, ".gitignore", "out.bin\n")
	r.commitIn(r.tree, "out.bin", "the task's\n")
	r.write(r.main, "out.bin", "the person's\n")
	e := &seamtest.Engine{}
	out := r.runMerge(r.merge(e, false))
	if out.State != seam.OpFailed || out.Reason != ReasonInTheWay || !slices.Equal(out.Paths, []string{"out.bin"}) {
		t.Fatalf("%+v", out)
	}
	if got, _ := os.ReadFile(filepath.Join(r.main, "out.bin")); string(got) != "the person's\n" || len(e.Steps("op1")) != 0 {
		t.Fatal("the ignored file was touched, or a step written")
	}
	r.commitIn(r.tree, "d/new.txt", "the task's\n")
	if err := os.Remove(filepath.Join(r.main, "out.bin")); err != nil {
		t.Fatal(err)
	}
	r.write(r.main, "d", "a file where the merge makes a folder\n")
	out = r.runMerge(r.merge(&seamtest.Engine{}, false))
	if out.Reason != ReasonInTheWay || !slices.Equal(out.Paths, []string{"d"}) {
		t.Fatalf("%+v", out)
	}
}

// A conflict in the preview refuses the merge with its paths; the
// checkout is never touched.
func TestAConflictIsRefusedWithItsPaths(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.commitIn(r.main, "base.txt", "the person's\n")
	r.commitIn(r.tree, "base.txt", "the task's\n")
	before := r.tip(r.main, "main")
	out := r.runMerge(r.merge(&seamtest.Engine{}, false))
	if out.State != seam.OpFailed || out.Reason != ReasonConflict || !slices.Equal(out.Paths, []string{"base.txt"}) {
		t.Fatalf("%+v", out)
	}
	if r.tip(r.main, "main") != before || there(filepath.Join(r.main, ".git", "MERGE_HEAD")) {
		t.Fatal("the checkout was touched")
	}
}

// H1: a tracked path the merge writes whose mode changed where git does
// not look (core.fileMode=false) refuses it, checkout_dirty.
func TestAChangeGitDoesNotSeeOnAPathTheMergeWritesRefusesIt(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no executable bit: a file's mode cannot change where git does not look")
	}
	r := newRepo(t)
	r.git(r.main, "config", "core.fileMode", "false")
	r.commitIn(r.tree, "base.txt", "the task's\n")
	if err := os.Chmod(filepath.Join(r.main, "base.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if status := r.git(r.main, "status", "--porcelain"); status != "" {
		t.Fatalf("git sees it: %q", status)
	}
	out := r.runMerge(r.merge(&seamtest.Engine{}, false))
	if out.State != seam.OpFailed || out.Reason != ReasonCheckoutDirty || !slices.Equal(out.Paths, []string{"base.txt"}) {
		t.Fatalf("%+v", out)
	}
}

// The physical checks, each refusing before anything is written.
func TestThePhysicalChecksRefuse(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.commitIn(r.tree, "task.txt", "task\n")
	refused := func(reason string, change func(m *Merge)) {
		t.Helper()
		m := r.merge(&seamtest.Engine{}, false)
		if change != nil {
			change(m)
		}
		if out := r.runMerge(m); out.State != seam.OpFailed || out.Reason != reason {
			t.Fatalf("want %s: %+v", reason, out)
		}
	}
	refused(ReasonCheckoutChanged, func(m *Merge) { m.FolderID = "other" })
	refused(ReasonCheckoutChanged, func(m *Merge) { m.CommonID = "other" })
	refused(ReasonHeadMoved, func(m *Merge) { m.Head = r.tip(r.main, "main") })
	refused(ReasonBranchElsewhere, func(m *Merge) { m.Tree = "" })

	r.write(r.main, "base.txt", "changed\n")
	refused(ReasonCheckoutDirty, nil)
	r.git(r.main, "checkout", "-q", "--", "base.txt")

	gitDir := filepath.Join(r.main, ".git")
	for _, busy := range []string{"MERGE_HEAD", "sequencer", "BISECT_START", "index.lock"} {
		r.write(gitDir, busy, "x\n")
		refused(ReasonGitBusy, nil)
		if err := os.Remove(filepath.Join(gitDir, busy)); err != nil {
			t.Fatal(err)
		}
	}
	r.git(r.main, "checkout", "-q", "-b", "other")
	r.git(r.main, "worktree", "add", "-q", filepath.Join(r.dir, "persons"), "main")
	refused(ReasonBaseElsewhere, nil)
}

// A base not checked out in the source's folder is merged into in a folder
// of the merge's own: the person's keeps its branch and what is changed in
// it, and the result is pushed as ever.
func TestABaseNotCheckedOutIsMergedIntoApart(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	origin := r.withOrigin()
	head := r.commitIn(r.tree, "task.txt", "task\n")
	before := r.tip(r.main, "main")
	r.git(r.main, "checkout", "-q", "-b", "other")
	r.write(r.main, "base.txt", "a person's change\n")
	r.write(r.main, "task.txt", "a person's own, not tracked\n")
	e := &seamtest.Engine{}
	m := r.merge(e, true)
	out := r.runMerge(m)
	if out.State != seam.OpDone || out.Outcome != seam.MergedPushed || !slices.Equal(e.Steps("op1"), fullMerge) {
		t.Fatalf("%+v, steps %v", out, e.Steps("op1"))
	}
	result := r.tip(r.main, "main")
	if !slices.Equal(out.Merged.Parents, []string{before, head}) || out.Merged.OID != result || r.tip(origin, "main") != result {
		t.Fatalf("merged %+v, main at %s", out.Merged, result)
	}
	if on := r.git(r.main, "symbolic-ref", "--short", "HEAD"); on != "other" {
		t.Fatalf("the person's folder is on %s", on)
	}
	for name, want := range map[string]string{"base.txt": "a person's change\n", "task.txt": "a person's own, not tracked\n"} {
		if got, err := os.ReadFile(filepath.Join(r.main, name)); err != nil || string(got) != want {
			t.Fatalf("%s is %q, %v", name, got, err)
		}
	}

	g := m.Git.In(r.main, r.env)
	for range 2 { // again, it is gone already
		if err := place.RemoveApart(context.Background(), g, m.Apart()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(m.Apart()); !place.IsGone(err) || strings.Contains(r.git(r.main, "worktree", "list", "--porcelain"), m.Apart()) {
		t.Fatalf("its folder is left: %v", err)
	}
}

// A merge a hook refuses in its own folder leaves the base as it was.
func TestAMergeApartAHookRefusesLeavesTheBase(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.commitIn(r.tree, "task.txt", "task\n")
	r.git(r.main, "checkout", "-q", "-b", "other")
	hook := filepath.Join(r.main, ".git", "hooks", "pre-merge-commit")
	r.write(filepath.Dir(hook), "pre-merge-commit", "#!/bin/sh\necho no merges today >&2\nexit 1\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	before := r.tip(r.main, "main")
	if out := r.runMerge(r.merge(&seamtest.Engine{}, false)); out.State != seam.OpFailed || out.Reason != seam.ReasonMergeAborted || !strings.Contains(out.Words, "no merges today") {
		t.Fatalf("%+v", out)
	}
	if r.tip(r.main, "main") != before {
		t.Fatal("the base moved")
	}
}

// #25: a person's hook that drops the trailer: merged at once, the
// trailer said missing.
func TestATrailerAHookDroppedIsSaidMissing(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.commitIn(r.tree, "task.txt", "task\n")
	r.write(filepath.Join(r.main, ".git", "hooks"), "commit-msg", "#!/bin/sh\nsed -i.bak '/^Quadit-Operation/d' \"$1\"\n")
	if err := os.Chmod(filepath.Join(r.main, ".git", "hooks", "commit-msg"), 0o755); err != nil {
		t.Fatal(err)
	}
	out := r.runMerge(r.merge(&seamtest.Engine{}, false))
	if out.Outcome != seam.MergedNotPushed || out.Reason != seam.NotPushedNever || out.Merged.Trailer != "" || !strings.Contains(out.Words, "trailer: missing") {
		t.Fatalf("%+v", out)
	}
}

// A hook refusing the merge: the abort verified, merge_aborted, the tip
// as before.
func TestAMergeAHookRefusesIsAbortedAndVerified(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.commitIn(r.tree, "task.txt", "task\n")
	hook := filepath.Join(r.main, ".git", "hooks", "pre-merge-commit")
	r.write(filepath.Dir(hook), "pre-merge-commit", "#!/bin/sh\necho no merges today >&2\nexit 1\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	before := r.tip(r.main, "main")
	e := &seamtest.Engine{}
	out := r.runMerge(r.merge(e, false))
	if out.State != seam.OpFailed || out.Reason != seam.ReasonMergeAborted {
		t.Fatalf("%+v", out)
	}
	if r.tip(r.main, "main") != before || there(filepath.Join(r.main, ".git", "MERGE_HEAD")) || r.git(r.main, "status", "--porcelain") != "" {
		t.Fatal("the checkout is not as it was")
	}
	if got := e.Steps("op1"); !slices.Equal(got, fullMerge[:2]) {
		t.Fatalf("steps %v", got)
	}
}

// #26: origin moved between the fetch and the push: the lease refuses
// it; the merge stands, merged_not_pushed with the remote's words.
func TestAPushTheLeaseRefusesIsMergedNotPushed(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	origin := r.withOrigin()
	r.commitIn(r.tree, "task.txt", "task\n")
	other := filepath.Join(r.dir, "other")
	r.git(r.dir, "clone", "-q", origin, other)
	e := &seamtest.Engine{FailStep: func(_ string, to seam.StepName) error {
		if to == seam.StepPushingBefore {
			r.commitIn(other, "theirs.txt", "theirs\n")
			r.git(other, "push", "-q", "origin", "main")
		}
		return nil
	}}
	out := r.runMerge(r.merge(e, true))
	if out.State != seam.OpDone || out.Outcome != seam.MergedNotPushed || out.Reason != seam.NotPushedRefused || !strings.Contains(out.Words, "stale info") {
		t.Fatalf("%+v", out)
	}
	if r.tip(origin, "main") != r.tip(other, "main") {
		t.Fatal("origin was overwritten")
	}
}

// §6.7 row 29: origin's base already holds the result (someone pushed it
// meanwhile): pushed, already, with nothing sent.
func TestAResultOriginHoldsAlreadyIsPushed(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	origin := r.withOrigin()
	r.commitIn(r.tree, "task.txt", "task\n")
	e := &seamtest.Engine{FailStep: func(_ string, to seam.StepName) error {
		if to == seam.StepMerged {
			r.git(r.main, "push", "-q", "origin", "main") // the merge, pushed by someone
			other := filepath.Join(r.dir, "other")
			r.git(r.dir, "clone", "-q", origin, other)
			r.commitIn(other, "later.txt", "later\n")
			r.git(other, "push", "-q", "origin", "main")
		}
		return nil
	}}
	out := r.runMerge(r.merge(e, true))
	if out.Outcome != seam.MergedPushed || !strings.Contains(out.Words, "holds it already") {
		t.Fatalf("%+v", out)
	}
	if got := e.Steps("op1"); !slices.Equal(got, fullMerge) {
		t.Fatalf("steps %v", got)
	}
	if f, _ := e.StepFacts("op1", seam.StepPushed); f.Pushed == nil || !f.Pushed.Already {
		t.Fatalf("%+v", f.Pushed)
	}
	if out.PushedCommits == nil || *out.PushedCommits != 0 {
		t.Fatalf("the push carried %v", out.PushedCommits)
	}
}

// The range rule: a commit on the base no merge made is not published;
// one past the most is not read further.
func TestAPushWouldPublishOnlyTheMergesCommits(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.withOrigin()
	r.commitIn(r.tree, "task.txt", "task\n")
	r.commitIn(r.main, "person.txt", "the person's, not pushed\n")
	out := r.runMerge(r.merge(&seamtest.Engine{}, true))
	if out.Outcome != seam.MergedNotPushed || out.Reason != seam.NotPushedBaseAhead || out.BaseAhead != 1 || !strings.Contains(out.Words, "main has 1 commit no merge made") ||
		!strings.Contains(out.Words, "would publish it") {
		t.Fatalf("%+v", out)
	}

	r2 := newRepo(t)
	origin2 := r2.withOrigin()
	r2.commitIn(r2.tree, "a.txt", "a\n")
	r2.commitIn(r2.tree, "b.txt", "b\n")
	m := r2.merge(&seamtest.Engine{}, true)
	m.MaxRange = 2
	if out := r2.runMerge(m); out.Outcome != seam.MergedNotPushed || out.Reason != seam.NotPushedRangeTooBig || out.BaseAhead != 0 || !strings.Contains(out.Words, "too many commits") {
		t.Fatalf("%+v", out)
	}
	if r2.tip(origin2, "main") == r2.tip(r2.main, "main") {
		t.Fatal("pushed")
	}
}

// However many merges came before, pushed or not, each is told from a
// person's commits.
func TestAPushTellsTheMergesApartHoweverMany(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	origin := r.withOrigin()
	var earlier []EarlierMerge
	for i := range 40 {
		r.commitIn(r.tree, "task.txt", fmt.Sprintf("task %d\n", i))
		e := EarlierMerge{BaseCommit: r.git(r.main, "merge-base", "main", r.branch), Before: r.tip(r.main, "main"), Head: r.tip(r.tree, "HEAD"), MergeCommit: true}
		r.git(r.main, "merge", "-q", "--no-ff", "-m", "merge", e.Head)
		e.Result = r.tip(r.main, "main")
		earlier = append(earlier, e)
	}
	for _, when := range []string{"none of them pushed", "all of them pushed"} {
		r.commitIn(r.tree, "task.txt", when+"\n")
		m := r.merge(&seamtest.Engine{}, true)
		m.Earlier = earlier
		if out := r.runMerge(m); out.Outcome != seam.MergedPushed {
			t.Fatalf("%s: %+v", when, out)
		}
		if r.tip(origin, "main") != r.tip(r.main, "main") {
			t.Fatalf("%s: not at origin", when)
		}
	}
}

// The total budget: spent before the merge's intent, out_of_time; spent
// after merged, merged_not_pushed.
func TestASpentBudgetStopsTheMerge(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.withOrigin()
	r.commitIn(r.tree, "task.txt", "task\n")
	start := time.Now()
	m := r.merge(&seamtest.Engine{}, true)
	m.Started, m.Now = start, func() time.Time { return start.Add(MergeTotal) }
	if out := r.runMerge(m); out.State != seam.OpFailed || out.Reason != seam.ReasonOutOfTime {
		t.Fatalf("%+v", out)
	}
	e := &seamtest.Engine{}
	m = r.merge(e, true)
	m.Started, m.Now = start, func() time.Time {
		if slices.Contains(e.Steps("op1"), seam.StepMerged) {
			return start.Add(MergeTotal)
		}
		return start
	}
	if out := r.runMerge(m); out.Outcome != seam.MergedNotPushed || out.Reason != seam.NotPushedOutOfTime {
		t.Fatalf("%+v", out)
	}
}

// --ask: the checks and the preview, no fetch, nothing written. Origin's
// main moved on: a fetch would move the tracking ref (R43).
func TestAnAskChecksWithoutActing(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	origin := r.withOrigin()
	other := filepath.Join(r.dir, "other")
	r.git(r.dir, "clone", "-q", origin, other)
	r.commitIn(other, "theirs.txt", "theirs\n")
	r.git(other, "push", "-q", "origin", "main")
	tracking := r.tip(r.main, "refs/remotes/origin/main")
	if tracking == r.tip(origin, "main") {
		t.Fatal("origin did not move on")
	}
	r.commitIn(r.tree, "task.txt", "task\n")
	before := r.tip(r.main, "main")
	e := &seamtest.Engine{}
	m := r.merge(e, true)
	m.Ask = true
	if out := r.runMerge(m); out.Outcome != seam.Asked || len(e.Steps("op1")) != 0 || r.tip(r.main, "main") != before {
		t.Fatalf("%+v", out)
	}
	if r.tip(r.main, "refs/remotes/origin/main") != tracking {
		t.Fatal("an ask fetched")
	}
}

// The crash points: a step the engine does not take stops the merge
// there, and the outcome is what the last durable step proves (H23):
// failed before merging:before, the merge proven after it.
func TestEachMergeStepNotTakenStopsItThere(t *testing.T) {
	t.Parallel()
	want := map[seam.StepName]seam.Outcome{
		seam.StepChecked:       {State: seam.OpFailed, Reason: seam.ReasonInterrupted},
		seam.StepMergingBefore: {State: seam.OpFailed, Reason: seam.ReasonInterrupted},
		seam.StepMerged:        {State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: seam.NotPushedInterrupted},
		seam.StepPushingBefore: {State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: seam.NotPushedInterrupted},
		seam.StepPushed:        {State: seam.OpDone, Outcome: seam.MergedPushed},
	}
	for i, at := range fullMerge {
		t.Run(string(at), func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			origin := r.withOrigin()
			r.commitIn(r.tree, "task.txt", "task\n")
			before := r.tip(r.main, "main")
			e := &seamtest.Engine{FailStep: func(_ string, to seam.StepName) error {
				if to == at {
					return errors.New("the engine is gone")
				}
				return nil
			}}
			out := r.runMerge(r.merge(e, true))
			if got := e.Steps("op1"); !slices.Equal(got, fullMerge[:i]) {
				t.Fatalf("steps %v", got)
			}
			if w := want[at]; out.State != w.State || out.Outcome != w.Outcome || out.Reason != w.Reason {
				t.Fatalf("%+v", out)
			}
			// H19: at the two boundaries with no later step written, the
			// live attempt gives the evidence it proved the end by.
			if evidence := at == seam.StepMerged || at == seam.StepPushed; (out.Recovered != nil) != evidence {
				t.Fatalf("recovered %+v", out.Recovered)
			}
			merged := r.tip(r.main, "main") != before
			pushed := r.tip(origin, "main") != before
			if merged != (i > 1) || pushed != (i > 3) {
				t.Fatalf("merged %v, pushed %v", merged, pushed)
			}
		})
	}
}

// Another fence: the merge stops with ErrFence, nothing finished.
func TestAMergeOnAnotherFenceStops(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.commitIn(r.tree, "task.txt", "task\n")
	if _, err := r.merge(&seamtest.Engine{Fence: 9}, false).Run(context.Background()); !errors.Is(err, seam.ErrFence) {
		t.Fatalf("%v", err)
	}
}

// #27: worktree add -b with the branch already there fails with 255 and
// makes nothing: a success of add -b proves the branch is the tree's.
func TestWorktreeAddOfABranchAlreadyThereMakesNothing(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	w := filepath.Join(r.dir, "w1")
	_, err := r.gitErr(r.main, "worktree", "add", "-q", "-b", r.branch, w, "main")
	var exit interface{ ExitCode() int }
	if !errors.As(err, &exit) || exit.ExitCode() != 255 {
		t.Fatalf("%v", err)
	}
	if there(w) || there(filepath.Join(r.main, ".git", "worktrees", "w1")) {
		t.Fatal("something was made")
	}
}

// R37: an origin whose address carries a credential is not pushed to:
// the address would be written into the push's durable intent.
func TestAnOriginWithACredentialInItsAddressIsNotPushedTo(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.withOrigin()
	r.git(r.main, "remote", "set-url", "origin", "https://ghp_aTokenOfThePersons@example.invalid/x.git")
	r.commitIn(r.tree, "task.txt", "task\n")
	e := &seamtest.Engine{}
	out := r.runMerge(r.merge(e, true))
	if out.Outcome != seam.MergedNotPushed || out.Reason != seam.NotPushedDestination || !strings.Contains(out.Words, "carries a credential") || strings.Contains(out.Words, "ghp_") {
		t.Fatalf("%+v", out)
	}
	if slices.Contains(e.Steps("op1"), seam.StepPushingBefore) {
		t.Fatal("a push intent was written with the credential in it")
	}
}

// C19an: a merge commit is the repository's own identity's when git has
// one for it; on a machine where git has none, Quadit's, given for that
// one command (the merge does not fail for want of one).
func TestAMergeCommitIsByTheRepositorysIdentityElseQuadits(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, config, want string
	}{
		{"none", "", "Quadit <quadit@localhost>"},
		{"the repository's", "Pat", "Pat <pat@example.com>"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			r.commitIn(r.tree, "task.txt", "task\n")
			if c.config != "" {
				r.git(r.main, "config", "user.name", c.config)
				r.git(r.main, "config", "user.email", "pat@example.com")
			}
			m := r.merge(&seamtest.Engine{}, false)
			bare := append(slices.DeleteFunc(slices.Clone(r.env), func(kv string) bool {
				return strings.HasPrefix(kv, "GIT_AUTHOR_") || strings.HasPrefix(kv, "GIT_COMMITTER_") || strings.HasPrefix(kv, "EMAIL=")
			}), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
			m.Env, m.HooksEnv = bare, bare
			if out := r.runMerge(m); out.State != seam.OpDone || out.Outcome != seam.MergedNotPushed {
				t.Fatalf("%+v", out)
			}
			if got := r.git(r.main, "log", "-1", "--format=%an <%ae>|%cn <%ce>", "main"); got != c.want+"|"+c.want {
				t.Fatalf("the merge commit is by %q", got)
			}
		})
	}
}
