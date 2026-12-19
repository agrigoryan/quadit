// Warm sessions (Phase 5E): keep idle agent CLI processes (Claude Code with
// --input-format stream-json) alive across follow-up turns for the same
// session, account, model, and folder so follow-up turns skip CLI cold-start
// latency while preserving Quadit's per-run tokens, locking, and crash-recovery
// invariants.
//
// Invariants:
//   - A warm process never inherits worktree/source OS lock descriptors; the
//     active claim holds locks in r.locks for the duration of each turn, and
//     any operation, source change, tree inspection, or chat folder removal
//     evicts matching idle warm sessions and refuses to proceed unless every
//     matching group is proven gone.
//   - Per-run credentials are passed via a mode-0600 QUADIT_RUN_FILE written
//     before each turn and wiped before parking (failing closed to teardown if
//     wiping fails); teardown removes the file completely.
//   - Every warm process is recorded under system.Groups (Owner "warm/<id>")
//     with full place metadata so startup recovery reaps orphans after a crash
//     and quarantine records block conflicting runs.

package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

const (
	defaultWarmIdle = 5 * time.Minute
	maxWarmProcs    = 8
)

// warmKey uniquely identifies a warm process's reusable execution context. Any
// difference in program, binary path, session, workspace, agent, asker,
// account/key, home, folder, extra dirs, model, effort, or static env forces a
// fresh process.
type warmKey struct {
	program   string
	path      string
	session   string
	workspace string
	agent     string
	askedBy   string
	accountID string
	keyHash   string
	home      string
	folder    string
	dirs      string
	model     string
	effort    string
	envHash   string
}

type warmRunFile struct {
	URL       string `json:"url"`
	Token     string `json:"token"`
	Run       string `json:"run"`
	Workspace string `json:"workspace"`
}

// warmProc is one live persistent agent CLI process.
type warmProc struct {
	id          string
	key         warmKey
	sourceIDs   []string
	treeID      string
	threadID    string
	folders     []string
	cmd         *exec.Cmd
	group       *system.ProcessGroup
	record      system.GroupRecord
	pipes       *programPipes
	runFile     string
	exited      <-chan struct{}
	readersDone chan struct{}
	lastOutput  *atomic.Int64

	// outMu protects the currently attached per-turn byte-bounded LineQueue.
	// While idle (queue == nil), any unexpected stdout line sets dirtyOut so
	// the process will not be reused and the stdout reader never blocks.
	outMu    sync.Mutex
	queue    *agent.LineQueue
	outEOF   bool
	dirtyOut atomic.Bool

	stderrMu sync.Mutex
	stderr   agent.Tail
	stderrCB func(line []byte) // active turn's log/mask sink; nil while idle

	prevUsage wire.Usage // cumulative process-lifetime result usage across turns
	parkedAt  time.Time
	lastMark  *wire.SessionMark
	idleTimer *time.Timer

	closeOnce sync.Once
	closed    atomic.Bool
	gone      atomic.Bool
}

type warmClosing struct {
	proc *warmProc
	done chan struct{}
}

// warmPool holds idle warm processes indexed by warmKey and tracks in-flight
// teardowns so evictions wait until termination is proven.
type warmPool struct {
	r       *Runner
	mu      sync.Mutex
	closed  bool
	idle    map[warmKey]*warmProc
	closing map[*warmProc]*warmClosing
}

func newWarmPool(r *Runner) *warmPool {
	return &warmPool{
		r:       r,
		idle:    map[warmKey]*warmProc{},
		closing: map[*warmProc]*warmClosing{},
	}
}

func (p *warmPool) warmTTL() time.Duration {
	if p.r.t != nil && p.r.t.warmIdle > 0 {
		return p.r.t.warmIdle
	}
	return defaultWarmIdle
}

func (wp *warmProc) matchesPlace(treeID, sourceID, threadID, folder string) bool {
	if treeID != "" && wp.treeID == treeID {
		return true
	}
	if sourceID != "" && slices.Contains(wp.sourceIDs, sourceID) {
		return true
	}
	if threadID != "" && wp.threadID == threadID {
		return true
	}
	if folder != "" && slices.Contains(wp.folders, folder) {
		return true
	}
	return false
}

// take pops an idle warm process matching key (if one exists, is still alive,
// and emitted no unexpected output while idle). Returns nil on a miss.
func (p *warmPool) take(key warmKey) *warmProc {
	p.mu.Lock()
	wp := p.idle[key]
	if wp != nil {
		delete(p.idle, key)
		if wp.idleTimer != nil {
			wp.idleTimer.Stop()
			wp.idleTimer = nil
		}
	}
	p.mu.Unlock()
	if wp == nil {
		return nil
	}
	if !system.ChanOpen(wp.exited) || wp.closed.Load() || wp.dirtyOut.Load() {
		p.teardown(wp, false)
		return nil
	}
	return wp
}

// park puts a healthy warm process back into the idle pool with an expiry timer
// and enforces maxWarmProcs by evicting the oldest idle entry. Fails closed to
// teardown if wiping credentials fails or if the runner is shutting down.
func (p *warmPool) park(wp *warmProc) {
	if wp == nil || wp.closed.Load() || !system.ChanOpen(wp.exited) || wp.dirtyOut.Load() {
		p.teardown(wp, false)
		return
	}
	if err := wipeRunFile(wp.runFile); err != nil {
		p.r.log.Warn("warm run file could not be wiped before parking; tearing down warm process", "warm", wp.id, "err", err)
		p.teardown(wp, false)
		return
	}
	wp.setStderrSink(nil)
	wp.parkedAt = time.Now()

	var evict []*warmProc
	p.mu.Lock()
	if p.closed || p.r.holdLost() {
		p.mu.Unlock()
		p.teardown(wp, false)
		return
	}
	if old := p.idle[wp.key]; old != nil && old != wp {
		if old.idleTimer != nil {
			old.idleTimer.Stop()
		}
		delete(p.idle, wp.key)
		evict = append(evict, old)
	}
	ttl := p.warmTTL()
	key := wp.key
	wp.idleTimer = time.AfterFunc(ttl, func() {
		p.evictExact(key, wp)
	})
	p.idle[key] = wp
	for len(p.idle) > maxWarmProcs {
		var oldestKey warmKey
		var oldest *warmProc
		for k, cand := range p.idle {
			if cand == wp {
				continue
			}
			if oldest == nil || cand.parkedAt.Before(oldest.parkedAt) {
				oldestKey, oldest = k, cand
			}
		}
		if oldest == nil {
			break
		}
		if oldest.idleTimer != nil {
			oldest.idleTimer.Stop()
		}
		delete(p.idle, oldestKey)
		evict = append(evict, oldest)
	}
	p.mu.Unlock()

	for _, e := range evict {
		p.teardown(e, false)
	}
}

func (p *warmPool) evictExact(key warmKey, target *warmProc) {
	p.mu.Lock()
	cur := p.idle[key]
	if cur != target {
		p.mu.Unlock()
		return
	}
	delete(p.idle, key)
	if cur.idleTimer != nil {
		cur.idleTimer.Stop()
		cur.idleTimer = nil
	}
	p.mu.Unlock()
	p.teardown(cur, false)
}

// evictPlace terminates and settles any idle or in-flight-teardown warm
// sessions matching treeID, sourceID, threadID, or folder. Returns true only
// when every matching warm process is proven gone.
func (p *warmPool) evictPlace(treeID, sourceID, threadID, folder string) bool {
	if p == nil {
		return true
	}
	var victims []*warmProc
	var inflight []*warmClosing
	p.mu.Lock()
	for k, wp := range p.idle {
		if wp.matchesPlace(treeID, sourceID, threadID, folder) {
			if wp.idleTimer != nil {
				wp.idleTimer.Stop()
				wp.idleTimer = nil
			}
			delete(p.idle, k)
			victims = append(victims, wp)
		}
	}
	for _, c := range p.closing {
		if c.proc.matchesPlace(treeID, sourceID, threadID, folder) {
			inflight = append(inflight, c)
		}
	}
	p.mu.Unlock()

	allGone := true
	for _, wp := range victims {
		if !p.teardown(wp, false) {
			allGone = false
		}
	}
	for _, c := range inflight {
		<-c.done
		if !c.proc.gone.Load() {
			allGone = false
		}
	}
	return allGone
}

// evictSession removes any idle warm session for sessionID (for example when
// warm sessions are disabled or a session is invalidated).
func (p *warmPool) evictSession(sessionID string) bool {
	if p == nil || sessionID == "" {
		return true
	}
	var victims []*warmProc
	var inflight []*warmClosing
	p.mu.Lock()
	for k, wp := range p.idle {
		if k.session == sessionID {
			if wp.idleTimer != nil {
				wp.idleTimer.Stop()
				wp.idleTimer = nil
			}
			delete(p.idle, k)
			victims = append(victims, wp)
		}
	}
	for _, c := range p.closing {
		if c.proc.key.session == sessionID {
			inflight = append(inflight, c)
		}
	}
	p.mu.Unlock()

	allGone := true
	for _, wp := range victims {
		if !p.teardown(wp, false) {
			allGone = false
		}
	}
	for _, c := range inflight {
		<-c.done
		if !c.proc.gone.Load() {
			allGone = false
		}
	}
	return allGone
}

// evictStaleForKey tears down any idle warm processes that belong to the same
// session or accountID with an obsolete key (for example after an API-key
// rotation or model change).
func (p *warmPool) evictStaleForKey(key warmKey) {
	if p == nil {
		return
	}
	var victims []*warmProc
	p.mu.Lock()
	for k, wp := range p.idle {
		staleSession := key.session != "" && k.session == key.session && k != key
		staleAccountKey := key.accountID != "" && k.accountID == key.accountID && k.keyHash != key.keyHash
		if staleSession || staleAccountKey {
			if wp.idleTimer != nil {
				wp.idleTimer.Stop()
				wp.idleTimer = nil
			}
			delete(p.idle, k)
			victims = append(victims, wp)
		}
	}
	p.mu.Unlock()
	for _, wp := range victims {
		p.teardown(wp, false)
	}
}

// closeAll marks the pool closed and terminates and settles every idle warm
// session (on runner shutdown or fence loss).
func (p *warmPool) closeAll() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.closed = true
	victims := make([]*warmProc, 0, len(p.idle))
	for k, wp := range p.idle {
		if wp.idleTimer != nil {
			wp.idleTimer.Stop()
			wp.idleTimer = nil
		}
		delete(p.idle, k)
		victims = append(victims, wp)
	}
	inflight := make([]*warmClosing, 0, len(p.closing))
	for _, c := range p.closing {
		inflight = append(inflight, c)
	}
	p.mu.Unlock()
	for _, wp := range victims {
		p.teardown(wp, false)
	}
	for _, c := range inflight {
		<-c.done
	}
}

// teardown closes a warm process cleanly (EOF on stdin, then Infra ladder if
// needed; or Force ladder immediately when force is true), abandons any active
// line queue so readers unblock immediately, reaps its leader, deletes its run
// file, and settles its group record (quarantining if not proven gone).
// Returns true if the group is proven gone.
func (p *warmPool) teardown(wp *warmProc, force bool) bool {
	if wp == nil {
		return true
	}
	var entry *warmClosing
	p.mu.Lock()
	if existing := p.closing[wp]; existing != nil {
		p.mu.Unlock()
		<-existing.done
		return wp.gone.Load()
	}
	entry = &warmClosing{proc: wp, done: make(chan struct{})}
	p.closing[wp] = entry
	p.mu.Unlock()

	defer func() {
		close(entry.done)
		p.mu.Lock()
		delete(p.closing, wp)
		p.mu.Unlock()
	}()

	wp.closeOnce.Do(func() {
		wp.closed.Store(true)
		wp.detachAndAbandonQueue()
		_ = os.Remove(wp.runFile)
		wp.pipes.closeIn.Do(func() { _ = wp.pipes.inWrite.Close() })
		gone := true
		if force {
			gone = p.r.t.ladders.Ladder(wp.group, p.r.t.ladders.Force, wp.exited)
		} else {
			// Give the process a short grace window to exit cleanly on stdin EOF.
			if !within(wp.exited, 500*time.Millisecond) {
				gone = p.r.t.ladders.Ladder(wp.group, p.r.t.ladders.Infra, wp.exited)
			}
			if gone && wp.group.Alive() {
				gone = p.r.t.ladders.Ladder(wp.group, p.r.t.ladders.Infra, wp.exited)
			}
		}
		wp.pipes.closeReads()
		within(wp.readersDone, p.r.t.drain)
		wp.group.Release()
		if gone {
			_ = wp.cmd.Wait()
			deadline := time.Now().Add(p.r.t.goneWithin)
			for p.r.groupGone(wp.record) != nil {
				if !time.Now().Before(deadline) {
					gone = false
					break
				}
				time.Sleep(p.r.t.ladders.Poll)
			}
		} else {
			go func() { _ = wp.cmd.Wait() }()
		}
		wp.gone.Store(gone)
		if gone {
			_ = p.r.groups.Remove(wp.record.ID)
		} else {
			k := &retained{key: "rec/" + wp.record.Owner, owns: ownedBy(wp.record.Owner), known: []system.GroupRecord{wp.record}}
			p.r.retain(k)
			p.r.Wake()
		}
	})
	return wp.gone.Load()
}

func (wp *warmProc) attachQueue(q *agent.LineQueue) bool {
	wp.outMu.Lock()
	defer wp.outMu.Unlock()
	if wp.outEOF {
		return false
	}
	wp.queue = q
	return true
}

func (wp *warmProc) detachQueue(q *agent.LineQueue) {
	wp.outMu.Lock()
	if wp.queue == q {
		wp.queue = nil
	}
	wp.outMu.Unlock()
}

func (wp *warmProc) detachAndAbandonQueue() {
	wp.outMu.Lock()
	q := wp.queue
	wp.queue = nil
	wp.outMu.Unlock()
	if q != nil {
		q.Abandon()
	}
}

func (wp *warmProc) setStderrSink(cb func([]byte)) {
	wp.stderrMu.Lock()
	wp.stderrCB = cb
	wp.stderrMu.Unlock()
}

func (wp *warmProc) resetStderr() {
	wp.stderrMu.Lock()
	wp.stderr = agent.Tail{}
	wp.stderrMu.Unlock()
}

func (wp *warmProc) stderrBytes() []byte {
	wp.stderrMu.Lock()
	defer wp.stderrMu.Unlock()
	return wp.stderr.Bytes()
}

// cleanupWarmRunFiles removes abandoned warm-*.json and .warm-run-* files left
// in locksDir after a runner crash before admitting new work.
func cleanupWarmRunFiles(locksDir string) {
	entries, err := os.ReadDir(locksDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if (strings.HasPrefix(name, "warm-") && strings.HasSuffix(name, ".json")) || strings.HasPrefix(name, ".warm-run-") {
			_ = os.Remove(filepath.Join(locksDir, name))
		}
	}
}

func writeRunFile(path string, rf warmRunFile) error {
	raw, err := json.Marshal(rf)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".warm-run-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if runtime.GOOS != "windows" {
		if err := tmp.Chmod(0o600); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
			return err
		}
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func wipeRunFile(path string) error {
	if path == "" {
		return nil
	}
	return writeRunFile(path, warmRunFile{})
}

func sha256Hex(s string) string {
	if s == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// warmProgramEnv builds the process environment for a warm process: identical
// to programEnv except QUADIT_TOKEN and QUADIT_RUN are omitted and replaced by
// QUADIT_RUN_FILE so per-run tokens can be swapped atomically across turns.
func (c *claim) warmProgramEnv(runFile string) ([]string, string) {
	base := c.programEnv()
	out := make([]string, 0, len(base)+1)
	static := make([]string, 0, len(base))
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		upper := system.EnvName(name)
		if upper == "QUADIT_TOKEN" || upper == "QUADIT_RUN" || upper == "QUADIT_RUN_FILE" {
			continue
		}
		out = append(out, kv)
		static = append(static, kv)
	}
	slices.Sort(static)
	out = append(out, "QUADIT_RUN_FILE="+runFile)
	return out, sha256Hex(strings.Join(static, "\x00"))
}

func (c *claim) buildWarmKey(spec agent.RunSpec, envHash string) warmKey {
	dirs := slices.Clone(spec.Dirs)
	slices.Sort(dirs)
	sess := spec.Resume
	if sess == "" {
		sess = spec.Session
	}
	return warmKey{
		program:   c.prog.Name(),
		path:      c.path,
		session:   sess,
		workspace: c.g.Workspace,
		agent:     c.g.Agent.Handle,
		askedBy:   c.g.AskedBy,
		accountID: c.g.Agent.AccountID,
		keyHash:   sha256Hex(c.g.Agent.APIKey),
		home:      c.home,
		folder:    spec.Folder,
		dirs:      strings.Join(dirs, "\x00"),
		model:     spec.Model,
		effort:    spec.Effort,
		envHash:   envHash,
	}
}

// dedupFolders preserves tagged Place metadata when the same path appears twice
// (for example an in-place run where working dir == source path).
func dedupFolders(in []system.GroupFolder) []system.GroupFolder {
	out := make([]system.GroupFolder, 0, len(in))
	idx := map[string]int{}
	for _, f := range in {
		if i, ok := idx[f.Path]; ok {
			if out[i].Place == (system.Place{}) && f.Place != (system.Place{}) {
				out[i] = f
			}
			continue
		}
		idx[f.Path] = len(out)
		out = append(out, f)
	}
	return out
}

// attemptWarm runs one attempt using a warm persistent process (reusing an
// idle matching process if available, or spawning a new warm process).
func (c *claim) attemptWarm(ctx context.Context, wp agent.WarmProgram, spec agent.RunSpec, prompt string, n int) (agent.Outcome, attemptEnd, error) {
	r := c.r
	spec.Warm = true

	// Build a temporary env hash (without the per-process runFile path) to look up
	// an existing idle warm process.
	_, envHash := c.warmProgramEnv("")
	key := c.buildWarmKey(spec, envHash)

	var proc *warmProc
	reused := false
	if spec.Resume != "" {
		if cand := r.warm.take(key); cand != nil {
			// Verify the session file on disk was not modified externally while idle.
			if curMark := c.sessionMark(spec.Resume); cand.lastMark != nil && curMark != nil && *cand.lastMark != *curMark {
				c.log.Line("attempt", fmt.Sprintf("%d: warm session %s changed externally; tearing down for cold resume", n, cand.id))
				r.warm.teardown(cand, false)
			} else {
				proc = cand
				reused = true
			}
		}
	}

	if proc != nil {
		out, how, retryCold, err := c.runOnWarm(ctx, wp, proc, spec, prompt, n, true)
		if !retryCold {
			return out, how, err
		}
		// Stale idle process died before accepting the turn: tear down and start fresh.
		c.log.Line("attempt", fmt.Sprintf("%d: warm process %s could not take turn; falling back to fresh warm start", n, proc.id))
		r.warm.teardown(proc, false)
		reused = false
	}

	// Evict any obsolete idle warm process for the same session or rotated account key.
	r.warm.evictStaleForKey(key)

	// Start a fresh warm process.
	proc, end, err := c.startWarmProc(ctx, spec, key, n)
	if err != nil || end != endedItself {
		if end == endedItself {
			return agent.Outcome{Kind: agent.OutcomeFailed, Detail: err.Error()}, endedItself, nil
		}
		return agent.Outcome{Kind: agent.OutcomeFailed, Detail: errString(err)}, end, err
	}
	out, how, _, err := c.runOnWarm(ctx, wp, proc, spec, prompt, n, reused)
	return out, how, err
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (c *claim) startWarmProc(ctx context.Context, spec agent.RunSpec, key warmKey, n int) (*warmProc, attemptEnd, error) {
	r := c.r
	args := c.prog.Command(spec)
	c.log.Line("attempt", fmt.Sprintf("%d: warm %s %s", n, c.path, c.masked(strings.Join(args, " "))))

	warmID := id.New()
	runFile := filepath.Join(r.path(dirLocks), "warm-"+warmID+".json")
	if err := writeRunFile(runFile, warmRunFile{URL: r.d.RunURL, Token: c.g.Token, Run: c.ref.Run, Workspace: c.g.Workspace}); err != nil {
		return nil, endedNotStarted, fmt.Errorf("write warm run file: %w", err)
	}
	env, _ := c.warmProgramEnv(runFile)
	cmd, err := system.ProgramCommand(context.WithoutCancel(ctx), c.path, args)
	if err == nil {
		err = system.CanStartIn(c.path, c.place.folder)
	}
	if err != nil {
		_ = os.Remove(runFile)
		c.log.Line("attempt", "not started: "+err.Error())
		return nil, endedItself, err
	}
	cmd.Dir = c.place.folder
	cmd.Env = env

	pipes, err := newProgramPipes()
	if err != nil {
		_ = os.Remove(runFile)
		return nil, endedItself, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = pipes.inRead, pipes.outWrite, pipes.errWrite

	if end := c.endNow(); end != endedItself {
		pipes.close()
		_ = os.Remove(runFile)
		return nil, end, nil
	}
	if err := c.launchCheck(); err != nil {
		pipes.close()
		_ = os.Remove(runFile)
		return nil, endedSourceNotReady, err
	}

	// Warm processes do NOT inherit OS lock FDs (Inherit: nil) so idle processes
	// never block merges/removals/source changes, but they record full Locks and
	// deduplicated tagged Folders metadata so quarantine records block conflicting
	// runs if a warm group cannot be stopped.
	child, err := r.groups.Start(cmd, system.GroupSpec{
		Kind:    system.GroupProgram,
		Owner:   "warm/" + warmID,
		Locks:   c.held(),
		Folders: dedupFolders(c.place.folders()),
	})
	pipes.started()
	if errors.Is(err, system.ErrFolderMoved) {
		pipes.close()
		_ = os.Remove(runFile)
		return nil, endedSourceNotReady, err
	}
	if err != nil {
		pipes.close()
		_ = os.Remove(runFile)
		c.log.Line("attempt", "not started: "+err.Error())
		return nil, endedNotStarted, err
	}
	group := child.Group
	abandon := func() {
		group.Release()
		group.Signal(system.SigKill)
		_ = cmd.Wait()
		pipes.close()
		_ = os.Remove(runFile)
		_ = r.groups.Remove(child.Record.ID)
	}

	if end := c.endNow(); end != endedItself {
		abandon()
		return nil, end, nil
	}
	if !c.launched {
		if err := r.retry(c.until(ctx), "launched", func() error { return r.eng.Launched(c.ref) }); err != nil {
			abandon()
			if end := c.endNow(); end != endedItself {
				return nil, end, nil
			}
			return nil, endedRefused, err
		}
		c.launched = true
	}
	if end := c.endNow(); end != endedItself {
		abandon()
		return nil, end, nil
	}
	if err := child.Run(); err != nil {
		abandon()
		return nil, endedNotStarted, fmt.Errorf("the program could not be let go: %w", err)
	}
	c.attemptN = n
	r.log.Info("a warm session program started", c.logAttrs("warm", warmID)...)
	switch group.LaunchSaid(system.LaunchWithin, c.forceAsked) {
	case system.LaunchFolderMoved:
		abandon()
		return nil, endedSourceNotReady, system.ErrFolderMoved
	case system.LaunchStalled:
		c.log.Line("attempt", fmt.Sprintf("%d: the launcher did not say within %s whether it started the program: taken as started", n, system.LaunchWithin))
	}

	var srcIDs, folders []string
	if c.place.folder != "" {
		folders = append(folders, c.place.folder)
	}
	if c.place.main != nil {
		if c.place.main.ID != "" {
			srcIDs = append(srcIDs, c.place.main.ID)
		}
		if c.place.main.Path != "" && !slices.Contains(folders, c.place.main.Path) {
			folders = append(folders, c.place.main.Path)
		}
	}
	for _, a := range c.place.attached {
		if a.ID != "" && !slices.Contains(srcIDs, a.ID) {
			srcIDs = append(srcIDs, a.ID)
		}
		if a.Path != "" && !slices.Contains(folders, a.Path) {
			folders = append(folders, a.Path)
		}
	}
	var treeID, threadID string
	if c.place.tree != nil {
		treeID = c.place.tree.id
	}
	if c.place.chat {
		threadID = c.g.Chat.ID
	}
	wp := &warmProc{
		id:          warmID,
		key:         key,
		sourceIDs:   srcIDs,
		treeID:      treeID,
		threadID:    threadID,
		folders:     folders,
		cmd:         cmd,
		group:       group,
		record:      child.Record,
		pipes:       pipes,
		runFile:     runFile,
		exited:      group.LeaderEnded(),
		readersDone: make(chan struct{}),
		lastOutput:  &atomic.Int64{},
	}
	wp.lastOutput.Store(int64(r.d.Clock.Awake()))

	// Persistent stdout/stderr reader goroutines live for the lifetime of wp.
	// Stdout feeds whichever byte-bounded LineQueue is attached for the active
	// turn (and never blocks when idle).
	var rwg sync.WaitGroup
	rwg.Add(2)
	go func() {
		defer rwg.Done()
		defer func() {
			wp.outMu.Lock()
			wp.outEOF = true
			q := wp.queue
			wp.queue = nil
			wp.outMu.Unlock()
			if q != nil {
				q.End()
			}
		}()
		agent.EachLine(pipes.outRead, func(line []byte, discarded bool) {
			wp.lastOutput.Store(int64(r.d.Clock.Awake()))
			wp.outMu.Lock()
			q := wp.queue
			wp.outMu.Unlock()
			if q != nil {
				q.Add(agent.OutputLine{Text: line, Discarded: discarded})
			} else {
				wp.dirtyOut.Store(true)
			}
		})
	}()
	go func() {
		defer rwg.Done()
		agent.EachLine(pipes.errRead, func(line []byte, _ bool) {
			wp.lastOutput.Store(int64(r.d.Clock.Awake()))
			wp.stderrMu.Lock()
			cb := wp.stderrCB
			wp.stderr.Add(line)
			wp.stderrMu.Unlock()
			if cb != nil {
				cb(line)
			}
		})
	}()
	go func() {
		rwg.Wait()
		close(wp.readersDone)
	}()
	return wp, endedItself, nil
}

// runOnWarm executes one turn on an already-started warm process. If reused is
// true and writing the prompt fails before any work begins, retryCold returns
// true so attemptWarm can transparently fall back to a cold start.
func (c *claim) runOnWarm(ctx context.Context, wp agent.WarmProgram, proc *warmProc, spec agent.RunSpec, prompt string, n int, reused bool) (agent.Outcome, attemptEnd, bool, error) {
	r := c.r
	t := r.t

	// Guarantee that a checked-out warm process is torn down if anything panics
	// before ownership is explicitly returned to the pool or closed.
	owned := true
	defer func() {
		if owned {
			r.warm.teardown(proc, true)
		}
	}()

	if reused {
		if end := c.endNow(); end != endedItself {
			owned = false
			r.warm.park(proc)
			return agent.Outcome{Kind: agent.OutcomeFailed}, end, false, nil
		}
		if err := c.launchCheck(); err != nil {
			owned = false
			r.warm.teardown(proc, false)
			return agent.Outcome{Kind: agent.OutcomeFailed, Detail: err.Error()}, endedSourceNotReady, false, err
		}
		if !c.launched {
			if err := r.retry(c.until(ctx), "launched", func() error { return r.eng.Launched(c.ref) }); err != nil {
				owned = false
				r.warm.park(proc)
				if end := c.endNow(); end != endedItself {
					return agent.Outcome{Kind: agent.OutcomeFailed}, end, false, nil
				}
				return agent.Outcome{Kind: agent.OutcomeFailed, Detail: err.Error()}, endedRefused, false, err
			}
			c.launched = true
		}
		if end := c.endNow(); end != endedItself {
			owned = false
			r.warm.park(proc)
			return agent.Outcome{Kind: agent.OutcomeFailed}, end, false, nil
		}
		if err := writeRunFile(proc.runFile, warmRunFile{URL: r.d.RunURL, Token: c.g.Token, Run: c.ref.Run, Workspace: c.g.Workspace}); err != nil {
			owned = false
			return agent.Outcome{Kind: agent.OutcomeFailed, Detail: err.Error()}, endedItself, true, nil
		}
		c.attemptN = n
		c.log.Line("attempt", fmt.Sprintf("%d: reusing warm session %s", n, proc.id))
		r.log.Info("a run reused a warm session", c.logAttrs("warm", proc.id)...)
	}

	proc.resetStderr()
	proc.setStderrSink(func(line []byte) {
		c.log.Line("err", c.loggable(line))
	})
	defer proc.setStderrSink(nil)

	stage := wire.StageStarting
	if spec.Resume != "" {
		stage = wire.StageResuming
	}
	c.transcript.setStage(stage)

	payload, err := wp.WarmPrompt(prompt)
	if err != nil {
		owned = false
		r.warm.teardown(proc, false)
		return agent.Outcome{Kind: agent.OutcomeFailed, Detail: err.Error()}, endedItself, false, nil
	}

	spec.PrevUsage = proc.prevUsage
	reader := c.prog.Reader(spec)
	turnReader, _ := reader.(agent.TurnReader)

	lines := agent.NewLineQueue()
	if !proc.attachQueue(lines) {
		if reused {
			owned = false
			return agent.Outcome{Kind: agent.OutcomeFailed, Detail: "warm process stdout already closed"}, endedItself, true, nil
		}
		owned = false
		r.warm.teardown(proc, false)
		return agent.Outcome{Kind: agent.OutcomeFailed, Detail: "warm process stdout closed before prompt"}, endedItself, false, nil
	}

	if err := writeWarmLine(proc.pipes.inWrite, payload, t.promptWrite); err != nil {
		proc.detachQueue(lines)
		lines.Abandon()
		if reused {
			owned = false
			return agent.Outcome{Kind: agent.OutcomeFailed, Detail: err.Error()}, endedItself, true, nil
		}
		owned = false
		r.warm.teardown(proc, false)
		return agent.Outcome{Kind: agent.OutcomeFailed, Detail: err.Error()}, endedItself, false, nil
	}

	caffeinate := r.tools.Caffeinate
	if r.t.asleep {
		caffeinate = ""
	}
	awake := system.KeepAwake(ctx, system.Awake{Groups: r.groups, Caffeinate: caffeinate, Dir: r.path(dirProbe), Owner: c.owner()}, proc.group.ID())
	defer awake()

	proc.lastOutput.Store(int64(r.d.Clock.Awake()))

	// Separate output actor goroutine keeps the lifecycle watchdog responsive
	// even if c.transcript.waitRoom() blocks under backpressure.
	var abandoned atomic.Bool
	var turnEnded atomic.Bool
	var eofSeen atomic.Bool
	acted := make(chan struct{})
	c.goSafe("the warm program's lines", func() {
		defer close(acted)
		bgClosed := false
		for {
			line, ok := lines.Next()
			if !ok {
				eofSeen.Store(true)
				return
			}
			if abandoned.Load() {
				return
			}
			if line.Discarded {
				c.log.Line("out", "(a line too long to read, passed over)")
				reader.Lost()
				c.sawEvents([]agent.Event{agent.UnreadableLine{}})
				continue
			}
			c.log.Line("out", c.loggable(c.prog.Logged(line.Text)))
			c.transcript.waitRoom()
			if abandoned.Load() {
				return
			}
			c.sawEvents(reader.Line(line.Text))
			if turnReader != nil {
				if turnReader.BackgroundUsed() && !bgClosed {
					// Background subagent started: close stdin so Claude runs to
					// its final post-notification result and exits cleanly on EOF.
					bgClosed = true
					proc.pipes.closeIn.Do(func() { _ = proc.pipes.inWrite.Close() })
				}
				if turnReader.TurnEnded() {
					turnEnded.Store(true)
					proc.detachQueue(lines)
					return
				}
			}
		}
	})

	how := endedItself
	tick := time.NewTicker(t.watchdogTick)
	defer tick.Stop()

watch:
	for {
		if isClosed(c.forceAsked) {
			how = endedByStop
			break watch
		}
		select {
		case <-acted:
			if c.stopped() {
				how = endedByStop
			}
			break watch
		case <-proc.exited:
			if c.stopped() {
				how = endedByStop
			}
			break watch
		case <-c.forceAsked:
			how = endedByStop
			break watch
		case <-c.stopAsked:
			how = endedByStop
			break watch
		case <-r.lost:
			how = endedLost
			break watch
		case <-c.superseded:
			how = endedSuperseded
			break watch
		case <-ctx.Done():
			how = endedInfra
			break watch
		case <-tick.C:
			if r.d.Clock.Awake()-time.Duration(proc.lastOutput.Load()) >= t.idle {
				how = endedIdle
				if c.stopped() || isClosed(c.forceAsked) {
					how = endedByStop
				}
				break watch
			}
		}
	}

	// If the leader exited before the actor finished draining buffered lines,
	// allow a bounded drain (matching the cold attempt path).
	cut := false
	stuckReading := false
	if how == endedItself && !turnEnded.Load() && system.ChanOpen(acted) {
		if !within(acted, t.drain) {
			cut = true
		}
	}
	if system.ChanOpen(acted) {
		proc.detachQueue(lines)
		abandoned.Store(true)
		lines.Abandon()
		if !within(acted, t.drain) {
			stuckReading = true
		}
	} else {
		proc.detachQueue(lines)
	}
	cut = cut || lines.Lost()
	if cut || stuckReading {
		c.sawEvents([]agent.Event{agent.UnreadableLine{}})
		c.log.Line("attempt", fmt.Sprintf("%d: its output was not all read: what it did is not known, so it is not started again", n))
	}

	canPark := how == endedItself && turnEnded.Load() && !eofSeen.Load() && !cut && !stuckReading &&
		turnReader != nil && turnReader.TurnDone() &&
		c.g.WarmSession && !r.holdLost() && ctx.Err() == nil && system.ChanOpen(proc.exited)

	if canPark {
		out := reader.End(0, proc.stderrBytes())
		out.Final, out.Detail = c.masked(out.Final), c.masked(out.Detail)
		proc.prevUsage = turnReader.RawResultUsage()
		owned = false
		if sess := c.currentSession(); sess != "" {
			proc.key.session = sess
			proc.lastMark = c.sessionMark(sess)
			r.warm.park(proc)
		} else {
			r.warm.teardown(proc, false)
		}
		c.log.Line("attempt", fmt.Sprintf("%d ended (warm parked): %s", n, out.Detail))
		return out, endedItself, false, nil
	}

	// Not parkable: tear down the warm process completely and settle its group.
	owned = false
	gone := r.warm.teardown(proc, isClosed(c.forceAsked))
	exit := -1
	if proc.cmd.ProcessState != nil {
		exit = proc.cmd.ProcessState.ExitCode()
	}
	if !gone && how != endedLost && how != endedSuperseded {
		how = endedLeft
	}
	var out agent.Outcome
	if stuckReading {
		out = agent.Outcome{Kind: agent.OutcomeFailed, Detail: "its output could not all be read: what acts on it did not end"}
	} else {
		out = reader.End(exit, proc.stderrBytes())
		out.Final, out.Detail = c.masked(out.Final), c.masked(out.Detail)
	}
	if cut && out.Kind == agent.OutcomeOK {
		out.Kind, out.Detail = agent.OutcomeFailed, "its output was not all read before it was let go of"
	}
	c.log.Line("attempt", fmt.Sprintf("%d ended (warm closed): exit %d, %s", n, exit, out.Detail))
	return out, how, false, nil
}

func writeWarmLine(f *os.File, payload []byte, within time.Duration) error {
	var cut *time.Timer
	if f.SetWriteDeadline(time.Now().Add(within)) != nil {
		cut = time.AfterFunc(within, func() { _ = f.Close() })
	}
	n, err := f.Write(payload)
	if cut != nil {
		cut.Stop()
	}
	_ = f.SetWriteDeadline(time.Time{})
	if err == nil && n < len(payload) {
		return fmt.Errorf("short write to warm stdin (%d of %d bytes)", n, len(payload))
	}
	return err
}
