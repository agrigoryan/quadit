// The inspection of a worktree (§5.1, §6.3): the facts Observed is given,
// and the removal mode they show, with its inventory. It reads; it acts
// on nothing.

package place

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/runner/system"
)

// Fact is one thing inspected: there, proven not there, or not known.
type Fact string

// The values of a fact.
const (
	Present Fact = "present"
	Absent  Fact = "absent"
	Unknown Fact = "unknown"
)

// WorktreeFacts are what Observed is given of a tree (P, F, R, G, B, H).
type WorktreeFacts struct {
	Places       Fact   `json:"places"`         // P: work/ and removed/ are the folders recorded
	Folder       Fact   `json:"folder"`         // F: work/<id>, a folder
	Removed      Fact   `json:"removed"`        // R: removed/<id>, a folder
	AdminDir     Fact   `json:"admin_dir"`      // an admin dir whose gitdir names F's or R's .git
	Registration Fact   `json:"registration"`   // G: that admin dir, named back by the folder's .git
	Branch       Fact   `json:"branch"`         // B: the row's branch, as a branch (not symbolic)
	HeadOnBranch Fact   `json:"head_on_branch"` // H: the admin dir's HEAD names the branch
	OutElsewhere Fact   `json:"out_elsewhere"`  // B: another checkout has the branch out
	BranchOID    string `json:"branch_oid,omitempty"`
	Symbolic     bool   `json:"symbolic,omitempty"` // the branch is symbolic, or a symbolic ref names it
	FolderID     string `json:"folder_id,omitempty"`
	RemovedID    string `json:"removed_id,omitempty"`
	AdminPath    string `json:"admin_path,omitempty"`
	AdminID      string `json:"admin_id,omitempty"`
	Why          string `json:"why,omitempty"` // what made a fact unknown
}

// allUnknown are facts of which nothing is known.
func allUnknown(why string) WorktreeFacts {
	return WorktreeFacts{Places: Unknown, Folder: Unknown, Removed: Unknown, AdminDir: Unknown, Registration: Unknown,
		Branch: Unknown, HeadOnBranch: Unknown, OutElsewhere: Unknown, Why: why}
}

// RemovalMode is what a removal finds, and so the steps it takes (§6.3).
type RemovalMode string

// The modes.
const (
	ModeRegisteredWork    RemovalMode = "registered_work"    // a registered tree at work/<id>
	ModeRegisteredRemoved RemovalMode = "registered_removed" // a registered tree at removed/<id>
	ModePlainWork         RemovalMode = "plain_work"         // a folder with no registration at work/<id>
	ModePlainRemoved      RemovalMode = "plain_removed"      // the same at removed/<id>
	ModeAdminAlone        RemovalMode = "admin_alone"        // an admin dir with no folder
	ModeBranchAlone       RemovalMode = "branch_alone"       // the branch, nothing else
	ModeNothing           RemovalMode = "nothing"
	ModeUnclear           RemovalMode = "unclear" // facts unknown, or no mode fits: no removal
)

// InspectInput is the tree to inspect and what was recorded of it.
type InspectInput struct {
	Git        GitRun // how git is run
	ID         string // the tree's folder name under work/ and removed/
	WorkDir    string // <data>/agents/work
	WorkID     string // its identity, recorded
	RemovedDir string // <data>/agents/removed
	RemovedID  string
	Common     string // the repository's common dir
	CommonID   string // its identity, recorded
	Branch     string // the row's branch, under refs/heads/
	Isolation  string // "host" (default, linked git worktree) or "container" (--shared clone)
	Env        []string
	Caps       Caps
}

// Inspection is the facts, the mode, and the mode's inventory.
type Inspection struct {
	Facts  WorktreeFacts
	Mode   RemovalMode
	Tree   *Inventory       // a registered tree's
	Folder *FolderInventory // a plain folder's
	Admin  *AdminInventory  // an admin dir's
	Branch *BranchInventory // the branch's, when the mode has it and no tree inventory binds it
}

// FolderInventory is every entry of a plain folder, walked without
// following links, with the SHA-256 of each file's bytes or link's target.
type FolderInventory struct {
	Digest   string     `json:"digest"`
	FolderID string     `json:"folder_id"`
	Entries  []PathFact `json:"entries"`
	Bytes    int64      `json:"bytes"`
}

// AdminInventory is an admin dir with no folder: every entry with its
// hash (its HEAD, ORIG_HEAD, ref files, reflogs and index among them),
// and the commits only it holds (both sides of every reflog line, every
// ref file, HEAD, ORIG_HEAD).
type AdminInventory struct {
	Digest  string     `json:"digest"`
	AdminID string     `json:"admin_id"`
	Entries []PathFact `json:"entries"`
	AtRisk  []string   `json:"at_risk"`
	Refs    []BoundRef `json:"refs"` // its refs (refs/worktree/…, refs/bisect/…) that name no commit: each at risk
}

// BranchInventory is the branch alone: bound by name, type and id, and
// the commits only it holds, its reflog's included.
type BranchInventory struct {
	Digest string   `json:"digest"`
	Branch BoundRef `json:"branch"`
	AtRisk []string `json:"at_risk"`
}

// Inspect reads the tree's facts, decides the removal mode, and takes
// the mode's inventory. A refusal of an inventory (a *Refusal) is given
// as the error, with the facts and the mode.
func Inspect(ctx context.Context, in InspectInput) (Inspection, error) {
	obsIn := in
	if in.Isolation == "container" {
		// Container --shared clones have no host worktree registration; remove
		// them as plain folders plus any host branch fetched during merge.
		obsIn.Isolation = ""
	}
	facts := ObserveWorktree(ctx, obsIn)
	ins := Inspection{Facts: facts, Mode: modeOf(facts)}
	caps := in.Caps
	if caps == (Caps{}) {
		caps = DefaultCaps
	}
	var err error
	switch ins.Mode {
	case ModeRegisteredWork, ModeRegisteredRemoved:
		tree := filepath.Join(in.WorkDir, in.ID)
		if ins.Mode == ModeRegisteredRemoved {
			tree = filepath.Join(in.RemovedDir, in.ID)
		}
		ins.Tree, err = TakeInventory(ctx, InventoryInput{Git: in.Git, Tree: tree, Branch: in.Branch, Env: in.Env, Caps: caps})
		if err == nil && (ins.Tree.FolderID != pick(ins.Mode == ModeRegisteredWork, facts.FolderID, facts.RemovedID) || ins.Tree.AdminID != facts.AdminID) {
			err = refuse(RefusedChanging, "the tree changed while it was inspected")
		}
	case ModePlainWork, ModePlainRemoved:
		folder := filepath.Join(in.WorkDir, in.ID)
		if ins.Mode == ModePlainRemoved {
			folder = filepath.Join(in.RemovedDir, in.ID)
		}
		ins.Folder, err = folderInventory(ctx, folder, caps)
		if err == nil && facts.Branch == Present {
			ins.Branch, err = branchInventory(ctx, in, caps, "")
		}
	case ModeAdminAlone:
		ins.Admin, err = adminInventory(ctx, in, facts, caps)
		if err == nil && facts.Branch == Present {
			ins.Branch, err = branchInventory(ctx, in, caps, facts.AdminPath)
		}
	case ModeBranchAlone:
		ins.Branch, err = branchInventory(ctx, in, caps, "")
	}
	return ins, err
}

func pick(first bool, a, b string) string {
	if first {
		return a
	}
	return b
}

// modeOf is the removal mode the facts show; any fact unknown where it
// matters, or a combination no mode has, is unclear.
func modeOf(f WorktreeFacts) RemovalMode {
	if f.Places != Present {
		return ModeUnclear
	}
	known := func(facts ...Fact) bool { return !slices.Contains(facts, Unknown) }
	if !known(f.Folder, f.Removed, f.AdminDir, f.Registration, f.Branch) {
		return ModeUnclear
	}
	switch {
	case f.Folder == Present && f.Removed == Present:
		return ModeUnclear // two folders: which one the removal is of is no fact
	case f.Registration == Present && f.Folder == Present:
		return ModeRegisteredWork
	case f.Registration == Present && f.Removed == Present:
		return ModeRegisteredRemoved
	case f.AdminDir == Present && (f.Folder == Present || f.Removed == Present):
		return ModeUnclear // named one way only
	case f.AdminDir == Present:
		return ModeAdminAlone
	case f.Folder == Present:
		return ModePlainWork
	case f.Removed == Present:
		return ModePlainRemoved
	case f.Branch == Present:
		return ModeBranchAlone
	}
	return ModeNothing
}

// ObserveWorktree reads the facts of a tree; what cannot be proven is
// unknown, never absent.
func ObserveWorktree(ctx context.Context, in InspectInput) WorktreeFacts {
	if !filepath.IsAbs(in.Git.Exe) {
		return allUnknown("git is not given by its full path")
	}
	if !sameFolder(in.WorkDir, in.WorkID) || !sameFolder(in.RemovedDir, in.RemovedID) {
		return allUnknown("work/ or removed/ is not the folder recorded")
	}
	f := allUnknown("")
	f.Places = Present
	f.Folder, f.FolderID = folderFact(filepath.Join(in.WorkDir, in.ID))
	f.Removed, f.RemovedID = folderFact(filepath.Join(in.RemovedDir, in.ID))
	if !sameFolder(in.Common, in.CommonID) {
		f.Why = "the repository is not the one recorded"
		return f
	}
	if in.Isolation == "container" {
		observeContainerClone(ctx, &f, in)
		return f
	}
	iv := &inventorying{ctx: ctx, in: InventoryInput{Git: in.Git, Tree: in.Common, Branch: in.Branch, Env: in.Env}, caps: DefaultCaps,
		env: append(slices.Clone(in.Env), "GIT_NO_REPLACE_OBJECTS=1")}
	registration(&f, in)
	branchFacts(iv, &f, in)
	return f
}

// observeContainerClone inspects a container-mode --shared clone at work/<id>.
// It has its own .git directory (not a linked worktree admin dir in common/worktrees).
func observeContainerClone(ctx context.Context, f *WorktreeFacts, in InspectInput) {
	f.AdminDir, f.Registration, f.Branch, f.HeadOnBranch, f.OutElsewhere = Absent, Absent, Absent, Absent, Absent
	if f.Folder == Absent && f.Removed == Absent {
		return
	}
	if f.Folder != Present {
		f.Why = "container clone is not at work/" + in.ID
		f.Registration, f.HeadOnBranch = Unknown, Unknown
		return
	}
	cloneDir := filepath.Join(in.WorkDir, in.ID)
	gitDir := filepath.Join(cloneDir, ".git")
	st, err := os.Lstat(gitDir)
	if err != nil || !st.IsDir() {
		f.Why = "container clone has no standalone .git directory"
		f.Registration, f.HeadOnBranch = Unknown, Unknown
		return
	}
	g := in.Git.In(cloneDir, append(slices.Clone(in.Env), "GIT_NO_REPLACE_OBJECTS=1"))
	head, err := g.Line(ctx, "symbolic-ref", "-q", "HEAD")
	if err != nil || head != "refs/heads/"+in.Branch {
		f.Why = "container clone HEAD is not on refs/heads/" + in.Branch
		f.Registration, f.HeadOnBranch = Unknown, Unknown
		return
	}
	oid, err := g.Line(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+in.Branch+"^{commit}")
	if err != nil || oid == "" {
		f.Why = "container clone branch commit could not be read"
		f.Registration, f.HeadOnBranch = Unknown, Unknown
		return
	}
	adminID, err := system.FolderIdentity(gitDir)
	if err != nil {
		f.Why = err.Error()
		return
	}
	f.AdminDir, f.Registration, f.Branch, f.HeadOnBranch, f.OutElsewhere = Present, Present, Present, Present, Absent
	f.BranchOID, f.AdminPath, f.AdminID = oid, gitDir, adminID
}

// sameFolder is whether path is a folder, not a link, with the identity
// recorded.
func sameFolder(path, id string) bool {
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() {
		return false
	}
	got, err := system.FolderIdentity(path)
	return err == nil && got == id
}

// folderFact is F or R: a folder there (present), nothing there (absent),
// or something else or unreadable (unknown).
func folderFact(path string) (Fact, string) {
	st, err := os.Lstat(path)
	switch {
	case IsGone(err):
		return Absent, ""
	case err != nil || !st.IsDir():
		return Unknown, ""
	}
	id, err := system.FolderIdentity(path)
	if err != nil {
		return Unknown, ""
	}
	return Present, id
}

// registration reads G from the admin dirs themselves: the one whose
// gitdir names F's or R's .git, and whether that folder's .git names it
// back; then H from its HEAD.
func registration(f *WorktreeFacts, in InspectInput) {
	f.AdminDir, f.Registration, f.HeadOnBranch = Unknown, Unknown, Unknown
	names := map[string]string{} // a .git path that may be named → which folder
	for _, dir := range []string{in.WorkDir, in.RemovedDir} {
		names[filepath.Join(dir, in.ID, ".git")] = dir
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			names[filepath.Join(resolved, in.ID, ".git")] = dir
		}
	}
	// Read under the common dir, no link on the way: a link put at
	// worktrees/ or an admin dir redirects nothing (R15).
	common, err := OpenBeneath(in.Common)
	if err != nil {
		return
	}
	defer func() { _ = common.Close() }()
	admins, err := common.ReadDir("worktrees")
	if err != nil && !IsGone(err) {
		return
	}
	var found []string
	for _, a := range admins {
		data, err := common.ReadMeta(filepath.Join("worktrees", a.Name(), "gitdir"), metaMost)
		if err != nil {
			if IsGone(err) {
				continue // an admin dir with no gitdir names nothing
			}
			return
		}
		if _, ok := names[filepath.Clean(framed(data))]; ok {
			found = append(found, filepath.Join(in.Common, "worktrees", a.Name()))
		}
	}
	switch len(found) {
	case 0:
		f.AdminDir, f.HeadOnBranch = Absent, Absent
		// A folder whose .git names an admin dir that does not name it
		// back is no registration, and not proven none either.
		if f.Folder == Absent && f.Removed == Absent || !namesAnAdmin(f, in) {
			f.Registration = Absent
		}
		return
	case 1:
	default:
		f.Why = "two admin dirs name the tree"
		return
	}
	admin := found[0]
	id, err := system.FolderIdentity(admin)
	if err != nil {
		return
	}
	f.AdminDir, f.AdminPath, f.AdminID = Present, admin, id
	f.Registration = Absent
	for _, folder := range []struct {
		fact Fact
		path string
	}{{f.Folder, filepath.Join(in.WorkDir, in.ID)}, {f.Removed, filepath.Join(in.RemovedDir, in.ID)}} {
		if folder.fact != Present {
			continue
		}
		named, err := GitFileNames(folder.path)
		switch {
		case err != nil:
			f.Registration = Unknown
		case named != "" && sameFolderAs(named, id):
			f.Registration = Present
		}
	}
	head, err := common.ReadMeta(filepath.Join("worktrees", filepath.Base(admin), "HEAD"), metaMost)
	switch {
	case err != nil:
		f.HeadOnBranch = Unknown
	case strings.TrimSpace(string(head)) == "ref: refs/heads/"+in.Branch:
		f.HeadOnBranch = Present
	default:
		f.HeadOnBranch = Absent // detached, or another branch
	}
}

// namesAnAdmin is whether F's or R's .git file names an admin dir that
// is there (or cannot be read): one it names that is gone is no
// registration (git itself finds the tree broken), so the folder is a
// plain one; one that is there and does not name it back is not proven
// none.
func namesAnAdmin(f *WorktreeFacts, in InspectInput) bool {
	for _, folder := range []struct {
		fact Fact
		path string
	}{{f.Folder, filepath.Join(in.WorkDir, in.ID)}, {f.Removed, filepath.Join(in.RemovedDir, in.ID)}} {
		if folder.fact != Present {
			continue
		}
		named, err := GitFileNames(folder.path)
		if err != nil {
			return true
		}
		if named == "" {
			continue
		}
		if _, err := os.Lstat(named); !IsGone(err) {
			return true
		}
	}
	return false
}

// GitFileNames is the admin dir a folder's .git file names, cleaned; ""
// when it has no .git, or one that is no file naming a dir.
func GitFileNames(folder string) (string, error) {
	path := filepath.Join(folder, ".git")
	st, err := os.Lstat(path)
	if IsGone(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", nil
	}
	data, err := readMeta(path, metaMost)
	if err != nil {
		return "", err
	}
	named, ok := strings.CutPrefix(framed(data), "gitdir: ")
	if !ok {
		return "", nil
	}
	if !filepath.IsAbs(named) {
		named = filepath.Join(folder, named)
	}
	// Cleaned: git for Windows writes D:/…, the runner's paths are D:\….
	return filepath.Clean(named), nil
}

// CheckoutCommon is the common dir of the checkout whose top folder is
// path, as its own files say it now (R8): its .git a folder (a main
// checkout: that folder), or a file naming its git dir (a linked one:
// that dir's commondir, else the dir itself). Neither: an error, as path
// is then no checkout's top folder.
func CheckoutCommon(path string) (string, error) {
	dotGit := filepath.Join(path, ".git")
	st, err := os.Lstat(dotGit)
	if err != nil {
		return "", err
	}
	gitDir := dotGit
	switch {
	case st.IsDir():
	case st.Mode().IsRegular():
		named, err := GitFileNames(path)
		if err != nil {
			return "", err
		}
		if named == "" {
			return "", fmt.Errorf("%s names no git dir", dotGit)
		}
		gitDir = named
	default:
		return "", fmt.Errorf("%s is neither a folder nor a file", dotGit)
	}
	data, err := readMeta(filepath.Join(gitDir, "commondir"), metaMost)
	if IsGone(err) {
		return filepath.Clean(gitDir), nil
	}
	if err != nil {
		return "", err
	}
	common := framed(data)
	if !filepath.IsAbs(common) {
		common = filepath.Join(gitDir, common)
	}
	return filepath.Clean(common), nil
}

func sameFolderAs(path, id string) bool {
	got, err := system.FolderIdentity(path)
	return err == nil && got == id
}

// branchFacts reads B: the branch from the common dir's refs, whether it
// is symbolic or named by one, and whether a checkout other than F and R
// has it out.
func branchFacts(iv *inventorying, f *WorktreeFacts, in InspectInput) {
	branchRef := "refs/heads/" + in.Branch
	refs, err := iv.refs(in.Common)
	if err != nil {
		f.Why = err.Error()
		return
	}
	f.Branch = Absent
	for _, r := range refs {
		switch {
		case r.name == branchRef && r.symref != "", r.symref == branchRef:
			f.Symbolic = true
			f.Branch = Unknown
			f.Why = r.name + " is symbolic"
			return
		case r.name == branchRef:
			f.Branch, f.BranchOID = Present, r.oid
		}
	}
	out, err := iv.git(in.Common, nil, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		f.Why = err.Error()
		return
	}
	f.OutElsewhere = Absent
	mine := []string{f.FolderID, f.RemovedID}
	for rec := range strings.SplitSeq(string(out), "\x00\x00") {
		var path, branch string
		for field := range strings.SplitSeq(strings.Trim(rec, "\x00"), "\x00") {
			key, value, _ := strings.Cut(field, " ")
			switch key {
			case "worktree":
				path = value
			case "branch":
				branch = value
			}
		}
		if branch != branchRef {
			continue
		}
		id, err := system.FolderIdentity(path)
		if err == nil && id != "" && slices.Contains(mine, id) {
			continue
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			f.OutElsewhere = Unknown
			continue
		}
		f.OutElsewhere = Present
		return
	}
}

// folderInventory walks a plain folder without following links.
func folderInventory(ctx context.Context, folder string, caps Caps) (*FolderInventory, error) {
	ctx, cancel := context.WithTimeout(ctx, caps.Within)
	defer cancel()
	iv := &inventorying{ctx: ctx, caps: caps}
	id, err := system.FolderIdentity(folder)
	if err != nil {
		return nil, refuse(RefusedUnreadable, "%v", err)
	}
	if iv.tree, err = openTree(folder); err != nil {
		return nil, refuse(RefusedUnreadable, "%v", err)
	}
	defer iv.tree.close()
	inv := &FolderInventory{FolderID: id, Entries: []PathFact{}}
	if inv.Entries, err = iv.walkAll(""); err != nil {
		return nil, err
	}
	inv.Bytes = iv.bytes
	fr := newFramer('f')
	fr.section(1, len(inv.Entries))
	for _, e := range inv.Entries {
		fr.record('e')
		fr.fact(e)
	}
	inv.Digest = fr.sum()
	return inv, nil
}

// walkAll is every entry under rel ("" the root), sorted, with content:
// folders by kind, files and links with their SHA-256. Blob ids need an
// object format: none is taken here.
func (iv *inventorying) walkAll(rel string) ([]PathFact, error) {
	names, err := iv.tree.list(rel)
	if err != nil {
		return nil, refuse(RefusedUnreadable, "%v", err)
	}
	slices.Sort(names)
	var facts []PathFact
	for _, name := range names {
		child := name
		if rel != "" {
			child = rel + "/" + name
		}
		if err := iv.count(1, 0); err != nil {
			return nil, err
		}
		fact, _, err := iv.look(child, true)
		if err != nil {
			return nil, err
		}
		facts = append(facts, fact)
		if fact.Kind == KindDir {
			inner, err := iv.walkAll(child)
			if err != nil {
				return nil, err
			}
			facts = append(facts, inner...)
		}
	}
	return facts, nil
}

// adminInventory is an admin dir with no folder: its entries with their
// hashes, and the commits only it holds.
func adminInventory(ctx context.Context, in InspectInput, facts WorktreeFacts, caps Caps) (*AdminInventory, error) {
	ctx, cancel := context.WithTimeout(ctx, caps.Within)
	defer cancel()
	iv := &inventorying{ctx: ctx, in: InventoryInput{Git: in.Git, Tree: in.Common, Branch: in.Branch, Env: in.Env}, caps: caps,
		env: append(slices.Clone(in.Env), "GIT_NO_REPLACE_OBJECTS=1")}
	if err := iv.formats(&Inventory{}); err != nil {
		return nil, err
	}
	admin := facts.AdminPath
	var err error
	if iv.tree, err = openTree(admin); err != nil {
		return nil, refuse(RefusedUnreadable, "%v", err)
	}
	defer iv.tree.close()
	inv := &AdminInventory{AdminID: facts.AdminID}
	if inv.Entries, err = iv.walkAll(""); err != nil {
		return nil, err
	}
	// Positives: HEAD, ORIG_HEAD, every ref file, both sides of every
	// reflog line. Negatives: every ref of the repository but the branch,
	// and every checkout's HEAD.
	var positives []string
	for _, e := range inv.Entries {
		if e.Kind != KindFile {
			continue
		}
		path := filepath.Join(admin, filepath.FromSlash(e.Path))
		switch {
		case e.Path == "HEAD" || e.Path == "ORIG_HEAD" || strings.HasPrefix(e.Path, "refs/"):
			ids, err := iv.oidsInFile(path, false)
			if err != nil {
				return nil, err
			}
			positives = append(positives, ids...)
		case strings.HasPrefix(e.Path, "logs/"):
			ids, err := iv.oidsInFile(path, true)
			if err != nil {
				return nil, err
			}
			positives = append(positives, ids...)
		}
	}
	if inv.Refs, err = iv.nonCommitRefs(in.Common, admin, inv.Entries); err != nil {
		return nil, err
	}
	negatives, err := iv.negatives(in.Common, "refs/heads/"+in.Branch, admin)
	if err != nil {
		return nil, err
	}
	if inv.AtRisk, err = iv.atRisk(in.Common, positives, negatives); err != nil {
		return nil, err
	}
	fr := newFramer('a')
	fr.section(1, len(inv.Entries))
	for _, e := range inv.Entries {
		fr.record('e')
		fr.fact(e)
	}
	fr.section(2, len(inv.AtRisk))
	for _, c := range inv.AtRisk {
		fr.record('c', c)
	}
	fr.section(3, len(inv.Refs))
	for _, r := range inv.Refs {
		fr.ref(r)
	}
	inv.Digest = fr.sum()
	return inv, nil
}

// nonCommitRefs are the admin dir's own ref files whose object is no
// commit (a blob, a tree, a tag, or missing): rev-list counts none of
// them, and each disappears with the admin dir.
func (iv *inventorying) nonCommitRefs(common, admin string, entries []PathFact) ([]BoundRef, error) {
	named := map[string][]string{}
	var ids []string
	for _, e := range entries {
		if e.Kind != KindFile || !strings.HasPrefix(e.Path, "refs/") {
			continue
		}
		got, err := iv.oidsInFile(filepath.Join(admin, filepath.FromSlash(e.Path)), false)
		if err != nil {
			return nil, err
		}
		for _, id := range got {
			named[id] = append(named[id], e.Path)
			ids = append(ids, id)
		}
	}
	types, err := iv.objectTypes(common, ids)
	if err != nil {
		return nil, err
	}
	out := []BoundRef{}
	for id, names := range named {
		if types[id] != "commit" {
			for _, n := range names {
				out = append(out, BoundRef{Name: n, Type: cmp.Or(types[id], "missing"), OID: id})
			}
		}
	}
	slices.SortFunc(out, func(a, b BoundRef) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// negatives are every ref of the repository but except (by exact name),
// and the HEAD of every checkout but the registration whose admin dir is
// skipAdmin (the one the removal takes away: its HEAD survives nothing),
// read from the admin dirs themselves, a registration whose folder is
// gone included.
func (iv *inventorying) negatives(common, except, skipAdmin string) ([]string, error) {
	refs, err := iv.refs(common)
	if err != nil {
		return nil, err
	}
	var ids []string
	byName := map[string]string{}
	for _, r := range refs {
		byName[r.name] = r.oid
		if r.name != except {
			ids = append(ids, r.oid)
		}
	}
	heads := []string{filepath.Join(common, "HEAD")}
	admins, err := os.ReadDir(filepath.Join(common, "worktrees"))
	if err != nil && !IsGone(err) {
		return nil, refuse(RefusedUnreadable, "%v", err)
	}
	for _, a := range admins {
		dir := filepath.Join(common, "worktrees", a.Name())
		if skipAdmin == "" || filepath.Clean(dir) != filepath.Clean(skipAdmin) {
			heads = append(heads, filepath.Join(dir, "HEAD"))
		}
	}
	for _, path := range heads {
		raw, err := readMeta(path, metaMost)
		if IsGone(err) {
			continue
		}
		if err != nil {
			return nil, refuse(RefusedUnreadable, "%v", err)
		}
		head := strings.TrimSuffix(string(raw), "\n")
		if ref, ok := strings.CutPrefix(head, "ref: "); ok {
			if id := byName[ref]; id != "" && ref != except {
				ids = append(ids, id)
			}
			continue
		}
		if iv.isOID(head) {
			ids = append(ids, head)
		}
	}
	return ids, nil
}

// branchInventory is the branch alone: its tip and both sides of its
// reflog against every other ref and every checkout's HEAD.
func branchInventory(ctx context.Context, in InspectInput, caps Caps, skipAdmin string) (*BranchInventory, error) {
	ctx, cancel := context.WithTimeout(ctx, caps.Within)
	defer cancel()
	iv := &inventorying{ctx: ctx, in: InventoryInput{Git: in.Git, Tree: in.Common, Branch: in.Branch, Env: in.Env}, caps: caps,
		env: append(slices.Clone(in.Env), "GIT_NO_REPLACE_OBJECTS=1")}
	if err := iv.formats(&Inventory{}); err != nil {
		return nil, err
	}
	branchRef := "refs/heads/" + in.Branch
	refs, err := iv.refs(in.Common)
	if err != nil {
		return nil, err
	}
	inv := &BranchInventory{Branch: BoundRef{Name: branchRef}}
	var positives []string
	for _, r := range refs {
		switch {
		case r.name == branchRef && r.symref != "", r.symref == branchRef:
			return nil, refuse(RefusedSymbolicBranch, "%s and %s", r.name, r.symref)
		case r.name == branchRef:
			inv.Branch = BoundRef{Name: r.name, Type: r.typ, OID: r.oid}
			positives = append(positives, r.oid)
		}
	}
	ids, err := iv.oidsInFile(filepath.Join(in.Common, "logs", filepath.FromSlash(branchRef)), true)
	if err != nil {
		return nil, err
	}
	positives = append(positives, ids...)
	negatives, err := iv.negatives(in.Common, branchRef, skipAdmin)
	if err != nil {
		return nil, err
	}
	if inv.AtRisk, err = iv.atRisk(in.Common, positives, negatives); err != nil {
		return nil, err
	}
	fr := newFramer('b')
	fr.section(1, 1)
	fr.ref(inv.Branch)
	fr.section(2, len(inv.AtRisk))
	for _, c := range inv.AtRisk {
		fr.record('c', c)
	}
	inv.Digest = fr.sum()
	return inv, nil
}

// InventoryMode is the inventory row's mode for the removal mode: tree,
// folder, admin_dir or branch; "" when nothing was found (the removal is
// done removed with no inventory) or no mode fits.
func (m RemovalMode) InventoryMode() string {
	switch m {
	case ModeRegisteredWork, ModeRegisteredRemoved:
		return "tree"
	case ModePlainWork, ModePlainRemoved:
		return "folder"
	case ModeAdminAlone:
		return "admin_dir"
	case ModeBranchAlone:
		return "branch"
	}
	return ""
}

// AtRiskAnything is whether removing the folder loses anything: any
// entry at all (nothing in it is generated).
func (f *FolderInventory) AtRiskAnything() bool { return len(f.Entries) > 0 }

// AtRiskAnything is whether removing the admin dir loses anything: a
// commit only it holds, a ref of its own that names no commit, or an
// entry git does not generate.
func (a *AdminInventory) AtRiskAnything() bool {
	if len(a.AtRisk) > 0 || len(a.Refs) > 0 {
		return true
	}
	for _, e := range a.Entries {
		top, _, _ := strings.Cut(e.Path, "/")
		if !slices.Contains(adminGenerated, top) && !strings.HasPrefix(top, "sharedindex.") {
			return true
		}
	}
	return false
}

// AtRiskAnything is whether deleting the branch loses anything: a commit
// only it holds, or a branch at no commit.
func (b *BranchInventory) AtRiskAnything() bool {
	return len(b.AtRisk) > 0 || b.Branch.OID != "" && b.Branch.Type != "commit"
}

// FolderInventoryOf is the folder inventory of a plain folder: what a
// removal takes again once it moved the folder.
func FolderInventoryOf(ctx context.Context, folder string, caps Caps) (*FolderInventory, error) {
	if caps == (Caps{}) {
		caps = DefaultCaps
	}
	return folderInventory(ctx, folder, caps)
}
