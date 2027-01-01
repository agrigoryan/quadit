package ops

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/seam/seamtest"
)

// numbers is a bench that gives each version its number, or its error.
type numbers struct {
	of   map[string]any
	rest any // any other version's
	runs []string
}

func (n *numbers) Measure(_ context.Context, commit string) (float64, int64, error) {
	n.runs = append(n.runs, commit)
	v, there := n.of[commit]
	if !there {
		v = n.rest
	}
	if err, is := v.(error); is {
		return 0, 0, err
	}
	return v.(float64), 7, nil
}

// try is a try at a number that never varies and is 100 at best, the
// repository's main.
func (r *repo) try(e *seamtest.Engine, b Bench) *Measuring {
	return &Measuring{Engine: e, Fence: 1, Op: "op1", Bench: b, Git: r.in.Git, Env: r.env, Tree: r.tree, Branch: r.branch,
		Asked: seam.MeasureAsked{Keep: "t1", Message: "Try 1", Beside: r.git(r.main, "rev-parse", "main"),
			Try: &seam.TryAsked{Better: core.LowerIsBetter, Best: 100, Start: []float64{100, 100, 100, 100, 100}}}}
}

func TestATryIsSavedMeasuredAndKeptOrUndone(t *testing.T) {
	for _, c := range []struct {
		name, outcome string
		gives         any
		kept          bool
	}{
		{"better", seam.MeasuredKept, 90.0, true},
		{"no better", seam.MeasuredUndone, 100.0, false},
		{"broken", seam.MeasuredBroken, &BrokenError{Words: "a test failed"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, e := newRepo(t), &seamtest.Engine{}
			r.write(r.tree, "base.txt", "changed\n")
			r.write(r.tree, "new.txt", "new\n")
			m := r.try(e, nil)
			m.Bench = &numbers{of: map[string]any{m.Asked.Beside: 100.0}, rest: c.gives}
			out, err := m.Run(context.Background())
			if err != nil || out.State != seam.OpDone || out.Outcome != c.outcome {
				t.Fatalf("%+v, %v", out, err)
			}
			if steps := e.Steps("op1"); !slices.Equal(steps, []seam.StepName{seam.StepSaved, seam.StepMeasured}) {
				t.Fatalf("the steps %v", steps)
			}
			want := m.Asked.Beside
			saved := r.git(r.main, "rev-parse", "refs/quadit/tries/t1")
			if c.kept {
				want = saved
			}
			if head := r.git(r.tree, "rev-parse", r.branch); head != want || saved == m.Asked.Beside {
				t.Errorf("the branch is on %s, want %s; saved %s", head, want, saved)
			}
			if there(filepath.Join(r.tree, "new.txt")) != c.kept || r.git(r.tree, "status", "--porcelain") != "" {
				t.Errorf("the worktree is not the version on its branch: %s", r.git(r.tree, "status"))
			}
			if got := r.git(r.main, "show", saved+":base.txt"); got != "changed" {
				t.Errorf("what was tried is not kept: %q", got)
			}
		})
	}
}

// One cut short after it measured is asked again with what it found: nothing
// is measured twice, and the tree is put in order.
func TestATryMeasuredAlreadyIsOnlyPutInOrder(t *testing.T) {
	r, e, b := newRepo(t), &seamtest.Engine{}, &numbers{}
	r.write(r.tree, "new.txt", "new\n")
	r.git(r.tree, "add", "-A")
	r.git(r.tree, "commit", "-q", "-m", "a try")
	m := r.try(e, b)
	m.Asked.Head, m.Asked.Found = r.git(r.tree, "rev-parse", "HEAD"), &seam.Measurement{Values: []float64{120}}
	r.git(r.tree, "reset", "-q", "--hard", "main") // it was under way
	if out, err := m.Run(context.Background()); err != nil || out.Outcome != seam.MeasuredUndone || len(b.runs) > 0 {
		t.Fatalf("%+v, %v, measured %v", out, err, b.runs)
	}
	m.Asked.Found = &seam.Measurement{Values: []float64{80, 80}, Beside: []float64{100}}
	m.Engine = &seamtest.Engine{}
	if out, err := m.Run(context.Background()); err != nil || out.Outcome != seam.MeasuredKept || r.git(r.tree, "rev-parse", r.branch) != m.Asked.Head {
		t.Fatalf("%+v, %v", out, err)
	}
}

func TestATryThatChangedNothingIsNotMeasured(t *testing.T) {
	r, b := newRepo(t), &numbers{}
	out, err := r.try(&seamtest.Engine{}, b).Run(context.Background())
	if err != nil || out.Outcome != seam.MeasuredUndone || len(b.runs) > 0 {
		t.Fatalf("%+v, %v, measured %v", out, err, b.runs)
	}
}

// Two versions measured to be told are measured in turns, and the tree keeps
// what it held.
func TestVersionsMeasuredToBeToldLeaveTheTree(t *testing.T) {
	r, e := newRepo(t), &seamtest.Engine{}
	r.write(r.tree, "new.txt", "new\n")
	m := r.try(e, nil)
	m.Asked.Try, m.Asked.Times = nil, 2
	start := m.Asked.Beside
	b := &numbers{of: map[string]any{start: 100.0}, rest: 50.0}
	m.Bench = b
	out, err := m.Run(context.Background())
	if err != nil || out.Outcome != seam.Measured {
		t.Fatalf("%+v, %v", out, err)
	}
	head := r.git(r.tree, "rev-parse", "HEAD")
	if !slices.Equal(b.runs, []string{head, start, head, start}) || !there(filepath.Join(r.tree, "new.txt")) {
		t.Fatalf("measured %v", b.runs)
	}
}

// What is wrong with the best version, or with the tree, says nothing of the
// try: the measurement fails, and the tree stays as it is.
func TestAMeasurementThatCannotBeMadeLeavesTheTry(t *testing.T) {
	r := newRepo(t)
	r.write(r.tree, "new.txt", "new\n")
	m := r.try(&seamtest.Engine{}, nil)
	m.Asked.Try.Start = []float64{100, 101, 99, 102, 98}
	m.Bench = &numbers{of: map[string]any{m.Asked.Beside: &BrokenError{Words: "the disk is full"}}, rest: 90.0}
	if out, err := m.Run(context.Background()); err != nil || out.State != seam.OpFailed || out.Reason != ReasonCannotMeasure {
		t.Fatalf("%+v, %v", out, err)
	}
	if !there(filepath.Join(r.tree, "new.txt")) {
		t.Fatal("the try is gone")
	}
}

// Whatever branch its agent left the worktree on, what it holds is the try;
// it ends on its own branch, and the other one is as the agent left it.
func TestATryMadeOnAnotherBranchIsTheTry(t *testing.T) {
	r := newRepo(t)
	r.git(r.tree, "switch", "-q", "-c", "elsewhere")
	r.write(r.tree, "new.txt", "new\n")
	m := r.try(&seamtest.Engine{}, nil)
	m.Bench = &numbers{of: map[string]any{m.Asked.Beside: 100.0}, rest: 90.0}
	if out, err := m.Run(context.Background()); err != nil || out.Outcome != seam.MeasuredKept {
		t.Fatalf("%+v, %v", out, err)
	}
	if on := r.git(r.tree, "branch", "--show-current"); on != r.branch || !there(filepath.Join(r.tree, "new.txt")) {
		t.Errorf("the worktree is on %q", on)
	}
	if r.git(r.main, "rev-parse", "elsewhere") != m.Asked.Beside {
		t.Error("the other branch moved")
	}
}

// At the end a version named is measured, and the worktree left on it: what
// it held besides is kept aside.
func TestAVersionNamedIsWhatTheTreeIsLeftOn(t *testing.T) {
	r := newRepo(t)
	m := r.try(&seamtest.Engine{}, &numbers{rest: 50.0})
	m.Asked.Head, m.Asked.Beside, m.Asked.Try, m.Asked.Times = m.Asked.Beside, "", nil, 1
	r.write(r.tree, "half.txt", "half a try\n")
	if out, err := m.Run(context.Background()); err != nil || out.Outcome != seam.Measured {
		t.Fatalf("%+v, %v", out, err)
	}
	if r.git(r.tree, "rev-parse", r.branch) != m.Asked.Head || there(filepath.Join(r.tree, "half.txt")) {
		t.Error("the worktree is not on the version named")
	}
	if got := r.git(r.main, "show", "refs/quadit/tries/t1:half.txt"); got != "half a try" {
		t.Errorf("what it held besides is gone: %q", got)
	}
}

// Somebody who works in the worktree while it is measured loses nothing: the
// measurement fails, and what the tree holds now is measured next.
func TestWhatComesToTheTreeWhileItIsMeasuredStays(t *testing.T) {
	for name, edit := range map[string]func(r *repo){
		"a file": func(r *repo) { r.write(r.tree, "mine.txt", "mine\n") },
		"a commit": func(r *repo) {
			r.write(r.tree, "mine.txt", "mine\n")
			r.git(r.tree, "add", "-A")
			r.git(r.tree, "commit", "-q", "-m", "mine")
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			r.write(r.tree, "new.txt", "new\n")
			m := r.try(&seamtest.Engine{}, nil)
			b := &editing{numbers: numbers{rest: 120.0}, edit: func() { edit(r) }}
			m.Bench = b
			if out, err := m.Run(context.Background()); err != nil || out.State != seam.OpFailed || out.Reason != ReasonTreeChanged {
				t.Fatalf("%+v, %v", out, err)
			}
			if !there(filepath.Join(r.tree, "mine.txt")) || !there(filepath.Join(r.tree, "new.txt")) {
				t.Fatal("what the worktree held is gone")
			}
			// Asked again with what was found of the version before, it measures this one.
			m.Engine, m.Asked.Head, m.Asked.Found, b.runs, b.edit = &seamtest.Engine{}, r.git(r.main, "rev-parse", "refs/quadit/tries/t1"), &seam.Measurement{Values: []float64{120}}, nil, func() {}
			if out, err := m.Run(context.Background()); err != nil || out.Outcome != seam.MeasuredUndone || len(b.runs) != 1 {
				t.Fatalf("%+v, %v, measured %v", out, err, b.runs)
			}
			if got := r.git(r.main, "show", "refs/quadit/tries/t1:mine.txt"); got != "mine" {
				t.Errorf("what came to it is not kept: %q", got)
			}
		})
	}
}

// editing is a bench while which somebody works in the worktree.
type editing struct {
	numbers
	edit func()
}

func (e *editing) Measure(ctx context.Context, commit string) (float64, int64, error) {
	e.edit()
	return e.numbers.Measure(ctx, commit)
}

func TestAMeasurementCutShortIsInterrupted(t *testing.T) {
	r := newRepo(t)
	r.write(r.tree, "new.txt", "new\n")
	ctx, stop := context.WithCancel(context.Background())
	m := r.try(&seamtest.Engine{}, stopping{stop})
	if out, err := m.Run(ctx); err != nil || out.State != seam.OpFailed || out.Reason != seam.ReasonInterrupted {
		t.Fatalf("%+v, %v", out, err)
	}
}

// stopping is a bench the holder stops at.
type stopping struct{ stop func() }

func (s stopping) Measure(context.Context, string) (float64, int64, error) {
	s.stop()
	return 0, 0, errors.New("cut short")
}
