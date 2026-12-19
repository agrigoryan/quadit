package place

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/system"
)

// inspected is a scratch repository whose tree lives at work/t1 of a data
// folder with work/ and removed/ recorded.
type inspected struct {
	*scratch
	in InspectInput
}

func newInspected(t *testing.T) *inspected {
	t.Helper()
	s := newScratch(t) // its tree is at <dir>/work/t1
	data := filepath.Dir(filepath.Dir(s.tree))
	removed := filepath.Join(data, "removed")
	if err := os.Mkdir(removed, 0o700); err != nil {
		t.Fatal(err)
	}
	id := func(p string) string {
		got, err := system.FolderIdentity(p)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	common := s.git(s.main, "rev-parse", "--path-format=absolute", "--git-common-dir")
	return &inspected{scratch: s, in: InspectInput{
		Git: Ungrouped(GitRun{Exe: s.exe}), ID: "t1", WorkDir: filepath.Join(data, "work"), WorkID: id(filepath.Join(data, "work")),
		RemovedDir: removed, RemovedID: id(removed), Common: common, CommonID: id(common), Branch: s.branch, Env: s.env,
	}}
}

func (x *inspected) inspect() Inspection {
	x.t.Helper()
	ins, err := Inspect(context.Background(), x.in)
	if err != nil {
		x.t.Fatalf("%v (facts %+v)", err, ins.Facts)
	}
	return ins
}

func (x *inspected) want(ins Inspection, mode RemovalMode, facts ...Fact) {
	x.t.Helper()
	f := ins.Facts
	got := []Fact{f.Folder, f.Removed, f.AdminDir, f.Registration, f.Branch, f.HeadOnBranch}
	if ins.Mode != mode || len(facts) != len(got) {
		x.t.Fatalf("mode %s, want %s (facts %+v)", ins.Mode, mode, f)
	}
	for i := range got {
		if got[i] != facts[i] {
			x.t.Fatalf("facts F R A G B H %v, want %v (%s)", got, facts, f.Why)
		}
	}
}

func TestARegisteredTreeAtWorkIsInventoriedWhole(t *testing.T) {
	t.Parallel()
	x := newInspected(t)
	mine := x.commit("mine")
	ins := x.inspect()
	x.want(ins, ModeRegisteredWork, Present, Absent, Present, Present, Present, Present)
	if ins.Mode.InventoryMode() != "tree" || ins.Tree == nil || len(ins.Tree.AtRisk) != 1 || ins.Tree.AtRisk[0] != mine {
		t.Fatalf("the tree's inventory: %+v", ins.Tree)
	}
	if ins.Tree.FolderID != ins.Facts.FolderID || ins.Tree.AdminID != ins.Facts.AdminID || ins.Facts.OutElsewhere != Absent {
		t.Fatalf("identities: %+v", ins.Facts)
	}
}

// A tree an earlier removal moved is found at removed/<id>, with the same
// digest.
func TestARegisteredTreeAtRemovedIsFoundThere(t *testing.T) {
	t.Parallel()
	x := newInspected(t)
	x.commit("mine")
	before := x.inspect().Tree.Digest
	x.git(x.main, "worktree", "move", x.tree, filepath.Join(x.in.RemovedDir, "t1"))
	ins := x.inspect()
	x.want(ins, ModeRegisteredRemoved, Absent, Present, Present, Present, Present, Present)
	if ins.Tree.Digest != before {
		t.Fatal("the digest changed with the move")
	}
}

// A detached HEAD: the tree is still registered, H proven not on the
// branch (Observed makes that unknown, not made).
func TestADetachedHeadIsNotOnTheBranch(t *testing.T) {
	t.Parallel()
	x := newInspected(t)
	x.git(x.tree, "checkout", "-q", "--detach")
	x.want(x.inspect(), ModeRegisteredWork, Present, Absent, Present, Present, Present, Absent)
}

// #18: a folder whose .git is gone is named one way only: no mode.
func TestAFolderWhoseGitFileIsGoneIsUnclear(t *testing.T) {
	t.Parallel()
	x := newInspected(t)
	if err := os.Remove(filepath.Join(x.tree, ".git")); err != nil {
		t.Fatal(err)
	}
	x.want(x.inspect(), ModeUnclear, Present, Absent, Present, Absent, Present, Present)
}

// #19: the folder gone, the registration left: an admin dir alone, its
// commits counted from its own reflogs.
func TestAnAdminDirAloneIsInventoriedFromItsOwnFiles(t *testing.T) {
	t.Parallel()
	x := newInspected(t)
	lost := x.commit("lost")
	x.git(x.tree, "reset", "-q", "--hard", "HEAD~1")
	_ = os.Remove(filepath.Join(x.admin(), "ORIG_HEAD"))
	x.git(x.main, "reflog", "expire", "--expire=now", "refs/heads/"+x.branch)
	if err := os.RemoveAll(x.tree); err != nil {
		t.Fatal(err)
	}
	ins := x.inspect()
	x.want(ins, ModeAdminAlone, Absent, Absent, Present, Absent, Present, Present)
	if ins.Mode.InventoryMode() != "admin_dir" || ins.Admin == nil || len(ins.Admin.AtRisk) != 1 || ins.Admin.AtRisk[0] != lost {
		t.Fatalf("the admin dir's inventory: %+v", ins.Admin)
	}
	if ins.Branch == nil || ins.Branch.Branch.OID == "" {
		t.Fatalf("the branch is not bound: %+v", ins.Branch)
	}
}

// A folder with no registration: every entry, links not followed.
func TestAPlainFolderIsWalkedWithoutFollowingLinks(t *testing.T) {
	t.Parallel()
	x := newInspected(t)
	x.git(x.main, "worktree", "remove", "--force", x.tree)
	x.git(x.main, "branch", "-D", x.branch)
	x.write(x.tree, "a/b.txt", "b\n")
	if err := os.Symlink(filepath.Dir(x.tree), filepath.Join(x.tree, "a", "root")); err != nil {
		t.Skipf("symlinks unavailable on this system: %v", err)
	}
	ins := x.inspect()
	x.want(ins, ModePlainWork, Present, Absent, Absent, Absent, Absent, Absent)
	var paths []string
	for _, e := range ins.Folder.Entries {
		paths = append(paths, e.Path+":"+e.Kind)
	}
	if len(paths) != 3 || paths[0] != "a:dir" || paths[1] != "a/b.txt:file" || paths[2] != "a/root:link" {
		t.Fatalf("entries %v", paths)
	}
	if ins.Mode.InventoryMode() != "folder" || ins.Folder.Digest == "" || ins.Branch != nil {
		t.Fatalf("%+v", ins)
	}
}

// The branch alone, then nothing.
func TestTheBranchAloneThenNothing(t *testing.T) {
	t.Parallel()
	x := newInspected(t)
	mine := x.commit("mine")
	x.git(x.main, "worktree", "remove", x.tree)
	ins := x.inspect()
	x.want(ins, ModeBranchAlone, Absent, Absent, Absent, Absent, Present, Absent)
	if ins.Mode.InventoryMode() != "branch" || len(ins.Branch.AtRisk) != 1 || ins.Branch.AtRisk[0] != mine || ins.Branch.Branch.OID != mine {
		t.Fatalf("the branch's inventory: %+v", ins.Branch)
	}
	x.git(x.main, "branch", "-D", x.branch)
	ins = x.inspect()
	x.want(ins, ModeNothing, Absent, Absent, Absent, Absent, Absent, Absent)
	if ins.Mode.InventoryMode() != "" {
		t.Fatal("nothing has an inventory")
	}
}

// Another checkout with the branch out is a fact; a symbolic ref at the
// branch makes it unknown.
func TestTheBranchElsewhereAndSymbolicAreFacts(t *testing.T) {
	t.Parallel()
	x := newInspected(t)
	x.git(x.main, "checkout", "-q", "--ignore-other-worktrees", x.branch)
	ins, err := Inspect(context.Background(), x.in)
	if r, ok := AsRefusal(err); !ok || r.Reason != RefusedCheckedOutElse || ins.Facts.OutElsewhere != Present {
		t.Fatalf("out elsewhere: %v, %+v", err, ins.Facts)
	}
	x.git(x.main, "checkout", "-q", "main")
	x.git(x.main, "symbolic-ref", "refs/heads/alias", "refs/heads/"+x.branch)
	ins = x.inspect()
	if !ins.Facts.Symbolic || ins.Facts.Branch != Unknown || ins.Mode != ModeUnclear {
		t.Fatalf("symbolic: %s %+v", ins.Mode, ins.Facts)
	}
}

// work/ or the repository not the one recorded: nothing is known.
func TestFoldersNotTheOnesRecordedMakeEveryFactUnknown(t *testing.T) {
	t.Parallel()
	x := newInspected(t)
	other := x.in
	other.WorkID = "0:0"
	ins, _ := Inspect(context.Background(), other)
	x.want(ins, ModeUnclear, Unknown, Unknown, Unknown, Unknown, Unknown, Unknown)
	other = x.in
	other.CommonID = "0:0"
	ins, _ = Inspect(context.Background(), other)
	x.want(ins, ModeUnclear, Present, Absent, Unknown, Unknown, Unknown, Unknown)
}

// R4: an admin dir alone whose own HEAD names the only copy of a commit
// (on its branch, or detached) does not count that HEAD as one that
// survives: it goes with the admin dir.
func TestTheHeadOfTheRegistrationRemovedIsNoSurvivor(t *testing.T) {
	t.Parallel()
	for _, detached := range []bool{false, true} {
		x := newInspected(t)
		unique := x.commit("unique")
		if detached {
			x.git(x.tree, "checkout", "-q", "--detach")
			x.git(x.main, "branch", "-f", x.branch, "main")
		}
		x.git(x.main, "reflog", "expire", "--expire=now", "--all")
		_ = os.Remove(filepath.Join(x.admin(), "ORIG_HEAD"))
		_ = os.Remove(filepath.Join(x.admin(), "logs", "HEAD"))
		if err := os.RemoveAll(x.tree); err != nil {
			t.Fatal(err)
		}
		ins := x.inspect()
		if ins.Mode != ModeAdminAlone || ins.Admin == nil {
			t.Fatalf("detached %v: mode %s", detached, ins.Mode)
		}
		atRisk := append(slices.Clone(ins.Admin.AtRisk), ins.Branch.AtRisk...)
		if !slices.Contains(atRisk, unique) {
			t.Fatalf("detached %v: the commit only its HEAD holds is not at risk: admin %v, branch %v", detached, ins.Admin.AtRisk, ins.Branch.AtRisk)
		}
	}
}

// R30: an admin dir alone whose own ref names no commit (a blob) has
// that ref at risk: rev-list counts no blob.
func TestAnAdminDirsRefToABlobIsAtRisk(t *testing.T) {
	t.Parallel()
	x := newInspected(t)
	blob := x.gitIn(x.tree, "unique bytes\n", "hash-object", "-w", "--stdin")
	x.git(x.tree, "update-ref", "refs/worktree/keep", blob)
	if err := os.RemoveAll(x.tree); err != nil {
		t.Fatal(err)
	}
	ins := x.inspect()
	if ins.Mode != ModeAdminAlone || ins.Admin == nil || !ins.Admin.AtRiskAnything() || !strings.Contains(fmt.Sprintf("%+v", *ins.Admin), "Name:refs/worktree/keep Type:blob OID:"+blob) {
		t.Fatalf("the admin dir's refs %+v", ins.Admin)
	}
}
