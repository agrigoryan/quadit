package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/locks"
	"github.com/agrigoryan/quadit/internal/runner/seam"
)

// tryOf is the queued measurement of what tree holds: its number is what
// script writes, and has been 100 so far.
func tryOf(t *testing.T, src seam.OpSource, tree, branch, script string) seam.QueuedOp {
	return seam.QueuedOp{ID: id.New(), Kind: seam.OpMeasure, Tree: tree, Version: 3, Source: src, Branch: branch, Made: true,
		Slot: 3, Measure: &seam.MeasureAsked{Key: "SVA-12", Keep: "t1", Message: "Try 1", Beside: gitOut(t, src.Path, "rev-parse", "main"), Script: "#!/bin/sh\n" + script, WithinMS: 10_000,
			Try: &seam.TryAsked{Better: core.LowerIsBetter, Best: 100, Start: []float64{100, 100, 100, 100, 100}}}}
}

// inScript is path as a word of a script: the backslashes of a Windows one
// would be taken for escapes.
func inScript(path string) string { return "'" + filepath.ToSlash(path) + "'" }

// measuredBy gives what op found, as its step said.
func (w *world) measuredBy(op string) *seam.Measurement {
	for _, c := range w.eng.Of("Step") {
		if c.Op == op && c.Facts.Measured != nil {
			return c.Facts.Measured
		}
	}
	return nil
}

// A try is measured in a folder of its own, set up as the task's is, with the
// files git leaves out; the folder is gone once it ended.
func TestATryIsMeasuredInAFolderOfItsOwnSetUpAsTheTasks(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	src, tree, branch, head := w.doneTree("SVA-12")
	dir := filepath.Join(w.dir, dirWork, tree)
	write(t, filepath.Join(src.Path, ".gitignore"), "secret.txt\nbuilt.txt\n")
	write(t, filepath.Join(src.Path, ".worktreeinclude"), "secret.txt\n")
	write(t, filepath.Join(src.Path, "secret.txt"), "9")
	write(t, filepath.Join(dir, ".gitignore"), "secret.txt\nbuilt.txt\n")
	write(t, filepath.Join(dir, ".quadit", "setup"), "#!/bin/sh\ntest \"$QUADIT_TASK $QUADIT_SLOT\" = \"SVA-12 3\" && cp secret.txt built.txt\n")
	if err := os.Chmod(filepath.Join(dir, ".quadit", "setup"), 0o755); err != nil {
		t.Fatal(err)
	}
	op := tryOf(t, src, tree, branch, "pwd > "+inScript(filepath.Join(w.root, "where"))+"\ncat built.txt > \"$QUADIT_MEASURED\" || echo 100 > \"$QUADIT_MEASURED\"\n")
	w.queue(op)
	got := w.await(op.ID)
	w.serve()
	if o := outcome(t, got); o.State != seam.OpDone || o.Outcome != seam.MeasuredKept {
		t.Fatalf("the outcome %+v: %+v", o, w.measuredBy(op.ID))
	}
	if m := w.measuredBy(op.ID); m == nil || len(m.Values) != 2 || m.Values[0] != 9 {
		t.Fatalf("measured %+v", m)
	}
	where, err := os.ReadFile(filepath.Join(w.root, "where"))
	if err != nil || !strings.Contains(string(where), dirApart) {
		t.Fatalf("measured in %q, %v", where, err)
	}
	if now := gitOut(t, dir, "rev-parse", "HEAD"); now == head || gitOut(t, dir, "status", "--porcelain") != "" {
		t.Fatalf("the try is not committed on %s", now)
	}
	w.waitFor(t, "its folders and groups gone", func() bool {
		left, err := os.ReadDir(filepath.Join(w.dir, dirApart))
		return err == nil && len(left) == 0 && len(groupsOf(t, w, "op/"+op.ID)) == 0
	})
	if trees := gitOut(t, src.Path, "worktree", "list"); strings.Contains(trees, dirApart) {
		t.Fatalf("git still has one: %s", trees)
	}
}

// The test data that came with how it is measured is the same for every
// version: a try that makes it smaller gains nothing.
func TestATryCannotChangeTheDataItIsMeasuredWith(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	src, tree, branch, base := w.doneTree("SVA-12")
	dir := filepath.Join(w.dir, dirWork, tree)
	write(t, filepath.Join(dir, "data.txt"), "100")
	gitOut(t, dir, "add", "-A")
	gitOut(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "test data")
	start := gitOut(t, dir, "rev-parse", "HEAD")
	write(t, filepath.Join(dir, "data.txt"), "1")
	op := tryOf(t, src, tree, branch, "cat data.txt > \"$QUADIT_MEASURED\"\n")
	op.BaseOID, op.Measure.Beside, op.Measure.Start = base, start, start
	w.queue(op)
	got := w.await(op.ID)
	w.serve()
	if o := outcome(t, got); o.State != seam.OpDone || o.Outcome != seam.MeasuredUndone {
		t.Fatalf("the outcome %+v: %+v", o, w.measuredBy(op.ID))
	}
}

func TestAMeasuringScriptThatGivesNoNumberBreaksTheTry(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ script, says string }{
		"fails":    {"echo 2 tests failed\nexit 1\n", "2 tests failed"},
		"silent":   {"true\n", "without writing a number"},
		"words":    {"echo fast > \"$QUADIT_MEASURED\"\n", `"fast", which is not a number`},
		"no end":   {"sleep 60\n", "took longer than"},
		"infinite": {"echo inf > \"$QUADIT_MEASURED\"\n", "not a number"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "claude")
			src, tree, branch, _ := w.doneTree("SVA-12")
			op := tryOf(t, src, tree, branch, c.script)
			if name == "no end" {
				op.Measure.WithinMS = 300
			}
			w.queue(op)
			got := w.await(op.ID)
			w.serve()
			if o := outcome(t, got); o.Outcome != seam.MeasuredBroken {
				t.Fatalf("the outcome %+v", o)
			}
			if m := w.measuredBy(op.ID); m == nil || !strings.Contains(m.Broken, c.says) {
				t.Fatalf("it says %+v, want %q", m, c.says)
			}
			if now := gitOut(t, filepath.Join(w.dir, dirWork, tree), "rev-parse", "HEAD"); now != op.Measure.Beside {
				t.Fatalf("the worktree is on %s", now)
			}
		})
	}
}

// While one measures, others merge in the repository, and no second one
// measures.
func TestAMeasurementLeavesTheRepositoryFreeAndRunsAlone(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	src, tree, branch, _ := w.doneTree("SVA-12")
	began, goOn := filepath.Join(w.root, "began"), filepath.Join(w.root, "go")
	op := tryOf(t, src, tree, branch, "echo >> "+inScript(began)+"\nwhile [ ! -e "+inScript(goOn)+" ]; do sleep 0.02; done\n{ [ -e hello.txt ] && echo 9 || echo 100; } > \"$QUADIT_MEASURED\"\n")
	op.Measure.WithinMS = 60_000
	src2, tree2, branch2, _ := w.doneTree("SVA-13")
	second := tryOf(t, src2, tree2, branch2, "{ [ -e hello.txt ] && echo 9 || echo 100; } > \"$QUADIT_MEASURED\"\n")
	w.queue(op)
	got := w.await(op.ID)
	w.serve()
	w.waitFor(t, "the script", func() bool { _, err := os.Stat(began); return err == nil })
	if !lockFree(t, locks.Repository(src.Common)) {
		t.Error("the repository is held while it measures")
	}
	if lockFree(t, locks.Turn(gitOut(t, filepath.Join(w.dir, dirWork, tree), "rev-parse", "--absolute-git-dir"))) {
		t.Error("the worktree is free while it is measured")
	}
	w.queue(second)
	time.Sleep(200 * time.Millisecond)
	if calls := w.eng.Methods(second.ID); len(calls) > 0 {
		t.Errorf("the second began: %v", calls)
	}
	write(t, goOn, "")
	if o := outcome(t, got); o.Outcome != seam.MeasuredKept {
		t.Fatalf("the outcome %+v", o)
	}
	if o := outcome(t, w.await(second.ID)); o.Outcome != seam.MeasuredKept {
		t.Fatalf("the second's %+v", o)
	}
}
