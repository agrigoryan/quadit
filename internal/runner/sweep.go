// The sweep (W11): at start and every while the runner looks at its
// worktrees, tells the server their state, learns which tasks are closed,
// and removes what nothing keeps (W10), checked again under the
// worktree's lock just before. What it keeps it says.

package runner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// gitReady says, once a Serve, whether the git on this computer makes
// worktrees.
func (s *serving) gitReady(ctx context.Context) error {
	s.gitOnce.Do(func() {
		if s.gitErr = place.CheckGit(ctx, s.env); s.gitErr == nil {
			s.hooks, s.gitErr = place.NoHooksDir(s.cfg.Dir)
		}
	})
	return s.gitErr
}

// fetched notes that the base branch of the repository was fetched now;
// fetchDue is whether the sweep fetches it again.
func (s *serving) fetched(repo, base string) {
	s.localMu.Lock()
	defer s.localMu.Unlock()
	if s.fetchedAt == nil {
		s.fetchedAt = map[string]time.Time{}
	}
	s.fetchedAt[repo+"\x00"+base] = time.Now()
}

func (s *serving) fetchDue(repo, base string) bool {
	s.localMu.Lock()
	defer s.localMu.Unlock()
	at, ok := s.fetchedAt[repo+"\x00"+base]
	return !ok || time.Since(at) >= s.times.fetchEvery
}

// sweepLoop sweeps at once, then every sweepEvery, until ctx ends.
func (s *serving) sweepLoop(ctx context.Context) {
	for {
		s.sweep(ctx)
		timer := time.NewTimer(s.times.sweepEvery)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// looked is a worktree as a sweep looked at it, and as it is told.
type looked struct {
	rec  place.WorktreeRecord
	look place.WorktreeLook
	held wire.HeldWorktree
}

// heldHere are the records of the worktrees this computer holds, of the
// folder of that identity alone when one is given.
func (s *serving) heldHere(folder string) []place.WorktreeRecord {
	var recs []place.WorktreeRecord
	for _, w := range place.WorktreeRecords(s.cfg.Dir) {
		if w.Machine == s.machine && (folder == "" || w.Folder == folder) {
			recs = append(recs, w)
		}
	}
	return recs
}

// lookAtAll looks at worktrees, their bases fetched first when due: each
// looked at, and one entry a task to tell. ok is false when the look was
// cut short.
func (s *serving) lookAtAll(ctx context.Context, recs []place.WorktreeRecord) (all []looked, held []wire.HeldWorktree, ok bool) {
	s.fetchBases(ctx, recs)
	told := map[string]bool{} // one entry a task
	for _, w := range recs {
		if ctx.Err() != nil {
			return nil, nil, false
		}
		l := place.LookAt(ctx, s.env, w, true)
		if l.Unread != nil && ctx.Err() == nil {
			s.say(w.Key, "its worktree %s could not be read: %s", w.Label, place.GitWords(l.Unread))
		}
		h := wire.HeldWorktree{Task: w.Task, Key: w.Key, Branch: w.Branch, Base: w.Base, Tree: l.Tree, Bytes: l.Bytes, Kept: s.keptNow(w, l, false)}
		all = append(all, looked{w, l, h})
		if h.Task != "" && !told[h.Task] {
			told[h.Task] = true
			held = append(held, h)
		}
	}
	return all, held, true
}

// tellFolder tells the server the worktrees of one folder as they are
// now, once a run in its main checkout ended (which may have merged their
// branches there, C8a), so the tasks that wait on them go on: told only.
// Nothing is removed, and the removals not yet told are left to the
// clock's sweep.
func (s *serving) tellFolder(ctx context.Context, folder string) {
	s.sweepMu.Lock()
	defer s.sweepMu.Unlock()
	recs := s.heldHere(folder)
	if len(recs) == 0 || s.gitReady(ctx) != nil {
		return
	}
	_, held, ok := s.lookAtAll(ctx, recs)
	for i := 0; ok && i < len(held); i += wire.MaxHeldReport {
		answer, err := s.srv.Worktrees(ctx, wire.WorktreesReport{Held: held[i:min(i+wire.MaxHeldReport, len(held))]})
		if err != nil {
			s.computerGone(err)
			s.failing("telling the server the worktrees", err)
			return
		}
		s.sayRefused(answer.Refused)
	}
}

// sweep is one look at the worktrees: told, and removed where W10 allows.
// Nothing is asked of a server while this computer holds no worktree and
// has no removal to tell.
func (s *serving) sweep(ctx context.Context) {
	s.sweepMu.Lock()
	defer s.sweepMu.Unlock()
	recs := s.heldHere("")
	if len(recs) == 0 && len(readRemoved(s.cfg.Dir)) == 0 && len(s.branchesKept()) == 0 {
		return
	}
	if err := s.gitReady(ctx); err != nil {
		s.failing("the sweep of the worktrees", err)
		return
	}
	all, held, ok := s.lookAtAll(ctx, recs)
	if !ok {
		return
	}
	defer s.dropBranchesKept(ctx)
	if len(recs) == 0 && len(readRemoved(s.cfg.Dir)) == 0 {
		return // branches kept alone: nothing to tell
	}
	closed := map[string]bool{}
	for i := 0; i == 0 || i < len(held); i += wire.MaxHeldReport {
		report := wire.WorktreesReport{Held: held[i:min(i+wire.MaxHeldReport, len(held))]}
		pending := readRemoved(s.cfg.Dir)
		if i == 0 {
			report.Removed = pending
		}
		answer, err := s.srv.Worktrees(ctx, report)
		if err != nil {
			s.computerGone(err)
			s.failing("telling the server the worktrees", err)
			return
		}
		refused := s.sayRefused(answer.Refused)
		for _, id := range answer.Closed {
			closed[id] = !refused[id]
		}
		if i == 0 && len(pending) > 0 {
			s.takeRemoved(ctx, pending)
		}
	}
	removed := false
	for _, l := range all {
		if !closed[l.rec.Task] || ctx.Err() != nil {
			continue
		}
		kept, words := l.held.Kept, ""
		if kept == "" {
			kept, words = s.removeIfFree(ctx, l.rec)
		}
		if kept == "" {
			removed = true
			if l.look.Ignored > 0 {
				words += "; with it went " + place.IgnoredWords(l.look.Ignored, l.look.IgnoredBytes)
			}
			s.say(l.rec.Key, "its worktree %s was removed, its task closed%s", l.rec.Label, words)
			continue
		}
		if words == "" {
			words = keptSaid(kept, l.look)
		}
		s.say(l.rec.Key, "its worktree %s is kept, its task closed: %s", l.rec.Label, words)
	}
	if !removed {
		return
	}
	pending := readRemoved(s.cfg.Dir)
	if _, err := s.srv.Worktrees(ctx, wire.WorktreesReport{Removed: pending}); err != nil {
		s.computerGone(err)
		return // told with the next sweep
	}
	s.takeRemoved(ctx, pending)
}

// fetchBases fetches the base branch of each repository the worktrees are
// of, from origin, when its while is due: that branch alone (FetchBase).
func (s *serving) fetchBases(ctx context.Context, recs []place.WorktreeRecord) {
	for _, w := range recs {
		if ctx.Err() != nil || !strings.HasPrefix(w.BaseRef, "refs/remotes/origin/") || !s.fetchDue(w.Repo, w.Base) {
			continue
		}
		s.fetched(w.Repo, w.Base) // tried: not again before its while
		if err := place.FetchBase(ctx, place.GitCall{Dir: w.Repo, Env: s.env, Hooks: s.hooks}, w.Base); err != nil && ctx.Err() == nil {
			s.say("", "%s of the repository %s could not be fetched, so its worktrees are told as it was last fetched: %s", w.Base, place.HomeLabel(s.home, w.Repo), place.GitWords(err))
		}
	}
}

// sayRefused says, once each, the entries the server refused; it gives
// their tasks.
func (s *serving) sayRefused(refused []wire.RefusedHeld) map[string]bool {
	tasks := map[string]bool{}
	for _, r := range refused {
		tasks[r.Task] = true
		s.localMu.Lock()
		said := s.refusedSaid[r.Task] == r.Why
		if s.refusedSaid == nil {
			s.refusedSaid = map[string]string{}
		}
		s.refusedSaid[r.Task] = r.Why
		s.localMu.Unlock()
		if !said {
			s.say("", "the server did not take the worktree of task %s: %s", r.Task, wire.OneLine(r.Why, 200))
		}
	}
	return tasks
}

// keptSaid says why a worktree is kept.
func keptSaid(kept string, l place.WorktreeLook) string {
	switch kept {
	case wire.KeptInUse:
		return "a run works in it"
	case wire.KeptStuck:
		return "something of an earlier run may still run in it"
	}
	return l.Words()
}

// keptNow is what keeps the worktree now: something of a run that may
// still run in it, a run (but for the caller's own lock, lockHeld), or
// what the look found (WorktreeLook.kept).
func (s *serving) keptNow(w place.WorktreeRecord, l place.WorktreeLook, lockHeld bool) string {
	key := place.WorktreeLockKey(w.Path)
	if _, stuck, err := stuckOver(s.cfg.Dir, key); stuck || err != nil {
		return wire.KeptStuck
	}
	if _, closed := s.closedOver(key); closed {
		return wire.KeptStuck
	}
	if !lockHeld && lockBusy(s.cfg.Dir, key) {
		return wire.KeptInUse
	}
	return l.Kept()
}

// lockBusyFor is how long a lock is tried before it is called held: a
// child forked a moment ago holds every file the process had open until
// it starts its program, a lock just let go among them.
const lockBusyFor = time.Second

// takeLock takes the lock of key, tried for lockBusyFor; ErrLocked when
// something holds it all that while.
func takeLock(dir, key string) (*os.File, error) {
	for until := time.Now().Add(lockBusyFor); ; time.Sleep(20 * time.Millisecond) {
		lock, err := folderLock(dir, key)
		if err != nil {
			return nil, err
		}
		if err = system.TryLock(lock); err == nil {
			return lock, nil
		}
		lock.Close()
		if !errors.Is(err, system.ErrLocked) || time.Now().After(until) {
			return nil, err
		}
	}
}

// lockBusy is whether something holds the lock of key.
func lockBusy(dir, key string) bool {
	lock, err := takeLock(dir, key)
	if err != nil {
		return errors.Is(err, system.ErrLocked)
	}
	lock.Close()
	return false
}

// removeIfFree removes a worktree of a closed task under its lock and
// its repository's, once its record was read again and what keeps it
// looked at again, sizes aside (W10); pushed is then confirmed with
// origin itself. It gives why it is kept ("": removed) and a few words
// more.
func (s *serving) removeIfFree(ctx context.Context, w place.WorktreeRecord) (kept, words string) {
	lock, err := takeLock(s.cfg.Dir, place.WorktreeLockKey(w.Path))
	if errors.Is(err, system.ErrLocked) {
		return wire.KeptInUse, ""
	}
	if err != nil {
		return wire.KeptInUse, "its lock could not be taken: " + err.Error()
	}
	defer lock.Close()
	repo, err := waitRepoLock(ctx, s.cfg.Dir, w.Repo, 30*time.Second)
	if err != nil {
		return wire.KeptInUse, "its repository is busy"
	}
	defer repo.Close()
	if now, err := place.ReadWorktree(w.Path); err != nil || now != w {
		return wire.KeptNotCommitted, "its record changed meanwhile"
	}
	l := place.LookAt(ctx, s.env, w, false)
	if kept := s.keptNow(w, l, true); kept != "" {
		return kept, keptSaid(kept, l)
	}
	if !l.Tree.Merged {
		if ok, why := place.PushedNow(ctx, place.GitCall{Dir: w.Repo, Env: s.env}, l.Tree.Head); !ok {
			return wire.KeptNotPushed, place.KeptWords(l.Tree) + ", not confirmed pushed now: " + why
		}
	}
	keep := branchUntilPushed(ctx, place.GitCall{Dir: w.Repo, Env: s.env}, l)
	branchKept, err := removeWorktree(ctx, s.env, s.hooks, s.cfg.Dir, w, false, keep)
	if err != nil {
		return wire.KeptNotCommitted, "git did not remove it: " + place.GitWords(err)
	}
	if keep != "" {
		return "", "; " + untilPushedWords(w)
	}
	if branchKept != "" {
		return "", fmt.Sprintf("; its branch %s stays (git keeps a branch not merged into what the main checkout is on)", branchKept)
	}
	return "", ""
}

// waitRepoLock takes the lock of a repository's worktrees, waiting at
// most within.
func waitRepoLock(ctx context.Context, dir, repo string, within time.Duration) (*os.File, error) {
	until := time.Now().Add(within)
	for {
		lock, err := folderLock(dir, place.RepoLockKey(repo))
		if err != nil {
			return nil, err
		}
		if err = system.TryLock(lock); err == nil {
			return lock, nil
		}
		lock.Close()
		if !errors.Is(err, system.ErrLocked) || time.Now().After(until) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// removeWorktree removes a worktree and its branch, the repository's lock
// held: only the repository's own worktree of its branch at its path
// (registration; never forgetting any other); unlocked, removed (with
// discard, whatever it holds; else git refuses one with changes), its
// branch deleted (with discard, whatever it holds; else only when git
// calls it merged, and kept otherwise: its name is given). The removal is
// written down for the server (removed.json), then its records go.
func removeWorktree(ctx context.Context, env []string, hooks, dir string, w place.WorktreeRecord, discard bool, keepHead string) (branchKept string, err error) {
	g := place.GitCall{Dir: w.Repo, Env: env, Hooks: hooks}
	_, statErr := os.Lstat(w.Path)
	if statErr != nil && !place.IsGone(statErr) {
		return "", fmt.Errorf("%s cannot be looked at (%w): it is kept", w.Label, statErr)
	}
	err = place.Registration(ctx, g, w.Path, w.Branch)
	switch {
	case errors.Is(err, place.ErrNotRegistered) && statErr == nil:
		return "", fmt.Errorf("git has no worktree of this repository at %s: Quadit removes nothing there, also with --discard", w.Label)
	case errors.Is(err, place.ErrNotRegistered):
	case err != nil:
		return "", fmt.Errorf("%w: Quadit removes no worktree git does not have as it made it, also with --discard; put it back, or remove it with git", err)
	default:
		_, _ = g.Run(ctx, "worktree", "unlock", w.Path)
		args := []string{"worktree", "remove"}
		if discard {
			args = append(args, "--force")
		}
		if _, err := g.Run(ctx, append(args, w.Path)...); err != nil {
			_, _ = g.Run(ctx, "worktree", "lock", w.Path)
			return "", err
		}
	}
	if keepHead != "" && !discard {
		// Kept until origin holds it (branchUntilPushed): the sweep
		// deletes it then, if it still stands at that commit. Written down
		// whatever git says of the branch now (a stop may cut that short),
		// before the worktree's record goes: the sweep finds it gone later.
		branchKept = w.Branch
		if err := changeBranchesKept(ctx, dir, func(have []keptBranch) []keptBranch {
			k := keptBranch{Machine: w.Machine, Repo: w.Repo, Branch: w.Branch, Base: w.Base, Head: keepHead}
			if !slices.Contains(have, k) {
				have = append(have, k)
			}
			return have
		}); err != nil {
			return branchKept, fmt.Errorf("its branch kept could not be written down (%w): its record stays", err)
		}
	} else if place.BranchThere(ctx, g, w.Branch) {
		flag := "-d"
		if discard {
			flag = "-D"
		}
		if _, err := g.Run(ctx, "branch", flag, w.Branch); err != nil {
			branchKept = w.Branch
		}
	}
	if w.Task != "" {
		if err := addRemoved(ctx, dir, []string{w.Task}); err != nil {
			return branchKept, fmt.Errorf("its removal could not be written down for the server (%w): its record stays", err)
		}
	}
	for _, f := range []string{place.SetupOf(w.Path), place.RecordOf(w.Path)} {
		if err := os.Remove(f); err != nil && !place.IsGone(err) {
			return branchKept, err
		}
	}
	return branchKept, nil
}

// The tasks whose worktree was removed and the server not told yet:
// work/removed.json, under its own lock (a person's removal writes
// it too).
func removedFile(dir string) string { return filepath.Join(place.WorktreesDir(dir), "removed.json") }

// readRemoved is that list; one that cannot be read tells nothing now
// (changeRemoved never writes over it).
func readRemoved(dir string) []string {
	list, _ := readList[string](removedFile(dir))
	return list
}

// changeRemoved changes the list under its lock; a stop asked meanwhile
// does not cut it short.
func changeRemoved(ctx context.Context, dir string, change func([]string) []string) error {
	return changeList(ctx, dir, "removed", removedFile(dir), change)
}

// readList is a list kept in a file of the runner's: none when there is
// no such file; one that cannot be read, or read whole, is an error.
func readList[T any](file string) ([]T, error) {
	var list []T
	err := system.ReadJSONFile(file, &list)
	if place.IsGone(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s cannot be read: %w", file, err)
	}
	return list, nil
}

// changeList changes a list kept in a file under the lock of name; a stop
// asked meanwhile does not cut it short. An empty list is no file; one
// that cannot be read is left as it is.
func changeList[T any](ctx context.Context, dir, name, file string, change func([]T) []T) error {
	lock, err := waitRepoLock(context.WithoutCancel(ctx), dir, name, 5*time.Second)
	if err != nil {
		return err
	}
	defer lock.Close()
	have, err := readList[T](file)
	if err != nil {
		return err
	}
	list := change(have)
	if len(list) == 0 {
		// Windows removes no file another has open (quadit runner
		// worktrees reading the list): tried again for a moment, or the
		// list would be read once more with the next look.
		var err error
		for range 20 {
			if err = os.Remove(file); err == nil || errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			time.Sleep(50 * time.Millisecond)
		}
		return err
	}
	return system.WriteJSONFile(file, list)
}

// keptBranch is the branch of a task whose worktree was removed while it
// was merged into the local base alone, ahead of origin's: kept until
// origin holds it (W10), in work/branches-kept.json.
type keptBranch struct {
	Machine string `json:"machine"`
	Repo    string `json:"repo"`
	Branch  string `json:"branch"`
	Base    string `json:"base"`
	// Head is the commit it was kept at: it is deleted only while it
	// still stands there.
	Head string `json:"head"`
}

func branchesKeptFile(dir string) string {
	return filepath.Join(place.WorktreesDir(dir), "branches-kept.json")
}

func changeBranchesKept(ctx context.Context, dir string, change func([]keptBranch) []keptBranch) error {
	return changeList(ctx, dir, "branches-kept", branchesKeptFile(dir), change)
}

// branchesKept are this computer's branches kept until pushed.
func (s *serving) branchesKept() []keptBranch {
	kept, _ := readList[keptBranch](branchesKeptFile(s.cfg.Dir)) // unreadable: none deleted now
	return slices.DeleteFunc(kept, func(k keptBranch) bool { return k.Machine != s.machine })
}

// branchUntilPushed is the commit of a worktree's branch when it is kept
// as the worktree goes ("" when it is not): merged into the local base
// alone, ahead of origin's, and its commit on no branch of origin when
// asked now. A reset of the local base would leave its commits with no
// name (W10).
func branchUntilPushed(ctx context.Context, g place.GitCall, l place.WorktreeLook) string {
	if !l.Tree.Merged || l.Base.Ahead == 0 || l.Tree.Head == "" {
		return ""
	}
	if ok, _ := place.PushedNow(ctx, g, l.Tree.Head); ok {
		return ""
	}
	return l.Tree.Head
}

// untilPushedWords say why a branch stays with its worktree gone.
func untilPushedWords(w place.WorktreeRecord) string {
	return fmt.Sprintf("its branch %s stays until %s is pushed: it is merged into your local %s alone", w.Branch, w.Base, w.Base)
}

// dropBranchesKept deletes the branches kept until pushed that origin
// holds now (asked now), and lets go of those gone or in a worktree
// again; the rest stay for the next sweep, also those git could not be
// asked of (a stop meanwhile ends the git asked).
func (s *serving) dropBranchesKept(ctx context.Context) {
	kept := s.branchesKept()
	if len(kept) == 0 || ctx.Err() != nil {
		return
	}
	inUse := map[[2]string]bool{}
	for _, w := range place.WorktreeRecords(s.cfg.Dir) {
		inUse[[2]string{w.Repo, w.Branch}] = true
	}
	s.fetchKeptBases(ctx, kept)
	var done []keptBranch
	for _, k := range kept {
		if ctx.Err() != nil {
			break
		}
		g := place.GitCall{Dir: k.Repo, Env: s.env, Hooks: s.hooks}
		head, known := keptHead(ctx, g, k)
		switch {
		case inUse[[2]string{k.Repo, k.Branch}] || known && head == "":
			done = append(done, k) // a worktree has it again, or it is gone
			continue
		case !known:
			continue
		case k.Head != "" && head != k.Head:
			// Moved since it was kept: what it holds now is someone's.
			done = append(done, k)
			s.say("", "the branch %s moved since its worktree went: it stays, and is no longer Quadit's to delete", k.Branch)
			continue
		}
		if ok, _ := place.PushedNow(ctx, g, head); !ok || onWorktree(ctx, g, k.Branch) {
			continue
		}
		// Origin holds its commit: nothing of it is lost with it. Deleted
		// only if it still stands at that commit.
		if _, err := g.Run(ctx, "update-ref", "-d", "refs/heads/"+k.Branch, head); err != nil {
			continue
		}
		done = append(done, k)
		s.say("", "the branch %s went: origin holds it now", k.Branch)
	}
	if len(done) == 0 {
		return
	}
	if err := changeBranchesKept(ctx, s.cfg.Dir, func(have []keptBranch) []keptBranch {
		return slices.DeleteFunc(have, func(k keptBranch) bool { return slices.Contains(done, k) })
	}); err != nil {
		s.say("", "the branches kept until pushed could not be written down: %v", err)
	}
}

// fetchKeptBases fetches the base of each branch kept until pushed when
// it is due, so a push made from elsewhere is seen (the worktrees' own
// bases are fetched by the sweep's look).
func (s *serving) fetchKeptBases(ctx context.Context, kept []keptBranch) {
	for _, k := range kept {
		g := place.GitCall{Dir: k.Repo, Env: s.env, Hooks: s.hooks}
		if ctx.Err() != nil || !place.ValidBase(k.Base) || !s.fetchDue(k.Repo, k.Base) || !place.HasOrigin(ctx, g) {
			continue
		}
		s.fetched(k.Repo, k.Base)
		if err := place.FetchBase(ctx, g, k.Base); err != nil && ctx.Err() == nil {
			s.say("", "%s of the repository %s could not be fetched for the branches kept until it is pushed: %s", k.Base, place.HomeLabel(s.home, k.Repo), place.GitWords(err))
		}
	}
}

// onWorktree is whether a worktree of the repository is on the branch (or
// whether that cannot be told): update-ref would delete it all the same.
func onWorktree(ctx context.Context, g place.GitCall, branch string) bool {
	wts, err := place.ListWorktrees(ctx, g)
	return err != nil || slices.ContainsFunc(wts, func(w place.GitWorktree) bool { return w.Branch == branch })
}

// keptHead is the commit of a branch kept until pushed, "" when it is
// gone (or its repository is), and whether that is known: only git's
// answer that the repository has no such branch says it is gone, never a
// git that failed or was stopped.
func keptHead(ctx context.Context, g place.GitCall, k keptBranch) (head string, known bool) {
	if _, err := os.Stat(k.Repo); errors.Is(err, fs.ErrNotExist) {
		return "", true
	}
	ref := "refs/heads/" + k.Branch
	out, err := g.Run(ctx, "for-each-ref", "--format=%(objectname) %(refname)", ref)
	if err != nil {
		return "", false
	}
	for line := range strings.Lines(string(out)) {
		if commit, name, _ := strings.Cut(strings.TrimSpace(line), " "); name == ref {
			return commit, true
		}
	}
	return "", true
}

func addRemoved(ctx context.Context, dir string, ids []string) error {
	return changeRemoved(ctx, dir, func(have []string) []string {
		for _, id := range ids {
			if id != "" && !slices.Contains(have, id) {
				have = append(have, id)
			}
		}
		return have
	})
}

// takeRemoved drops the ids the server took.
func (s *serving) takeRemoved(ctx context.Context, ids []string) {
	if err := changeRemoved(ctx, s.cfg.Dir, func(have []string) []string {
		return slices.DeleteFunc(have, func(id string) bool { return slices.Contains(ids, id) })
	}); err != nil {
		s.say("", "the worktrees removed could not be written down as told: %v", err)
	}
}
