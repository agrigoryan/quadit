package place

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// E4 and #8: the commits at risk are enumerated explicitly; a commit left
// only on the old side of a reflog line is caught.
func TestTheCommitsAtRiskAreEnumeratedWithBothSidesOfTheReflogs(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	var mine []string
	for _, m := range []string{"a", "b", "c"} {
		mine = append(mine, s.commit(m))
	}
	lost := s.commit("lost")
	s.git(s.tree, "reset", "-q", "--hard", "HEAD~1")
	// The entries that made it are deleted, without --rewrite, and the
	// ORIG_HEAD the reset left: lost is left only as the old side of the
	// resets' lines (R40: no other evidence of it).
	s.git(s.tree, "reflog", "delete", "HEAD@{1}")
	s.git(s.main, "reflog", "delete", "refs/heads/"+s.branch+"@{1}")
	s.git(s.tree, "update-ref", "-d", "ORIG_HEAD")
	s.git(s.main, "branch", "other", "main") // a negative of its own
	for _, log := range []string{"HEAD", "refs/heads/" + s.branch} {
		in := s.tree
		if log != "HEAD" {
			in = s.main
		}
		if news := s.git(in, "log", "-g", "--format=%H", log); strings.Contains(news, lost) {
			t.Fatalf("lost is still the new side of a line of %s", log)
		}
	}
	if refs := s.git(s.main, "for-each-ref", "--contains", lost); refs != "" {
		t.Fatalf("a ref holds lost: %s", refs)
	}
	inv := s.take()
	want := append(slices.Clone(mine), lost)
	slices.Sort(want)
	if !slices.Equal(inv.AtRisk, want) {
		t.Fatalf("at risk %v, want %v", inv.AtRisk, want)
	}
	// Merged into main: nothing of it is at risk.
	s.git(s.main, "merge", "-q", "--ff-only", mine[2])
	s.git(s.main, "update-ref", "refs/keep/lost", lost)
	if inv := s.take(); len(inv.AtRisk) != 0 {
		t.Fatalf("at risk %v once merged", inv.AtRisk)
	}
}

// #1, #2: full ids, every stage of the index; a path with only stages
// 1-3 is a conflict and a change.
func TestTheIndexIsReadWholeWithFullIdsAndEveryStage(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.write(s.tree, "f.txt", "ours\n")
	s.git(s.tree, "add", "f.txt")
	s.git(s.tree, "commit", "-q", "-m", "ours")
	s.write(s.main, "f.txt", "theirs\n")
	s.git(s.main, "add", "f.txt")
	s.git(s.main, "commit", "-q", "-m", "theirs")
	cmd := exec.Command("git", "merge", "-q", "main")
	cmd.Dir, cmd.Env = s.tree, s.env
	_ = cmd.Run() // a conflict
	// The merge's state files would be refused (an operation in progress);
	// the conflicted index stays.
	for _, name := range []string{"MERGE_HEAD", "MERGE_MSG", "MERGE_MODE", "AUTO_MERGE", "MERGE_AUTOSTASH"} {
		_ = os.Remove(filepath.Join(s.admin(), name))
	}
	inv := s.take()
	var stages []int
	for _, e := range inv.Index {
		if len(e.OID) != 40 {
			t.Fatalf("an id not full: %q", e.OID)
		}
		if e.Path == "f.txt" {
			stages = append(stages, e.Stage)
		}
	}
	if !slices.Equal(stages, []int{2, 3}) && !slices.Equal(stages, []int{1, 2, 3}) {
		t.Fatalf("stages of f.txt %v", stages)
	}
	if !slices.Equal(inv.Conflicts, []string{"f.txt"}) {
		t.Fatalf("conflicts %v", inv.Conflicts)
	}
	if c, ok := change(inv, "f.txt"); !ok || !c.Unmerged {
		t.Fatalf("the conflicted path is no change: %+v", c)
	}
}

// #4: a file checked out with CRLF, unchanged, is no change.
func TestAFileConvertedOnCheckoutIsNoChange(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.write(s.tree, ".gitattributes", "c.txt text eol=crlf\n")
	s.write(s.tree, "c.txt", "one\ntwo\n")
	s.git(s.tree, "add", "-A")
	s.git(s.tree, "commit", "-q", "-m", "c")
	if err := os.Remove(filepath.Join(s.tree, "c.txt")); err != nil {
		t.Fatal(err)
	}
	s.git(s.tree, "checkout", "--", "c.txt")
	raw, _ := os.ReadFile(filepath.Join(s.tree, "c.txt"))
	if !strings.Contains(string(raw), "\r\n") {
		t.Fatal("not checked out with CRLF")
	}
	if c, ok := change(s.take(), "c.txt"); ok {
		t.Fatalf("an unchanged converted file is a change: %+v", c)
	}
}

// #6: a split index is read whole; its shared file is known in the admin
// dir.
func TestASplitIndexIsReadWhole(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	for _, m := range []string{"a", "b", "c", "d"} {
		s.commit(m)
	}
	s.git(s.tree, "update-index", "--split-index")
	entries, _ := filepath.Glob(filepath.Join(s.admin(), "sharedindex.*"))
	if len(entries) == 0 {
		t.Fatal("no shared index in the admin dir")
	}
	if inv := s.take(); len(inv.Index) != 5 {
		t.Fatalf("%d entries, not 5", len(inv.Index))
	}
}

// #7: a sparse index is expanded; an entry outside the cone, absent, is
// no deletion.
func TestASparseIndexIsExpandedAndItsAbsentEntriesAreNoDeletion(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.write(s.tree, "d/in.txt", "in\n")
	s.write(s.tree, "x/y/z", "out\n")
	s.git(s.tree, "add", "-A")
	s.git(s.tree, "commit", "-q", "-m", "tree")
	s.git(s.tree, "sparse-checkout", "init", "--cone", "--sparse-index")
	s.git(s.tree, "sparse-checkout", "set", "d")
	if _, err := os.Lstat(filepath.Join(s.tree, "x")); err == nil {
		t.Fatal("x is still checked out")
	}
	inv := s.take()
	found := false
	for _, e := range inv.Index {
		if e.Path == "x/y/z" {
			found = e.SkipWorktree
		}
	}
	if !found {
		t.Fatal("x/y/z is not listed as skip-worktree")
	}
	if len(inv.Working) != 0 {
		t.Fatalf("changes %+v", inv.Working)
	}
}

// #9: ORIG_HEAD in the admin dir is a positive.
func TestOrigHeadInTheAdminDirIsAPositive(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	kept := s.commit("kept")
	s.git(s.tree, "reset", "-q", "--hard", "HEAD~1")
	s.git(s.tree, "reflog", "expire", "--expire=now", "--all")
	if _, err := os.Stat(filepath.Join(s.admin(), "ORIG_HEAD")); err != nil {
		t.Fatal(err)
	}
	if inv := s.take(); !slices.Equal(inv.AtRisk, []string{kept}) {
		t.Fatalf("at risk %v, want %s", inv.AtRisk, kept)
	}
}

// #10, #28: the tree's own refs, seen only from it, disappear with it:
// bound by name, type and full id, a ref to a blob too.
func TestTheTreesOwnRefsAreBoundByNameTypeAndId(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	keep := s.commit("keep")
	s.git(s.tree, "reset", "-q", "--hard", "HEAD~1")
	s.git(s.tree, "reflog", "expire", "--expire=now", "--all")
	_ = os.Remove(filepath.Join(s.admin(), "ORIG_HEAD"))
	s.git(s.tree, "update-ref", "refs/worktree/keep", keep)
	blob := s.git(s.tree, "hash-object", "-w", "base.txt")
	s.git(s.tree, "update-ref", "refs/worktree/blob", blob)
	if out := s.git(s.main, "for-each-ref", "refs/worktree"); out != "" {
		t.Fatalf("seen from the main checkout: %q", out)
	}
	inv := s.take()
	want := []BoundRef{
		{Name: "refs/heads/" + s.branch, Type: "commit", OID: s.git(s.tree, "rev-parse", "HEAD")},
		{Name: "refs/worktree/blob", Type: "blob", OID: blob},
		{Name: "refs/worktree/keep", Type: "commit", OID: keep},
	}
	if !slices.Equal(inv.Refs, want) {
		t.Fatalf("refs %+v, want %+v", inv.Refs, want)
	}
	if !slices.Equal(inv.AtRisk, []string{keep}) {
		t.Fatalf("at risk %v", inv.AtRisk)
	}
}

// #11: a symbolic ref at the branch, or the branch symbolic, is refused.
func TestASymbolicBranchIsRefused(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.git(s.main, "symbolic-ref", "refs/heads/alias", "refs/heads/"+s.branch)
	s.refused(RefusedSymbolicBranch)
}

// #12: the branch checked out in another checkout is refused.
func TestABranchCheckedOutElsewhereIsRefused(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.git(s.main, "checkout", "-q", "--ignore-other-worktrees", s.branch)
	s.refused(RefusedCheckedOutElse)
}

// #13: replace objects are not looked at.
func TestReplaceObjectsAreNotLookedAt(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	var mine []string
	for _, m := range []string{"a", "b", "c", "d"} {
		mine = append(mine, s.commit(m))
	}
	s.git(s.main, "replace", "--graft", mine[3], "main")
	if out := s.git(s.main, "rev-list", "--count", s.branch, "^main"); out != "1" {
		t.Fatalf("with the replacement git counts %s", out)
	}
	if inv := s.take(); len(inv.AtRisk) != 4 {
		t.Fatalf("at risk %v, not the 4", inv.AtRisk)
	}
}

// #14: a tree moved keeps its digest; its folder's identity stays too.
func TestATreeMovedKeepsItsDigest(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.write(s.tree, "untracked.txt", "u\n")
	s.write(s.tree, "base.txt", "changed\n")
	before := s.take()
	moved := filepath.Join(filepath.Dir(filepath.Dir(s.tree)), "removed", "t1")
	if err := os.MkdirAll(filepath.Dir(moved), 0o755); err != nil {
		t.Fatal(err)
	}
	s.git(s.main, "worktree", "move", s.tree, moved)
	s.tree = moved
	after := s.take()
	if before.Digest != after.Digest || before.FolderID != after.FolderID || before.AdminID != after.AdminID {
		t.Fatalf("moved: digest %s → %s, folder %s → %s", before.Digest, after.Digest, before.FolderID, after.FolderID)
	}
	s.write(s.tree, "untracked.txt", "v\n")
	if s.take().Digest == after.Digest {
		t.Fatal("a changed untracked file kept the digest")
	}
}

// #15: a locked worktree is refused.
func TestALockedWorktreeIsRefused(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.git(s.main, "worktree", "lock", s.tree)
	s.refused(RefusedLocked)
}

// #16: a submodule is refused.
func TestASubmoduleIsRefused(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.git(s.tree, "update-index", "--add", "--cacheinfo", "160000,"+s.git(s.tree, "rev-parse", "HEAD")+",sub")
	s.refused(RefusedSubmodule)
}

// A nested repository is refused.
func TestANestedRepositoryIsRefused(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.git(s.tree, "init", "-q", "nested")
	s.write(filepath.Join(s.tree, "nested"), "n.txt", "n\n")
	s.refused(RefusedNestedRepository)
}

// The admin dir: an operation in progress or fsmonitor is refused.
func TestAnOperationInProgressOrFsmonitorIsRefused(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.write(s.admin(), "REVERT_HEAD", s.git(s.tree, "rev-parse", "HEAD")+"\n")
	s.refused(RefusedOperation)
	_ = os.Remove(filepath.Join(s.admin(), "REVERT_HEAD"))
	s.git(s.tree, "config", "core.fsmonitor", "true")
	s.refused(RefusedFsmonitor)
	s.git(s.tree, "config", "--unset", "core.fsmonitor")
	s.write(s.admin(), "quadit-present.lock", "")
	if inv := s.take(); inv.AtRiskAnything() {
		t.Fatalf("a clean tree with our lock file is at risk: %+v", inv)
	}
}

// H2: the admin dir's files git does not generate (a commit message, a
// hook, anything else) are inventoried with their content, and at risk.
func TestTheAdminDirsPersonalFilesAreInventoried(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.write(s.admin(), "hooks/pre-commit", "#!/bin/sh\n")
	s.write(s.admin(), "MERGE_MSG", "a message being written\n")
	inv := s.take()
	var got []string
	for _, f := range inv.Admin {
		got = append(got, f.Path+":"+f.Kind)
	}
	if !slices.Equal(got, []string{"MERGE_MSG:file", "hooks:dir", "hooks/pre-commit:file"}) || inv.Admin[0].SHA256 == "" {
		t.Fatalf("admin files %v", got)
	}
	if !inv.AtRiskAnything() {
		t.Fatal("a person's file in the admin dir is not at risk")
	}
	before := inv.Digest
	s.write(s.admin(), "MERGE_MSG", "another message\n")
	if s.take().Digest == before {
		t.Fatal("a changed personal file kept the digest")
	}
}

// Refs kept in another storage than files, and a main checkout, are
// refused.
func TestOtherRefStorageAndTheMainCheckoutAreRefused(t *testing.T) {
	t.Parallel()
	m := newScratch(t)
	m.tree = m.main
	m.refused(RefusedNotLinked)
	if exec.Command("git", "init", "-q", "--ref-format=reftable", filepath.Join(t.TempDir(), "probe")).Run() != nil {
		t.Skip("git does not support --ref-format=reftable")
	}
	s := newScratch(t, "--ref-format=reftable")
	s.refused(RefusedRefStorage)
}

// Past its caps an inventory is refused.
func TestAnInventoryPastItsCapsIsRefused(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.write(s.tree, "big.txt", strings.Repeat("x", 100))
	_, err := s.inventory(Caps{Paths: 1, Bytes: 1 << 20, Within: DefaultCaps.Within})
	if r, ok := AsRefusal(err); !ok || r.Reason != RefusedOverCaps {
		t.Fatalf("paths: %v", err)
	}
	_, err = s.inventory(Caps{Paths: 100, Bytes: 50, Within: DefaultCaps.Within})
	if r, ok := AsRefusal(err); !ok || r.Reason != RefusedOverCaps {
		t.Fatalf("bytes: %v", err)
	}
}

// H2: MERGE_MSG and SQUASH_MSG are git's only when they are HEAD's
// message; a squash not yet committed leaves a person's.
func TestAMergeOrSquashMessageIsGitsOnlyAsHeadsMessage(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.git(s.main, "checkout", "-q", "-b", "side")
	s.write(s.main, "side.txt", "side\n")
	s.git(s.main, "add", "-A")
	s.git(s.main, "commit", "-q", "-m", "side work")
	s.git(s.tree, "merge", "-q", "--squash", "side")
	if got := s.personal(); !slices.Equal(got, []string{"SQUASH_MSG"}) {
		t.Fatalf("a squash not committed: %v", got)
	}
	s.git(s.tree, "commit", "-q", "--no-edit")
	head := s.git(s.tree, "log", "-1", "--format=%B")
	s.write(s.admin(), "SQUASH_MSG", head+"\n")
	s.write(s.admin(), "MERGE_MSG", head+"\n# Conflicts:\n")
	if got := s.personal(); len(got) != 0 {
		t.Fatalf("HEAD's own message taken for a person's: %v", got)
	}
	s.write(s.admin(), "MERGE_MSG", "with -m\n")
	if got := s.personal(); !slices.Equal(got, []string{"MERGE_MSG"}) {
		t.Fatalf("a message not HEAD's: %v", got)
	}
}

// R1: a new file staged on a branch already merged, its working bytes
// those staged, is at risk: nothing else holds it.
func TestAChangeStagedAndNotCommittedIsAtRisk(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.write(s.tree, "staged.txt", "staged\n")
	s.git(s.tree, "add", "staged.txt")
	inv := s.take()
	if len(inv.Working) != 0 || len(inv.Untracked) != 0 || !inv.AtRiskAnything() || !strings.Contains(fmt.Sprintf("%+v", *inv), "Staged:[staged.txt]") {
		t.Fatalf("working %v, untracked %v, at risk %v: %+v", inv.Working, inv.Untracked, inv.AtRiskAnything(), *inv)
	}
}

// R13: a repository inside an ignored folder is refused: its history is
// no ignored file.
func TestARepositoryInsideAnIgnoredFolderIsRefused(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.write(s.tree, ".gitignore", "build/\n")
	s.git(s.tree, "add", ".gitignore")
	s.git(s.tree, "commit", "-q", "-m", "ignore build")
	s.git(s.tree, "init", "-q", filepath.Join(s.tree, "build", "project"))
	s.refused(RefusedNestedRepository)
}
