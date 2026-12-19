package runner

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// The states a source check gives (§8).
const (
	sourceReady         = "ready"
	sourceMissing       = "missing"
	sourceNotAFolder    = "not_a_folder"
	sourceNotARepo      = "not_a_repository"
	sourceNotTop        = "not_top"
	sourceBaseMissing   = "base_missing"
	sourceUnreadable    = "unreadable"
	sourceInsideData    = "inside_data"
	sourceUnknown       = "unknown"
	sourceCheckWithin   = 30 * time.Second
	sourceOwner         = "source"
	errNotARepoFragment = "not a git repository"
)

// inspectSource reads the place path, of mode, with base (worktree mode)
// as §8 says, writing nothing: its canonical path by components, the
// folder's identity, its repository's toplevel and common dir with its
// identity (both modes), in worktree mode the base resolved and HEAD's
// branch; and its state. Its git runs through the groups, in path, within
// the check's 30 s in all.
func (r *Runner) inspectSource(ctx context.Context, path, mode, base string, managedCloneID ...string) seam.SourceFacts {
	ctx, cancel := context.WithTimeout(ctx, r.t.sourceWithin())
	defer cancel()
	f := seam.SourceFacts{State: sourceUnknown}
	if !filepath.IsAbs(path) {
		f.State, f.Words = sourceUnreadable, "the path is not absolute"
		return f
	}
	canon, err := filepath.EvalSymlinks(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		f.State, f.Words = sourceMissing, "nothing is there"
		return f
	case err != nil:
		f.State, f.Words = sourceUnreadable, err.Error()
		return f
	}
	canon = filepath.Clean(canon)
	cloneID := ""
	if len(managedCloneID) > 0 {
		cloneID = managedCloneID[0]
	}
	managedOK := false
	if cloneID != "" {
		if clonesRoot, err := filepath.EvalSymlinks(r.path(dirClones)); err == nil {
			clonesRoot = filepath.Clean(clonesRoot)
			managedOK = filepath.Clean(filepath.Dir(canon)) == clonesRoot && id.Valid(filepath.Base(canon))
		}
	}
	if !managedOK {
		if data, err := filepath.EvalSymlinks(filepath.Dir(r.d.Dir)); err == nil && (canon == data || place.WithinRoot(data, canon) || place.WithinRoot(canon, data)) {
			f.State, f.Words = sourceInsideData, "it is inside Quadit's own data folder, or holds it"
			return f
		}
	}
	f.Path = pathComponents(canon)
	st, err := os.Lstat(canon)
	switch {
	case err != nil:
		f.State, f.Words = sourceUnreadable, err.Error()
		return f
	case !st.IsDir():
		f.State, f.Words = sourceNotAFolder, "it is not a folder"
		return f
	}
	if f.FolderID, err = system.FolderIdentity(canon); err != nil {
		f.State, f.Words = sourceUnreadable, err.Error()
		return f
	}
	g := r.gitRun(sourceOwner, nil).In(canon, r.env)
	top, err := g.Line(ctx, "rev-parse", "--show-toplevel")
	switch {
	case err != nil && ctx.Err() != nil:
		f.State, f.Words = sourceUnknown, "the check took longer than it may"
		return f
	case err != nil && strings.Contains(err.Error(), errNotARepoFragment):
		if mode == wire.ModeWorktree {
			f.State, f.Words = sourceNotARepo, "worktrees are made in a git repository"
			return f
		}
		f.State = sourceReady // a folder in no repository, worked in place
		return f
	case err != nil:
		f.State, f.Words = sourceUnreadable, place.GitWords(err)
		return f
	}
	if top, err = filepath.EvalSymlinks(top); err != nil || filepath.Clean(top) != canon {
		f.Toplevel = top
		f.State, f.Words = sourceNotTop, "it is not its repository's top folder"
		return f
	}
	f.Toplevel = canon
	if f.Common, err = g.Line(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir"); err != nil {
		f.State, f.Words = sourceUnreadable, place.GitWords(err)
		return f
	}
	if f.CommonID, err = system.FolderIdentity(f.Common); err != nil {
		f.State, f.Words = sourceUnreadable, err.Error()
		return f
	}
	if mode == wire.ModeWorktree {
		f.HeadBranch, _ = g.Line(ctx, "symbolic-ref", "-q", "--short", "HEAD") // detached: none
		f.DefaultBranch = defaultBranch(ctx, g, f.HeadBranch)
		f.MergeIdentity, _ = place.MergeIdentity(ctx, g) // not read: said as none
		if base == "" || !wire.BaseForm.MatchString(base) {
			f.State, f.Words = sourceBaseMissing, "no base branch is named"
			return f
		}
		oid, err := g.Line(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+base+"^{commit}")
		if err != nil || oid == "" {
			if ctx.Err() != nil {
				f.State, f.Words = sourceUnknown, "the check took longer than it may"
			} else {
				f.State, f.Words = sourceBaseMissing, "the branch "+base+" is not there"
			}
			return f
		}
		f.BaseRef, f.BaseOID = "refs/heads/"+base, oid
	}
	f.State = sourceReady
	return f
}

// defaultBranch is the base a source that names none takes: origin's
// default branch when origin says one (refs/remotes/origin/HEAD, as a
// clone or `git remote set-head` leaves it), else the branch the checkout
// is on (head), else main.
func defaultBranch(ctx context.Context, g place.GitCall, head string) string {
	if ref, err := g.Line(ctx, "symbolic-ref", "-q", "refs/remotes/origin/HEAD"); err == nil {
		if name, ok := strings.CutPrefix(ref, "refs/remotes/origin/"); ok && wire.BaseForm.MatchString(name) {
			return name
		}
	}
	if head != "" && wire.BaseForm.MatchString(head) {
		return head
	}
	return "main"
}

// pathComponents is a canonical path by its components, the root first.
func pathComponents(p string) []string {
	vol := filepath.VolumeName(p)
	rest := strings.Trim(filepath.ToSlash(p[len(vol):]), "/")
	parts := []string{vol + string(filepath.Separator)}
	if rest != "" {
		parts = append(parts, strings.Split(rest, "/")...)
	}
	return parts
}

// checkSource checks a source of this binding (§8): its observation
// number taken, its recorded place read, the result written by
// compare-and-set. It says whether the hold stands.
func (r *Runner) checkSource(ctx context.Context, source string) bool {
	ref, err := r.eng.SourceBegin(r.d.Fence, source)
	if r.fenced(err) {
		return false
	}
	if err != nil {
		r.log.Warn("a source check could not begin", "source", source, "err", err)
		return true
	}
	managed := ""
	if ref.Kind == "git" {
		managed = ref.Source
	}
	f := r.inspectSource(ctx, ref.Path, ref.Mode, ref.Base, managed)
	f.Words = r.d.Masker.Text(f.Words)
	// Written until it commits: a check the engine never got leaves the
	// source waiting for one. A refusal (a newer asking, the source gone)
	// is said where it is answered (guarded).
	err = r.retry(ctx, "source checked", func() error { return r.eng.SourceChecked(ref, f) })
	if errors.Is(err, seam.ErrFence) {
		return false
	}
	if _, refused := seam.AsRefused(err); err != nil && !refused {
		r.log.Warn("a source check was not written", "source", source, "err", err)
	}
	return true
}

// sourceWithin is a source check's time in all.
func (t *timings) sourceWithin() time.Duration {
	if t.sourceCheck > 0 {
		return t.sourceCheck
	}
	return sourceCheckWithin
}
