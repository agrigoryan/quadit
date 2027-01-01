package place

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// A folder apart is a linked worktree Quadit makes for one act of its own,
// so that a person's folder stays as it is, and removes after it. What the
// act leaves in the repository is all that is kept of it.

// MakeApart makes a folder apart at dir with branch checked out, no hook of
// the person's run: git refuses a branch checked out somewhere already. g
// runs in the repository.
func MakeApart(ctx context.Context, g GitCall, dir, branch string) error {
	_, err := g.Run(ctx, "worktree", "add", "--quiet", dir, branch)
	return err
}

// MakeApartAt makes a folder apart at dir that holds commit, on no branch.
func MakeApartAt(ctx context.Context, g GitCall, dir, commit string) error {
	_, err := g.Run(ctx, "worktree", "add", "--quiet", "--detach", dir, commit)
	return err
}

// RemoveApart removes the folder apart at dir and what the repository notes
// of it, whatever is in it; one that is not there is removed. g runs in the
// repository.
func RemoveApart(ctx context.Context, g GitCall, dir string) error {
	if _, err := os.Lstat(dir); IsGone(err) && !apartNoted(ctx, g, dir) {
		return nil
	}
	if _, err := g.Run(ctx, "worktree", "remove", "--force", "--force", dir); err != nil && apartNoted(ctx, g, dir) {
		return err
	}
	return os.RemoveAll(dir) // one git never came to note
}

// apartNoted is whether the repository notes a worktree at dir.
func apartNoted(ctx context.Context, g GitCall, dir string) bool {
	out, err := g.Run(ctx, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return true // not known: git is asked to remove it
	}
	want := dir
	if parent, err := filepath.EvalSymlinks(filepath.Dir(dir)); err == nil {
		want = filepath.Join(parent, filepath.Base(dir)) // as git names it, itself gone or not
	}
	for field := range strings.SplitSeq(string(out), "\x00") {
		if p, ok := strings.CutPrefix(field, "worktree "); ok && filepath.Clean(filepath.FromSlash(p)) == want {
			return true
		}
	}
	return false
}
