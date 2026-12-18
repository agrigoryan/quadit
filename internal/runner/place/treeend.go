package place

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// TreeAtEnd is what a worktree holds as its run ends, read from its
// inventory (§7) and its base branch: its branch's commit; its commits
// ahead of and behind refs/heads/<base>; its paths not committed (a
// working change, a conflict, an untracked file, a staged change),
// counted once each; whether a remote branch holds its commit, and
// whether the base does. It changes nothing.
func TreeAtEnd(ctx context.Context, in InventoryInput, base string) (wire.Tree, error) {
	inv, err := TakeInventory(ctx, in)
	if err != nil {
		return wire.Tree{}, err
	}
	head := inv.Branch.OID
	if head == "" || inv.Branch.Type != "commit" {
		return wire.Tree{}, errors.New("its branch names no commit")
	}
	t := wire.Tree{Head: head}
	g := in.Git.In(in.Tree, append(slices.Clone(in.Env), "GIT_NO_REPLACE_OBJECTS=1"))
	paths := map[string]bool{}
	for _, w := range inv.Working {
		paths[w.Fact.Path] = true
	}
	for _, p := range inv.Untracked {
		paths[p.Path] = true
	}
	for _, p := range inv.Conflicts {
		paths[p] = true
	}
	staged, err := g.Run(ctx, "diff-index", "--cached", "--name-only", "-z", "--no-renames", "--ignore-submodules=none", head, "--")
	if err != nil {
		return wire.Tree{}, err
	}
	for p := range strings.SplitSeq(string(staged), "\x00") {
		if p != "" {
			paths[p] = true
		}
	}
	t.Dirty = len(paths)
	remote, err := g.Line(ctx, "for-each-ref", "--count=1", "--contains", head, "--format=%(refname)", "refs/remotes/")
	t.Pushed = err == nil && remote != ""
	tip, err := g.Line(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+base+"^{commit}")
	if err != nil || tip == "" {
		return t, errors.New("its base " + base + " cannot be read")
	}
	counts, err := g.Line(ctx, "rev-list", "--left-right", "--count", tip+"..."+head)
	if err != nil {
		return t, err
	}
	if f := strings.Fields(counts); len(f) == 2 {
		t.Behind, _ = strconv.Atoi(f[0])
		t.Ahead, _ = strconv.Atoi(f[1])
	}
	t.Merged = head == tip || g.OK(ctx, "merge-base", "--is-ancestor", head, tip)
	return t, nil
}
