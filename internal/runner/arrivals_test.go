package runner

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/seam/seamtest"
)

// Work merged into another branch is looked for in the one a task waits to
// see it in, and told once it is there; a branch that is not there yet is
// made from the project's, so has what that has.
func TestWorkIsToldOnceItReachesTheBranchItIsAwaitedIn(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	src, tree, _, head := w.doneTree("SVA-12")
	src.Base = "main"
	git(t, src.Path, "branch", "faster", "main")
	w.eng.Work = func() seam.Work {
		return seam.Work{Arrivals: []seam.Arrival{{Tree: tree, Source: src, Head: head, Branch: "faster"}, {Tree: tree, Source: src, Head: head, Branch: "new"}}}
	}
	arrived := func(branch string) bool {
		return slices.ContainsFunc(w.eng.Of("Arrived"), func(c seamtest.Call) bool { return c.Op == tree && c.Name == branch })
	}
	w.serve()
	rounds := len(w.eng.Of("Pending"))
	w.waitFor(t, "some rounds", func() bool { return len(w.eng.Of("Pending")) > rounds+3 })
	if len(w.eng.Of("Arrived")) != 0 {
		t.Fatalf("told before it is there: %+v", w.eng.Of("Arrived"))
	}
	git(t, src.Path, "merge", "-q", head)
	w.waitFor(t, "told in the project's", func() bool { return arrived("new") })
	if arrived("faster") {
		t.Fatal("told of a branch that does not have it")
	}
	git(t, src.Path, "branch", "-f", "faster", "main")
	w.waitFor(t, "told in the branch", func() bool { return arrived("faster") })
}

// A branch that only origin has is looked at as origin has it, not taken
// for one not made yet.
func TestWorkIsNotToldInABranchOnlyOriginHas(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	src, tree, _, head := w.doneTree("SVA-12")
	src.Base = "main"
	origin := filepath.Join(t.TempDir(), "origin.git")
	git(t, src.Path, "init", "-q", "--bare", origin)
	git(t, src.Path, "remote", "add", "origin", origin)
	git(t, src.Path, "push", "-q", "origin", "main", "main:refs/heads/release")
	git(t, src.Path, "update-ref", "-d", "refs/remotes/origin/release")
	git(t, src.Path, "merge", "-q", head)
	git(t, src.Path, "push", "-q", "origin", "main")
	w.eng.Work = func() seam.Work {
		return seam.Work{Arrivals: []seam.Arrival{{Tree: tree, Source: src, Head: head, Branch: "release"}, {Tree: tree, Source: src, Head: head, Branch: "new"}}}
	}
	w.serve()
	w.waitFor(t, "told in the one not made yet", func() bool { return len(w.eng.Of("Arrived")) > 0 })
	w.waitFor(t, "the branch fetched", func() bool {
		return strings.Contains(gitOut(t, src.Path, "branch", "-r"), "origin/release")
	})
	rounds := len(w.eng.Of("Pending"))
	w.waitFor(t, "some rounds", func() bool { return len(w.eng.Of("Pending")) > rounds+3 })
	for _, c := range w.eng.Of("Arrived") {
		if c.Name != "new" {
			t.Fatalf("told in %s", c.Name)
		}
	}
}
