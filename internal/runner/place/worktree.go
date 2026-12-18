// A worktree per task: in a folder of worktree mode each task works in a
// worktree of its own, on a branch of its own, made from the base branch,
// in the runner's folder. Its record lies beside it, and whether its setup
// ran beside that. Git is the runner's own here (GitCall), hooks off.

package place

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// WorktreeFormat is the format of a worktree's record: one of another
// format is not this runner's to read.
const WorktreeFormat = 1

// WorktreeRecord is a worktree's record, <path>.json: what it was made
// for, from and on.
type WorktreeRecord struct {
	Format int `json:"format"`
	// ID is the worktree's id, the name of its folder: an opaque id the
	// runner is given (id.Valid), never made from a key.
	ID        string `json:"id"`
	Machine   string `json:"machine"`
	ProjectID string `json:"project_id"`
	Project   string `json:"project"`
	Task      string `json:"task,omitempty"` // the task's id, when the server said it
	Key       string `json:"key"`
	Branch    string `json:"branch"`
	// Base is the base branch's name (main); BaseRef what it is read from
	// (refs/remotes/origin/main; with no remote refs/heads/main), and
	// BaseCommit the commit the worktree was made from.
	Base       string `json:"base"`
	BaseRef    string `json:"base_ref"`
	BaseCommit string `json:"base_commit"`
	// BaseAhead is how far the local base branch it was cut from was ahead
	// of origin's then (W4): 0 when cut from origin's.
	BaseAhead int    `json:"base_ahead,omitempty"`
	Path      string `json:"path"`
	Repo      string `json:"repo"`           // the main checkout's root
	Sub       string `json:"sub,omitempty"`  // the subfolder the program starts in, with /
	Folder    string `json:"folder"`         // the identity of the folder it was made for
	Label     string `json:"label"`          // its path as a label
	Slot      int    `json:"slot"`           // QUADIT_SLOT, for its life
	Made      string `json:"made,omitempty"` // when, RFC 3339
	// Making is a worktree being made: written before its checkout, so a
	// half tree an earlier start left is told from one made.
	Making bool `json:"making,omitempty"`
	// Head is its branch's commit when its last run ended: what quadit
	// runner merge merges, and only while the branch still stands there
	// (C8c).
	Head string `json:"head,omitempty"`
}

// SetupState is whether a worktree's setup ran: <path>.setup.json.
type SetupState struct {
	State   string `json:"state"` // SetupDone or SetupFailed
	At      string `json:"at"`
	Seconds int    `json:"seconds"`
}

// The states of a worktree's setup.
const (
	SetupDone   = "done"
	SetupFailed = "failed"
)

// WorktreesDir is where the worktrees and their records lie.
func WorktreesDir(dir string) string { return filepath.Join(dir, "work") }

// WorktreePath is a worktree's folder, by the opaque id the caller gives
// it (id.Valid): stable, as a session hangs on it, whatever its task's or
// its project's key becomes, and of a form every system takes as a
// folder's name.
func WorktreePath(dir, worktree string) string {
	return filepath.Join(WorktreesDir(dir), worktree)
}

// RecordOf is the file of the record of the worktree at path, beside it.
func RecordOf(path string) string { return path + ".json" }

// SetupOf is the file that says whether the setup of the worktree at path
// ran, beside it.
func SetupOf(path string) string { return path + ".setup.json" }

// WorktreeLockKey is the lock key of a worktree (its runs, one at a time):
// never a folder's identity, so never a folder's lock.
func WorktreeLockKey(path string) string { return "worktree\x00" + path }

// RepoLockKey is the lock key of a repository (its worktrees made, found
// and removed, one at a time): never a folder's identity either.
func RepoLockKey(repo string) string { return "repository\x00" + repo }

// ValidBase is whether name is a branch name the runner takes as a base.
func ValidBase(name string) bool {
	return wire.BaseForm.MatchString(name) && !strings.Contains(name, "..") && !strings.Contains(name, "//") &&
		!strings.HasSuffix(name, "/") && !strings.HasSuffix(name, ".lock") && !strings.HasSuffix(name, ".") && !strings.Contains(name, "/.")
}

// BranchFor is a task's branch: quadit/<KEY>-<slug of its title>, the
// slug at most 40 letters.
func BranchFor(key, title string) string {
	var b strings.Builder
	dash := false
	for _, c := range strings.ToLower(title) {
		ok := c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
		switch {
		case ok:
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(c)
		default:
			dash = true
		}
		if b.Len() >= 40 {
			break
		}
	}
	slug := strings.Trim(b.String()[:min(b.Len(), 40)], "-")
	if slug == "" {
		return "quadit/" + key
	}
	return "quadit/" + key + "-" + slug
}

// OurBranch is whether branch is of the form BranchFor gives for key: a
// branch the server names is taken only so.
func OurBranch(key, branch string) bool {
	rest, ok := strings.CutPrefix(branch, "quadit/"+key)
	if !ok {
		return false
	}
	if rest == "" {
		return true
	}
	slug, ok := strings.CutPrefix(rest, "-")
	return ok && len(slug) <= 40 && regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`).MatchString(slug)
}

// ReadWorktree reads the record of the worktree at path.
func ReadWorktree(path string) (WorktreeRecord, error) {
	var w WorktreeRecord
	if err := system.ReadJSONFile(RecordOf(path), &w); err != nil {
		return w, err
	}
	if w.Format != WorktreeFormat {
		return w, fmt.Errorf("its record is of another version of Quadit (format %d)", w.Format)
	}
	if w.Path != path {
		return w, errors.New("its record names another path")
	}
	if w.ID != filepath.Base(path) {
		return w, errors.New("its record names another worktree")
	}
	return w, nil
}

// WorktreeRecords are the records of the worktrees in the runner's
// folder dir; what cannot be read is passed over.
func WorktreeRecords(dir string) []WorktreeRecord {
	var out []WorktreeRecord
	files, _ := os.ReadDir(WorktreesDir(dir))
	for _, f := range files {
		worktree, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || !id.Valid(worktree) {
			continue
		}
		if w, err := ReadWorktree(WorktreePath(dir, worktree)); err == nil {
			out = append(out, w)
		}
	}
	return out
}

// ReadSetupState is whether the worktree's setup ran.
func ReadSetupState(path string) SetupState {
	var st SetupState
	_ = system.ReadJSONFile(SetupOf(path), &st)
	return st
}

// Base is a worktree's base found: its name, the ref it is recorded as
// read from (origin's branch, with a remote), and its commit as ReadBase
// reads it: ahead is how far the local branch read in place of origin's
// is ahead of it.
type Base struct {
	Name, Ref, Commit string
	Ahead             int
}

// baseRead is a base as one look reads it (ReadBase): the ref chosen, its
// commit, and how far that local branch is ahead of origin's.
type baseRead struct {
	Ref, Commit string
	Ahead       int
}

// ReadBase reads a base recorded as ref now (W4): with a remote, the
// local branch of its name when it holds origin's (the same commit, or
// ahead of it), else origin's (the local branch behind, diverged, or
// missing). A base of a repository with no remote is its local branch
// already. Both refs are read to their commits once, and those commits
// alone are compared and given: every reading of a base goes through it,
// what a worktree is cut from, and what its branch is ahead of, behind,
// and merged into.
func ReadBase(ctx context.Context, g GitCall, ref string) (baseRead, error) {
	theirs, err := g.Line(ctx, "rev-parse", "--verify", "-q", ref+"^{commit}")
	if err != nil || theirs == "" {
		return baseRead{}, fmt.Errorf("its base %s cannot be read: %w", refWords(ref), cmp.Or(err, errors.New("no commit")))
	}
	read := baseRead{Ref: ref, Commit: theirs}
	name, ok := strings.CutPrefix(ref, "refs/remotes/origin/")
	if !ok {
		return read, nil
	}
	local := "refs/heads/" + name
	if ours, ok := g.lineOK(ctx, "rev-parse", "--verify", "-q", local+"^{commit}"); ok && (ours == theirs || g.OK(ctx, "merge-base", "--is-ancestor", theirs, ours)) {
		if n, ok := g.lineOK(ctx, "rev-list", "--count", theirs+".."+ours); ok {
			ahead, _ := strconv.Atoi(n)
			return baseRead{Ref: local, Commit: ours, Ahead: ahead}, nil
		}
	}
	return read, nil // the local branch behind, diverged, missing or not read
}

// HasOrigin is whether the repository has a remote named origin.
func HasOrigin(ctx context.Context, g GitCall) bool {
	return g.OK(ctx, "config", "--get", "remote.origin.url")
}

// refWords is a ref as a person reads it: origin/main, or main.
func refWords(ref string) string {
	return strings.TrimPrefix(strings.TrimPrefix(ref, "refs/remotes/"), "refs/heads/")
}

// FindBase finds the base (W4): the branch asked, else origin/HEAD, else
// origin/main or origin/master, else with no remote the branch the main
// checkout is on; its commit as ReadBase reads it.
func FindBase(ctx context.Context, g GitCall, asked string) (Base, error) {
	b, err := findBaseRef(ctx, g, asked)
	if err != nil {
		return b, err
	}
	read, err := ReadBase(ctx, g, b.Ref)
	if err != nil {
		return Base{}, err
	}
	b.Commit, b.Ahead = read.Commit, read.Ahead
	return b, nil
}

// findBaseRef is FindBase's branch, as recorded: origin's, with a remote.
func findBaseRef(ctx context.Context, g GitCall, asked string) (Base, error) {
	commitOf := func(ref string) (string, bool) {
		c, err := g.Line(ctx, "rev-parse", "--verify", "-q", ref+"^{commit}")
		return c, err == nil && c != ""
	}
	origin := HasOrigin(ctx, g)
	if asked != "" {
		if !ValidBase(asked) {
			return Base{}, fmt.Errorf("the base %q is not a branch name Quadit takes", asked)
		}
		for _, ref := range []string{"refs/remotes/origin/" + asked, "refs/heads/" + asked} {
			if strings.HasPrefix(ref, "refs/remotes/") && !origin {
				continue
			}
			if c, ok := commitOf(ref); ok {
				return Base{Name: asked, Ref: ref, Commit: c}, nil
			}
		}
		return Base{}, fmt.Errorf("the base %s is not a branch of the repository", asked)
	}
	if origin {
		names := []string{"main", "master"}
		if head, err := g.Line(ctx, "symbolic-ref", "-q", "refs/remotes/origin/HEAD"); err == nil {
			if name, ok := strings.CutPrefix(head, "refs/remotes/origin/"); ok && ValidBase(name) {
				names = append([]string{name}, names...)
			}
		}
		for _, name := range names {
			if c, ok := commitOf("refs/remotes/origin/" + name); ok {
				return Base{Name: name, Ref: "refs/remotes/origin/" + name, Commit: c}, nil
			}
		}
		return Base{}, errors.New("origin has no default branch here (origin/HEAD, origin/main or origin/master): quadit runner add with --base BRANCH chooses one")
	}
	head, err := g.Line(ctx, "symbolic-ref", "-q", "HEAD")
	name, ok := strings.CutPrefix(head, "refs/heads/")
	if err != nil || !ok || !ValidBase(name) {
		return Base{}, errors.New("the repository has no remote and its main checkout is on no branch: quadit runner add with --base BRANCH chooses one")
	}
	c, ok := commitOf(head)
	if !ok {
		return Base{}, fmt.Errorf("the branch %s has no commit", name)
	}
	return Base{Name: name, Ref: head, Commit: c}, nil
}

// fetchWithin bounds a fetch of the base.
const fetchWithin = time.Minute

// FetchBase fetches the base branch name of origin into its own
// remote-tracking branch, bounded, and nothing else: the repository's
// configured refspecs are not followed (--refmap=), nothing is pruned, no
// tag, submodule or FETCH_HEAD is written, no maintenance runs after.
func FetchBase(ctx context.Context, g GitCall, name string) error {
	if !ValidBase(name) {
		return fmt.Errorf("%q is not a branch name Quadit takes", name)
	}
	g.Network, g.Within = true, fetchWithin
	_, err := g.Run(ctx, "fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--no-prune", "--no-write-fetch-head", "--no-auto-maintenance",
		"--refmap=", "origin", "+refs/heads/"+name+":refs/remotes/origin/"+name)
	return err
}

// PushedNow is whether origin, asked now (ls-remote, bounded), has a
// branch that holds head: one whose remote-tracking branch here holds it
// and whose commit there is still that one, or one that has head in its
// history. No answer is not pushed; why is said.
func PushedNow(ctx context.Context, g GitCall, head string) (bool, string) {
	if !HasOrigin(ctx, g) {
		return false, "the repository has no remote"
	}
	cached, err := g.Run(ctx, "for-each-ref", "--contains", head, "--format=%(objectname) %(refname)", "refs/remotes/origin/")
	if err != nil {
		return false, GitWords(err)
	}
	asked := g
	asked.Network, asked.Within = true, fetchWithin
	out, err := asked.Run(ctx, "ls-remote", "--heads", "origin")
	if err != nil {
		return false, "origin could not be asked: " + GitWords(err)
	}
	there := map[string]string{} // a branch of origin → its commit there
	for line := range strings.Lines(string(out)) {
		if commit, ref, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok {
			if name, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
				there[name] = commit
			}
		}
	}
	for line := range strings.Lines(string(cached)) {
		commit, ref, _ := strings.Cut(strings.TrimSpace(line), " ")
		name := strings.TrimPrefix(ref, "refs/remotes/origin/")
		now, ok := there[name]
		if ok && (now == commit || g.OK(ctx, "merge-base", "--is-ancestor", head, now)) {
			return true, ""
		}
	}
	return false, "no branch of origin holds it now"
}

// urlSecrets are the user and password of a URL as git may say it.
var urlSecrets = regexp.MustCompile(`://[^/@\s]+@`)

// GitWords is a git error as a line a person reads: no credentials of a
// remote's URL in it.
func GitWords(err error) string {
	return wire.OneLine(urlSecrets.ReplaceAllString(err.Error(), "://…@"), 300)
}

// RealPath is path with its symlinks resolved, or path when it cannot be.
func RealPath(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	return filepath.Clean(path)
}

// commonDir is the git folder the repository at dir shares with its
// worktrees, resolved.
func commonDir(ctx context.Context, g GitCall) (string, error) {
	dir, err := g.Line(ctx, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(g.Dir, dir)
	}
	return RealPath(dir), nil
}

// IsWorktreeOf is whether path is the root of a worktree of the
// repository whose main checkout is repo.
func IsWorktreeOf(ctx context.Context, env []string, path, repo string) bool {
	if st, err := os.Lstat(filepath.Join(path, ".git")); err != nil || st.IsDir() {
		return false
	}
	g := GitCall{Dir: path, Env: env}
	top, err := g.Line(ctx, "rev-parse", "--show-toplevel")
	if err != nil || !SamePath(top, path) {
		return false
	}
	here, err := commonDir(ctx, g)
	there, err2 := commonDir(ctx, GitCall{Dir: repo, Env: env})
	return err == nil && err2 == nil && SamePath(here, there)
}

// BranchThere is whether the repository has the branch.
func BranchThere(ctx context.Context, g GitCall, branch string) bool {
	return g.OK(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+branch+"^{commit}")
}

// GitWorktree is a worktree as the repository has it (git worktree list
// --porcelain): its path, and the branch its HEAD is on ("" when on none).
type GitWorktree struct {
	Path, Branch string
}

// ListWorktrees are the repository's worktrees, its main checkout first.
func ListWorktrees(ctx context.Context, g GitCall) ([]GitWorktree, error) {
	out, err := g.Run(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var all []GitWorktree
	for line := range strings.Lines(string(out)) {
		line = strings.TrimRight(line, "\r\n")
		if path, ok := strings.CutPrefix(line, "worktree "); ok {
			all = append(all, GitWorktree{Path: path})
		} else if ref, ok := strings.CutPrefix(line, "branch "); ok && len(all) > 0 {
			all[len(all)-1].Branch = strings.TrimPrefix(ref, "refs/heads/")
		}
	}
	return all, nil
}

// SamePath is whether a and b are one path, their symlinks resolved as
// far as they are there: in one form whichever separator git printed (/
// on Windows too), without case on Windows, whose folders have none.
func SamePath(a, b string) bool {
	ra, rb := resolved(a), resolved(b)
	return ra == rb || runtime.GOOS == "windows" && strings.EqualFold(ra, rb)
}

// resolved is path with the symlinks of the longest part of it that is
// there resolved.
func resolved(path string) string {
	path = filepath.Clean(path)
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(resolved(parent), filepath.Base(path))
}

// ErrNotRegistered is a path the repository has no worktree at.
var ErrNotRegistered = errors.New("the repository has no worktree there")

// Registration is the repository's own worktree at path, which must be on
// branch, with branch checked out nowhere else: ErrNotRegistered when it
// has none there; an OffBranch when it has one there on another branch or
// none, or branch is checked out elsewhere too. What else a worktree at
// the path is, git alone says.
func Registration(ctx context.Context, g GitCall, path, branch string) error {
	all, err := ListWorktrees(ctx, g)
	if err != nil {
		return err
	}
	var at *GitWorktree
	for i, w := range all {
		switch {
		case SamePath(w.Path, path):
			at = &all[i]
		case w.Branch == branch:
			return OffBranch(fmt.Sprintf("its branch %s is checked out at %s too", branch, w.Path))
		}
	}
	switch {
	case at == nil:
		return ErrNotRegistered
	case at.Branch == "":
		return OffBranch("git has it on no branch (a detached HEAD), not on its branch " + branch)
	case at.Branch != branch:
		return OffBranch(fmt.Sprintf("git has it on the branch %s, not on its branch %s", at.Branch, branch))
	}
	return nil
}

// OffBranch is a worktree that is not as it was made: its HEAD off its
// branch, git doing something in it, or its branch checked out elsewhere
// too. It is kept, and nothing of it is reused or removed but by a person.
type OffBranch string

func (o OffBranch) Error() string { return string(o) }

// gitBusyFiles are what git leaves in a worktree's git folder while a
// rebase, merge, cherry-pick, revert, bisect or am goes on there.
var gitBusyFiles = []struct{ file, words string }{
	{"rebase-merge", "a rebase"}, {"rebase-apply", "a rebase or am"}, {"MERGE_HEAD", "a merge"},
	{"CHERRY_PICK_HEAD", "a cherry-pick"}, {"REVERT_HEAD", "a revert"}, {"BISECT_LOG", "a bisect"},
}

// GitBusy is what git is in the middle of in the worktree at g.dir ("":
// nothing). One whose files cannot be looked at is taken as busy.
func GitBusy(ctx context.Context, g GitCall) (string, error) {
	args := []string{"rev-parse"}
	for _, b := range gitBusyFiles {
		args = append(args, "--git-path", b.file)
	}
	out, err := g.Run(ctx, args...)
	if err != nil {
		return "", err
	}
	paths := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	if len(paths) != len(gitBusyFiles) {
		return "", errors.New("git did not say where its files are")
	}
	for i, p := range paths {
		if !filepath.IsAbs(p) {
			p = filepath.Join(g.Dir, p)
		}
		if _, err := os.Lstat(p); err == nil || !IsGone(err) {
			return gitBusyFiles[i].words + " is in progress in it", nil
		}
	}
	return "", nil
}

// FreeSlot is the smallest whole number from 1 no other worktree of the
// folder of identity has (W7).
func FreeSlot(dir, identity, path string) int {
	used := map[int]bool{}
	for _, w := range WorktreeRecords(dir) {
		if w.Folder == identity && w.Path != path {
			used[w.Slot] = true
		}
	}
	slot := 1
	for used[slot] {
		slot++
	}
	return slot
}

// ReadTree is what the worktree's branch holds against its base (W9):
// its commit, ahead and behind, merged, and pushed as of the last fetch;
// dirty is counted in the worktree at g.dir when inTree. What it read
// before an error is given with it: a base that cannot be read leaves
// ahead, behind and merged unknown.
func ReadTree(ctx context.Context, g GitCall, branch, baseRef string, inTree bool) (wire.Tree, baseRead, error) {
	var t wire.Tree
	head, err := g.Line(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+branch+"^{commit}")
	if err != nil {
		return t, baseRead{}, fmt.Errorf("its branch %s cannot be read: %w", branch, err)
	}
	t.Head = head
	remote, err := g.Line(ctx, "for-each-ref", "--count=1", "--contains", head, "--format=%(refname)", "refs/remotes/")
	t.Pushed = err == nil && remote != ""
	if inTree {
		out, err := g.Run(ctx, "status", "--porcelain", "-z", "--untracked-files=all", "--ignore-submodules=none")
		if err != nil {
			return t, baseRead{}, err
		}
		t.Dirty = len(statusEntries(out, ""))
	}
	b, err := ReadBase(ctx, g, baseRef)
	if err != nil {
		return t, b, err
	}
	counts, err := g.Line(ctx, "rev-list", "--left-right", "--count", b.Commit+"..."+head)
	if err != nil {
		return t, b, fmt.Errorf("its base %s cannot be read: %w", refWords(b.Ref), err)
	}
	if f := strings.Fields(counts); len(f) == 2 {
		t.Behind, _ = strconv.Atoi(f[0])
		t.Ahead, _ = strconv.Atoi(f[1])
	}
	t.Merged = head == b.Commit || g.OK(ctx, "merge-base", "--is-ancestor", head, b.Commit)
	return t, b, nil
}

// statusEntries are the paths `git status --porcelain -z` names, those of
// the status kind only when kind is given ("!!": ignored): a rename or
// copy names two paths, counted once.
func statusEntries(out []byte, kind string) []string {
	var paths []string
	fields := strings.Split(string(out), "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		if kind == "" || f[:2] == kind {
			paths = append(paths, f[3:])
		}
		if f[0] == 'R' || f[0] == 'C' {
			i++ // the path it came from
		}
	}
	return paths
}

// WorktreeLook is a look at a worktree: what its branch holds, and why it
// is kept whatever that is.
type WorktreeLook struct {
	Tree wire.Tree
	Gone bool // its folder is not there: what its branch holds is told
	// Off is why it is not as it was made (OffBranch): kept, and removed
	// only by a person's --discard.
	Off    string
	Unread error // what could not be read; tree has what could
	// Base is the base as the look read it (ReadBase): what is merged
	// into a local base ahead of origin's is on this computer only until
	// it is pushed.
	Base baseRead
	// Its size, and the files in it git ignores and their size, when sizes
	// were asked.
	Bytes, IgnoredBytes int64
	Ignored             int
}

// LookAt looks at a worktree: its folder (only a folder that is not there
// at all is gone; one that cannot be looked at is not read), the
// repository's own worktree at its path (registration), what git is in
// the middle of there, and what its branch holds; with sizes, its size
// and what git ignores there (never under a removal's locks: slow).
func LookAt(ctx context.Context, env []string, w WorktreeRecord, sizes bool) WorktreeLook {
	var l WorktreeLook
	_, err := os.Lstat(w.Path)
	switch {
	case IsGone(err):
		l.Gone = true
	case err != nil:
		l.Unread = err
		return l
	}
	g := GitCall{Dir: w.Repo, Env: env}
	err = Registration(ctx, g, w.Path, w.Branch)
	var off OffBranch
	switch {
	case errors.As(err, &off):
		l.Off = string(off)
	case errors.Is(err, ErrNotRegistered):
		if !l.Gone {
			l.Off = "git has no worktree of this repository at its path"
		}
	case err != nil:
		l.Unread = err
		return l
	}
	ours := !l.Gone && err == nil
	if ours && !IsWorktreeOf(ctx, env, w.Path, w.Repo) {
		l.Off, ours = "it is no worktree of the repository it was made from", false
	}
	in := GitCall{Dir: w.Path, Env: env}
	if ours {
		busy, err := GitBusy(ctx, in)
		if err != nil {
			l.Unread = err
			return l
		}
		l.Off = busy
	}
	switch {
	case BranchThere(ctx, g, w.Branch) && ours:
		l.Tree, l.Base, l.Unread = ReadTree(ctx, in, w.Branch, w.BaseRef, true)
	case BranchThere(ctx, g, w.Branch):
		l.Tree, l.Base, l.Unread = ReadTree(ctx, g, w.Branch, w.BaseRef, false)
	case l.Gone:
		l.Tree = wire.Tree{Merged: true} // nothing of it is left anywhere
	case l.Off == "":
		l.Off = "its branch " + w.Branch + " is gone"
	}
	if sizes && !l.Gone {
		until := time.Now().Add(10 * time.Second)
		_, l.Bytes = treeSize(w.Path, until)
		if ours {
			l.Ignored, l.IgnoredBytes = ignoredIn(ctx, in, until)
		}
	}
	return l
}

// Kept is why the look keeps the worktree, runs aside (keptNow): not as
// made, or not read, or what exists only there (W10); "": nothing.
func (l WorktreeLook) Kept() string {
	switch {
	case l.Unread != nil || l.Off != "" || l.Tree.Dirty > 0:
		return wire.KeptNotCommitted
	case !l.Tree.Merged && !l.Tree.Pushed:
		return wire.KeptNotPushed
	}
	return ""
}

// Words say what the look found, in words.
func (l WorktreeLook) Words() string {
	switch {
	case l.Unread != nil && l.Off != "":
		return l.Off + "; not all read: " + GitWords(l.Unread)
	case l.Unread != nil:
		return "not read: " + GitWords(l.Unread)
	case l.Off != "":
		return l.Off + ", " + KeptWords(l.Tree)
	}
	return KeptWords(l.Tree)
}

// KeptWords say a tree's state in words: what exists only there. Pushed
// is as of the last fetch.
func KeptWords(t wire.Tree) string {
	var parts []string
	if t.Dirty > 0 {
		parts = append(parts, Plural(t.Dirty, "file", "files")+" not committed")
	}
	if t.Ahead > 0 && !t.Merged {
		w := Plural(t.Ahead, "commit", "commits")
		if t.Pushed {
			parts = append(parts, w+", pushed as last fetched")
		} else {
			parts = append(parts, w+" not pushed")
		}
	}
	if len(parts) == 0 {
		if t.Merged {
			return "clean, in its base"
		}
		return "clean, pushed as last fetched"
	}
	return strings.Join(parts, ", ")
}

// IgnoredWords say what git ignores in a worktree, which goes with it.
func IgnoredWords(files int, bytes int64) string {
	return fmt.Sprintf("%s git ignores (%s)", Plural(files, "file", "files"), SizeWords(bytes))
}

// SizeWords say a size in bytes as a person reads it.
func SizeWords(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// Plural is n with the word one or many, as n calls for.
func Plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// ignoredIn counts the files git ignores in the worktree at g.dir, and
// their bytes, walked until until.
func ignoredIn(ctx context.Context, g GitCall, until time.Time) (files int, bytes int64) {
	out, err := g.Run(ctx, "status", "--porcelain", "-z", "--ignored=matching", "--untracked-files=normal", "--ignore-submodules=all")
	if err != nil {
		return 0, 0
	}
	for _, rel := range statusEntries(out, "!!") {
		n, b := treeSize(filepath.Join(g.Dir, filepath.FromSlash(strings.TrimSuffix(rel, "/"))), until)
		files, bytes = files+n, bytes+b
	}
	return files, bytes
}

// treeSize is the files under path (or path itself) and their bytes, its
// symlinks not followed, counted until until.
func treeSize(path string, until time.Time) (files int, bytes int64) {
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		switch {
		case time.Now().After(until):
			return filepath.SkipAll
		case err == nil && d.Type().IsRegular():
			if info, err := d.Info(); err == nil {
				files, bytes = files+1, bytes+info.Size()
			}
		}
		return nil // what cannot be read counts nothing
	})
	return files, bytes
}

// The bounds of .worktreeinclude: its own size, the paths its patterns
// match, and what it copies in all, files and bytes (a node_modules of a
// few hundred megabytes fits; a runaway pattern does not run away). What
// is past them is left out, and said.
const (
	maxIncludeFile  = 64 << 10
	maxIncludePaths = 1000
	MaxIncludeFiles = 10_000
	maxIncludeBytes = 1 << 30
)

// Included is what .worktreeinclude copied, and what it left out, why.
type Included struct {
	Copied  int
	Bytes   int64
	LeftOut []string
}

// includeEntry is a file or symlink .worktreeinclude names, relative to
// the repository's root, with /.
type includeEntry struct {
	rel  string
	info fs.FileInfo
}

// CopyIncluded copies into the worktree what the main checkout's
// .worktreeinclude names (W6): globs relative to the repository's root;
// only files git ignores in the main checkout and in the worktree too (one
// git would see in the worktree, where the agent commits what it sees, is
// not copied); both trees opened as roots (os.Root), so no path leaves
// either, whatever symlink lies on the way, and nothing is taken through a
// symlinked folder; a symlink made again only when it points, relatively,
// inside; each file opened without waiting (a pipe is no file), checked
// to be the very file looked at, and copied whole or not at all, never
// over what the worktree has already; bounded (most files, at most
// MaxIncludeFiles; maxIncludeBytes), and stopped once ctx ends.
func CopyIncluded(ctx context.Context, env []string, repo, worktree string, most int) (Included, error) {
	var res Included
	src, err := os.OpenRoot(repo)
	if err != nil {
		return res, err
	}
	defer func() { _ = src.Close() }()
	raw, err := readInclude(src)
	if raw == nil || err != nil {
		return res, err
	}
	dst, err := os.OpenRoot(worktree)
	if err != nil {
		return res, err
	}
	defer func() { _ = dst.Close() }()
	var tops []string
	seen := map[string]bool{}
	for line := range strings.Lines(string(raw)) {
		pat := strings.TrimSpace(line)
		if pat == "" || strings.HasPrefix(pat, "#") {
			continue
		}
		pat = strings.TrimPrefix(filepath.ToSlash(pat), "/")
		if !utf8.ValidString(pat) || filepath.IsAbs(pat) || filepath.VolumeName(pat) != "" || slices.Contains(strings.Split(pat, "/"), "..") {
			res.LeftOut = append(res.LeftOut, wire.OneLine(pat, 80)+" (outside the checkout)")
			continue
		}
		matches, err := fs.Glob(src.FS(), pat)
		if err != nil {
			res.LeftOut = append(res.LeftOut, wire.OneLine(pat, 80)+" (not a pattern)")
			continue
		}
		for _, m := range matches {
			if m != "." && m != ".git" && !strings.HasPrefix(m, ".git/") && !seen[m] && len(tops) < maxIncludePaths {
				seen[m] = true
				tops = append(tops, m)
			}
		}
	}
	slices.Sort(tops)
	files, links, past, err := includeEntries(ctx, src, tops, most)
	if err != nil {
		return res, err
	}
	rels := make([]string, 0, len(files)+len(links))
	for _, e := range slices.Concat(files, links) {
		rels = append(rels, e.rel)
	}
	inMain, err := ignoredOf(ctx, GitCall{Dir: repo, Env: env}, rels)
	if err != nil {
		return res, err
	}
	inTree, err := ignoredOf(ctx, GitCall{Dir: worktree, Env: env}, rels)
	if err != nil {
		return res, err
	}
	var unread, outside int
	var notIgnored, seenThere []string
	for _, e := range slices.Concat(files, links) {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		switch {
		case !inMain[e.rel]:
			notIgnored = append(notIgnored, e.rel)
		case !inTree[e.rel]:
			seenThere = append(seenThere, e.rel)
		case e.info.Mode()&fs.ModeSymlink != 0:
			switch made, err := linkIn(src, dst, e.rel); {
			case errors.Is(err, errLinkOutside):
				outside++
			case made:
				res.Copied++
			}
		case res.Bytes+e.info.Size() > maxIncludeBytes:
			past++
		default:
			n, err := copyFileIn(ctx, src, dst, e)
			switch {
			case ctx.Err() != nil:
				return res, ctx.Err()
			case err == nil:
				res.Copied, res.Bytes = res.Copied+1, res.Bytes+n
			case !errors.Is(err, fs.ErrExist):
				unread++
			}
		}
	}
	if len(notIgnored) > 0 {
		res.LeftOut = append(res.LeftOut, fewPaths(notIgnored)+" (not ignored by git)")
	}
	if len(seenThere) > 0 {
		res.LeftOut = append(res.LeftOut, fewPaths(seenThere)+" (git would see it in the worktree)")
	}
	if outside > 0 {
		res.LeftOut = append(res.LeftOut, Plural(outside, "symlink", "symlinks")+" pointing outside")
	}
	if unread > 0 {
		res.LeftOut = append(res.LeftOut, Plural(unread, "file", "files")+" that changed or could not be copied")
	}
	if past > 0 {
		res.LeftOut = append(res.LeftOut, fmt.Sprintf("%s past the bounds (%d files, %s in all)", Plural(past, "file", "files"), most, SizeWords(maxIncludeBytes)))
	}
	return res, nil
}

// fewPaths names the first five paths, and how many more.
func fewPaths(paths []string) string {
	words := strings.Join(paths[:min(len(paths), 5)], ", ")
	if len(paths) > 5 {
		words += fmt.Sprintf(" and %d more", len(paths)-5)
	}
	return words
}

// readInclude reads .worktreeinclude from the root of the main checkout:
// nil when there is none.
func readInclude(src *os.Root) ([]byte, error) {
	st, err := src.Lstat(".worktreeinclude")
	if IsGone(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxIncludeFile {
		return nil, errors.New(".worktreeinclude is not a file of at most 64 KiB")
	}
	f, err := src.OpenFile(".worktreeinclude", os.O_RDONLY|system.OpenNoWait, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if now, err := f.Stat(); err != nil || !os.SameFile(now, st) {
		return nil, errors.New(".worktreeinclude changed while it was read")
	}
	return io.ReadAll(io.LimitReader(f, maxIncludeFile))
}

// includeEntries are the files and symlinks under the paths tops of src,
// in order, at most most files; past counts those left out by that bound.
// A path under a symlinked folder is passed over.
func includeEntries(ctx context.Context, src *os.Root, tops []string, most int) (files, links []includeEntry, past int, err error) {
	for _, top := range tops {
		if throughLink(src, top) {
			continue
		}
		if st, err := src.Lstat(top); err == nil && st.Mode()&fs.ModeSymlink != 0 {
			links = append(links, includeEntry{top, st})
			continue
		}
		werr := fs.WalkDir(src.FS(), top, func(p string, d fs.DirEntry, walkErr error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if walkErr == nil && !d.IsDir() { // what cannot be read is not copied
				files, links, past = takeEntry(src, p, most, files, links, past)
			}
			return nil
		})
		if werr != nil {
			return nil, nil, 0, werr
		}
	}
	return files, links, past, nil
}

// takeEntry takes the entry p of src among files or links, or counts it
// past the bound most; what cannot be looked at, or is neither, is left.
func takeEntry(src *os.Root, p string, most int, files, links []includeEntry, past int) ([]includeEntry, []includeEntry, int) {
	info, err := src.Lstat(p)
	switch {
	case err != nil:
	case info.Mode()&fs.ModeSymlink != 0:
		links = append(links, includeEntry{p, info})
	case !info.Mode().IsRegular():
	case len(files) >= most:
		past++
	default:
		files = append(files, includeEntry{p, info})
	}
	return files, links, past
}

// throughLink is whether a path is reached through a symlinked folder,
// or cannot be told: a symlink itself is made again (linkIn), never
// followed.
func throughLink(src *os.Root, rel string) bool {
	parts := strings.Split(rel, "/")
	for i := range parts[:len(parts)-1] {
		st, err := src.Lstat(strings.Join(parts[:i+1], "/"))
		if err != nil || st.Mode()&fs.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// ignoredOf is which of rels git ignores in the checkout at g.dir, asked
// of git at once, paths with NUL between them.
func ignoredOf(ctx context.Context, g GitCall, rels []string) (map[string]bool, error) {
	ignored := map[string]bool{}
	if len(rels) == 0 {
		return ignored, nil
	}
	g.stdin = []byte(strings.Join(rels, "\x00") + "\x00")
	out, err := g.Run(ctx, "check-ignore", "-z", "--stdin")
	var ge *gitError
	if err != nil && (!errors.As(err, &ge) || strings.TrimSpace(ge.said) != "") {
		return nil, err // 1 with nothing said is none ignored
	}
	for p := range strings.SplitSeq(string(out), "\x00") {
		if p != "" {
			ignored[p] = true
		}
	}
	return ignored, nil
}

// errLinkOutside is a symlink that points outside its tree.
var errLinkOutside = errors.New("it points outside")

// linkIn makes the symlink rel of src again in dst, when it points,
// relatively, inside; one dst has there already stays. It says whether it
// made it.
func linkIn(src, dst *os.Root, rel string) (bool, error) {
	target, err := src.Readlink(rel)
	if err != nil {
		return false, err
	}
	if filepath.IsAbs(target) || filepath.VolumeName(target) != "" || !filepath.IsLocal(filepath.Join(filepath.Dir(rel), target)) {
		return false, errLinkOutside
	}
	if _, err := dst.Lstat(rel); !IsGone(err) {
		return false, err
	}
	if dir := filepath.Dir(rel); dir != "." {
		if err := dst.MkdirAll(dir, 0o755); err != nil {
			return false, err
		}
	}
	return dst.Symlink(target, rel) == nil, nil
}

// copyFileIn copies the file e of src into dst, whole or not at all:
// opened without waiting and checked to be the regular file looked at,
// written beside under a name of its own, then given its own;
// fs.ErrExist when dst has something there already, which stays.
func copyFileIn(ctx context.Context, src, dst *os.Root, e includeEntry) (int64, error) {
	in, err := src.OpenFile(e.rel, os.O_RDONLY|system.OpenNoWait, 0)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	if st, err := in.Stat(); err != nil || !st.Mode().IsRegular() || !os.SameFile(st, e.info) {
		return 0, errors.New("it changed while it was copied")
	}
	if dir := filepath.Dir(e.rel); dir != "." {
		if err := dst.MkdirAll(dir, 0o755); err != nil {
			return 0, err
		}
	}
	if _, err := dst.Lstat(e.rel); !IsGone(err) {
		return 0, cmp.Or(err, fs.ErrExist)
	}
	part := e.rel + ".quadit-copy"
	_ = dst.Remove(part) // one an earlier start left
	out, err := dst.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, e.info.Mode().Perm())
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, ctxReader{ctx, in})
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		if _, lerr := dst.Lstat(e.rel); !IsGone(lerr) {
			err = cmp.Or(lerr, fs.ErrExist)
		}
	}
	if err == nil {
		err = dst.Rename(part, e.rel)
	}
	if err != nil {
		_ = dst.Remove(part)
		return 0, err
	}
	return n, nil
}

// ctxReader reads r until ctx ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// HomeLabel is path as a label: the home folder written ~.
func HomeLabel(home, path string) string {
	if home != "" {
		if rel, err := filepath.Rel(home, path); err == nil && filepath.IsLocal(rel) {
			return filepath.Join("~", rel)
		}
		if filepath.Clean(path) == filepath.Clean(home) {
			return "~"
		}
	}
	return path
}

// ShortCommit is a commit's first seven letters.
func ShortCommit(c string) string { return c[:min(len(c), 7)] }

// RepoFolder is a folder's git repository, as a folder of worktree mode
// needs it: the root of the checkout it is in, its subfolder there (with
// /; "": the root), and the git folder the repository's worktrees share.
// Committed is whether the subfolder is a folder of HEAD's commit: one
// git ignores, or not committed yet, is in no worktree made from it.
type RepoFolder struct {
	Root, Sub, Common string
	Committed         bool
}

// ErrNoRepository is a folder in no git repository that has a commit: it
// works in place.
var ErrNoRepository = errors.New("it is in no git repository with a commit")

// FolderRepo is the git repository the folder is in, with git as the
// runner runs it: ErrNoRepository only when git says it is in none, or
// its HEAD has no commit; any other failure (git's time, a repository git
// refuses as another's, a broken HEAD) is an error with git's words.
func FolderRepo(ctx context.Context, folder string) (RepoFolder, error) {
	env := os.Environ()
	g := GitCall{Dir: folder, Env: env}
	top, err := g.Line(ctx, "rev-parse", "--show-toplevel")
	var ge *gitError
	switch {
	case errors.As(err, &ge) && strings.Contains(ge.said, "not a git repository"):
		return RepoFolder{}, ErrNoRepository
	case err != nil:
		return RepoFolder{}, err
	case top == "":
		return RepoFolder{}, errors.New("git says no checkout for it (a bare repository?)")
	}
	root := RealPath(top)
	g.Dir = root
	if _, err := g.Run(ctx, "rev-parse", "--verify", "-q", "HEAD^{commit}"); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &ge) && strings.TrimSpace(ge.said) == "" && errors.As(err, &exit) && exit.ExitCode() == 1 {
			return RepoFolder{}, ErrNoRepository // no commit yet: git says nothing
		}
		return RepoFolder{}, err
	}
	common, err := commonDir(ctx, g)
	if err != nil {
		return RepoFolder{}, err
	}
	sub, err := filepath.Rel(root, RealPath(folder))
	if err != nil || !filepath.IsLocal(sub) && sub != "." {
		return RepoFolder{}, fmt.Errorf("%s is not inside its repository's checkout %s", folder, root)
	}
	if sub == "." {
		return RepoFolder{Root: root, Common: common, Committed: true}, nil
	}
	sub = filepath.ToSlash(sub)
	out, err := g.Run(ctx, "--literal-pathspecs", "ls-tree", "-z", "HEAD", "--", sub)
	if err != nil {
		return RepoFolder{}, err
	}
	committed := false
	for entry := range strings.SplitSeq(string(out), "\x00") {
		meta, path, _ := strings.Cut(entry, "\t")
		committed = committed || path == sub && strings.Contains(meta, " tree ")
	}
	return RepoFolder{Root: root, Sub: sub, Common: common, Committed: committed}, nil
}

// CheckBase says whether base is a branch the repository at root has, as
// a base of its worktrees: on origin, or its own.
func CheckBase(ctx context.Context, root, name string) error {
	_, err := FindBase(ctx, GitCall{Dir: root, Env: os.Environ()}, name)
	return err
}

// WithinRoot is whether path, cleaned, is root or lies inside it.
func WithinRoot(root, path string) bool {
	rel, err := filepath.Rel(root, filepath.Clean(path))
	return err == nil && filepath.IsLocal(rel)
}
