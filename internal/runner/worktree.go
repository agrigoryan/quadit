// A worktree per task: in a folder of worktree mode each task works in a
// worktree of its own, on a branch of its own, made from the base branch,
// in the runner's folder. Its record lies beside it, and whether its setup
// ran beside that. Git is the runner's own here (gitCall), hooks off.

package runner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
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
	Path       string `json:"path"`
	Repo       string `json:"repo"`           // the main checkout's root
	Sub        string `json:"sub,omitempty"`  // the subfolder the program starts in, with /
	Folder     string `json:"folder"`         // the identity of the folder it was made for
	Label      string `json:"label"`          // its path as a label
	Slot       int    `json:"slot"`           // QUADIT_SLOT, for its life
	Made       string `json:"made,omitempty"` // when, RFC 3339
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

// base is a worktree's base found: its name, the ref it is read from, and
// its commit.
type base struct {
	name, ref, commit string
}

// hasOrigin is whether the repository has a remote named origin.
func hasOrigin(ctx context.Context, g gitCall) bool {
	return g.ok(ctx, "config", "--get", "remote.origin.url")
}

// findBase finds the base (W4): the branch asked, else origin/HEAD, else
// origin/main or origin/master, else with no remote the branch the main
// checkout is on.
func findBase(ctx context.Context, g gitCall, asked string) (base, error) {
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
				return base{asked, ref, c}, nil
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
				return base{name, "refs/remotes/origin/" + name, c}, nil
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
	return base{name, head, c}, nil
}

// fetchWithin bounds a fetch of the base.
const fetchWithin = time.Minute

// fetchOrigin fetches origin, bounded, its tags and submodules left alone.
func fetchOrigin(ctx context.Context, g gitCall) error {
	g.network, g.within = true, fetchWithin
	_, err := g.run(ctx, "fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "origin")
	return err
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
	if err != nil || realPath(top) != realPath(path) {
		return false
	}
	here, err := commonDir(ctx, g)
	there, err2 := commonDir(ctx, gitCall{dir: repo, env: env})
	return err == nil && err2 == nil && here == there
}

// branchThere is whether the repository has the branch.
func branchThere(ctx context.Context, g gitCall, branch string) bool {
	return g.ok(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+branch+"^{commit}")
}

// letGoOfGone makes git forget a worktree whose folder is gone: unlocked
// first, as git keeps a locked one however gone it is.
func letGoOfGone(ctx context.Context, g gitCall, path string) {
	_, _ = g.run(ctx, "worktree", "unlock", path)
	_, _ = g.run(ctx, "worktree", "prune")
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

// readTree is what a worktree holds (W9): rev (HEAD in the worktree at
// g.dir, or a branch when its folder is gone) against the base; dirty
// counted only in a worktree there.
func readTree(ctx context.Context, g gitCall, rev, baseRef string, inTree bool) (Tree, error) {
	var t Tree
	head, err := g.line(ctx, "rev-parse", "--verify", "-q", rev+"^{commit}")
	if err != nil {
		return t, err
	}
	t.Head = head
	counts, err := g.line(ctx, "rev-list", "--left-right", "--count", baseRef+"..."+head)
	if err != nil {
		return t, err
	}
	if f := strings.Fields(counts); len(f) == 2 {
		t.Behind, _ = strconv.Atoi(f[0])
		t.Ahead, _ = strconv.Atoi(f[1])
	}
	t.Merged = g.ok(ctx, "merge-base", "--is-ancestor", head, baseRef)
	remote, err := g.line(ctx, "for-each-ref", "--count=1", "--contains", head, "--format=%(refname)", "refs/remotes/")
	t.Pushed = err == nil && remote != ""
	if inTree {
		out, err := g.run(ctx, "status", "--porcelain", "-z", "--untracked-files=all", "--ignore-submodules=none")
		if err != nil {
			return t, err
		}
		t.Dirty = statusEntries(out)
	}
	return t, nil
}

// statusEntries counts the files `git status --porcelain -z` names: a
// rename or copy names two paths, counted once.
func statusEntries(out []byte) int {
	n := 0
	fields := strings.Split(string(out), "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		n++
		if f[0] == 'R' || f[0] == 'C' {
			i++ // the path it came from
		}
	}
	return n
}

// keptFor is why a worktree is kept with tree t, of a task closed or not:
// what exists only there (W10); "": nothing.
func keptFor(t Tree) string {
	switch {
	case t.Dirty > 0:
		return KeptNotCommitted
	case !t.Merged && !t.Pushed:
		return KeptNotPushed
	}
	return ""
}

// keptWords say a tree's state in words: what exists only there.
func keptWords(t Tree) string {
	var parts []string
	if t.Dirty > 0 {
		parts = append(parts, plural(t.Dirty, "file", "files")+" not committed")
	}
	if t.Ahead > 0 && !t.Merged {
		w := plural(t.Ahead, "commit", "commits")
		if t.Pushed {
			parts = append(parts, w+", pushed")
		} else {
			parts = append(parts, w+" not pushed")
		}
	}
	if len(parts) == 0 {
		if t.Merged {
			return "clean, in its base"
		}
		return "clean, pushed"
	}
	return strings.Join(parts, ", ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// treeSize is the bytes of the files under path, its symlinks not
// followed, counted for at most within.
func treeSize(path string, within time.Duration) int64 {
	var n int64
	until := time.Now().Add(within)
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		switch {
		case time.Now().After(until):
			return filepath.SkipAll
		case err == nil && d.Type().IsRegular():
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil // what cannot be read counts nothing
	})
	return n
}

// The bounds of .worktreeinclude: its size, and the paths copied by it.
const (
	maxIncludeFile  = 64 << 10
	maxIncludePaths = 1000
)

// included is what .worktreeinclude copied, and what it left out, why.
type included struct {
	copied  int
	leftOut []string
}

// copyIncluded copies into the worktree the paths of the main checkout's
// .worktreeinclude (W6): globs relative to the repository's root, only
// paths git ignores, nothing outside the checkout, no symlink followed
// out; what is in the worktree already stays.
func copyIncluded(ctx context.Context, g gitCall, repo, worktree string) (included, error) {
	var res included
	file := filepath.Join(repo, ".worktreeinclude")
	st, err := os.Lstat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return res, nil
	}
	if err != nil {
		return res, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxIncludeFile {
		return res, errors.New(".worktreeinclude is not a file of at most 64 KiB")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return res, err
	}
	root := realPath(repo)
	var candidates []string // relative to the root, with /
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
		matches, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(pat)))
		if err != nil {
			res.leftOut = append(res.leftOut, oneLine(pat, 80)+" (not a pattern)")
			continue
		}
		for _, m := range matches {
			rel, err := filepath.Rel(root, m)
			if err != nil || rel == "." || !filepath.IsLocal(rel) {
				continue
			}
			rel = filepath.ToSlash(rel)
			if rel == ".git" || strings.HasPrefix(rel, ".git/") {
				continue
			}
			if !seen[rel] && len(candidates) < maxIncludePaths {
				seen[rel] = true
				candidates = append(candidates, rel)
			}
		}
	}
	slices.Sort(candidates)
	ignored := map[string]bool{}
	for chunk := range slices.Chunk(candidates, 100) {
		out, err := g.run(ctx, append([]string{"check-ignore", "--"}, chunk...)...)
		var ge *gitError
		if err != nil && (!errors.As(err, &ge) || strings.TrimSpace(ge.said) != "") {
			return res, err // 1 with nothing said is none ignored
		}
		for l := range strings.Lines(string(out)) {
			ignored[strings.TrimRight(l, "\r\n")] = true
		}
	}
	for _, rel := range candidates {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		switch {
		case !ignored[rel]:
			res.leftOut = append(res.leftOut, rel+" (not ignored by git)")
		case symlinkOnTheWay(root, rel):
			res.leftOut = append(res.leftOut, rel+" (through a symlink)")
		default:
			n, out := copyInto(filepath.Join(root, filepath.FromSlash(rel)), filepath.Join(worktree, filepath.FromSlash(rel)), root)
			res.copied += n
			if out > 0 {
				res.leftOut = append(res.leftOut, fmt.Sprintf("%s (%s pointing outside)", rel, plural(out, "symlink", "symlinks")))
			}
		}
	}
	return res, nil
}

// symlinkOnTheWay is whether a folder on the way from root to rel is a
// symlink: what lies under it lies elsewhere.
func symlinkOnTheWay(root, rel string) bool {
	parts := strings.Split(rel, "/")
	p := root
	for _, part := range parts[:len(parts)-1] {
		p = filepath.Join(p, part)
		if st, err := os.Lstat(p); err != nil || st.Mode()&fs.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// copyInto copies the file or folder from to to, what is at to already
// kept; a symlink is made again only when it points, relatively, inside
// root. It gives the files copied and the symlinks left out.
func copyInto(from, to, root string) (copied, leftOut int) {
	_ = filepath.WalkDir(from, func(p string, d fs.DirEntry, walkErr error) error {
		var info fs.FileInfo
		err := walkErr
		if err == nil {
			info, err = d.Info()
		}
		if rel, relErr := filepath.Rel(from, p); err == nil && relErr == nil {
			c, out := copyOne(p, filepath.Join(to, rel), root, d, info)
			copied, leftOut = copied+c, leftOut+out
		}
		return nil // what cannot be read is not copied
	})
	return copied, leftOut
}

// copyOne copies one entry of copyInto: a folder made, a file copied, a
// symlink made again when it points, relatively, inside root. It gives
// the files copied (0 or 1) and the symlinks left out.
func copyOne(p, dest, root string, d fs.DirEntry, info fs.FileInfo) (copied, leftOut int) {
	switch {
	case d.IsDir():
		_ = os.MkdirAll(dest, info.Mode().Perm()|0o700)
	case d.Type()&fs.ModeSymlink != 0:
		target, err := os.Readlink(p)
		if err != nil || filepath.IsAbs(target) || !withinRoot(root, filepath.Join(filepath.Dir(p), target)) {
			return 0, 1
		}
		if _, err := os.Lstat(dest); err == nil {
			return 0, 0
		}
		_ = os.MkdirAll(filepath.Dir(dest), 0o700)
		if os.Symlink(target, dest) == nil {
			return 1, 0
		}
	case d.Type().IsRegular():
		if _, err := os.Lstat(dest); err == nil {
			return 0, 0
		}
		_ = os.MkdirAll(filepath.Dir(dest), 0o700)
		if copyFile(p, dest, info.Mode().Perm()) == nil {
			return 1, 0
		}
	}
	return 0, 0
}

// withinRoot is whether path, cleaned, lies inside root.
func withinRoot(root, path string) bool {
	rel, err := filepath.Rel(root, filepath.Clean(path))
	return err == nil && filepath.IsLocal(rel)
}

func copyFile(from, to string, perm fs.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if _, err := out.ReadFrom(in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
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
type RepoFolder struct {
	Root, Sub, Common string
}

// ErrNoRepository is a folder in no git repository that has a commit: it
// works in place.
var ErrNoRepository = errors.New("it is in no git repository with a commit")

// FolderRepo is the git repository the folder is in, with git as the
// runner runs it: ErrNoRepository when it is in none that has a commit.
func FolderRepo(ctx context.Context, folder string) (RepoFolder, error) {
	env := os.Environ()
	g := gitCall{dir: folder, env: env}
	top, err := g.line(ctx, "rev-parse", "--show-toplevel")
	if err != nil || top == "" {
		var ge *gitError
		if errors.As(err, &ge) || err == nil {
			return RepoFolder{}, ErrNoRepository
		}
		return RepoFolder{}, err
	}
	root := realPath(top)
	g.dir = root
	if !g.ok(ctx, "rev-parse", "--verify", "-q", "HEAD^{commit}") {
		return RepoFolder{}, ErrNoRepository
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
		sub = ""
	}
	return RepoFolder{Root: root, Sub: filepath.ToSlash(sub), Common: common}, nil
}

// CheckGit says whether the git on this computer makes worktrees.
func CheckGit(ctx context.Context) error { return checkGit(ctx, os.Environ()) }

// CheckBase says whether base is a branch the repository at root has, as
// a base of its worktrees: on origin, or its own.
func CheckBase(ctx context.Context, root, name string) error {
	_, err := findBase(ctx, gitCall{dir: root, env: os.Environ()}, name)
	return err
}
