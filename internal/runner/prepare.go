// A claim's place: the folder its program starts in, the sources open to
// it, and the locks it holds there (§6.2), taken by tries before anything
// is made or started, the identities read again under them.

package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/locks"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// claimPlace is where a claim works and what it holds there.
type claimPlace struct {
	folder   string            // where the program starts
	label    string            // the folder as the prompt names it
	main     *seam.GrantSource // the claim's own source; nil for a chat of no project
	attached []seam.GrantSource
	inMain   bool       // a chat in the main checkout of a source of worktree mode
	chat     bool       // a chat of no project, in its own folder
	tree     *treePlace // a task's worktree
	holds    []*locks.Hold
	held     []system.HeldLock // every lock held, for the groups' records
}

// release lets go of every lock the place holds.
func (p *claimPlace) release() {
	for _, h := range slices.Backward(p.holds) {
		h.Release()
	}
	p.holds = nil
}

// releasePlace lets go of the claim's locks, under its lock: an
// operation may be lent some meanwhile (lend).
func (c *claim) releasePlace() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.place != nil {
		c.place.release()
	}
}

// files are the lock files a program inherits: every one held.
func (p *claimPlace) files() []*os.File {
	var paths []string
	for _, l := range p.held {
		paths = append(paths, l.Path)
	}
	var out []*os.File
	for _, h := range p.holds {
		out = append(out, h.Files(paths...)...)
	}
	return out
}

// dirs are the sources open to the program beside its folder.
func (p *claimPlace) dirs() []string {
	var out []string
	for _, s := range p.attached {
		dir := s.Path
		if s.Subfolder != "" {
			if resolved, err := place.ResolveSubfolder(s.Path, s.Subfolder); err == nil {
				dir = resolved
			}
		}
		out = append(out, dir)
	}
	return out
}

// folders are every folder the program is given, for its group's record.
func (p *claimPlace) folders() []system.GroupFolder {
	out := []system.GroupFolder{{Path: p.folder}}
	if p.main != nil {
		out = append(out, system.GroupFolder{Path: p.main.Path, Place: system.Place{Source: p.main.ID}})
	}
	if p.tree != nil {
		out = append(out, system.GroupFolder{Path: p.tree.path, Place: system.Place{Tree: p.tree.id}})
	}
	for _, s := range p.attached {
		out = append(out, system.GroupFolder{Path: s.Path, Place: system.Place{Source: s.ID}})
	}
	return out
}

// wirePlace is the run's place as its accept tells it: its worktree, or
// the main checkout's mode alone; nil in place.
func (p *claimPlace) wirePlace() *wire.Place {
	switch {
	case p.inMain:
		return &wire.Place{Mode: wire.ModeMain}
	case p.tree != nil:
		return &wire.Place{Mode: wire.ModeWorktree, Branch: p.tree.branch, Base: p.tree.base, BaseCommit: p.tree.baseOID, Path: p.label}
	}
	return nil
}

// take takes wants as one act's tries (a run waits on no lock, §6.2) and
// keeps them with the place; held says what each is, for the records.
func (c *claim) take(ctx context.Context, wants []locks.Want, held []system.HeldLock, busyReason string) (ending, bool) {
	h, err := c.r.locks.Acquire(ctx, 0, wants...)
	if err != nil {
		if end, ok := c.endedYet(); !ok {
			return end, false
		}
		if errors.Is(err, locks.ErrBusy) {
			// No failure: the run is offered again (§6.2, ruling d).
			return ending{busy: busyReason, line: "busy: " + err.Error()}, false
		}
		return failed(wire.ReasonSourceNotReady, "A folder of this run is not the one Quadit was given: "+c.masked(err.Error()), err.Error()), false
	}
	c.mu.Lock()
	c.place.holds = append(c.place.holds, h)
	c.place.held = append(c.place.held, held...)
	c.mu.Unlock()
	return ending{}, true
}

// lend is the claim's references on paths, lent to an operation it asked
// (the merge of its held call, §6.4), when one of its holds has them all:
// the claim's end then cannot let the checkout go under the merge.
func (c *claim) lend(paths ...string) *locks.Hold {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.place == nil {
		return nil
	}
	for _, h := range c.place.holds {
		if lent, err := h.Lend(paths...); err == nil {
			return lent
		}
	}
	return nil
}

// sourceCheck reads a source's pinned identities again (§8): its folder,
// and its repository's common dir.
func sourceCheck(s seam.GrantSource) func() error {
	return func() error {
		if now, err := system.FolderIdentity(s.Path); err != nil || now != s.FolderID {
			return fmt.Errorf("the folder of %s is not the one pinned (moved or replaced)", s.Project)
		}
		if s.CommonID != "" {
			if now, err := system.FolderIdentity(s.Common); err != nil || now != s.CommonID {
				return fmt.Errorf("the repository of %s is not the one pinned (moved or replaced)", s.Project)
			}
			// The checkout's own files, read now: its .git may name
			// another repository though both folders stand (R8).
			if err := checkoutInRepository(s.Path, s.CommonID); err != nil {
				return fmt.Errorf("the folder of %s %w", s.Project, err)
			}
		}
		return nil
	}
}

// errOtherRepository is a checkout whose .git names another repository
// than the one pinned, or none.
var errOtherRepository = errors.New("is not a checkout of the repository pinned (its .git names another, or none)")

// checkoutInRepository is nil when the checkout at path is one of the
// repository whose common dir's identity is commonID, as its own files
// say it now (place.CheckoutCommon).
func checkoutInRepository(path, commonID string) error {
	common, err := place.CheckoutCommon(path)
	if err != nil {
		return fmt.Errorf("%w: %w", errOtherRepository, err)
	}
	if now, err := system.FolderIdentity(common); err != nil || now != commonID {
		return errOtherRepository
	}
	return nil
}

// checkoutLocks are a source's turn and presence: beside git, in its
// checkout's git dir, for a repository; under locks/ for a folder in
// none.
func (c *claim) checkoutLocks(ctx context.Context, s seam.GrantSource) (turn, presence string, err error) {
	if s.Common == "" {
		return locks.Folder(c.r.path(dirLocks), s.Path)
	}
	gitDir, err := c.git(s.Path).Line(ctx, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", "", err
	}
	return locks.Turn(gitDir), locks.Presence(gitDir), nil
}

// presenceOf is a source's presence, shared, and what it is for its
// records.
func (c *claim) presenceOf(ctx context.Context, s seam.GrantSource) (locks.Want, system.HeldLock, error) {
	_, presence, err := c.checkoutLocks(ctx, s)
	if err != nil {
		return locks.Want{}, system.HeldLock{}, err
	}
	return locks.Want{Path: presence, Mode: locks.Shared, Check: sourceCheck(s)},
		system.HeldLock{Path: presence, Mode: system.LockShared, Place: system.Place{Source: s.ID}}, nil
}

// git is the claim's own git in dir: through its groups, with its locks
// in their records, with no hook of the person's.
func (c *claim) git(dir string) place.GitCall {
	r := c.r
	g := r.gitRun(c.owner(), c.held()).In(dir, r.env)
	g.Within = r.t.gitWithin
	return g
}

// prepare finds the claim's place and takes its locks: a chat of no
// project's own folder, a task's worktree (made, found, set up), or the
// source itself (a chat in its main checkout, a task in place). Each
// attached source's presence is taken too (§9).
func (c *claim) prepare(ctx context.Context) (ending, bool) {
	g := c.g
	p := &claimPlace{}
	c.mu.Lock()
	c.place = p
	c.mu.Unlock()
	for i := range g.Sources {
		if g.Sources[i].Main {
			if p.main != nil {
				return failed(wire.ReasonStartFailed, "The run was given two folders of its own.", "two main sources"), false
			}
			p.main = &g.Sources[i]
		} else {
			p.attached = append(p.attached, g.Sources[i])
		}
	}
	for _, s := range g.Sources {
		if !filepath.IsAbs(s.Path) || strings.ContainsFunc(s.Path, isControl) || s.FolderID == "" {
			return failed(wire.ReasonSourceNotReady, "A folder of this run is not of a form Quadit starts a program in.", "a source's path or identity is not of its form"), false
		}
	}
	switch {
	case p.main == nil && g.Chat.ThreadID != "":
		return c.prepareChatFolder(ctx)
	case p.main == nil:
		return failed(wire.ReasonStartFailed, "The run was given no folder to work in.", "no main source"), false
	case g.Tree != nil:
		return c.prepareTree(ctx)
	}
	return c.prepareSource(ctx)
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }

// prepareSource is a run in its source itself: a chat in the main
// checkout of a source of worktree mode, or a run in a source worked in
// place. turn(main) T, presence(main) shared T, then each attached
// source's presence shared T.
func (c *claim) prepareSource(ctx context.Context) (ending, bool) {
	p, s := c.place, *c.place.main
	turn, presence, err := c.checkoutLocks(ctx, s)
	if err != nil {
		return c.notReady(s, err)
	}
	wants := []locks.Want{{Path: turn, Mode: locks.Exclusive, Check: sourceCheck(s)}, {Path: presence, Mode: locks.Shared}}
	held := []system.HeldLock{{Path: turn, Mode: system.LockExclusive, Place: system.Place{Source: s.ID}}, {Path: presence, Mode: system.LockShared, Place: system.Place{Source: s.ID}}}
	for _, a := range p.attached {
		w, h, err := c.presenceOf(ctx, a)
		if err != nil {
			return c.notReady(a, err)
		}
		wants, held = append(wants, w), append(held, h)
	}
	if end, ok := c.take(ctx, wants, held, wire.ReasonSourceBusy); !ok {
		return end, false
	}
	folder := s.Path
	if s.Subfolder != "" {
		resolved, err := place.ResolveSubfolder(s.Path, s.Subfolder)
		if err != nil {
			return failed(wire.ReasonSourceNotReady, fmt.Sprintf("The subfolder %s of %s cannot be read: %s", s.Subfolder, s.Project, err.Error()), "invalid subfolder"), false
		}
		folder = resolved
	}
	p.folder, p.label = folder, place.HomeLabel(c.home, folder)
	p.inMain = c.g.Chat.Key != "" && s.Mode == wire.ModeWorktree
	return ending{}, true
}

// prepareChatFolder is a chat of no project's own folder, made 0700 at
// its first grant (§9): t(thread) T, then each attached source's
// presence shared T.
func (c *claim) prepareChatFolder(ctx context.Context) (ending, bool) {
	p, g := c.place, c.g
	if !wire.ChatKeyForm.MatchString(g.Chat.Key) || !id.Valid(g.Chat.ThreadID) {
		return failed(wire.ReasonStartFailed, fmt.Sprintf("The chat's key %q or thread's id is not of a form Quadit names a folder by, so it did not start.", g.Chat.Key),
			"the chat's key or thread's id is not of a form its folder is named by"), false
	}
	folder := c.r.path(dirChats, g.Chat.ThreadID)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return failed(wire.ReasonStartFailed, "Quadit could not make the chat's folder: "+c.masked(err.Error()), "the chat's folder: "+err.Error()), false
	}
	lock := locks.Chat(c.r.path(dirLocks), g.Chat.ThreadID)
	wants := []locks.Want{{Path: lock, Mode: locks.Exclusive}}
	held := []system.HeldLock{{Path: lock, Mode: system.LockExclusive, Place: system.Place{Run: c.ref.Run}}}
	for _, a := range p.attached {
		w, h, err := c.presenceOf(ctx, a)
		if err != nil {
			return c.notReady(a, err)
		}
		wants, held = append(wants, w), append(held, h)
	}
	if end, ok := c.take(ctx, wants, held, wire.ReasonSourceBusy); !ok {
		return end, false
	}
	p.folder, p.label, p.chat = folder, place.HomeLabel(c.home, folder), true
	return ending{}, true
}

// notReady is a source that cannot be read as the grant pins it.
func (c *claim) notReady(s seam.GrantSource, err error) (ending, bool) {
	if end, ok := c.endedYet(); !ok {
		return end, false
	}
	words := c.masked(place.GitWords(err))
	return failed(wire.ReasonSourceNotReady, fmt.Sprintf("The folder of %s cannot be read as Quadit was given it: %s", s.Project, words), "a source not ready: "+words), false
}

// launchCheck compares every source's canonical path and identity with
// the grant's, right before the held start (§9): a mismatch ends the
// attempt source_not_ready.
func (c *claim) launchCheck() error {
	var sources []seam.GrantSource
	if c.place.main != nil {
		sources = append(sources, *c.place.main)
	}
	sources = append(sources, c.place.attached...)
	for _, s := range sources {
		if canon, err := filepath.EvalSymlinks(s.Path); err != nil || canon != filepath.Clean(s.Path) {
			return fmt.Errorf("the folder of %s is not at its path (moved, or a link in its way)", s.Project)
		}
		if err := sourceCheck(s)(); err != nil {
			return err
		}
		if s.Subfolder != "" {
			root := s.Path
			if c.place.main != nil && s.ID == c.place.main.ID && c.place.tree != nil {
				root = c.place.tree.path
			}
			if _, err := place.ResolveSubfolder(root, s.Subfolder); err != nil {
				return fmt.Errorf("the subfolder %s of %s is not valid: %w", s.Subfolder, s.Project, err)
			}
		}
	}
	return nil
}

// gitNow is the git state of each place the run may change, by its
// project's key: its own folder (no key), and each source attached.
func (p *claimPlace) gitNow(ctx context.Context, c *claim) []attachedGit {
	var out []attachedGit
	if !p.chat {
		out = append(out, attachedGit{state: place.GitNow(ctx, c.git(p.folder))})
	}
	for _, a := range p.attached {
		out = append(out, attachedGit{project: a.Project, state: place.GitNow(ctx, c.git(a.Path))})
	}
	return out
}

// attachedGit is the git state of a folder open to the run, by its
// project's key: nil for one that is not in a repository.
type attachedGit struct {
	project string
	state   *place.GitState
}

// changedIn is what changed in the folders open to the run while it ran,
// each file with its project's key (none for its own folder), in order;
// at most MaxFiles in all, and how many more.
func changedIn(ctx context.Context, before []attachedGit) ([]wire.FileChange, int) {
	var out []wire.FileChange
	more := 0
	for _, b := range before {
		files, n := b.state.Changed(ctx)
		more += n
		for _, f := range files {
			if len(out) == place.MaxFiles {
				more++
				continue
			}
			f.Project = b.project
			out = append(out, f)
		}
	}
	return out, more
}
