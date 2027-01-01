// A worktree per task: in a folder of worktree mode each task works in a
// worktree of its own, on a branch of its own, made from the base branch,
// in the runner's folder. Its record lies beside it, and whether its setup
// ran beside that. Git is the runner's own here (GitCall), hooks off.

package place

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// ValidBase is whether name is a branch name the runner takes as a base.
func ValidBase(name string) bool {
	return wire.BaseForm.MatchString(name) && !strings.Contains(name, "..") && !strings.Contains(name, "//") &&
		!strings.HasSuffix(name, "/") && !strings.HasSuffix(name, ".lock") && !strings.HasSuffix(name, ".") && !strings.Contains(name, "/.")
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

// ErrNoBranch is a base named that is no branch, here or at origin.
var ErrNoBranch = errors.New("is not a branch of the repository")

// OwnBranch is a base's branch here, for work to be merged into, made when
// it is not here yet: following origin's when that has it, else new, from
// b's commit.
func OwnBranch(ctx context.Context, g GitCall, b Base) error {
	if g.OK(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+b.Name) {
		return nil
	}
	from := []string{"--no-track", b.Name, b.Commit}
	if theirs := "refs/remotes/origin/" + b.Name; b.Ref == theirs {
		from = []string{"--track", b.Name, theirs}
	}
	_, err := g.Run(ctx, append([]string{"branch"}, from...)...)
	return err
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
		return Base{}, fmt.Errorf("the base %s %w", asked, ErrNoBranch)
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
		return Base{}, errors.New("origin has no default branch here (origin/HEAD, origin/main or origin/master): name a base branch in the project's source")
	}
	head, err := g.Line(ctx, "symbolic-ref", "-q", "HEAD")
	name, ok := strings.CutPrefix(head, "refs/heads/")
	if err != nil || !ok || !ValidBase(name) {
		return Base{}, errors.New("the repository has no remote and its main checkout is on no branch: name a base branch in the project's source")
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

// StartOf is where work that goes into the branch name starts from, origin's
// fetched first. A branch that is nowhere yet, when it is not the
// project's, starts from where the project's is. failed hears of a fetch
// that did not work, when what was fetched last is used.
func StartOf(ctx context.Context, g GitCall, name, project string, failed func(name string, err error)) (Base, error) {
	own := name != "" && project != "" && name != project
	if name != "" && HasOrigin(ctx, g) {
		if err := FetchBase(ctx, g, name); err != nil {
			if ctx.Err() != nil {
				return Base{}, err
			}
			// A branch of a task's own may be here alone: git says so.
			if !own || !strings.Contains(err.Error(), "couldn't find remote ref") {
				failed(name, err)
			}
		}
	}
	b, err := FindBase(ctx, g, name)
	if !own || !errors.Is(err, ErrNoBranch) {
		return b, err
	}
	b, err = StartOf(ctx, g, project, project, failed)
	b.Name = name
	return b, err
}

// urlSecrets are the user and password of a URL as git may say it.
var urlSecrets = regexp.MustCompile(`://[^/@\s]+@`)

// GitWords is a git error as a line a person reads: no credentials of a
// remote's URL in it.
func GitWords(err error) string {
	return wire.OneLine(urlSecrets.ReplaceAllString(err.Error(), "://…@"), 300)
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
// MaxIncludeFiles; maxIncludeBytes), and stopped once ctx ends. git is
// how git runs (its Dir is set here).
func CopyIncluded(ctx context.Context, git GitCall, repo, worktree string, most int) (Included, error) {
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
	inMain, err := ignoredOf(ctx, git.In(repo), rels)
	if err != nil {
		return res, err
	}
	inTree, err := ignoredOf(ctx, git.In(worktree), rels)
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
	// A name of this call's own, made exclusively: nothing already there
	// (a person's file of that name) is touched, and only what this call
	// made is removed on failure.
	var nonce [8]byte
	_, _ = rand.Read(nonce[:]) // crypto/rand does not fail
	part := e.rel + ".quadit-copy-" + hex.EncodeToString(nonce[:])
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

// WithinRoot is whether path, cleaned, is root or lies inside it.
func WithinRoot(root, path string) bool {
	rel, err := filepath.Rel(root, filepath.Clean(path))
	return err == nil && filepath.IsLocal(rel)
}
