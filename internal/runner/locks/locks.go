// Package locks is the locks a holder takes on the host: a repository's,
// a checkout's turn and a checkout's presence, kept beside git and shared
// with every install on the host; a folder's in no repository and a chat
// folder's, kept under the agents folder. In the holder they are counted
// by the lock file's physical identity: each file is opened and locked
// once, however many acts hold it.
//
// One rule for every act: the first lock it takes may wait, within its
// budget; every later one is a try, and a busy try lets go of everything
// the act took.
package locks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/system"
)

// Mode is how a lock is held.
type Mode int

// The modes of a lock.
const (
	Shared Mode = iota
	Exclusive
)

func (m Mode) String() string {
	if m == Shared {
		return "shared"
	}
	return "exclusive"
}

// The names of the lock files beside git. They are never deleted by
// Quadit: every install on the host meets the same files.
const (
	RepositoryName = "quadit.lock"
	TurnName       = "quadit-checkout.lock"
	PresenceName   = "quadit-present.lock"
)

// Repository is the repository's lock: in its common directory.
func Repository(commonDir string) string { return filepath.Join(commonDir, RepositoryName) }

// Turn is a checkout's turn: in its own git directory (`git rev-parse
// --absolute-git-dir`), the common directory for the main checkout, the
// admin directory for a linked worktree.
func Turn(gitDir string) string { return filepath.Join(gitDir, TurnName) }

// Presence is a checkout's presence, beside its turn.
func Presence(gitDir string) string { return filepath.Join(gitDir, PresenceName) }

// Folder is the turn and the presence of a folder worked in place that
// is in no repository, under locksDir (`<data>/agents/locks`), by the
// folder's identity: the same folder has the same locks whatever path
// names it.
func Folder(locksDir, folder string) (turn, presence string, err error) {
	id, err := system.FolderIdentity(folder)
	if err != nil {
		return "", "", err
	}
	key := strings.NewReplacer(":", "-").Replace(id)
	return filepath.Join(locksDir, "c-"+key+".lock"), filepath.Join(locksDir, "p-"+key+".lock"), nil
}

// Chat is a chat folder's lock, under locksDir.
func Chat(locksDir, thread string) string { return filepath.Join(locksDir, "t-"+thread+".lock") }

// ContainerTree is the turn and presence lock paths of a container --shared
// clone, keyed stably by its worktree ID under locksDir so recovery and removal
// still lock the tree when its folder is absent or moved to removed/<id>.
func ContainerTree(locksDir, treeID string) (turn, presence string) {
	return filepath.Join(locksDir, "wt-"+treeID+".turn"), filepath.Join(locksDir, "wt-"+treeID+".presence")
}

// ErrBusy is a lock another holds, here or in another process.
var ErrBusy = errors.New("busy")

// BusyError says which lock was busy.
type BusyError struct{ Path string }

func (e *BusyError) Error() string { return "the lock " + e.Path + " is busy" }

func (e *BusyError) Unwrap() error { return ErrBusy }

// Want is one lock an act asks for. Check, when set, is run once the lock
// is held: the identities the act relies on, read again under the lock
// (a checkout's toplevel and common directory against the source's
// pinned ones). Its error lets go of everything.
type Want struct {
	Path  string
	Mode  Mode
	Check func() error
}

// entry is one lock file held in this process.
type entry struct {
	key  string
	file *os.File
	mode Mode
	refs int
}

// Table is the locks this process holds, by the lock file's identity.
type Table struct {
	mu   sync.Mutex
	held map[string]*entry
	poll time.Duration
}

// NewTable is an empty table.
func NewTable() *Table { return &Table{held: map[string]*entry{}, poll: 25 * time.Millisecond} }

// Hold is what one act holds: a reference on each of its locks.
type Hold struct {
	t       *Table
	entries []*entry
	paths   []string // the path each entry was asked by: one lock file may be reached by more than one (a link, a second name)
}

// Acquire takes wants in order. The first may wait until ctx ends or wait
// is over; every later one is a try. Busy, or a failed Check, lets go of
// everything taken and answers the error (a BusyError for busy). A lock
// this process already holds is shared again when both are shared; any
// other is busy, without a second open (which would exclude its own
// holder): a reference on a held lock is lent by Lend, never taken again.
func (t *Table) Acquire(ctx context.Context, wait time.Duration, wants ...Want) (*Hold, error) {
	h := &Hold{t: t}
	for i, w := range wants {
		var e *entry
		var err error
		if i == 0 && wait > 0 {
			e, err = t.waitFor(ctx, wait, w)
		} else {
			e, err = t.try(w)
		}
		if err == nil && w.Check != nil {
			if err = w.Check(); err != nil {
				t.release(e)
				err = fmt.Errorf("under the lock %s: %w", w.Path, err)
			}
		}
		if err != nil {
			h.Release()
			return nil, err
		}
		h.entries, h.paths = append(h.entries, e), append(h.paths, w.Path)
	}
	return h, nil
}

// waitFor tries w until it is taken, wait is over or ctx ends.
func (t *Table) waitFor(ctx context.Context, wait time.Duration, w Want) (*entry, error) {
	deadline := time.Now().Add(wait)
	for {
		e, err := t.try(w)
		if !errors.Is(err, ErrBusy) || !time.Now().Before(deadline) {
			return e, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(t.poll):
		}
	}
}

// try takes w at once, or answers busy.
func (t *Table) try(w Want) (*entry, error) {
	f, err := system.OpenLockFile(w.Path, os.O_CREATE)
	if err != nil {
		return nil, err
	}
	key, err := system.FileIdentity(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if e := t.held[key]; e != nil {
		f.Close() // another open of a file locked here: closing it lets nothing go
		if e.mode == Shared && w.Mode == Shared {
			e.refs++
			return e, nil
		}
		return nil, &BusyError{Path: w.Path}
	}
	lock := system.TryLock
	if w.Mode == Shared {
		lock = system.TryLockShared
	}
	if err := lock(f); err != nil {
		f.Close()
		if errors.Is(err, system.ErrLocked) {
			return nil, &BusyError{Path: w.Path}
		}
		return nil, err
	}
	e := &entry{key: key, file: f, mode: w.Mode, refs: 1}
	t.held[key] = e
	return e, nil
}

// release drops one reference; the last one closes the file, which lets
// the lock go. The file is never deleted.
func (t *Table) release(e *entry) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e.refs--
	if e.refs > 0 {
		return
	}
	delete(t.held, e.key)
	e.file.Close()
}

// Release lets go of every reference the hold has; a second call does
// nothing.
func (h *Hold) Release() {
	for _, e := range slices.Backward(h.entries) {
		h.t.release(e)
	}
	h.entries, h.paths = nil, nil
}

// Lend is a hold of its own on the locks of h at paths: another act (an
// operation that borrows a chat's checkout) keeps them held after h is
// let go, until it lets go of its own.
func (h *Hold) Lend(paths ...string) (*Hold, error) {
	lent := &Hold{t: h.t}
	for _, p := range paths {
		e := h.find(p)
		if e == nil {
			lent.Release()
			return nil, fmt.Errorf("the lock %s is not held to lend", p)
		}
		h.t.mu.Lock()
		e.refs++
		h.t.mu.Unlock()
		lent.entries, lent.paths = append(lent.entries, e), append(lent.paths, p)
	}
	return lent, nil
}

// find is the entry asked by path, as it was asked: not the path the
// lock file was first taken by in this process.
func (h *Hold) find(path string) *entry {
	for i, e := range h.entries {
		if h.paths[i] == path {
			return e
		}
	}
	return nil
}

// Files are the open lock files of the hold at paths, for a program to
// inherit: its processes keep the locks while any of them lives.
func (h *Hold) Files(paths ...string) []*os.File {
	var files []*os.File
	for _, p := range paths {
		if e := h.find(p); e != nil {
			files = append(files, e.file)
		}
	}
	return files
}

// Held says whether this process holds the lock file at path, and how.
func (t *Table) Held(path string) (Mode, int, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	key, err := system.FileIdentity(f)
	if err != nil {
		return 0, 0, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if e := t.held[key]; e != nil {
		return e.mode, e.refs, true
	}
	return 0, 0, false
}
