// Process groups written down on the host's disk before they run, and
// taken off only once they are proven gone: what a server that ends,
// however it ends, leaves for the next one to find.

package system

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// GroupKind is what a process group is.
type GroupKind string

// The kinds of process group a runner starts.
const (
	GroupProgram GroupKind = "program"
	GroupSetup   GroupKind = "setup"
	GroupGit     GroupKind = "git"
	GroupProbe   GroupKind = "probe"
	GroupAwake   GroupKind = "awake" // macOS's caffeinate, for a program's attempt
)

// LockMode is how a lock a group inherits is held.
type LockMode string

// The modes of a lock.
const (
	LockShared    LockMode = "shared"
	LockExclusive LockMode = "exclusive"
)

// Place names what a lock or a folder belongs to: a source, a worktree, a
// run (each an id, any of them empty), so a quarantine can say what it
// keeps without looking anything up.
type Place struct {
	Source string `json:"source,omitempty"`
	Tree   string `json:"tree,omitempty"`
	Run    string `json:"run,omitempty"`
}

// HeldLock is a lock file a group inherits.
type HeldLock struct {
	Path  string   `json:"path"`
	Mode  LockMode `json:"mode"`
	Place Place    `json:"place"`
}

// GroupFolder is a folder a group is given to work in.
type GroupFolder struct {
	Path  string `json:"path"`
	Place Place  `json:"place"`
}

// GroupRecord is a process group as written down: what it is, whose, its
// id and its leader's start, and every lock and folder it holds.
type GroupRecord struct {
	ID          string        `json:"id"`
	Kind        GroupKind     `json:"kind"`
	Owner       string        `json:"owner"` // run/<run>/<claim> or op/<op>
	Pgid        int           `json:"pgid"`
	LeaderStart string        `json:"leader_start"`
	Container   string        `json:"container,omitempty"` // managed Docker container name, when isolated
	Locks       []HeldLock    `json:"locks"`
	Folders     []GroupFolder `json:"folders"`
}

// GroupSpec is what Start is told of a group beside its command.
type GroupSpec struct {
	Kind      GroupKind
	Owner     string
	Session   bool          // a session of its own (git), else a group of its own
	Container string        // managed Docker container name, when isolated
	Inherit   []*os.File    // lock files the group inherits (Locks says what each is)
	Locks     []HeldLock    // every lock it holds, inherited or not
	Folders   []GroupFolder // every folder it is given
}

// Groups is the folder of group records (`<data>/agents/groups`): one
// `<id>.json` per group that may be alive, and its `<id>.hold`.
type Groups struct {
	dir string
	// Admit, when set, is asked as each child's gate is about to open: an
	// error keeps it shut (Run answers it), as the hold lost does.
	Admit func() error

	writeFault func(path string) bool // a test's: a record write fails where it says so

	mu   sync.Mutex
	live map[string]*ProcessGroup // the groups this process started and has not released, by id
}

// OpenGroups is the group records in dir, made when it is not there.
func OpenGroups(dir string) (*Groups, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Groups{dir: dir}, nil
}

// writeRecord writes rec down as the record of id.
func (gs *Groups) writeRecord(id string, rec GroupRecord) error {
	if gs.writeFault != nil && gs.writeFault(gs.recordPath(id)) {
		return errors.New("the write failed (a test's fault)")
	}
	return WriteJSONFile(gs.recordPath(id), rec)
}

// Dir is the folder of the records.
func (gs *Groups) Dir() string { return gs.dir }

func (gs *Groups) recordPath(id string) string { return filepath.Join(gs.dir, id+".json") }

// HoldPath is the hold file of the group id.
func (gs *Groups) HoldPath(id string) string { return filepath.Join(gs.dir, id+".hold") }

// newGroupID is a group's id: random, so no two records ever share one.
func newGroupID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand does not fail
	return hex.EncodeToString(b[:])
}

// Child is a group started by Start: its command, its group and its
// record. It is held until Run.
type Child struct {
	Cmd    *exec.Cmd
	Group  *ProcessGroup
	Record GroupRecord
	admit  func() error
}

// Run lets the child go: the launcher becomes the program. Its groups'
// Admit is asked first: refused, the gate stays shut.
func (c *Child) Run() error {
	if c.admit != nil {
		if err := c.admit(); err != nil {
			return err
		}
	}
	return c.Group.Run()
}

// Start starts cmd held (StartHeld) in a group of its own, with a hold
// file of its own that only this server ever opens, locked and inherited
// by the group; writes the group's record (every lock and folder in spec);
// and only then gives it back, still held: Run lets it go. A record that
// cannot be written leaves nothing started. cmd.Dir is the folder the
// launcher checks it is in.
func (gs *Groups) Start(cmd *exec.Cmd, spec GroupSpec) (*Child, error) {
	if cmd.Dir == "" {
		return nil, errors.New("a group is started in a folder it is given")
	}
	identity, err := FolderIdentity(cmd.Dir)
	if err != nil {
		return nil, err
	}
	id := newGroupID()
	cmd.Env = marked(cmd.Env, id)
	hold, err := takeHold(gs.HoldPath(id))
	if err != nil {
		return nil, fmt.Errorf("the group's hold file: %w", err)
	}
	inherit := append(slices.Clone(spec.Inherit), hold)
	group, err := StartHeld(cmd, inherit, identity, spec.Session)
	if err != nil {
		hold.Close()
		_ = RemoveFile(gs.HoldPath(id))
		return nil, err
	}
	// Unix: the group holds its own copy of the hold now; this process's
	// is let go, so a try of the lock succeeds once no member holds it.
	// Windows: the runner keeps it with the group's job until it releases
	// the group (keepHold).
	if !group.keepHold(hold) {
		hold.Close()
	}
	gs.track(id, group)
	rec := GroupRecord{
		ID: id, Kind: spec.Kind, Owner: spec.Owner, Pgid: group.ID(), LeaderStart: group.Started(),
		Container: spec.Container, Locks: spec.Locks, Folders: spec.Folders,
	}
	if err := gs.writeRecord(id, rec); err != nil {
		// Held, it ran nothing: its gate closed, the launcher ends by itself.
		group.Release()
		group.Signal(SigKill)
		_ = cmd.Wait()
		_ = RemoveFile(gs.HoldPath(id))
		return nil, fmt.Errorf("the group could not be written down: %w", err)
	}
	return &Child{Cmd: cmd, Group: group, Record: rec, admit: gs.Admit}, nil
}

// GroupEntry is one record found: read, or not readable (Err).
type GroupEntry struct {
	ID     string
	Record GroupRecord
	Err    error
}

// List is every group record in the folder, read or not, and the ids of
// hold files no record names (a start that ended before its record was
// written).
func (gs *Groups) List() (entries []GroupEntry, holdsAlone []string, err error) {
	names, err := os.ReadDir(gs.dir)
	if err != nil {
		return nil, nil, err
	}
	records := map[string]bool{}
	var holds []string
	for _, e := range names {
		name := e.Name()
		switch {
		case strings.HasSuffix(name, ".json"):
			id := strings.TrimSuffix(name, ".json")
			records[id] = true
			var rec GroupRecord
			err := ReadJSONFile(filepath.Join(gs.dir, name), &rec)
			if errors.Is(err, fs.ErrNotExist) {
				continue // removed since the folder was read: proven gone
			}
			if err == nil && (rec.ID != id || rec.Pgid <= 1 || rec.LeaderStart == "") {
				err = fmt.Errorf("the record %s does not name a group", name)
			}
			entries = append(entries, GroupEntry{ID: id, Record: rec, Err: err})
		case strings.HasSuffix(name, ".hold"):
			holds = append(holds, strings.TrimSuffix(name, ".hold"))
		}
	}
	for _, id := range holds {
		if !records[id] {
			holdsAlone = append(holdsAlone, id)
		}
	}
	return entries, holdsAlone, nil
}

// ErrNotGone is a group that may still have a process: its records stay.
var ErrNotGone = errors.New("the group may still have a process")

// Gone proves the group of rec gone: no process left in its id
// (verified, not taken from its leader alone), its hold file free (no
// process that kept it lives, whatever group it is in now), and no
// process of this user that carries its marker (GroupMarker: what it
// started, wherever it went, its descriptors closed). Any one unclear is
// ErrNotGone, with what was found. On Windows a group this process still
// holds is proven by its job's own count (jobProof): the runner keeps its
// hold file meanwhile.
func (gs *Groups) Gone(rec GroupRecord) error {
	gs.mu.Lock()
	g := gs.live[rec.ID]
	var proven bool
	var err error
	if g != nil {
		proven, err = g.jobProof()
	}
	gs.mu.Unlock()
	if proven {
		return err
	}
	if err := groupEmpty(rec); err != nil {
		return err
	}
	if err := holdFree(gs.HoldPath(rec.ID)); err != nil {
		return err
	}
	return noneMarked(rec.ID)
}

// Remove takes a group's record and hold file away, once Gone proved it
// gone. The record goes first: a hold alone names nothing.
func (gs *Groups) Remove(id string) error {
	if err := RemoveFile(gs.recordPath(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := RemoveFile(gs.HoldPath(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Settle takes the record of a group away when it is proven gone, and
// says so; otherwise the record stays (ErrNotGone, for a quarantine).
func (gs *Groups) Settle(rec GroupRecord) error {
	if err := gs.Gone(rec); err != nil {
		return err
	}
	return gs.Remove(rec.ID)
}

// RemoveHoldAlone takes away a hold file no record names, when no process
// holds it: what a start that failed before its record left.
func (gs *Groups) RemoveHoldAlone(id string) error {
	if _, err := os.Stat(gs.recordPath(id)); err == nil {
		return errors.New("a record names it")
	}
	if err := holdFree(gs.HoldPath(id)); err != nil {
		return err
	}
	return RemoveFile(gs.HoldPath(id))
}

// track keeps group as this process's until it is released.
func (gs *Groups) track(id string, group *ProcessGroup) {
	gs.mu.Lock()
	defer gs.mu.Unlock()
	if gs.live == nil {
		gs.live = map[string]*ProcessGroup{}
	}
	gs.live[id] = group
	group.recordedAs(id)
	group.untrack = func() {
		gs.mu.Lock()
		defer gs.mu.Unlock()
		delete(gs.live, id)
	}
}

// takeHold makes a group's hold file and locks it.
func takeHold(path string) (*os.File, error) {
	f, err := OpenLockFile(path, os.O_CREATE|os.O_EXCL)
	if err != nil {
		return nil, err
	}
	if err := TryLock(f); err != nil {
		f.Close()
		_ = RemoveFile(path)
		return nil, err
	}
	return f, nil
}

// holdFree says whether no process holds the hold file at path: a lock of
// it taken and let go at once. A file not there proves nothing.
func holdFree(path string) error {
	f, err := OpenLockFile(path, 0)
	if err != nil {
		return fmt.Errorf("%w: its hold file cannot be opened: %w", ErrNotGone, err)
	}
	defer f.Close()
	if err := TryLock(f); err != nil {
		if errors.Is(err, ErrLocked) {
			return fmt.Errorf("%w: a process holds its hold file", ErrNotGone)
		}
		return fmt.Errorf("%w: its hold file: %w", ErrNotGone, err)
	}
	return nil
}
