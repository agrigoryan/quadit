// A worktree per task: in a folder of worktree mode each task works in a
// worktree of its own, on a branch of its own, made from the base branch,
// in the runner's folder. Its record lies beside it, and whether its setup
// ran beside that. Git is the runner's own here (gitCall), hooks off.

package runner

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
)

// worktreeFormat is the format of a worktree's record: one of another
// format is not this runner's to read.
const worktreeFormat = 1

// worktreeRecord is a worktree's record, <path>.json: what it was made
// for, from and on.
type worktreeRecord struct {
	Format    int    `json:"format"`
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

// setupState is whether a worktree's setup ran: <path>.setup.json.
type setupState struct {
	State   string `json:"state"` // setupDone or setupFailed
	At      string `json:"at"`
	Seconds int    `json:"seconds"`
}

const (
	setupDone   = "done"
	setupFailed = "failed"
)

// worktreesDir is where the worktrees and their records lie.
func worktreesDir(dir string) string { return filepath.Join(dir, "worktrees") }

// worktreePath is a task's worktree: stable, as a session hangs on it.
func worktreePath(dir, project, key string) string {
	return filepath.Join(worktreesDir(dir), project, key)
}

func recordOf(path string) string { return path + ".json" }
func setupOf(path string) string  { return path + ".setup.json" }

// The lock keys of a worktree (its runs, one at a time) and of a
// repository (its worktrees made, found and removed, one at a time):
// never a folder's identity, so neither is ever a folder's lock.
func worktreeLockKey(path string) string { return "worktree\x00" + path }
func repoLockKey(repo string) string     { return "repository\x00" + repo }

// The forms a project key, a task key, a branch of Quadit's and a base
// must have to be used in a path, a branch or the prompt.
var (
	projectKeyForm = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)
	taskKeyForm    = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}-[1-9][0-9]{0,9}$`)
	baseForm       = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/-]{0,199}$`)
)

// deviceName is whether a project key is a name Windows keeps for a
// device (CON, PRN, AUX, NUL, COM0-9, LPT0-9), which no folder may have:
// a task key (CON-1) is none.
func deviceName(key string) bool {
	switch key {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	return len(key) == 4 && (strings.HasPrefix(key, "COM") || strings.HasPrefix(key, "LPT")) && key[3] >= '0' && key[3] <= '9'
}

// validBase is whether name is a branch name the runner takes as a base.
func validBase(name string) bool {
	return baseForm.MatchString(name) && !strings.Contains(name, "..") && !strings.Contains(name, "//") &&
		!strings.HasSuffix(name, "/") && !strings.HasSuffix(name, ".lock") && !strings.HasSuffix(name, ".") && !strings.Contains(name, "/.")
}

// branchFor is a task's branch: quadit/<KEY>-<slug of its title>, the
// slug at most 40 letters.
func branchFor(key, title string) string {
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

// ourBranch is whether branch is of the form branchFor gives for key: a
// branch the server names is taken only so.
func ourBranch(key, branch string) bool {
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

// readWorktree reads the record of the worktree at path.
func readWorktree(path string) (worktreeRecord, error) {
	var w worktreeRecord
	if err := readJSONFile(recordOf(path), &w); err != nil {
		return w, err
	}
	if w.Format != worktreeFormat {
		return w, fmt.Errorf("its record is of another version of Quadit (format %d)", w.Format)
	}
	if w.Path != path {
		return w, errors.New("its record names another path")
	}
	return w, nil
}

// worktreeRecords are the records of the worktrees in the runner's
// folder dir; what cannot be read is passed over.
func worktreeRecords(dir string) []worktreeRecord {
	var out []worktreeRecord
	projects, _ := os.ReadDir(worktreesDir(dir))
	for _, p := range projects {
		if !p.IsDir() || !projectKeyForm.MatchString(p.Name()) {
			continue
		}
		files, _ := os.ReadDir(filepath.Join(worktreesDir(dir), p.Name()))
		for _, f := range files {
			key, ok := strings.CutSuffix(f.Name(), ".json")
			if !ok || !taskKeyForm.MatchString(key) {
				continue
			}
			if w, err := readWorktree(worktreePath(dir, p.Name(), key)); err == nil {
				out = append(out, w)
			}
		}
	}
	return out
}

// readSetupState is whether the worktree's setup ran.
func readSetupState(path string) setupState {
	var st setupState
	_ = readJSONFile(setupOf(path), &st)
	return st
}

// base is a worktree's base found: its name, the ref it is recorded as
// read from (origin's branch, with a remote), and its commit as readBase
// reads it: ahead is how far the local branch read in place of origin's
// is ahead of it.
type base struct {
	name, ref, commit string
	ahead             int
}

// baseRead is a base as one look reads it (readBase): the ref chosen, its
// commit, and how far that local branch is ahead of origin's.
type baseRead struct {
	ref, commit string
	ahead       int
}

// readBase reads a base recorded as ref now (W4): with a remote, the
// local branch of its name when it holds origin's (the same commit, or
// ahead of it), else origin's (the local branch behind, diverged, or
// missing). A base of a repository with no remote is its local branch
// already. Both refs are read to their commits once, and those commits
// alone are compared and given: every reading of a base goes through it,
// what a worktree is cut from, and what its branch is ahead of, behind,
// and merged into.
func readBase(ctx context.Context, g gitCall, ref string) (baseRead, error) {
	theirs, err := g.line(ctx, "rev-parse", "--verify", "-q", ref+"^{commit}")
	if err != nil || theirs == "" {
		return baseRead{}, fmt.Errorf("its base %s cannot be read: %w", refWords(ref), cmp.Or(err, errors.New("no commit")))
	}
	read := baseRead{ref: ref, commit: theirs}
	name, ok := strings.CutPrefix(ref, "refs/remotes/origin/")
	if !ok {
		return read, nil
	}
	local := "refs/heads/" + name
	if ours, ok := g.lineOK(ctx, "rev-parse", "--verify", "-q", local+"^{commit}"); ok && (ours == theirs || g.ok(ctx, "merge-base", "--is-ancestor", theirs, ours)) {
		if n, ok := g.lineOK(ctx, "rev-list", "--count", theirs+".."+ours); ok {
			ahead, _ := strconv.Atoi(n)
			return baseRead{ref: local, commit: ours, ahead: ahead}, nil
		}
	}
	return read, nil // the local branch behind, diverged, missing or not read
}

// hasOrigin is whether the repository has a remote named origin.
func hasOrigin(ctx context.Context, g gitCall) bool {
	return g.ok(ctx, "config", "--get", "remote.origin.url")
}

// refWords is a ref as a person reads it: origin/main, or main.
func refWords(ref string) string {
	return strings.TrimPrefix(strings.TrimPrefix(ref, "refs/remotes/"), "refs/heads/")
}

// findBase finds the base (W4): the branch asked, else origin/HEAD, else
// origin/main or origin/master, else with no remote the branch the main
// checkout is on; its commit as readBase reads it.
func findBase(ctx context.Context, g gitCall, asked string) (base, error) {
	b, err := findBaseRef(ctx, g, asked)
	if err != nil {
		return b, err
	}
	read, err := readBase(ctx, g, b.ref)
	if err != nil {
		return base{}, err
	}
	b.commit, b.ahead = read.commit, read.ahead
	return b, nil
}

// findBaseRef is findBase's branch, as recorded: origin's, with a remote.
func findBaseRef(ctx context.Context, g gitCall, asked string) (base, error) {
	commitOf := func(ref string) (string, bool) {
		c, err := g.line(ctx, "rev-parse", "--verify", "-q", ref+"^{commit}")
		return c, err == nil && c != ""
	}
	origin := hasOrigin(ctx, g)
	if asked != "" {
		if !validBase(asked) {
			return base{}, fmt.Errorf("the base %q is not a branch name Quadit takes", asked)
		}
		for _, ref := range []string{"refs/remotes/origin/" + asked, "refs/heads/" + asked} {
			if strings.HasPrefix(ref, "refs/remotes/") && !origin {
				continue
			}
			if c, ok := commitOf(ref); ok {
				return base{name: asked, ref: ref, commit: c}, nil
			}
		}
		return base{}, fmt.Errorf("the base %s is not a branch of the repository", asked)
	}
	if origin {
		names := []string{"main", "master"}
		if head, err := g.line(ctx, "symbolic-ref", "-q", "refs/remotes/origin/HEAD"); err == nil {
			if name, ok := strings.CutPrefix(head, "refs/remotes/origin/"); ok && validBase(name) {
				names = append([]string{name}, names...)
			}
		}
		for _, name := range names {
			if c, ok := commitOf("refs/remotes/origin/" + name); ok {
				return base{name: name, ref: "refs/remotes/origin/" + name, commit: c}, nil
			}
		}
		return base{}, errors.New("origin has no default branch here (origin/HEAD, origin/main or origin/master): quadit runner add with --base BRANCH chooses one")
	}
	head, err := g.line(ctx, "symbolic-ref", "-q", "HEAD")
	name, ok := strings.CutPrefix(head, "refs/heads/")
	if err != nil || !ok || !validBase(name) {
		return base{}, errors.New("the repository has no remote and its main checkout is on no branch: quadit runner add with --base BRANCH chooses one")
	}
	c, ok := commitOf(head)
	if !ok {
		return base{}, fmt.Errorf("the branch %s has no commit", name)
	}
	return base{name: name, ref: head, commit: c}, nil
}

// fetchWithin bounds a fetch of the base.
const fetchWithin = time.Minute

// fetchBase fetches the base branch name of origin into its own
// remote-tracking branch, bounded, and nothing else: the repository's
// configured refspecs are not followed (--refmap=), nothing is pruned, no
// tag, submodule or FETCH_HEAD is written, no maintenance runs after.
func fetchBase(ctx context.Context, g gitCall, name string) error {
	if !validBase(name) {
		return fmt.Errorf("%q is not a branch name Quadit takes", name)
	}
	g.network, g.within = true, fetchWithin
	_, err := g.run(ctx, "fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--no-prune", "--no-write-fetch-head", "--no-auto-maintenance",
		"--refmap=", "origin", "+refs/heads/"+name+":refs/remotes/origin/"+name)
	return err
}

// pushedNow is whether origin, asked now (ls-remote, bounded), has a
// branch that holds head: one whose remote-tracking branch here holds it
// and whose commit there is still that one, or one that has head in its
// history. No answer is not pushed; why is said.
func pushedNow(ctx context.Context, g gitCall, head string) (bool, string) {
	if !hasOrigin(ctx, g) {
		return false, "the repository has no remote"
	}
	cached, err := g.run(ctx, "for-each-ref", "--contains", head, "--format=%(objectname) %(refname)", "refs/remotes/origin/")
	if err != nil {
		return false, gitWords(err)
	}
	asked := g
	asked.network, asked.within = true, fetchWithin
	out, err := asked.run(ctx, "ls-remote", "--heads", "origin")
	if err != nil {
		return false, "origin could not be asked: " + gitWords(err)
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
		if ok && (now == commit || g.ok(ctx, "merge-base", "--is-ancestor", head, now)) {
			return true, ""
		}
	}
	return false, "no branch of origin holds it now"
}

// urlSecrets are the user and password of a URL as git may say it.
var urlSecrets = regexp.MustCompile(`://[^/@\s]+@`)

// gitWords is a git error as a line a person reads: no credentials of a
// remote's URL in it.
func gitWords(err error) string {
	return oneLine(urlSecrets.ReplaceAllString(err.Error(), "://…@"), 300)
}

// realPath is path with its symlinks resolved, or path when it cannot be.
func realPath(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	return filepath.Clean(path)
}

// commonDir is the git folder the repository at dir shares with its
// worktrees, resolved.
func commonDir(ctx context.Context, g gitCall) (string, error) {
	dir, err := g.line(ctx, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(g.dir, dir)
	}
	return realPath(dir), nil
}

// isWorktreeOf is whether path is the root of a worktree of the
// repository whose main checkout is repo.
func isWorktreeOf(ctx context.Context, env []string, path, repo string) bool {
	if st, err := os.Lstat(filepath.Join(path, ".git")); err != nil || st.IsDir() {
		return false
	}
	g := gitCall{dir: path, env: env}
	top, err := g.line(ctx, "rev-parse", "--show-toplevel")
	if err != nil || !samePath(top, path) {
		return false
	}
	here, err := commonDir(ctx, g)
	there, err2 := commonDir(ctx, gitCall{dir: repo, env: env})
	return err == nil && err2 == nil && samePath(here, there)
}

// branchThere is whether the repository has the branch.
func branchThere(ctx context.Context, g gitCall, branch string) bool {
	return g.ok(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+branch+"^{commit}")
}

// gitWorktree is a worktree as the repository has it (git worktree list
// --porcelain): its path, and the branch its HEAD is on ("" when on none).
type gitWorktree struct {
	path, branch string
}

// listWorktrees are the repository's worktrees, its main checkout first.
func listWorktrees(ctx context.Context, g gitCall) ([]gitWorktree, error) {
	out, err := g.run(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var all []gitWorktree
	for line := range strings.Lines(string(out)) {
		line = strings.TrimRight(line, "\r\n")
		if path, ok := strings.CutPrefix(line, "worktree "); ok {
			all = append(all, gitWorktree{path: path})
		} else if ref, ok := strings.CutPrefix(line, "branch "); ok && len(all) > 0 {
			all[len(all)-1].branch = strings.TrimPrefix(ref, "refs/heads/")
		}
	}
	return all, nil
}

// samePath is whether a and b are one path, their symlinks resolved as
// far as they are there: in one form whichever separator git printed (/
// on Windows too), without case on Windows, whose folders have none.
func samePath(a, b string) bool {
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

// errNotRegistered is a path the repository has no worktree at.
var errNotRegistered = errors.New("the repository has no worktree there")

// registration is the repository's own worktree at path, which must be on
// branch, with branch checked out nowhere else: errNotRegistered when it
// has none there; an offBranch when it has one there on another branch or
// none, or branch is checked out elsewhere too. What else a worktree at
// the path is, git alone says.
func registration(ctx context.Context, g gitCall, path, branch string) error {
	all, err := listWorktrees(ctx, g)
	if err != nil {
		return err
	}
	var at *gitWorktree
	for i, w := range all {
		switch {
		case samePath(w.path, path):
			at = &all[i]
		case w.branch == branch:
			return offBranch(fmt.Sprintf("its branch %s is checked out at %s too", branch, w.path))
		}
	}
	switch {
	case at == nil:
		return errNotRegistered
	case at.branch == "":
		return offBranch("git has it on no branch (a detached HEAD), not on its branch " + branch)
	case at.branch != branch:
		return offBranch(fmt.Sprintf("git has it on the branch %s, not on its branch %s", at.branch, branch))
	}
	return nil
}

// offBranch is a worktree that is not as it was made: its HEAD off its
// branch, git doing something in it, or its branch checked out elsewhere
// too. It is kept, and nothing of it is reused or removed but by a person.
type offBranch string

func (o offBranch) Error() string { return string(o) }

// gitBusyFiles are what git leaves in a worktree's git folder while a
// rebase, merge, cherry-pick, revert, bisect or am goes on there.
var gitBusyFiles = []struct{ file, words string }{
	{"rebase-merge", "a rebase"}, {"rebase-apply", "a rebase or am"}, {"MERGE_HEAD", "a merge"},
	{"CHERRY_PICK_HEAD", "a cherry-pick"}, {"REVERT_HEAD", "a revert"}, {"BISECT_LOG", "a bisect"},
}

// gitBusy is what git is in the middle of in the worktree at g.dir ("":
// nothing). One whose files cannot be looked at is taken as busy.
func gitBusy(ctx context.Context, g gitCall) (string, error) {
	args := []string{"rev-parse"}
	for _, b := range gitBusyFiles {
		args = append(args, "--git-path", b.file)
	}
	out, err := g.run(ctx, args...)
	if err != nil {
		return "", err
	}
	paths := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	if len(paths) != len(gitBusyFiles) {
		return "", errors.New("git did not say where its files are")
	}
	for i, p := range paths {
		if !filepath.IsAbs(p) {
			p = filepath.Join(g.dir, p)
		}
		if _, err := os.Lstat(p); err == nil || !isGone(err) {
			return gitBusyFiles[i].words + " is in progress in it", nil
		}
	}
	return "", nil
}

// freeSlot is the smallest whole number from 1 no other worktree of the
// folder of identity has (W7).
func freeSlot(dir, identity, path string) int {
	used := map[int]bool{}
	for _, w := range worktreeRecords(dir) {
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

// readTree is what the worktree's branch holds against its base (W9):
// its commit, ahead and behind, merged, and pushed as of the last fetch;
// dirty is counted in the worktree at g.dir when inTree. What it read
// before an error is given with it: a base that cannot be read leaves
// ahead, behind and merged unknown.
func readTree(ctx context.Context, g gitCall, branch, baseRef string, inTree bool) (Tree, baseRead, error) {
	var t Tree
	head, err := g.line(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+branch+"^{commit}")
	if err != nil {
		return t, baseRead{}, fmt.Errorf("its branch %s cannot be read: %w", branch, err)
	}
	t.Head = head
	remote, err := g.line(ctx, "for-each-ref", "--count=1", "--contains", head, "--format=%(refname)", "refs/remotes/")
	t.Pushed = err == nil && remote != ""
	if inTree {
		out, err := g.run(ctx, "status", "--porcelain", "-z", "--untracked-files=all", "--ignore-submodules=none")
		if err != nil {
			return t, baseRead{}, err
		}
		t.Dirty = len(statusEntries(out, ""))
	}
	b, err := readBase(ctx, g, baseRef)
	if err != nil {
		return t, b, err
	}
	counts, err := g.line(ctx, "rev-list", "--left-right", "--count", b.commit+"..."+head)
	if err != nil {
		return t, b, fmt.Errorf("its base %s cannot be read: %w", refWords(b.ref), err)
	}
	if f := strings.Fields(counts); len(f) == 2 {
		t.Behind, _ = strconv.Atoi(f[0])
		t.Ahead, _ = strconv.Atoi(f[1])
	}
	t.Merged = head == b.commit || g.ok(ctx, "merge-base", "--is-ancestor", head, b.commit)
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

// worktreeLook is a look at a worktree: what its branch holds, and why it
// is kept whatever that is.
type worktreeLook struct {
	tree Tree
	gone bool // its folder is not there: what its branch holds is told
	// off is why it is not as it was made (offBranch): kept, and removed
	// only by a person's --discard.
	off    string
	unread error // what could not be read; tree has what could
	// base is the base as the look read it (readBase): what is merged
	// into a local base ahead of origin's is on this computer only until
	// it is pushed.
	base baseRead
	// Its size, and the files in it git ignores and their size, when sizes
	// were asked.
	bytes, ignoredBytes int64
	ignored             int
}

// lookAt looks at a worktree: its folder (only a folder that is not there
// at all is gone; one that cannot be looked at is not read), the
// repository's own worktree at its path (registration), what git is in
// the middle of there, and what its branch holds; with sizes, its size
// and what git ignores there (never under a removal's locks: slow).
func lookAt(ctx context.Context, env []string, w worktreeRecord, sizes bool) worktreeLook {
	var l worktreeLook
	_, err := os.Lstat(w.Path)
	switch {
	case isGone(err):
		l.gone = true
	case err != nil:
		l.unread = err
		return l
	}
	g := gitCall{dir: w.Repo, env: env}
	err = registration(ctx, g, w.Path, w.Branch)
	var off offBranch
	switch {
	case errors.As(err, &off):
		l.off = string(off)
	case errors.Is(err, errNotRegistered):
		if !l.gone {
			l.off = "git has no worktree of this repository at its path"
		}
	case err != nil:
		l.unread = err
		return l
	}
	ours := !l.gone && err == nil
	if ours && !isWorktreeOf(ctx, env, w.Path, w.Repo) {
		l.off, ours = "it is no worktree of the repository it was made from", false
	}
	in := gitCall{dir: w.Path, env: env}
	if ours {
		busy, err := gitBusy(ctx, in)
		if err != nil {
			l.unread = err
			return l
		}
		l.off = busy
	}
	switch {
	case branchThere(ctx, g, w.Branch) && ours:
		l.tree, l.base, l.unread = readTree(ctx, in, w.Branch, w.BaseRef, true)
	case branchThere(ctx, g, w.Branch):
		l.tree, l.base, l.unread = readTree(ctx, g, w.Branch, w.BaseRef, false)
	case l.gone:
		l.tree = Tree{Merged: true} // nothing of it is left anywhere
	case l.off == "":
		l.off = "its branch " + w.Branch + " is gone"
	}
	if sizes && !l.gone {
		until := time.Now().Add(10 * time.Second)
		_, l.bytes = treeSize(w.Path, until)
		if ours {
			l.ignored, l.ignoredBytes = ignoredIn(ctx, in, until)
		}
	}
	return l
}

// kept is why the look keeps the worktree, runs aside (keptNow): not as
// made, or not read, or what exists only there (W10); "": nothing.
func (l worktreeLook) kept() string {
	switch {
	case l.unread != nil || l.off != "" || l.tree.Dirty > 0:
		return KeptNotCommitted
	case !l.tree.Merged && !l.tree.Pushed:
		return KeptNotPushed
	}
	return ""
}

// words say what the look found, in words.
func (l worktreeLook) words() string {
	switch {
	case l.unread != nil && l.off != "":
		return l.off + "; not all read: " + gitWords(l.unread)
	case l.unread != nil:
		return "not read: " + gitWords(l.unread)
	case l.off != "":
		return l.off + ", " + keptWords(l.tree)
	}
	return keptWords(l.tree)
}

// keptWords say a tree's state in words: what exists only there. Pushed
// is as of the last fetch.
func keptWords(t Tree) string {
	var parts []string
	if t.Dirty > 0 {
		parts = append(parts, plural(t.Dirty, "file", "files")+" not committed")
	}
	if t.Ahead > 0 && !t.Merged {
		w := plural(t.Ahead, "commit", "commits")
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

// ignoredWords say what git ignores in a worktree, which goes with it.
func ignoredWords(files int, bytes int64) string {
	return fmt.Sprintf("%s git ignores (%s)", plural(files, "file", "files"), SizeWords(bytes))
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

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// ignoredIn counts the files git ignores in the worktree at g.dir, and
// their bytes, walked until until.
func ignoredIn(ctx context.Context, g gitCall, until time.Time) (files int, bytes int64) {
	out, err := g.run(ctx, "status", "--porcelain", "-z", "--ignored=matching", "--untracked-files=normal", "--ignore-submodules=all")
	if err != nil {
		return 0, 0
	}
	for _, rel := range statusEntries(out, "!!") {
		n, b := treeSize(filepath.Join(g.dir, filepath.FromSlash(strings.TrimSuffix(rel, "/"))), until)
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
	maxIncludeFiles = 10_000
	maxIncludeBytes = 1 << 30
)

// included is what .worktreeinclude copied, and what it left out, why.
type included struct {
	copied  int
	bytes   int64
	leftOut []string
}

// includeEntry is a file or symlink .worktreeinclude names, relative to
// the repository's root, with /.
type includeEntry struct {
	rel  string
	info fs.FileInfo
}

// copyIncluded copies into the worktree what the main checkout's
// .worktreeinclude names (W6): globs relative to the repository's root;
// only files git ignores in the main checkout and in the worktree too (one
// git would see in the worktree, where the agent commits what it sees, is
// not copied); both trees opened as roots (os.Root), so no path leaves
// either, whatever symlink lies on the way, and nothing is taken through a
// symlinked folder; a symlink made again only when it points, relatively,
// inside; each file opened without waiting (a pipe is no file), checked
// to be the very file looked at, and copied whole or not at all, never
// over what the worktree has already; bounded (most files, at most
// maxIncludeFiles; maxIncludeBytes), and stopped once ctx ends.
func copyIncluded(ctx context.Context, env []string, repo, worktree string, most int) (included, error) {
	var res included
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
			res.leftOut = append(res.leftOut, oneLine(pat, 80)+" (outside the checkout)")
			continue
		}
		matches, err := fs.Glob(src.FS(), pat)
		if err != nil {
			res.leftOut = append(res.leftOut, oneLine(pat, 80)+" (not a pattern)")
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
	inMain, err := ignoredOf(ctx, gitCall{dir: repo, env: env}, rels)
	if err != nil {
		return res, err
	}
	inTree, err := ignoredOf(ctx, gitCall{dir: worktree, env: env}, rels)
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
				res.copied++
			}
		case res.bytes+e.info.Size() > maxIncludeBytes:
			past++
		default:
			n, err := copyFileIn(ctx, src, dst, e)
			switch {
			case ctx.Err() != nil:
				return res, ctx.Err()
			case err == nil:
				res.copied, res.bytes = res.copied+1, res.bytes+n
			case !errors.Is(err, fs.ErrExist):
				unread++
			}
		}
	}
	if len(notIgnored) > 0 {
		res.leftOut = append(res.leftOut, fewPaths(notIgnored)+" (not ignored by git)")
	}
	if len(seenThere) > 0 {
		res.leftOut = append(res.leftOut, fewPaths(seenThere)+" (git would see it in the worktree)")
	}
	if outside > 0 {
		res.leftOut = append(res.leftOut, plural(outside, "symlink", "symlinks")+" pointing outside")
	}
	if unread > 0 {
		res.leftOut = append(res.leftOut, plural(unread, "file", "files")+" that changed or could not be copied")
	}
	if past > 0 {
		res.leftOut = append(res.leftOut, fmt.Sprintf("%s past the bounds (%d files, %s in all)", plural(past, "file", "files"), most, SizeWords(maxIncludeBytes)))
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
	if isGone(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxIncludeFile {
		return nil, errors.New(".worktreeinclude is not a file of at most 64 KiB")
	}
	f, err := src.OpenFile(".worktreeinclude", os.O_RDONLY|openNoWait, 0)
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
func ignoredOf(ctx context.Context, g gitCall, rels []string) (map[string]bool, error) {
	ignored := map[string]bool{}
	if len(rels) == 0 {
		return ignored, nil
	}
	g.stdin = []byte(strings.Join(rels, "\x00") + "\x00")
	out, err := g.run(ctx, "check-ignore", "-z", "--stdin")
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
	if _, err := dst.Lstat(rel); !isGone(err) {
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
	in, err := src.OpenFile(e.rel, os.O_RDONLY|openNoWait, 0)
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
	if _, err := dst.Lstat(e.rel); !isGone(err) {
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
		if _, lerr := dst.Lstat(e.rel); !isGone(lerr) {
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

// homeLabel is path as a label: the home folder written ~.
func homeLabel(home, path string) string {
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

// shortCommit is a commit's first seven letters.
func shortCommit(c string) string { return c[:min(len(c), 7)] }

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
	g := gitCall{dir: folder, env: env}
	top, err := g.line(ctx, "rev-parse", "--show-toplevel")
	var ge *gitError
	switch {
	case errors.As(err, &ge) && strings.Contains(ge.said, "not a git repository"):
		return RepoFolder{}, ErrNoRepository
	case err != nil:
		return RepoFolder{}, err
	case top == "":
		return RepoFolder{}, errors.New("git says no checkout for it (a bare repository?)")
	}
	root := realPath(top)
	g.dir = root
	if _, err := g.run(ctx, "rev-parse", "--verify", "-q", "HEAD^{commit}"); err != nil {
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
	sub, err := filepath.Rel(root, realPath(folder))
	if err != nil || !filepath.IsLocal(sub) && sub != "." {
		return RepoFolder{}, fmt.Errorf("%s is not inside its repository's checkout %s", folder, root)
	}
	if sub == "." {
		return RepoFolder{Root: root, Common: common, Committed: true}, nil
	}
	sub = filepath.ToSlash(sub)
	out, err := g.run(ctx, "--literal-pathspecs", "ls-tree", "-z", "HEAD", "--", sub)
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

// CheckGit says whether the git on this computer makes worktrees.
func CheckGit(ctx context.Context) error { return checkGit(ctx, os.Environ()) }

// CheckBase says whether base is a branch the repository at root has, as
// a base of its worktrees: on origin, or its own.
func CheckBase(ctx context.Context, root, name string) error {
	_, err := findBase(ctx, gitCall{dir: root, env: os.Environ()}, name)
	return err
}

// withinRoot is whether path, cleaned, is root or lies inside it.
func withinRoot(root, path string) bool {
	rel, err := filepath.Rel(root, filepath.Clean(path))
	return err == nil && filepath.IsLocal(rel)
}
