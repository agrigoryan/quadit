// The computer's local state, in the runner's folder (Config.Dir, the
// person's configuration folder's runner/):
//
//	runner.json          Setup: the server, the workspace, this computer and its token, its folders
//	serve.lock           held by the one runner serving
//	runs/<run>_<claim>/  a run's own files (runfiles.go)
//	refused/             the last 20 runs the server refused or no longer knew, kept for a person to look at
//	logs/<run>.log       what a run's program printed; the last 20 runs' kept
//	locks/<folder>.lock  held by the run working in a folder
//	sessions.json        each session's file as the last run left it (the session_open check)
//	plans.json           each session's to-do list as its last run left it (a resumed one goes on from it)

package runner

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agrigoryan/quadit/internal/privatefile"
)

// Setup is this computer as its runner keeps it (runner.json): written by
// the person's commands (quadit runner add, remove, forget), read by the
// serving runner, which never writes it.
type Setup struct {
	Server    string         `json:"server"` // the server's URL
	Workspace SetupWorkspace `json:"workspace"`
	Computer  string         `json:"computer"` // the computer's id on the server
	Name      string         `json:"name"`
	MachineID string         `json:"machine_id"` // made once (NewMachineID)
	// Token is the computer's token: good for the computer's own routes
	// and nothing else. The file is kept to its owner (privatefile).
	Token   string        `json:"token"`
	Folders []LocalFolder `json:"folders"`
}

// SetupWorkspace is the workspace a computer works in.
type SetupWorkspace struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// LocalFolder is the folder an agent works in for one project, kept by
// the project's id.
type LocalFolder struct {
	ProjectID string `json:"project_id"` // as the server answered
	Project   string `json:"project"`    // the project's key, as it was then: for people to read
	Path      string `json:"path"`       // the folder, as the system names it
	Label     string `json:"label"`      // what people see of it (~/devel/game)
	// Identity is the folder's (FolderIdentity) when it was added: a run
	// starts only in that very folder, and its lock is the identity's.
	Identity string `json:"identity"`
	// Mode is ModeInPlace (also when not said: a setup of before) or
	// ModeWorktree: each task then works in a worktree of its own, made
	// from Base ("": the remote's default branch) in the repository whose
	// checkout's root is Repo, starting in the same subfolder Sub of it
	// ("": its root; with /).
	Mode string `json:"mode,omitempty"`
	Base string `json:"base,omitempty"`
	Repo string `json:"repo,omitempty"`
	Sub  string `json:"sub,omitempty"`
	// Merge and Push are how a chat merges its tasks' branches into the
	// base and pushes it after, in worktree mode (C8b): "" is the default.
	Merge string `json:"merge,omitempty"`
	Push  string `json:"push,omitempty"`
}

// placeFor is where a run of a task of kind works in a folder of mode:
// ModeMain for a chat in a folder of worktree mode, else the folder's mode.
func placeFor(mode, kind string) string {
	if mode == ModeWorktree && kind == KindChat {
		return ModeMain
	}
	return mode
}

// mode is the folder's mode, ModeInPlace when not said.
func (f LocalFolder) mode() string {
	if f.Mode == ModeWorktree {
		return ModeWorktree
	}
	return ModeInPlace
}

// merge is how a chat merges its tasks' branches in the folder: MergeAsk
// when set so, else MergeAuto; "" for a folder in place.
func (f LocalFolder) merge() string {
	switch {
	case f.mode() != ModeWorktree:
		return ""
	case f.Merge == MergeAsk:
		return MergeAsk
	}
	return MergeAuto
}

// push is whether a chat pushes the base after its merge: PushNever when
// set so, else PushAfterMerge; "" for a folder in place.
func (f LocalFolder) push() string {
	switch {
	case f.mode() != ModeWorktree:
		return ""
	case f.Push == PushNever:
		return PushNever
	}
	return PushAfterMerge
}

// Spec is the folder as the server is told it.
func (f LocalFolder) Spec() FolderSpec {
	return FolderSpec{Label: f.Label, Mode: f.mode(), Base: f.Base, Merge: f.merge(), Push: f.push()}
}

// Settings say how a chat merges and pushes in the folder, in words, for
// a listing: "" for a folder in place.
func (f LocalFolder) Settings() string {
	if f.mode() != ModeWorktree {
		return ""
	}
	return "merge " + f.merge() + ", push " + f.push()
}

// CheckFolderSettings checks a folder's merge and push as a person asked
// them (quadit runner add --merge, --push; "" for each not asked, the
// default): an error says what is not a value they take, or that a folder
// in place takes neither.
func CheckFolderSettings(mode, merge, push string) error {
	switch {
	case merge != "" && merge != MergeAsk && merge != MergeAuto:
		return fmt.Errorf("--merge is %s or %s, not %q", MergeAuto, MergeAsk, merge)
	case push != "" && push != PushAfterMerge && push != PushNever:
		return fmt.Errorf("--push is %s or %s, not %q", PushAfterMerge, PushNever, push)
	case mode != ModeWorktree && (merge != "" || push != ""):
		return errors.New("--merge and --push are for worktree mode: a folder in place has no tasks' branches to merge")
	}
	return nil
}

const setupFile = "runner.json"

// ReadSetup reads the runner's folder's setup; an error that is
// fs.ErrNotExist when this computer was never set up.
func ReadSetup(dir string) (Setup, error) {
	var s Setup
	raw, err := readFile(filepath.Join(dir, setupFile))
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, fmt.Errorf("%s is not a runner's setup: %w", filepath.Join(dir, setupFile), err)
	}
	if missing := s.missing(); missing != "" {
		return s, fmt.Errorf("%w: %s has no %s; quadit runner forget --local, then set this computer up again", ErrIncompleteSetup, filepath.Join(dir, setupFile), missing)
	}
	// A value of merge or push not of the forms is never read as the
	// default (which merges and pushes): only a missing one is (C8b).
	for _, f := range s.Folders {
		if err := CheckFolderSettings(f.mode(), f.Merge, f.Push); err != nil {
			return s, fmt.Errorf("the folder %s of %s in %s: %s; nothing is read from it until it is put right there (or the field taken out, for the default)",
				f.Label, f.Project, filepath.Join(dir, setupFile), strings.TrimPrefix(strings.ReplaceAll(err.Error(), "--", ""), " "))
		}
	}
	return s, nil
}

// ErrNotThatComputer is a command given the computer it is for (quadit
// runner --computer ID) on a computer not set up as that one: nothing is
// done, and no setup is made.
var ErrNotThatComputer = errors.New("this computer is not set up as the computer given")

// ErrIncompleteSetup is a setup without a field it must have (missing):
// read as it is, for quadit runner forget --local alone.
var ErrIncompleteSetup = errors.New("this computer's setup is not whole")

// missing names a field a setup must have and does not: its server, its
// workspace's id, its computer, its token and its machine; "" when it has
// them all.
func (s Setup) missing() string {
	for _, f := range []struct{ name, value string }{
		{"server", s.Server}, {"workspace id", s.Workspace.ID}, {"computer", s.Computer}, {"token", s.Token}, {"machine id", s.MachineID},
	} {
		if strings.TrimSpace(f.value) == "" {
			return f.name
		}
	}
	return ""
}

// WriteSetup writes the setup whole, kept to its owner: it holds the
// computer's token.
func WriteSetup(dir string, s Setup) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return privatefile.Write(filepath.Join(dir, setupFile), append(raw, '\n'))
}

// ForgetSetup removes the setup and everything the runner kept: the
// computer is no longer one on this side either.
func ForgetSetup(dir string) error {
	err := os.Remove(filepath.Join(dir, setupFile))
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	// The runs of another host sharing this home are its own: left.
	keys, kerr := openRuns(dir)
	foreign := kerr != nil
	for _, k := range keys {
		if anotherHosts(dir, k) {
			foreign = true
			continue
		}
		err = errors.Join(err, dropRunFiles(dir, k))
	}
	if !foreign {
		err = errors.Join(err, os.RemoveAll(filepath.Join(dir, "runs")))
	}
	err = errors.Join(err, os.RemoveAll(filepath.Join(dir, "sessions.json")), os.RemoveAll(filepath.Join(dir, "plans.json")))
	return errors.Join(err, removeFolderState(dir))
}

// anotherHosts is whether the run's files were written by another host
// sharing this home (its record's, or its end's, host).
func anotherHosts(dir string, k runKey) bool {
	var rec runRecord
	if readJSONFile(k.record(dir), &rec) == nil && rec.Host != "" {
		return rec.Host != hostName()
	}
	var end runEnd
	if readJSONFile(k.end(dir), &end) == nil && end.Host != "" {
		return end.Host != hostName()
	}
	return false
}

// removeFolderState removes the folders' state but their locks: a lock file
// is never removed, free or not, as what waits for it, or holds it, holds
// that very file, and a new one beside it would be another lock.
func removeFolderState(dir string) error {
	entries, err := os.ReadDir(filepath.Join(dir, "locks"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		path := filepath.Join(dir, "locks", e.Name())
		if strings.HasSuffix(e.Name(), ".lock") {
			continue
		}
		if strings.HasSuffix(e.Name(), ".stuck") {
			var st stuckRun
			if readJSONFile(path, &st) == nil && st.Host != hostName() {
				continue // another host's, sharing this home: left alone
			}
		}
		_ = os.Remove(path)
	}
	_ = os.Remove(filepath.Join(dir, "locks")) // not empty: kept
	return nil
}

// joiningFile is the machine id a join uses, written down before it
// registers and removed once the setup is written: a join whose answer
// was lost may have bound the computer to it on the server, and the next
// join of the same computer must register as the same machine. It holds
// no token.
const joiningFile = "joining.json"

type joiningRecord struct {
	Format    int    `json:"format"`
	Server    string `json:"server"`
	Workspace string `json:"workspace"`
	Computer  string `json:"computer"`
	MachineID string `json:"machine_id"`
}

// JoiningMachine is the machine id a join of computer, in workspace on
// server, registers with: that of an earlier join of the same that did
// not finish, else a new one, written down before it is used.
func JoiningMachine(dir, server, workspace, computer string) (string, error) {
	var was joiningRecord
	if readJSONFile(filepath.Join(dir, joiningFile), &was) == nil && was.Format == 1 &&
		was.Server == server && was.Workspace == workspace && was.Computer == computer && checkMachineID(was.MachineID) {
		return was.MachineID, nil
	}
	rec := joiningRecord{Format: 1, Server: server, Workspace: workspace, Computer: computer, MachineID: NewMachineID()}
	raw, err := json.Marshal(rec)
	if err == nil {
		err = os.MkdirAll(dir, 0o700)
	}
	if err == nil {
		err = privatefile.Write(filepath.Join(dir, joiningFile), append(raw, '\n'))
	}
	if err != nil {
		return "", fmt.Errorf("cannot write down the machine id this join uses (%w): nothing was sent", err)
	}
	return rec.MachineID, nil
}

// JoinDone removes what a finished join wrote down (JoiningMachine).
func JoinDone(dir string) error {
	err := os.Remove(filepath.Join(dir, joiningFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// checkMachineID says whether id is a machine id's form (NewMachineID).
func checkMachineID(id string) bool {
	if len(id) != 16 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil && strings.ToLower(id) == id
}

// NewMachineID is a computer's machine id: 16 lower-case hexadecimal
// characters, made once.
func NewMachineID() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand does not fail
	return hex.EncodeToString(b[:])
}

// folderOf is the setup's folder for the project of id.
func (s Setup) folderOf(projectID string) (LocalFolder, bool) {
	for _, f := range s.Folders {
		if projectID != "" && f.ProjectID == projectID {
			return f, true
		}
	}
	return LocalFolder{}, false
}

// FolderFor is the setup's folder for a project, by its key or its id, as
// a person names it.
func (s Setup) FolderFor(project string) (LocalFolder, bool) {
	for _, f := range s.Folders {
		if f.ProjectID != "" && f.ProjectID == project {
			return f, true // an id first: it names one project for good
		}
	}
	for _, f := range s.Folders {
		if strings.EqualFold(f.Project, project) {
			return f, true
		}
	}
	return LocalFolder{}, false
}

// OpenRuns are the ids of the runs whose files are still in the runner's
// folder: running now, or left for the next serve to finish.
func OpenRuns(dir string) ([]string, error) {
	keys, err := openRuns(dir)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k.run)
	}
	return out, err
}

// errLocked is a lock another holds.
var errLocked = errors.New("held by another")

// ErrAnotherServes is a second runner asked to serve the computer one
// already serves.
var ErrAnotherServes = errors.New("another runner already serves this computer")

// takeServeLock takes serve.lock: one runner per computer and setup.
func takeServeLock(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "serve.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := tryLock(f); err != nil {
		f.Close()
		if errors.Is(err, errLocked) {
			return nil, ErrAnotherServes
		}
		return nil, err
	}
	return f, nil
}

// HoldServe takes the lock a serving runner holds, for a command that
// must not run beside one (quadit runner forget): ErrAnotherServes while
// a runner serves. Closing the file lets one serve again.
func HoldServe(dir string) (io.Closer, error) { return takeServeLock(dir) }

// HoldSetupUntil is HoldSetup that gives up once ctx ends (a stop asked
// while it waits).
func HoldSetupUntil(ctx context.Context, dir string) (io.Closer, error) {
	return holdSetupCtx(ctx, dir)
}

// setupWait is how long a command waits for another to be done with the
// setup.
const setupWait = time.Minute

// holdSetupCtx is HoldSetup that gives up when ctx ends.
func holdSetupCtx(ctx context.Context, dir string) (io.Closer, error) {
	type held struct {
		c   io.Closer
		err error
	}
	got := make(chan held, 1)
	go func() {
		c, err := HoldSetup(dir)
		got <- held{c, err}
	}()
	select {
	case h := <-got:
		return h.c, h.err
	case <-ctx.Done():
		go func() {
			if h := <-got; h.err == nil {
				h.c.Close()
			}
		}()
		return nil, ctx.Err()
	}
}

// HoldSetup takes the lock of the setup, for a command that makes it or
// reads it to write it again (quadit runner add): two at once would make
// two computers, or one would lose the other's folder. It waits while
// another command holds it, at most a minute. Closing lets it go.
func HoldSetup(dir string) (io.Closer, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "setup.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	for until := time.Now().Add(setupWait); ; {
		err := tryLock(f)
		switch {
		case err == nil:
			return f, nil
		case !errors.Is(err, errLocked) || time.Now().After(until):
			f.Close()
			if errors.Is(err, errLocked) {
				return nil, fmt.Errorf("another quadit runner command has changed the setup in %s for a minute now; try again once it is done", dir)
			}
			return nil, err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// hostName is this computer's own name, as its system says it: what
// tells two computers apart that share one home (and so one setup).
func hostName() string {
	h, _ := os.Hostname() // none: "", which is no other computer's either
	return h
}

// folderLock is the lock file of a folder, by its identity: one per
// folder, whatever its project or the path it is named by.
func folderLock(dir, identity string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Join(dir, "locks"), 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(folderState(dir, identity)+".lock", os.O_RDWR|os.O_CREATE, 0o600)
}

// folderState is where a folder's state is kept, by its identity, but
// for the ending: its lock (.lock), and what keeps it closed (.stuck).
func folderState(dir, identity string) string {
	sum := sha256.Sum256([]byte(identity))
	return filepath.Join(dir, "locks", hex.EncodeToString(sum[:8]))
}

// recordFormat is the format of a run's records: a record of another
// format is not this runner's to read.
const recordFormat = 1

// runRecord is a run's record.json: written before its program starts and
// again once it did, so a runner that stops however it stops finds,
// on its next start, the run and the program it left.
type runRecord struct {
	Format   int    `json:"format"`
	Machine  string `json:"machine"` // the computer's machine id: a record of another is left alone
	Host     string `json:"host"`    // the host's own name (hostName): a record of another host sharing the home is left alone
	Run      string `json:"run"`
	Claim    string `json:"claim"`
	Task     string `json:"task"`
	Program  string `json:"program"`
	Agent    string `json:"agent,omitempty"`     // the agent's handle
	Claimed  string `json:"claimed,omitempty"`   // when this computer claimed the run (RFC 3339, its own clock)
	Folder   string `json:"folder,omitempty"`    // the folder's path, once known
	FolderID string `json:"folder_id,omitempty"` // its identity (FolderIdentity): what its lock is by
	Holding  bool   `json:"holding,omitempty"`   // it holds its folder's lock (until then it waits for it)
	Label    string `json:"label,omitempty"`
	Worktree string `json:"worktree,omitempty"` // in worktree mode, the task's worktree
	Attempt  int    `json:"attempt"`            // the program's start in this run, from 1
	PID      int    `json:"pid,omitempty"`      // the program's process (its group's) id, once started
	Started  string `json:"start,omitempty"`    // that process's start, as the kernel keeps it (processStart)
	Session  string `json:"session,omitempty"`
	// Accepted is the accept report, once made; AcceptSent whether the
	// server took it.
	Accepted   *Accepted `json:"accepted,omitempty"`
	AcceptSent bool      `json:"accept_sent,omitempty"`
	// Chat is set for a chat's run in the main checkout of a folder of
	// worktree mode: what quadit runner merge holds a merge to (C8c).
	Chat *runChat `json:"chat,omitempty"`
}

// runChat is a chat's run in a main checkout as quadit runner merge reads
// it: the chat, the person it is for, and the tasks it handed off, as its
// claim said them.
type runChat struct {
	ID     string   `json:"id"`
	Key    string   `json:"key"`
	Asker  string   `json:"asker"`  // the person's handle
	Handed []string `json:"handed"` // the keys of the tasks the chat handed off
}

// chatOf is a chat's claim as its run's record keeps it: the tasks it
// handed off are those its work marks so and those its news is of.
func chatOf(c Claim) *runChat {
	out := &runChat{ID: c.Task.ID, Key: c.Task.Key, Asker: strings.TrimPrefix(c.AskedBy, "@"), Handed: []string{}}
	for _, w := range c.Work {
		if w.FromChat && taskKeyForm.MatchString(w.Key) && !slices.Contains(out.Handed, w.Key) {
			out.Handed = append(out.Handed, w.Key)
		}
	}
	for _, it := range c.Items {
		if it.Outcome != nil && taskKeyForm.MatchString(it.Outcome.Task) && !slices.Contains(out.Handed, it.Outcome.Task) {
			out.Handed = append(out.Handed, it.Outcome.Task)
		}
	}
	return out
}

// runEnd is a run's end.json: the end report, written before it is sent
// and kept until the server took it or said the run is no longer this
// computer's.
type runEnd struct {
	Format  int       `json:"format"`
	Machine string    `json:"machine"`
	Host    string    `json:"host"`
	Run     string    `json:"run"`
	Claim   string    `json:"claim"`
	Accept  *Accepted `json:"accept,omitempty"` // an accept report not yet delivered, sent first
	End     Ended     `json:"end"`
}

func writeJSONFile(path string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeFile(path, raw)
}

// writeFault, for tests, makes a write fail where it says so.
var writeFault atomic.Pointer[func(path string, data []byte) bool]

// writeFile writes a file of the runner's whole, its folder made first.
func writeFile(path string, data []byte) error {
	if fault := writeFault.Load(); fault != nil && (*fault)(path, data) {
		return errors.New("the write failed (a test's fault)")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return privatefile.Write(path, data)
}

func readJSONFile(path string, v any) error {
	raw, err := readFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

// readFile reads a file the runner writes. Windows refuses to open a file
// while another holds it in a way that shuts others out (a sharing
// violation): the serving runner's rename over the file, or another read
// in a program that shares no writes; that is over in moments, so the read
// is tried again for a while (busyFor) before the error is given.
func readFile(path string) ([]byte, error) {
	return readTrying(path, os.ReadFile, fileBusy)
}

// busyFor is how long a read is tried again while the file is busy, and
// busyPause the pause between tries.
const (
	busyFor   = 200 * time.Millisecond
	busyPause = 20 * time.Millisecond
)

// readTrying reads path with read, again while busy says the error is the
// file being busy, until busyFor is over.
func readTrying(path string, read func(string) ([]byte, error), busy func(error) bool) ([]byte, error) {
	until := time.Now().Add(busyFor)
	for {
		raw, err := read(path)
		if err == nil || !busy(err) || time.Now().After(until) {
			return raw, err
		}
		time.Sleep(busyPause)
	}
}

// keptLogs is how many runs' logs are kept.
const keptLogs = 20

// pruneLogs removes the logs of all but the last keptLogs runs.
func pruneLogs(dir string) {
	logs := filepath.Join(dir, "logs")
	entries, err := os.ReadDir(logs)
	if err != nil {
		return
	}
	type logFile struct {
		name string
		at   time.Time
	}
	var files []logFile
	for _, e := range entries {
		if info, err := e.Info(); err == nil && strings.HasSuffix(e.Name(), ".log") {
			files = append(files, logFile{e.Name(), info.ModTime()})
		}
	}
	slices.SortFunc(files, func(a, b logFile) int { return b.at.Compare(a.at) })
	for _, f := range files[min(len(files), keptLogs):] {
		_ = os.Remove(filepath.Join(logs, f.name)) // a log not removed is removed next time
	}
}

// sessionMarks are the session files as the last run left them, by
// session: a file changed since, and lately, is being written by something
// else (a person going on with the session in a terminal).
type sessionMarks struct {
	mu   sync.Mutex
	path string
}

// fileMark is what a session file looked like.
type fileMark struct {
	MTime int64 `json:"mtime"` // Unix milliseconds
	Size  int64 `json:"size"`
}

func (m *sessionMarks) read() map[string]fileMark {
	marks := map[string]fileMark{}
	// None yet, or unreadable: no marks, so no wait; a file holding null
	// leaves none too, never a map that cannot be written.
	if readJSONFile(m.path, &marks) != nil || marks == nil {
		marks = map[string]fileMark{}
	}
	return marks
}

// get is the mark of session, if any.
func (m *sessionMarks) get(session string) (fileMark, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mark, ok := m.read()[session]
	return mark, ok
}

// set marks the session's file as it is now; a file not there unmarks it.
func (m *sessionMarks) set(session, file string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	marks := m.read()
	if st, err := os.Stat(file); err == nil {
		marks[session] = fileMark{MTime: st.ModTime().UnixMilli(), Size: st.Size()}
	} else {
		delete(marks, session)
	}
	if len(marks) > 200 {
		// The oldest go: a session left that long is resumed without the check.
		keys := slices.SortedFunc(maps.Keys(marks), func(a, b string) int { return cmp.Compare(marks[a].MTime, marks[b].MTime) })
		for _, k := range keys[:len(marks)-200] {
			delete(marks, k)
		}
	}
	_ = writeJSONFile(m.path, marks) // a mark not kept: the next run of the session does not wait
}

// sessionPlans are the agents' to-do lists by session, as each session's
// last run left it: the program keeps its list in its session, so a
// resumed one goes on from it. The lists written last are kept, 200 at
// most and maxPlansBytes of their entries at most.
type sessionPlans struct {
	mu   sync.Mutex
	path string
}

// maxPlansBytes bounds the lists kept: one list at its bound is smaller.
const maxPlansBytes = 4 << 20

// keptPlan is a session's list, and when it was written.
type keptPlan struct {
	At    int64      `json:"at"` // Unix milliseconds
	Tasks []planTask `json:"tasks"`
}

func (p *sessionPlans) read() map[string]keptPlan {
	plans := map[string]keptPlan{}
	if readJSONFile(p.path, &plans) != nil || plans == nil {
		plans = map[string]keptPlan{} // none yet, or unreadable: a resumed session's list starts empty
	}
	return plans
}

// get is the list session's last run left, at most maxPlan entries.
func (p *sessionPlans) get(session string) []planTask {
	p.mu.Lock()
	defer p.mu.Unlock()
	tasks := p.read()[session].Tasks
	return tasks[:min(len(tasks), maxPlan)]
}

// set keeps session's list as it is now.
func (p *sessionPlans) set(session string, tasks []planTask, now time.Time) {
	if session == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	plans := p.read()
	plans[session] = keptPlan{At: now.UnixMilli(), Tasks: tasks[:min(len(tasks), maxPlan)]}
	size := 0
	for i, k := range slices.SortedFunc(maps.Keys(plans), func(a, b string) int { return cmp.Compare(plans[b].At, plans[a].At) }) {
		for _, task := range plans[k].Tasks {
			size += len(task.ID) + len(task.Subject) + len(task.Status) + 48 // its JSON's own
		}
		if k != session && (i >= 200 || size > maxPlansBytes) {
			delete(plans, k) // newest first: what is let go of is older
		}
	}
	_ = writeJSONFile(p.path, plans) // a list not kept: the session's next run starts from what it reads of it
}
