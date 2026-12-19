// The inventory of a registered tree (§7): everything a removal would take
// away, bound by a digest a person confirms and the removal checks again.
// Pure reading: it runs git to read, never to change, and acts on
// nothing.

package place

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // git's object ids, not a secret
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/system"
)

// InventoryVersion is the first byte of every digest: a digest of another
// version is never equal.
const InventoryVersion byte = 1

// Caps bound one inventory: what it reads, the paths it looks at, and its
// time. Past any of them it is refused (RefusedOverCaps).
type Caps struct {
	Bytes  int64
	Paths  int
	Within time.Duration
}

// DefaultCaps are the inventory's bounds (§7).
var DefaultCaps = Caps{Bytes: 8 << 30, Paths: 200_000, Within: 5 * time.Minute}

// RefusalReason is why a tree is not inventoried, and so not removed.
type RefusalReason string

// The reasons (§7.1).
const (
	RefusedNotLinked        RefusalReason = "not_linked_worktree"
	RefusedRefStorage       RefusalReason = "ref_storage"
	RefusedObjectFormat     RefusalReason = "object_format"
	RefusedSymbolicBranch   RefusalReason = "symbolic_branch"
	RefusedCheckedOutElse   RefusalReason = "checked_out_elsewhere"
	RefusedOperation        RefusalReason = "operation_in_progress"
	RefusedSubmodule        RefusalReason = "submodule"
	RefusedNestedRepository RefusalReason = "nested_repository"
	RefusedLocked           RefusalReason = "locked_worktree"
	RefusedFsmonitor        RefusalReason = "fsmonitor"
	RefusedUnreadable       RefusalReason = "unreadable"
	RefusedChanging         RefusalReason = "changing"
	RefusedOverCaps         RefusalReason = "over_caps"
)

// Refusal is an inventory refused, with its reason and what it was about.
type Refusal struct {
	Reason RefusalReason
	Detail string
}

func (r *Refusal) Error() string { return "refused (" + string(r.Reason) + "): " + r.Detail }

func refuse(reason RefusalReason, format string, args ...any) error {
	return &Refusal{Reason: reason, Detail: fmt.Sprintf(format, args...)}
}

// AsRefusal is err's refusal, when it is one.
func AsRefusal(err error) (*Refusal, bool) {
	var r *Refusal
	ok := errors.As(err, &r)
	return r, ok
}

// errChanging is a file that changed while it was read.
var errChanging = errors.New("changed while it was read")

// The kinds of what is at a path, read without following links.
const (
	KindFile    = "file"
	KindLink    = "link"
	KindDir     = "dir"
	KindOther   = "other"   // a pipe, a device, a socket
	KindAbsent  = "absent"  // not there
	KindBlocked = "blocked" // a component before it is no folder (a link, a file)
)

// entryFact is what is at one path.
type entryFact struct {
	Kind      string
	Exec      bool
	Size      int64
	MtimeNS   int64
	Target    []byte // a link's
	BlockedAt string
}

// InventoryInput is the tree to inventory: P, its branch, and git's
// environment.
type InventoryInput struct {
	Git        GitRun   // how git is run
	Tree       string   // P: the folder of a linked worktree (or standalone container clone)
	Branch     string   // <b>: the branch's name under refs/heads/
	Env        []string // what git's environment is made of (GitEnv)
	Caps       Caps     // zero: DefaultCaps
	Standalone bool     // true for container --shared clones (gitDir == commonDir)
	BaseOID    string   // fallback base commit when refs/heads/<base> is absent in a standalone clone
}

// BoundRef is a ref the removal deletes, bound by name, object type and
// full id; a branch not there has neither.
type BoundRef struct {
	Name string `json:"name"`
	Type string `json:"type"`
	OID  string `json:"oid"`
}

// IndexEntry is one entry of the index, at one stage.
type IndexEntry struct {
	Path         string `json:"path"`
	Stage        int    `json:"stage"`
	Mode         string `json:"mode"`
	OID          string `json:"oid"`
	SkipWorktree bool   `json:"skip_worktree,omitempty"`
}

// PathFact is what is at a path of the tree, as the inventory binds it:
// its kind, its executable bit, its size, and the SHA-256 of its bytes (a
// link's: of its target). Ignored paths carry no content, their time
// instead.
type PathFact struct {
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	Exec      bool   `json:"exec,omitempty"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256,omitempty"`
	MtimeNS   int64  `json:"mtime_ns,omitempty"`
	BlockedAt string `json:"blocked_at,omitempty"`
}

// WorkingChange is an indexed path whose working bytes differ from the
// index: each condition apart.
type WorkingChange struct {
	Fact     PathFact `json:"fact"`
	Unmerged bool     `json:"unmerged,omitempty"` // no stage 0: always a change
	Deleted  bool     `json:"deleted,omitempty"`
	Type     bool     `json:"type,omitempty"`
	Mode     bool     `json:"mode,omitempty"`
	Content  bool     `json:"content,omitempty"`
}

func (w WorkingChange) flags() string {
	var f []string
	for _, c := range []struct {
		on   bool
		name string
	}{{w.Unmerged, "unmerged"}, {w.Deleted, "deleted"}, {w.Type, "type"}, {w.Mode, "mode"}, {w.Content, "content"}} {
		if c.on {
			f = append(f, c.name)
		}
	}
	return strings.Join(f, ",")
}

// Inventory is what a removal of the tree takes away.
type Inventory struct {
	Digest       string          `json:"digest"`
	FolderID     string          `json:"folder_id"`
	AdminID      string          `json:"admin_id"`
	AdminDir     string          `json:"admin_dir"`
	CommonDir    string          `json:"common_dir"`
	ObjectFormat string          `json:"object_format"`
	Branch       BoundRef        `json:"branch"`
	Refs         []BoundRef      `json:"refs"` // every disappearing ref, the branch first
	AtRisk       []string        `json:"at_risk"`
	Index        []IndexEntry    `json:"index"`
	Conflicts    []string        `json:"conflicts"`
	Staged       []string        `json:"staged"` // paths whose index entry differs from HEAD's (all, on an unborn HEAD)
	Working      []WorkingChange `json:"working"`
	Untracked    []PathFact      `json:"untracked"`
	Ignored      []PathFact      `json:"ignored"`
	Admin        []PathFact      `json:"admin"` // the admin dir's entries git does not generate (H2)
	IgnoredFiles int             `json:"ignored_files"`
	IgnoredBytes int64           `json:"ignored_bytes"`
	ModeKnown    bool            `json:"mode_known"` // false: no executable bit on this system
}

// inventorying is one inventory being taken.
type inventorying struct {
	ctx    context.Context
	in     InventoryInput
	caps   Caps
	env    []string
	format string
	bytes  int64
	paths  int
	tree   *treeRoot
}

// TakeInventory inventories the linked worktree at in.Tree, or refuses
// (a *Refusal) with why. It changes nothing.
func TakeInventory(ctx context.Context, in InventoryInput) (*Inventory, error) {
	if !filepath.IsAbs(in.Git.Exe) {
		return nil, errors.New("the inventory runs the git found once, by its full path")
	}
	caps := in.Caps
	if caps == (Caps{}) {
		caps = DefaultCaps
	}
	ctx, cancel := context.WithTimeout(ctx, caps.Within)
	defer cancel()
	iv := &inventorying{ctx: ctx, in: in, caps: caps, env: append(slices.Clone(in.Env), "GIT_NO_REPLACE_OBJECTS=1")}
	inv, err := iv.take()
	if err != nil && ctx.Err() != nil {
		return nil, refuse(RefusedOverCaps, "past %s", caps.Within)
	}
	return inv, err
}

// git runs git in dir, reading only.
func (iv *inventorying) git(dir string, stdin []byte, args ...string) ([]byte, error) {
	g := iv.in.Git.In(dir, iv.env)
	g.Within, g.Most, g.stdin = iv.caps.Within, 1<<30, stdin
	return g.Run(iv.ctx, args...)
}

// gitMaybe is git, with exit status 1 (a config not set, a ref not
// there) answered as nothing, not an error.
func (iv *inventorying) gitMaybe(dir string, args ...string) ([]byte, bool, error) {
	out, err := iv.git(dir, nil, args...)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return nil, false, nil
	}
	return out, err == nil, err
}

func (iv *inventorying) line(dir string, args ...string) (string, error) {
	out, err := iv.git(dir, nil, args...)
	return framed(out), err
}

// readMeta reads a metadata file of git's for the inventory: no link at
// its last component, no pipe or device, within the bytes left of the
// caps and their time, which it charges.
func (iv *inventorying) readMeta(path string) ([]byte, error) {
	if err := iv.ctx.Err(); err != nil {
		return nil, refuse(RefusedOverCaps, "past %s", iv.caps.Within)
	}
	data, err := readMeta(path, max(0, iv.caps.Bytes-iv.bytes))
	if errors.Is(err, errOverMost) {
		return nil, refuse(RefusedOverCaps, "more than %d bytes", iv.caps.Bytes)
	}
	if err != nil {
		return nil, err
	}
	return data, iv.count(0, int64(len(data)))
}

func (iv *inventorying) take() (*Inventory, error) {
	p := iv.in.Tree
	branchRef := "refs/heads/" + iv.in.Branch
	admin, err := iv.line(p, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return nil, err
	}
	common, err := iv.line(p, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, err
	}
	if filepath.Clean(admin) == filepath.Clean(common) {
		return nil, refuse(RefusedNotLinked, "%s is a repository's main checkout", p)
	}
	inv := &Inventory{AdminDir: admin, CommonDir: common, ModeKnown: ModeKnown}
	if inv.FolderID, err = system.FolderIdentity(p); err != nil {
		return nil, refuse(RefusedUnreadable, "%v", err)
	}
	if inv.AdminID, err = system.FolderIdentity(admin); err != nil {
		return nil, refuse(RefusedUnreadable, "%v", err)
	}
	if err := iv.formats(inv); err != nil {
		return nil, err
	}
	if err := iv.fsmonitor(); err != nil {
		return nil, err
	}
	personal, err := checkAdmin(admin)
	if err != nil {
		return nil, err
	}
	personal = slices.DeleteFunc(personal, func(name string) bool { return iv.messageGenerated(admin, name) })
	otherHeads, err := iv.worktrees(inv.FolderID, branchRef)
	if err != nil {
		return nil, err
	}

	// Refs: the branch and every negative from the common repository; the
	// tree's own namespaces from the tree (visible only from it).
	all, err := iv.refs(common)
	if err != nil {
		return nil, err
	}
	var positives, negatives []string
	inv.Branch = BoundRef{Name: branchRef}
	for _, r := range all {
		switch {
		case r.name == branchRef && r.symref != "":
			return nil, refuse(RefusedSymbolicBranch, "%s points at %s", branchRef, r.symref)
		case r.symref == branchRef:
			return nil, refuse(RefusedSymbolicBranch, "%s points at %s", r.name, branchRef)
		case r.name == branchRef:
			inv.Branch = BoundRef{Name: r.name, Type: r.typ, OID: r.oid}
			positives = append(positives, r.oid)
		default:
			negatives = append(negatives, r.oid)
		}
	}
	inv.Refs = append(inv.Refs, inv.Branch)
	own, err := iv.refs(p, "refs/worktree", "refs/bisect", "refs/rewritten")
	if err != nil {
		return nil, err
	}
	for _, r := range own {
		inv.Refs = append(inv.Refs, BoundRef{Name: r.name, Type: r.typ, OID: r.oid})
		positives = append(positives, r.oid)
	}
	slices.SortFunc(inv.Refs[1:], func(a, b BoundRef) int { return strings.Compare(a.Name, b.Name) })
	negatives = append(negatives, otherHeads...)

	// Positives beside the refs: the tree's HEAD, what its admin dir
	// remembers, and both sides of every reflog the removal deletes.
	head, born, err := iv.gitMaybe(p, "rev-parse", "--verify", "-q", "HEAD")
	if err != nil {
		return nil, err
	}
	if born {
		positives = append(positives, strings.TrimSpace(string(head)))
	}
	for _, name := range []string{"ORIG_HEAD", "FETCH_HEAD", "AUTO_MERGE"} {
		ids, err := iv.oidsInFile(filepath.Join(admin, name), false)
		if err != nil {
			return nil, err
		}
		positives = append(positives, ids...)
	}
	logs := []string{filepath.Join(admin, "logs", "HEAD"), filepath.Join(common, "logs", filepath.FromSlash(branchRef))}
	err = filepath.WalkDir(filepath.Join(admin, "logs", "refs"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if IsGone(err) {
				return nil
			}
			return err
		}
		if d.Type().IsRegular() {
			logs = append(logs, path)
		}
		return nil
	})
	if err != nil {
		return nil, refuse(RefusedUnreadable, "%v", err)
	}
	for _, log := range logs {
		ids, err := iv.oidsInFile(log, true)
		if err != nil {
			return nil, err
		}
		positives = append(positives, ids...)
	}
	if inv.AtRisk, err = iv.atRisk(common, positives, negatives); err != nil {
		return nil, err
	}

	// The index, the working bytes, untracked and ignored.
	if iv.tree, err = openTree(p); err != nil {
		return nil, refuse(RefusedUnreadable, "%v", err)
	}
	defer iv.tree.close()
	if err := iv.index(inv); err != nil {
		return nil, err
	}
	if err := iv.staged(inv, born); err != nil {
		return nil, err
	}
	if err := iv.untracked(inv); err != nil {
		return nil, err
	}
	if err := iv.ignored(inv); err != nil {
		return nil, err
	}
	if inv.Admin, err = iv.adminFiles(admin, personal); err != nil {
		return nil, err
	}
	inv.Digest = digest(inv)
	return inv, nil
}

// formats refuses ref storage other than files, and an object format
// other than sha1 or sha256.
func (iv *inventorying) formats(inv *Inventory) error {
	format, err := iv.line(iv.in.Tree, "rev-parse", "--show-object-format")
	if err != nil {
		return err
	}
	if format != "sha1" && format != "sha256" {
		return refuse(RefusedObjectFormat, "objects in %q", format)
	}
	iv.format, inv.ObjectFormat = format, format
	storage, set, err := iv.gitMaybe(iv.in.Tree, "config", "--get", "extensions.refStorage")
	if err != nil {
		return err
	}
	if s := strings.TrimSpace(string(storage)); set && s != "files" {
		return refuse(RefusedRefStorage, "refs in %q", s)
	}
	return nil
}

// fsmonitor refuses a tree whose configuration sets core.fsmonitor (the
// runner's own `-c core.fsmonitor=false` aside): its data is never
// trusted, and the tree is not looked at until that is tried (§14).
func (iv *inventorying) fsmonitor() error {
	out, _, err := iv.gitMaybe(iv.in.Tree, "config", "--show-scope", "--get-all", "core.fsmonitor")
	if err != nil {
		return err
	}
	value := ""
	for l := range strings.Lines(string(out)) {
		scope, v, _ := strings.Cut(strings.TrimRight(l, "\n"), "\t")
		if scope != "command" {
			value = v
		}
	}
	switch strings.ToLower(value) {
	case "", "false", "no", "off", "0":
		return nil
	}
	return refuse(RefusedFsmonitor, "core.fsmonitor is %q", value)
}

// adminGenerated are the entries of a linked worktree's admin dir that
// git writes for itself (and our two lock files): everything else there
// is a person's (a draft message, config.worktree, info/, a hook) and is
// inventoried as such (H2); a message file that is git's copy of a
// commit's message is git's (messageGenerated).
var adminGenerated = []string{"HEAD", "ORIG_HEAD", "FETCH_HEAD", "AUTO_MERGE", "index", "logs", "refs", "commondir", "gitdir",
	"quadit-checkout.lock", "quadit-present.lock"}

// The message files git leaves in the admin dir, and how many commits
// reachable from HEAD a COMMIT_EDITMSG is compared with (past them, it
// stays a person's: at risk, never lost).
const (
	commitMsg        = "COMMIT_EDITMSG"
	mergeMsg         = "MERGE_MSG"
	squashMsg        = "SQUASH_MSG"
	messagesCompared = 10000
	messageMost      = 1 << 20
)

// messageGenerated is whether the admin dir's message file name is git's
// own copy of a commit's message, not a person's draft: its content,
// cleaned as git cleans a message (stripspace --strip-comments), is the
// message of a commit it was written for. For COMMIT_EDITMSG that is a
// commit HEAD's reflog names or HEAD reaches; for MERGE_MSG and
// SQUASH_MSG, HEAD itself. A content that cleans to nothing (a commit
// aborted with an empty message) holds nothing of a person's. Anything
// that cannot be read stays a person's.
func (iv *inventorying) messageGenerated(admin, name string) bool {
	if name != commitMsg && name != mergeMsg && name != squashMsg {
		return false
	}
	path := filepath.Join(admin, name)
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > messageMost {
		return false
	}
	raw, err := iv.readMeta(path)
	if err != nil {
		return false
	}
	cleaned, err := iv.git(iv.in.Tree, raw, "stripspace", "--strip-comments")
	if err != nil {
		return false
	}
	msg := strings.TrimRight(string(cleaned), "\n")
	if msg == "" {
		return true
	}
	lists := [][]string{{"log", "-1", "-z", "--format=%B", "HEAD"}}
	if name == commitMsg {
		lists = [][]string{{"log", "-g", "-z", "--format=%B", "HEAD"}, {"log", "-z", "--format=%B", "--max-count=" + strconv.Itoa(messagesCompared), "HEAD"}}
	}
	for _, args := range lists {
		out, err := iv.git(iv.in.Tree, nil, args...)
		if err != nil {
			continue // no reflog, or no HEAD: nothing matches there
		}
		for m := range strings.SplitSeq(string(out), "\x00") {
			if strings.TrimRight(m, "\n") == msg {
				return true
			}
		}
	}
	return false
}

// adminOperations are entries an operation in progress leaves.
var adminOperations = []string{"MERGE_HEAD", "rebase-merge", "rebase-apply", "CHERRY_PICK_HEAD", "REVERT_HEAD", "sequencer"}

// checkAdmin refuses an admin dir that is locked or has an operation in
// progress, and gives its entries git does not generate, sorted.
func checkAdmin(admin string) ([]string, error) {
	entries, err := os.ReadDir(admin)
	if err != nil {
		return nil, refuse(RefusedUnreadable, "%v", err)
	}
	var personal []string
	for _, e := range entries {
		name := e.Name()
		switch {
		case name == "locked":
			return nil, refuse(RefusedLocked, "the worktree is locked")
		case slices.Contains(adminOperations, name) || strings.HasPrefix(name, "BISECT_"):
			return nil, refuse(RefusedOperation, "%s in the admin dir", name)
		case slices.Contains(adminGenerated, name) || strings.HasPrefix(name, "sharedindex."):
		default:
			personal = append(personal, name)
		}
	}
	slices.Sort(personal)
	return personal, nil
}

// adminFiles walks the admin dir's personal entries without following
// links, with their content's hashes.
func (iv *inventorying) adminFiles(admin string, personal []string) ([]PathFact, error) {
	if len(personal) == 0 {
		return []PathFact{}, nil
	}
	tree, err := openTree(admin)
	if err != nil {
		return nil, refuse(RefusedUnreadable, "%v", err)
	}
	defer tree.close()
	walker := &inventorying{ctx: iv.ctx, caps: iv.caps, format: iv.format, tree: tree, paths: iv.paths, bytes: iv.bytes}
	facts := []PathFact{}
	for _, name := range personal {
		if err := walker.count(1, 0); err != nil {
			return nil, err
		}
		fact, _, err := walker.look(name, true)
		if err != nil {
			return nil, err
		}
		facts = append(facts, fact)
		if fact.Kind == KindDir {
			inner, err := walker.walkAll(name)
			if err != nil {
				return nil, err
			}
			facts = append(facts, inner...)
		}
	}
	iv.paths, iv.bytes = walker.paths, walker.bytes
	return facts, nil
}

// worktrees reads the repository's checkouts: P's own must be there and
// unlocked, the branch the HEAD of no other; the others' HEADs are
// negatives.
func (iv *inventorying) worktrees(folderID, branchRef string) ([]string, error) {
	out, err := iv.git(iv.in.Tree, nil, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	var heads []string
	found := false
	for rec := range strings.SplitSeq(string(out), "\x00\x00") {
		if rec == "" {
			continue
		}
		var path, head, branch string
		locked := false
		for f := range strings.SplitSeq(strings.Trim(rec, "\x00"), "\x00") {
			key, value, _ := strings.Cut(f, " ")
			switch key {
			case "worktree":
				path = value
			case "HEAD":
				head = value
			case "branch":
				branch = value
			case "locked":
				locked = true
			}
		}
		if id, err := system.FolderIdentity(path); err == nil && id == folderID {
			found = true
			if locked {
				return nil, refuse(RefusedLocked, "the worktree is locked")
			}
			continue
		}
		if branch == branchRef {
			return nil, refuse(RefusedCheckedOutElse, "%s is checked out at %s", branchRef, path)
		}
		if head != "" {
			heads = append(heads, head)
		}
	}
	if !found {
		return nil, refuse(RefusedNotLinked, "%s is no worktree of its repository", iv.in.Tree)
	}
	return heads, nil
}

type refLine struct{ typ, oid, name, symref string }

// refs are the refs for-each-ref lists in dir, under patterns (none:
// all).
func (iv *inventorying) refs(dir string, patterns ...string) ([]refLine, error) {
	args := append([]string{"for-each-ref", "--format=%(objecttype)%00%(objectname)%00%(refname)%00%(symref)"}, patterns...)
	out, err := iv.git(dir, nil, args...)
	if err != nil {
		return nil, err
	}
	var refs []refLine
	for l := range strings.Lines(string(out)) {
		f := strings.Split(strings.TrimSuffix(l, "\n"), "\x00")
		if len(f) != 4 {
			return nil, fmt.Errorf("for-each-ref printed %q", l)
		}
		refs = append(refs, refLine{typ: f[0], oid: f[1], name: f[2], symref: f[3]})
	}
	return refs, nil
}

// oidsInFile are the object ids in a ref file (ORIG_HEAD, FETCH_HEAD:
// the first word of each line) or a reflog (both: the first two words),
// the null id dropped. A file not there has none.
func (iv *inventorying) oidsInFile(path string, both bool) ([]string, error) {
	data, err := iv.readMeta(path)
	if IsGone(err) {
		return nil, nil
	}
	if _, ok := errors.AsType[*Refusal](err); ok {
		return nil, err
	}
	if err != nil {
		return nil, refuse(RefusedUnreadable, "%v", err)
	}
	var ids []string
	for l := range strings.Lines(string(data)) {
		words := strings.Fields(l)
		n := 1
		if both {
			n = 2
		}
		for _, w := range words[:min(n, len(words))] {
			if iv.isOID(w) && strings.Trim(w, "0") != "" {
				ids = append(ids, w)
			}
		}
	}
	return ids, nil
}

func (iv *inventorying) isOID(s string) bool {
	want := 40
	if iv.format == "sha256" {
		want = 64
	}
	_, err := hex.DecodeString(s)
	return len(s) == want && err == nil && strings.ToLower(s) == s
}

// atRisk are the commits reachable from a positive and from no negative,
// sorted: rev-list fed each by id. Ids of objects not there (a reflog
// past gc) are left out first: nothing of theirs is left to lose.
// objectTypes are the type of each id in the repository ("missing" for
// one not there).
func (iv *inventorying) objectTypes(common string, ids []string) (map[string]string, error) {
	types := map[string]string{}
	if len(ids) == 0 {
		return types, nil
	}
	var check bytes.Buffer
	for _, id := range ids {
		check.WriteString(id + "\n")
	}
	out, err := iv.git(common, check.Bytes(), "cat-file", "--batch-check=%(objectname) %(objecttype)")
	if err != nil {
		return nil, err
	}
	for l := range strings.Lines(string(out)) {
		if f := strings.Fields(l); len(f) == 2 {
			types[f[0]] = f[1] // "<id> missing" for one not there
		}
	}
	return types, nil
}

func (iv *inventorying) atRisk(common string, positives, negatives []string) ([]string, error) {
	ids := slices.Concat(positives, negatives)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(positives) == 0 {
		return []string{}, nil
	}
	var check bytes.Buffer
	for _, id := range ids {
		check.WriteString(id + "\n")
	}
	out, err := iv.git(common, check.Bytes(), "cat-file", "--batch-check=%(objectname) %(objecttype)")
	if err != nil {
		return nil, err
	}
	present := map[string]bool{}
	for l := range strings.Lines(string(out)) {
		id, typ, _ := strings.Cut(strings.TrimSpace(l), " ")
		if typ != "missing" {
			present[id] = true
		}
	}
	var feed bytes.Buffer
	for _, id := range positives {
		if present[id] {
			feed.WriteString(id + "\n")
		}
	}
	if feed.Len() == 0 {
		return []string{}, nil
	}
	for _, id := range negatives {
		if present[id] {
			feed.WriteString("^" + id + "\n")
		}
	}
	out, err = iv.git(common, feed.Bytes(), "rev-list", "--stdin")
	if err != nil {
		return nil, err
	}
	commits := strings.Fields(string(out))
	slices.Sort(commits)
	return slices.Compact(commits), nil
}

// count takes n paths and b bytes off the caps.
func (iv *inventorying) count(n int, b int64) error {
	iv.paths += n
	iv.bytes += b
	switch {
	case iv.paths > iv.caps.Paths:
		return refuse(RefusedOverCaps, "more than %d paths", iv.caps.Paths)
	case iv.bytes > iv.caps.Bytes:
		return refuse(RefusedOverCaps, "more than %d bytes", iv.caps.Bytes)
	}
	return iv.ctx.Err()
}

// look is what is at rel, and with content the hashes of its bytes (a
// link's target): git's blob id and SHA-256.
func (iv *inventorying) look(rel string, content bool) (PathFact, string, error) {
	f, file, err := iv.tree.look(rel, content)
	if err != nil {
		if errors.Is(err, errChanging) {
			return PathFact{}, "", refuse(RefusedChanging, "%s %v", rel, err)
		}
		return PathFact{}, "", refuse(RefusedUnreadable, "%v", err)
	}
	fact := PathFact{Path: rel, Kind: f.Kind, Exec: f.Exec, Size: f.Size, BlockedAt: f.BlockedAt}
	if !content {
		fact.MtimeNS = f.MtimeNS
		return fact, "", nil
	}
	var src io.Reader
	switch {
	case file != nil:
		defer file.Close()
		src = file
	case f.Kind == KindLink:
		src = bytes.NewReader(f.Target)
		fact.Size = int64(len(f.Target))
	default:
		return fact, "", nil
	}
	if err := iv.count(0, fact.Size); err != nil {
		return PathFact{}, "", err
	}
	blob := iv.objectHash()
	fmt.Fprintf(blob, "blob %d\x00", fact.Size)
	sum := sha256.New()
	n, err := io.CopyN(io.MultiWriter(blob, sum), src, fact.Size)
	if err != nil || n != fact.Size {
		return PathFact{}, "", refuse(RefusedChanging, "%s %v", rel, errChanging)
	}
	if extra, _ := src.Read(make([]byte, 1)); extra > 0 {
		return PathFact{}, "", refuse(RefusedChanging, "%s %v", rel, errChanging)
	}
	fact.SHA256 = hex.EncodeToString(sum.Sum(nil))
	return fact, hex.EncodeToString(blob.Sum(nil)), nil
}

func (iv *inventorying) objectHash() hash.Hash {
	if iv.format == "sha256" {
		return sha256.New()
	}
	return sha1.New() //nolint:gosec // git's object ids
}

// index reads every entry of the index, all stages, and compares the
// working bytes over the union of its paths.
func (iv *inventorying) index(inv *Inventory) error {
	out, err := iv.git(iv.in.Tree, nil, "ls-files", "--stage", "-v", "-z")
	if err != nil {
		return err
	}
	byPath := map[string][]IndexEntry{}
	var paths []string
	for rec := range strings.SplitSeq(string(out), "\x00") {
		if rec == "" {
			continue
		}
		head, path, ok := strings.Cut(rec, "\t")
		f := strings.Fields(head)
		if !ok || len(f) != 4 {
			return fmt.Errorf("ls-files printed %q", rec)
		}
		stage, err := strconv.Atoi(f[3])
		if err != nil {
			return fmt.Errorf("ls-files printed %q", rec)
		}
		e := IndexEntry{Path: path, Stage: stage, Mode: f[1], OID: f[2], SkipWorktree: f[0] == "S" || f[0] == "s"}
		if e.Mode == "160000" || path == ".gitmodules" {
			return refuse(RefusedSubmodule, "%s", path)
		}
		if _, seen := byPath[path]; !seen {
			paths = append(paths, path)
		}
		byPath[path] = append(byPath[path], e)
		inv.Index = append(inv.Index, e)
	}
	slices.SortFunc(inv.Index, func(a, b IndexEntry) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return a.Stage - b.Stage
	})
	slices.Sort(paths)
	if gm, _, err := iv.look(".gitmodules", false); err != nil {
		return err
	} else if gm.Kind != KindAbsent {
		return refuse(RefusedSubmodule, ".gitmodules")
	}
	inv.Conflicts, inv.Working = []string{}, []WorkingChange{}
	for _, path := range paths {
		if err := iv.count(1, 0); err != nil {
			return err
		}
		var stage0 *IndexEntry
		for i, e := range byPath[path] {
			if e.Stage == 0 {
				stage0 = &byPath[path][i]
			}
		}
		fact, blob, err := iv.look(path, true)
		if err != nil {
			return err
		}
		if stage0 == nil {
			inv.Conflicts = append(inv.Conflicts, path)
			inv.Working = append(inv.Working, WorkingChange{Fact: fact, Unmerged: true})
			continue
		}
		change := WorkingChange{Fact: fact}
		switch want := indexKind(stage0.Mode); {
		case fact.Kind == KindAbsent:
			change.Deleted = !stage0.SkipWorktree
		case fact.Kind != want:
			change.Type = true
		default:
			change.Mode = ModeKnown && fact.Kind == KindFile && fact.Exec != (stage0.Mode == "100755")
			if blob != stage0.OID {
				same, err := iv.smudgedEqual(path, stage0.OID, fact)
				if err != nil {
					return err
				}
				change.Content = !same
			}
		}
		if change.Deleted || change.Type || change.Mode || change.Content {
			inv.Working = append(inv.Working, change)
		}
	}
	return nil
}

func indexKind(mode string) string {
	if mode == "120000" {
		return KindLink
	}
	return KindFile
}

// smudgedEqual is whether the working bytes of a regular file equal the
// index blob as checked out (its conversion: eol, a filter's smudge):
// a raw id that differs is no change when only conversion made it differ.
func (iv *inventorying) smudgedEqual(path, oid string, fact PathFact) (bool, error) {
	if fact.Kind != KindFile {
		return false, nil
	}
	out, err := iv.git(iv.in.Tree, nil, "cat-file", "--filters", "--path="+path, oid)
	if err != nil {
		return false, err
	}
	if err := iv.count(0, int64(len(out))); err != nil {
		return false, err
	}
	sum := sha256.Sum256(out)
	return hex.EncodeToString(sum[:]) == fact.SHA256, nil
}

// staged lists the paths whose index entry differs from HEAD's: work
// staged and never committed, which the working bytes may match. On an
// unborn HEAD every indexed path is.
func (iv *inventorying) staged(inv *Inventory, born bool) error {
	inv.Staged = []string{}
	if !born {
		for _, e := range inv.Index {
			if !slices.Contains(inv.Staged, e.Path) {
				inv.Staged = append(inv.Staged, e.Path)
			}
		}
		return nil
	}
	out, err := iv.git(iv.in.Tree, nil, "diff-index", "--cached", "--no-renames", "--ignore-submodules=none", "--name-only", "-z", "HEAD", "--")
	if err != nil {
		return err
	}
	inv.Staged = sortedNUL(out)
	if inv.Staged == nil {
		inv.Staged = []string{}
	}
	return nil
}

// untracked hashes every untracked, not ignored file; a nested
// repository (an entry git lists as a folder) is refused.
func (iv *inventorying) untracked(inv *Inventory) error {
	out, err := iv.git(iv.in.Tree, nil, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return err
	}
	inv.Untracked = []PathFact{}
	for _, path := range sortedNUL(out) {
		if strings.HasSuffix(path, "/") {
			return refuse(RefusedNestedRepository, "%s", path)
		}
		if err := iv.count(1, 0); err != nil {
			return err
		}
		fact, _, err := iv.look(path, true)
		if err != nil {
			return err
		}
		inv.Untracked = append(inv.Untracked, fact)
	}
	return nil
}

// ignored lists every ignored path, folders walked without following
// links: kind, size and time, no content. It refuses on the caps, and on
// a nested repository found inside an ignored folder (its history is no
// ignored file).
func (iv *inventorying) ignored(inv *Inventory) error {
	out, err := iv.git(iv.in.Tree, nil, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	if err != nil {
		return err
	}
	inv.Ignored = []PathFact{}
	var walk func(rel string) error
	walk = func(rel string) error {
		if err := iv.count(1, 0); err != nil {
			return err
		}
		fact, _, err := iv.look(rel, false)
		if err != nil {
			return err
		}
		inv.Ignored = append(inv.Ignored, fact)
		if fact.Kind != KindDir {
			inv.IgnoredFiles++
			inv.IgnoredBytes += fact.Size
			return nil
		}
		names, err := iv.tree.list(rel)
		if err != nil {
			return refuse(RefusedUnreadable, "%v", err)
		}
		if slices.Contains(names, ".git") {
			return refuse(RefusedNestedRepository, "%s (ignored)", rel)
		}
		slices.Sort(names)
		for _, name := range names {
			if err := walk(rel + "/" + name); err != nil {
				return err
			}
		}
		return nil
	}
	for _, path := range sortedNUL(out) {
		if err := walk(strings.TrimSuffix(path, "/")); err != nil {
			return err
		}
	}
	slices.SortFunc(inv.Ignored, func(a, b PathFact) int { return strings.Compare(a.Path, b.Path) })
	return nil
}

func sortedNUL(out []byte) []string {
	var paths []string
	for p := range strings.SplitSeq(string(out), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	return paths
}

// digest is the SHA-256 over the version byte and the sections, in order:
// bound refs, commits, index, conflicts, working bytes, untracked,
// ignored, the admin dir's personal files. Each section is its number and its count; each record a kind
// byte and its fields, each a u32 big-endian length and its bytes. Paths
// are relative to the tree's root: a tree moved keeps its digest.
func digest(inv *Inventory) string {
	f := newFramer(0)
	f.section(1, len(inv.Refs))
	for _, r := range inv.Refs {
		f.ref(r)
	}
	f.section(2, len(inv.AtRisk))
	for _, c := range inv.AtRisk {
		f.record('c', c)
	}
	f.section(3, len(inv.Index))
	for _, e := range inv.Index {
		f.record('i', e.Path)
		f.num(int64(e.Stage))
		f.field(e.Mode)
		f.field(e.OID)
		f.flag(e.SkipWorktree)
	}
	f.section(4, len(inv.Conflicts))
	for _, p := range inv.Conflicts {
		f.record('x', p)
	}
	f.section(5, len(inv.Working))
	for _, c := range inv.Working {
		f.record('w', c.flags())
		f.fact(c.Fact)
	}
	f.section(6, len(inv.Untracked))
	for _, u := range inv.Untracked {
		f.record('u')
		f.fact(u)
	}
	f.section(7, len(inv.Ignored))
	for _, g := range inv.Ignored {
		f.record('g')
		f.fact(g)
	}
	f.section(8, len(inv.Admin))
	for _, a := range inv.Admin {
		f.record('a')
		f.fact(a)
	}
	return f.sum()
}

// framer writes a digest's framed records.
type framer struct {
	h hash.Hash
	w *bufio.Writer
}

// newFramer starts a digest: the version byte, and the mode's byte
// unless it is 0 (a registered tree's), so no two modes' digests are
// ever equal.
func newFramer(mode byte) *framer {
	h := sha256.New()
	f := &framer{h: h, w: bufio.NewWriter(h)}
	_ = f.w.WriteByte(InventoryVersion)
	if mode != 0 {
		_ = f.w.WriteByte(mode)
	}
	return f
}

func (f *framer) field(s string) {
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(s))) //nolint:gosec // a path or an id: far below 4 GiB
	_, _ = f.w.Write(n[:])
	_, _ = f.w.WriteString(s)
}

func (f *framer) num(n int64) { f.field(strconv.FormatInt(n, 10)) }

func (f *framer) flag(b bool) { f.field(strconv.FormatBool(b)) }

func (f *framer) section(no byte, count int) {
	_ = f.w.WriteByte(no)
	f.num(int64(count))
}

func (f *framer) record(kind byte, fields ...string) {
	_ = f.w.WriteByte(kind)
	for _, s := range fields {
		f.field(s)
	}
}

func (f *framer) ref(r BoundRef) { f.record('r', r.Name, r.Type, r.OID) }

func (f *framer) fact(p PathFact) {
	f.field(p.Path)
	f.field(p.Kind)
	f.flag(p.Exec)
	f.num(p.Size)
	f.field(p.SHA256)
	f.num(p.MtimeNS)
	f.field(p.BlockedAt)
}

func (f *framer) sum() string {
	_ = f.w.Flush()
	return hex.EncodeToString(f.h.Sum(nil))
}

// AtRiskAnything is whether removing the tree loses anything a person
// may want: a commit only it holds, a change to a tracked path, an
// untracked file, a change staged and not committed, a conflict, a
// personal file of its admin dir, or a ref
// that disappears beside its branch, or the branch at no commit. Ignored
// files never are.
func (inv *Inventory) AtRiskAnything() bool {
	return len(inv.AtRisk) > 0 || len(inv.Working) > 0 || len(inv.Untracked) > 0 || len(inv.Conflicts) > 0 || len(inv.Staged) > 0 ||
		len(inv.Admin) > 0 || len(inv.Refs) > 1 || inv.Branch.OID != "" && inv.Branch.Type != "commit"
}
