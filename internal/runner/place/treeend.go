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
	if in.Standalone {
		return treeAtEndStandalone(ctx, in, base)
	}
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
	t.Lines = branchLines(ctx, g, tip, head)
	t.Merged = head == tip || g.OK(ctx, "merge-base", "--is-ancestor", head, tip)
	return t, nil
}

// treeAtEndStandalone reads end-of-run state for a container --shared clone
// (whose .git is a standalone directory rather than a linked worktree).
func treeAtEndStandalone(ctx context.Context, in InventoryInput, base string) (wire.Tree, error) {
	g := in.Git.In(in.Tree, append(slices.Clone(in.Env), "GIT_NO_REPLACE_OBJECTS=1"))
	head, err := g.Line(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+in.Branch+"^{commit}")
	if err != nil || head == "" {
		return wire.Tree{}, errors.New("its branch names no commit")
	}
	t := wire.Tree{Head: head}
	status, err := g.Run(ctx, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return t, err
	}
	dirty := 0
	parts := strings.Split(string(status), "\x00")
	for i := 0; i < len(parts); i++ {
		p := parts[i]
		if len(p) < 3 {
			continue
		}
		dirty++
		if p[0] == 'R' || p[0] == 'C' || p[1] == 'R' || p[1] == 'C' {
			i++ // rename/copy carries the original path as the next NUL field
		}
	}
	t.Dirty = dirty
	remote, err := g.Line(ctx, "for-each-ref", "--count=1", "--contains", head, "--format=%(refname)", "refs/remotes/")
	t.Pushed = err == nil && remote != ""
	tip, err := g.Line(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+base+"^{commit}")
	if (err != nil || tip == "") && in.BaseOID != "" {
		tip, err = g.Line(ctx, "rev-parse", "--verify", "-q", in.BaseOID+"^{commit}")
	}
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
	t.Lines = branchLines(ctx, g, tip, head)
	t.Merged = head == tip || g.OK(ctx, "merge-base", "--is-ancestor", head, tip)
	return t, nil
}

// branchLines counts the lines head adds and removes since it left tip's
// history; nil when git does not say, as for a binary file, which has none
// to count.
func branchLines(ctx context.Context, g GitCall, tip, head string) *int {
	out, err := g.Run(ctx, "diff", "--numstat", "-z", "--no-ext-diff", "--no-textconv", "--no-renames", "--ignore-submodules=none", tip+"..."+head, "--")
	if err != nil {
		return nil
	}
	lines := 0
	for rec := range strings.SplitSeq(string(out), "\x00") {
		added, rest, _ := strings.Cut(rec, "\t")
		removed, _, _ := strings.Cut(rest, "\t")
		if rec == "" || rest == "" {
			continue
		}
		for _, n := range []string{added, removed} {
			n, err := strconv.Atoi(n)
			if err != nil {
				return nil // "-": a binary file, or one git is told to take for one
			}
			lines += n
		}
	}
	return &lines
}
