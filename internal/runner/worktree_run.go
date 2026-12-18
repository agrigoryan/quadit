// A run in a folder of worktree mode: its place is the task's worktree,
// found, or made (W3–W7), set up once, and locked as one run at a time a
// task (W13).

package runner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// worktreePlace is where a run of the folder works in worktree mode: the
// task's worktree, the same subfolder in it as the folder is of its
// repository, locked by the worktree's own key. A task's worktree is found
// by its id first: its project's key may have changed since it was made,
// and its work is where it was. Nothing is made yet.
func (r *run) worktreePlace(folder LocalFolder) (LocalFolder, ending, bool) {
	c := r.c
	if folder.Repo == "" {
		return LocalFolder{}, failed(wire.ReasonStartFailed, fmt.Sprintf("The folder %s on %s was added for worktrees by a Quadit that did not say its repository: quadit runner add %s FOLDER on %s adds it again.",
			folder.Label, r.setup.Name, c.Task.ProjectKey, r.setup.Name), "the folder "+folder.Label+" says no repository: add it again"), false
	}
	if !id.Valid(c.Task.ID) || !id.Valid(worktreeID(c)) {
		return LocalFolder{}, failed(wire.ReasonStartFailed, fmt.Sprintf("The server did not say the id of %s, which a worktree is kept by, so no worktree was made and it did not start on %s.", c.Task.Key, r.setup.Name),
			"the claim says no task id: no worktree is made without it"), false
	}
	if !wire.ProjectKeyForm.MatchString(c.Task.ProjectKey) || !wire.TaskKeyForm.MatchString(c.Task.Key) {
		return LocalFolder{}, failed(wire.ReasonStartFailed, fmt.Sprintf("The task's key %q is not of a form Quadit names a branch by, so it did not start on %s.", c.Task.Key, r.setup.Name),
			"the task's key is not of a form a branch is named by"), false
	}
	path := place.WorktreePath(r.s.cfg.Dir, worktreeID(c))
	r.wtPath = path
	start := path
	if folder.Sub != "" {
		start = filepath.Join(path, filepath.FromSlash(folder.Sub))
	}
	return LocalFolder{ProjectID: folder.ProjectID, Project: folder.Project, Path: start, Label: place.HomeLabel(r.s.home, start), Identity: place.WorktreeLockKey(path),
		Mode: wire.ModeWorktree, Base: folder.Base, Repo: folder.Repo, Sub: folder.Sub}, ending{}, true
}

// worktreeID is the id the task's worktree is kept by: the task's own,
// until the claim names the server's worktree row (B3).
func worktreeID(c *wire.Claim) string { return c.Task.ID }

// insideWorktree says whether the folder the program starts in resolves
// inside the run's worktree: a subfolder made a symlink leads elsewhere.
func (r *run) insideWorktree() bool {
	start, err := filepath.EvalSymlinks(r.folder.Path)
	if err != nil {
		return false
	}
	st, err := os.Stat(start)
	return err == nil && st.IsDir() && place.WithinRoot(place.RealPath(r.wtPath), start)
}

// prepareWorktree finds the task's worktree, or makes it, then sets it up
// when its setup has not run to its end yet; the worktree's lock held,
// all of it in one context that ends on a stop, the claim lost, its lease
// or its time to start over (prepCtx). A worktree that cannot be made or
// found fails the run: there is no other folder to work in (W5).
func (r *run) prepareWorktree(ctx context.Context) (ending, bool) {
	s, c := r.s, r.c
	prep, cancel := r.prepCtx(ctx)
	defer cancel()
	fail := func(err error) (ending, bool) {
		if end, ok := r.endedYet(ctx); !ok {
			return end, false
		}
		words := r.masked(place.GitWords(err))
		return failed(wire.ReasonStartFailed, fmt.Sprintf("Quadit could not make or find the worktree of %s on %s: %s", c.Task.Key, r.setup.Name, words), "its worktree: "+words), false
	}
	if err := s.gitReady(prep); err != nil {
		return fail(err)
	}
	repoLock, end, ok := r.holdRepo(ctx, prep)
	if !ok {
		return end, false
	}
	rec, made, err := r.findOrMake(prep)
	repoLock.Close()
	if err != nil {
		return fail(err)
	}
	r.mu.Lock()
	r.wt = &rec
	r.mu.Unlock()
	if r.main.Sub != "" {
		// The folder's subfolder not in the commit the worktree was made
		// from (ignored, or not committed on its base): no folder to start in.
		if _, err := os.Lstat(filepath.Join(rec.Path, filepath.FromSlash(r.main.Sub))); place.IsGone(err) {
			return failed(wire.ReasonStartFailed, fmt.Sprintf("The folder %s is not in the worktree of %s, made from %s at %s (git ignores it, or it is not committed on %s), so the agent did not start on %s: commit it to %s, or quadit runner add %s FOLDER --mode in_place works in the folder itself.",
				r.main.Label, c.Task.Key, rec.Base, place.ShortCommit(rec.BaseCommit), rec.Base, r.setup.Name, rec.Base, c.Task.ProjectKey),
				fmt.Sprintf("the folder %s is not in its worktree, made from %s at %s", r.main.Label, rec.Base, place.ShortCommit(rec.BaseCommit))), false
		}
	}
	if !made && place.ReadSetupState(rec.Path).State == place.SetupDone {
		return ending{}, true
	}
	return r.setUp(ctx, prep, rec)
}

// prepCtx is the context of a worktree's preparation: it ends on a stop,
// the claim lost, the lease or the time to start over (looked at each
// second), or ctx ending. The run's end is read of ctx after (endedYet).
func (r *run) prepCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	prep, cancel := context.WithCancel(ctx)
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-r.stopAsked:
			case <-r.lost:
			case <-prep.Done():
			case <-tick.C:
				if end, flight := r.leaseNow(); end == endedItself || flight != nil {
					continue
				}
			}
			cancel()
			return
		}
	}()
	return prep, cancel
}

// holdRepo takes the lock of the folder's repository, waiting while
// another run or the sweep holds it, until prep ends.
func (r *run) holdRepo(ctx, prep context.Context) (*os.File, ending, bool) {
	key := place.RepoLockKey(r.main.Repo)
	for {
		lock, err := folderLock(r.s.cfg.Dir, key)
		if err == nil {
			if err = system.TryLock(lock); err == nil {
				return lock, ending{}, true
			}
			lock.Close()
		}
		if !errors.Is(err, system.ErrLocked) {
			return nil, failed(wire.ReasonStartFailed, "Quadit could not take the repository of "+r.main.Label+" on "+r.setup.Name+".", "the repository's lock: "+err.Error()), false
		}
		select {
		case <-time.After(r.s.times.folderPoll):
		case <-prep.Done():
			if end, ok := r.endedYet(ctx); !ok {
				return nil, end, false
			}
			return nil, failed(wire.ReasonInterrupted, "Quadit stopped on "+r.setup.Name+" before this run started.", "Quadit stopped before this run started"), false
		}
	}
}

// notAsMade is a worktree git does not have as Quadit made it, in words: it
// is left as it is.
func notAsMade(label string, err error) error {
	if _, ok := errors.AsType[place.OffBranch](err); ok {
		return fmt.Errorf("%s is not as Quadit made it: %w. Quadit leaves it as it is; put it back, or remove it with git", label, err)
	}
	return err
}

// findOrMake finds the task's worktree, or makes it: from its branch when
// the branch is there (nothing of it is lost), else as a new branch from
// the base. Only the repository's own worktree of its branch at its path
// is used (registration); one git still has there with its folder gone is
// made again at that path (worktree add -f), and git forgets nothing
// else. The record says the worktree is being made until it is: one an
// earlier start left half made is removed first (it holds nothing yet; its
// branch stays). It says whether it made it. The repository's lock is
// held.
func (r *run) findOrMake(ctx context.Context) (place.WorktreeRecord, bool, error) {
	s, c := r.s, r.c
	path, repo := r.wtPath, r.main.Repo
	label := place.HomeLabel(s.home, path)
	g := place.GitCall{Dir: repo, Env: s.env, Hooks: s.hooks}
	rec, err := place.ReadWorktree(path)
	have := err == nil
	if err != nil && !place.IsGone(err) {
		return rec, false, fmt.Errorf("its record cannot be read (%w): quadit runner worktree remove %s --discard removes it", err, c.Task.Key)
	}
	if have && (rec.Machine != r.setup.MachineID || !place.SamePath(rec.Repo, repo)) {
		return rec, false, fmt.Errorf("%s was made from another repository or on another computer: quadit runner worktree remove %s --discard removes it", rec.Label, c.Task.Key)
	}
	_, statErr := os.Lstat(path)
	if statErr != nil && !place.IsGone(statErr) {
		return rec, false, fmt.Errorf("%s cannot be looked at (%w): Quadit leaves it as it is", label, statErr)
	}
	there := statErr == nil
	if have && rec.Making {
		if err := unmake(ctx, g, rec, there); err != nil {
			return rec, false, err
		}
		r.transcript.notice("Removed a worktree an earlier start left half made, to make it again")
		there = false
	}
	if there {
		branch := rec.Branch
		if !have {
			// Its record lost: the worktree is found again as it is, on the
			// branch git has it on.
			all, err := place.ListWorktrees(ctx, g)
			if err != nil {
				return rec, false, err
			}
			for _, w := range all {
				if place.SamePath(w.Path, path) {
					branch = cmp.Or(w.Branch, "\x00")
				}
			}
			switch branch {
			case "":
				return rec, false, fmt.Errorf("%s is there and is no worktree of the repository of %s: Quadit leaves it as it is", label, r.main.Label)
			case "\x00":
				return rec, false, fmt.Errorf("%s is on no branch: Quadit leaves it as it is", label)
			}
			if !strings.HasPrefix(branch, "quadit/") || !place.ValidBase(branch) {
				return rec, false, fmt.Errorf("%s is on the branch %s, which is not one of Quadit's: Quadit leaves it as it is", label, branch)
			}
		}
		if err := place.Registration(ctx, g, path, branch); errors.Is(err, place.ErrNotRegistered) || err == nil && !place.IsWorktreeOf(ctx, s.env, path, repo) {
			return rec, false, fmt.Errorf("%s is there and is no worktree of the repository of %s: Quadit leaves it as it is", label, r.main.Label)
		} else if err != nil {
			return rec, false, notAsMade(label, err)
		}
		if have {
			return rec, false, nil
		}
		b, err := place.FindBase(ctx, g, r.main.Base)
		if err != nil {
			return rec, false, err
		}
		if mb, err := g.Line(ctx, "merge-base", b.Commit, "refs/heads/"+branch); err == nil && mb != b.Commit {
			b.Commit, b.Ahead = mb, 0 // an earlier commit: how it stood to origin's is not known
		}
		rec = r.newWorktreeRecord(branch, b)
		if err := system.WriteJSONFile(place.RecordOf(path), rec); err != nil {
			return rec, false, err
		}
		r.transcript.notice(fmt.Sprintf("Found its worktree again on %s", branch))
		return rec, false, nil
	}
	branch := place.BranchFor(c.Task.Key, c.Task.Title)
	switch {
	case have:
		branch = rec.Branch
	case place.OurBranch(c.Task.Key, c.Place.Branch):
		branch = c.Place.Branch
	}
	err = place.Registration(ctx, g, path, branch)
	registered := err == nil
	if err != nil && !errors.Is(err, place.ErrNotRegistered) {
		return rec, false, notAsMade(label, err)
	}
	fromBranch := place.BranchThere(ctx, g, branch)
	if registered && !fromBranch {
		return rec, false, fmt.Errorf("git still has the worktree %s on its branch %s, which is gone: Quadit leaves it as it is; git worktree remove %s lets go of it", label, branch, path)
	}
	var b place.Base
	if !fromBranch || !have {
		if b, err = r.freshBase(ctx, g); err != nil {
			return rec, false, err
		}
	}
	switch {
	case have && fromBranch:
	case have:
		rec.Base, rec.BaseRef, rec.BaseCommit, rec.BaseAhead = b.Name, b.Ref, b.Commit, b.Ahead
	case fromBranch:
		if mb, err := g.Line(ctx, "merge-base", b.Commit, "refs/heads/"+branch); err == nil && mb != b.Commit {
			b.Commit, b.Ahead = mb, 0 // an earlier commit: how it stood to origin's is not known
		}
		rec = r.newWorktreeRecord(branch, b)
	default:
		rec = r.newWorktreeRecord(branch, b)
	}
	// Written down before the checkout: a start that ends during it leaves
	// a record that says so. The setup of an earlier worktree here holds
	// no more.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return rec, false, err
	}
	if err := os.Remove(place.SetupOf(path)); err != nil && !place.IsGone(err) {
		return rec, false, err
	}
	rec.Making = true
	if err := system.WriteJSONFile(place.RecordOf(path), rec); err != nil {
		return rec, false, err
	}
	switch {
	case registered:
		_, _ = g.Run(ctx, "worktree", "unlock", path) // git makes a locked one again only with -f -f
		_, err = g.Run(ctx, "worktree", "add", "--lock", "-f", path, branch)
	case fromBranch:
		_, err = g.Run(ctx, "worktree", "add", "--lock", path, branch)
	default:
		_, err = g.Run(ctx, "worktree", "add", "--lock", "-b", branch, path, b.Commit)
	}
	if err != nil {
		return rec, false, err
	}
	rec.Making = false
	if err := system.WriteJSONFile(place.RecordOf(path), rec); err != nil {
		return rec, false, err
	}
	from := baseWords(b)
	if b.Ahead > 0 {
		from += "," // from your local main, 1 commit ahead of origin's, at abc1234
	}
	switch {
	case have && fromBranch:
		r.transcript.notice(fmt.Sprintf("Its worktree was gone: made it again on %s, which keeps its commits", branch))
	case have:
		r.transcript.notice(fmt.Sprintf("Its worktree and its branch were gone: made them again, %s from %s at %s", branch, from, place.ShortCommit(b.Commit)))
	case fromBranch:
		r.transcript.notice(fmt.Sprintf("Made a worktree on %s, a branch of this task from before", branch))
	default:
		r.transcript.notice(fmt.Sprintf("Made a worktree on %s from %s at %s", branch, from, place.ShortCommit(b.Commit)))
	}
	return rec, true, nil
}

// unmake removes the worktree an earlier start left half made (its record
// says making): only the repository's own worktree of its branch at its
// path; its branch stays.
func unmake(ctx context.Context, g place.GitCall, rec place.WorktreeRecord, there bool) error {
	err := place.Registration(ctx, g, rec.Path, rec.Branch)
	switch {
	case errors.Is(err, place.ErrNotRegistered) && !there:
		return nil
	case errors.Is(err, place.ErrNotRegistered):
		return fmt.Errorf("%s was being made by an earlier start, and git has no worktree there: Quadit leaves it as it is", rec.Label)
	case err != nil:
		return notAsMade(rec.Label, err)
	}
	_, _ = g.Run(ctx, "worktree", "unlock", rec.Path)
	_, err = g.Run(ctx, "worktree", "remove", "--force", rec.Path)
	return err
}

// freshBase is the base (W4), with a remote fetched first: only the base
// branch, into its remote-tracking branch (FetchBase). A fetch that fails
// is a notice, and the base as last fetched is used.
func (r *run) freshBase(ctx context.Context, g place.GitCall) (place.Base, error) {
	if place.HasOrigin(ctx, g) {
		name := r.main.Base
		if b, err := place.FindBase(ctx, g, ""); name == "" && err == nil {
			name = b.Name
		}
		if name != "" {
			if err := place.FetchBase(ctx, g, name); err != nil {
				if ctx.Err() != nil {
					return place.Base{}, err
				}
				r.transcript.notice(fmt.Sprintf("Could not fetch %s of origin, so the base is as it was last fetched: %s", name, r.masked(place.GitWords(err))))
			} else {
				r.s.fetched(r.main.Repo, name)
			}
		}
	}
	return place.FindBase(ctx, g, r.main.Base)
}

// baseOfMain is the name of the base of a folder a chat works in the main
// checkout of, found as a worktree's is (W4), with no fetch and no
// worktree made: "" when git or the base cannot be read.
func (r *run) baseOfMain(ctx context.Context) string {
	if r.s.gitReady(ctx) != nil {
		return ""
	}
	b, err := place.FindBase(ctx, place.GitCall{Dir: r.main.Repo, Env: r.s.env, Hooks: r.s.hooks}, r.main.Base)
	if err != nil {
		return ""
	}
	return b.Name
}

// baseWords say where a base is read from: origin/main, your local main
// ahead of it, or main.
func baseWords(b place.Base) string {
	if b.Ahead > 0 {
		return fmt.Sprintf("your local %s, %s ahead of origin's", b.Name, place.Plural(b.Ahead, "commit", "commits"))
	}
	if remote, ok := strings.CutPrefix(b.Ref, "refs/remotes/"); ok {
		return remote
	}
	return b.Name
}

// newWorktreeRecord is the record of the task's worktree made now.
func (r *run) newWorktreeRecord(branch string, b place.Base) place.WorktreeRecord {
	c := r.c
	return place.WorktreeRecord{Format: place.WorktreeFormat, ID: filepath.Base(r.wtPath), Machine: r.setup.MachineID, ProjectID: c.Task.ProjectID, Project: c.Task.ProjectKey, Task: c.Task.ID, Key: c.Task.Key,
		Branch: branch, Base: b.Name, BaseRef: b.Ref, BaseCommit: b.Commit, BaseAhead: b.Ahead, Path: r.wtPath, Repo: r.main.Repo, Sub: r.main.Sub, Folder: r.main.Identity,
		Label: place.HomeLabel(r.s.home, r.wtPath), Slot: place.FreeSlot(r.s.cfg.Dir, r.main.Identity, r.wtPath), Made: r.s.clock.Now().UTC().Format(time.RFC3339)}
}

// errSetupCut is a setup ended by a stop, the run lost, or the runner
// stopping: not a failure of the setup's own.
var errSetupCut = errors.New("the setup was cut short")

// setupProgram is the worktree's own .quadit/setup ("": none): a regular
// file, through no symlink; executable on macOS and Linux.
func setupProgram(path string) (string, error) {
	dir := filepath.Join(path, ".quadit")
	st, err := os.Lstat(dir)
	switch {
	case place.IsGone(err):
		return "", nil
	case err != nil:
		return "", err
	case !st.IsDir():
		return "", errors.New(".quadit is not a folder (a symlink is not followed)")
	}
	file := filepath.Join(dir, "setup")
	st, err = os.Lstat(file)
	switch {
	case place.IsGone(err):
		return "", nil
	case err != nil:
		return "", err
	case !st.Mode().IsRegular():
		return "", errors.New(".quadit/setup is not a regular file (a symlink is not run)")
	case runtime.GOOS != "windows" && st.Mode().Perm()&0o111 == 0:
		return "", errors.New(".quadit/setup is not executable (chmod +x .quadit/setup)")
	}
	return file, nil
}

// setUp copies what .worktreeinclude names, then runs the worktree's own
// .quadit/setup when it has one, to its end (W6). Done or failed is
// written down beside the worktree's record; a setup that failed is run
// again by the next run.
func (r *run) setUp(ctx, prep context.Context, rec place.WorktreeRecord) (ending, bool) {
	s := r.s
	inc, err := place.CopyIncluded(prep, s.env, rec.Repo, rec.Path, place.MaxIncludeFiles)
	switch {
	case err != nil && prep.Err() == nil:
		r.transcript.notice("Could not copy what .worktreeinclude names: " + r.masked(wire.OneLine(err.Error(), 200)))
	case inc.Copied > 0 || len(inc.LeftOut) > 0:
		words := fmt.Sprintf("Copied %s (%s) of .worktreeinclude from the main checkout", place.Plural(inc.Copied, "file", "files"), place.SizeWords(inc.Bytes))
		if len(inc.LeftOut) > 0 {
			words += "; left out: " + strings.Join(inc.LeftOut, ", ")
		}
		r.transcript.notice(r.masked(words))
	}
	if prep.Err() != nil {
		if end, ok := r.endedYet(ctx); !ok {
			return end, false
		}
	}
	writeState := func(st place.SetupState) (ending, bool) {
		st.At = s.clock.Now().UTC().Format(time.RFC3339)
		if err := system.WriteJSONFile(place.SetupOf(rec.Path), st); err != nil {
			return failed(wire.ReasonStartFailed, "Quadit could not write down the worktree's setup on "+r.setup.Name+": "+err.Error(), err.Error()), false
		}
		return ending{}, true
	}
	setup, err := setupProgram(rec.Path)
	if err != nil {
		words := r.masked(wire.OneLine(err.Error(), 200))
		if end, ok := writeState(place.SetupState{State: place.SetupFailed}); !ok {
			return end, false
		}
		return failed(wire.ReasonStartFailed, fmt.Sprintf("The worktree's .quadit/setup cannot be run on %s (%s), so the agent did not start; the next run tries it again.", r.setup.Name, words),
			".quadit/setup cannot be run: "+words), false
	}
	if setup == "" {
		return writeState(place.SetupState{State: place.SetupDone})
	}
	r.transcript.notice("Running .quadit/setup")
	began := time.Now()
	lines, err := r.runSetup(prep, rec, setup)
	took := time.Since(began)
	if errors.Is(err, errSetupCut) {
		if end, ok := r.endedYet(ctx); !ok {
			return end, false
		}
	}
	state := place.SetupState{State: place.SetupDone, Seconds: int(took.Seconds())}
	if err != nil {
		state.State = place.SetupFailed
	}
	if end, ok := writeState(state); !ok && err == nil {
		return end, false
	}
	if err != nil {
		words := r.masked(err.Error())
		final := fmt.Sprintf("The worktree's .quadit/setup failed on %s (%s), so the agent did not start; the next run tries it again.", r.setup.Name, words)
		if lines != "" {
			final += " Its last lines:\n" + lines
		}
		r.transcript.notice(".quadit/setup failed: " + words)
		return failed(wire.ReasonStartFailed, final, ".quadit/setup failed: "+words), false
	}
	r.transcript.notice(fmt.Sprintf("Ran .quadit/setup in %s", secondsWords(took)))
	return ending{}, true
}

// secondsWords say a while in whole seconds.
func secondsWords(d time.Duration) string {
	return strconv.Itoa(int(d.Round(time.Second).Seconds())) + " s"
}

// The bounds of a setup's last lines told.
const (
	setupLines     = 20
	setupLinesMost = 2000
)

// runSetup runs the worktree's .quadit/setup in it, as the agent is
// started (StartHeld): held until its group is written down in the run's
// record, so a runner that ends meanwhile leaves it for recovery to stop;
// with the worktree's lock, which it and all it starts inherit, so no run
// enters the worktree while any of them lives. Its environment is the
// run's with the worktree's four variables; it runs at most setupWithin,
// until prep ends; what it started and left running is stopped with it.
// It gives its last lines, masked.
func (r *run) runSetup(prep context.Context, rec place.WorktreeRecord, setup string) (string, error) {
	s := r.s
	id, err := system.FolderIdentity(rec.Path)
	if err != nil {
		return "", fmt.Errorf("its worktree cannot be looked at: %w", err)
	}
	cmd, err := place.SetupCommand(prep, s.env, setup)
	if err != nil {
		return "", fmt.Errorf("it could not be started: %w", err)
	}
	cmd.Dir = rec.Path
	cmd.Env = append(r.scriptEnv(), "QUADIT_TASK="+r.c.Task.Key, "QUADIT_SLOT="+strconv.Itoa(rec.Slot), "QUADIT_WORKTREE="+rec.Path, "QUADIT_MAIN_CHECKOUT="+rec.Repo)
	out := &place.TailBuffer{Most: 16 << 10}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 2 * time.Second // what it left holding its output does not hold the run
	group, err := system.StartHeld(cmd, inherited(r.lock), id, false)
	if err != nil {
		return "", fmt.Errorf("it could not be started: %w", err)
	}
	defer group.Release()
	abandon := func() {
		group.Release()
		group.Signal(system.SigKill)
		_ = cmd.Wait()
	}
	if err := r.saveRecord(func(rr *runRecord) { rr.PID, rr.Started = group.ID(), group.Started() }); err != nil {
		abandon()
		return "", fmt.Errorf("it could not be written down: %w", err)
	}
	if prep.Err() != nil {
		abandon()
		return "", errSetupCut
	}
	if err := group.Run(); err != nil {
		abandon()
		return "", fmt.Errorf("it could not be let go: %w", err)
	}
	if group.LaunchSaid(system.LaunchWithin, r.forceAsked) == system.LaunchFolderMoved {
		_ = cmd.Wait()
		return "", errors.New("its worktree was moved or replaced as it started")
	}
	exited := group.LeaderEnded()
	timer := time.NewTimer(s.times.setupWithin)
	defer timer.Stop()
	var why error
	select {
	case <-exited:
	case <-timer.C:
		why = fmt.Errorf("it took longer than %s", s.times.setupWithin)
	case <-prep.Done():
		why = errSetupCut
	}
	if (system.ChanOpen(exited) || group.Alive()) && !s.times.ladders.Ladder(group, s.times.ladders.Infra, exited) {
		// Something of it may still run: the worktree stays closed.
		r.stuck, r.stuckPID, r.stuckStart = true, group.ID(), group.Started()
		s.say(r.c.Task.Key, "run %s: something .quadit/setup started may still run in %s; it stays closed until it ended, or quadit runner clear %s", r.c.Run.ID, rec.Label, r.c.Run.ID)
		go func() { _ = cmd.Wait() }()
		return r.setupLines(out), errors.New("what it started could not be stopped")
	}
	_ = cmd.Wait()
	switch {
	case why != nil:
		return r.setupLines(out), why
	case cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 0:
		return r.setupLines(out), fmt.Errorf("it ended with %s", cmd.ProcessState)
	}
	return "", nil
}

// setupLines are the last lines a setup printed: masked first, then cut,
// so no secret is cut in two; a first line cut by the tail kept is
// dropped.
func (r *run) setupLines(out *place.TailBuffer) string {
	text, cut := out.Tail()
	if cut {
		_, text, _ = strings.Cut(text, "\n")
	}
	return lastLines(r.masked(text))
}

// lastLines are the last lines of text, bounded.
func lastLines(text string) string {
	lines := strings.Split(strings.TrimRight(strings.ToValidUTF8(text, "�"), "\n"), "\n")
	text = strings.Join(lines[max(0, len(lines)-setupLines):], "\n")
	if len(text) > setupLinesMost {
		text = "…" + strings.ToValidUTF8(text[len(text)-setupLinesMost:], "")
	}
	return strings.TrimSpace(text)
}

// promptPlace is what the prompt says of the run's worktree; nil in place.
func (r *run) promptPlace() *promptWorktree {
	if r.wt == nil {
		return nil
	}
	return &promptWorktree{Branch: r.wt.Branch, Base: baseWords(place.Base{Name: r.wt.Base, Ref: r.wt.BaseRef}), BaseAhead: r.wt.BaseAhead, Siblings: r.c.Place.Siblings}
}

// promptChat is what the prompt says of a chat; nil for a task.
func (r *run) promptChat() *promptChat {
	c := r.c
	if !c.IsChat() {
		return nil
	}
	return &promptChat{Project: c.Chat.ProjectKey, Anywhere: c.Anywhere(), Folders: r.attached, Main: r.inMain, Base: r.mainBase, Merge: r.main.merge(), Work: c.Work, WorkMore: c.WorkMore, History: c.History, HistoryMore: c.HistoryMore}
}

// place is the run's worktree as its accept tells it, or the main
// checkout's mode alone; nil in place.
func (r *run) place() *wire.Place {
	if r.inMain {
		return &wire.Place{Mode: wire.ModeMain}
	}
	if r.wt == nil {
		return nil
	}
	return &wire.Place{Mode: wire.ModeWorktree, Branch: r.wt.Branch, Base: r.wt.Base, BaseCommit: r.wt.BaseCommit, Path: r.folder.Label}
}

// tree is what the run's worktree holds now; nil in place, or when it
// cannot be read.
func (r *run) tree(ctx context.Context) *wire.Tree {
	r.mu.Lock()
	wt := r.wt
	r.mu.Unlock()
	if wt == nil {
		return nil
	}
	t, _, err := place.ReadTree(ctx, place.GitCall{Dir: wt.Path, Env: r.s.env}, wt.Branch, wt.BaseRef, true)
	if err != nil {
		r.log.Line("end", "its worktree could not be read: "+err.Error())
		return nil
	}
	// The run holds its worktree's lock.
	if err := recordHead(wt.Path, t.Head); err != nil {
		r.log.Line("end", "the head of its worktree could not be written down: "+err.Error())
	}
	return &t
}

// recordHead keeps with a worktree's record the head its last run ended
// at (C8c).
func recordHead(path, head string) error {
	now, err := place.ReadWorktree(path)
	if err != nil || head == "" || now.Head == head {
		return err
	}
	now.Head = head
	return system.WriteJSONFile(place.RecordOf(path), now)
}

// withTree is the end with what the run's worktree holds, in worktree
// mode, once it was found or made; a run lost reports nothing.
func (r *run) withTree(ctx context.Context, end ending) ending {
	if !end.lost {
		scan, cancel := r.scanCtx(ctx)
		end.end.Tree = r.tree(scan)
		cancel()
	}
	return end
}

// programEnv is the environment of the run's program (B7): the runner's
// as agent.ProgramEnv keeps it, the run's variables, the run's home, and
// the program's own.
func (r *run) programEnv() []string {
	s := r.s
	return append(agent.WithHome(agent.ProgramEnv(s.env, s.cfg.PassEnv, s.cfg.Quadit, r.vars()), r.home), r.prog.Env()...)
}

// scriptEnv is the environment of a worktree's setup (B7): the runner's
// as place.ScriptEnv keeps it (never a provider's key or sign-in), the
// run's variables and the run's home. The caller adds the worktree's.
func (r *run) scriptEnv() []string {
	s := r.s
	return append(agent.WithHome(place.ScriptEnv(s.env, s.cfg.PassEnv, s.cfg.Quadit), r.home), r.vars().Env()...)
}

// vars are the run's variables: what its program and its setup are
// given of Quadit.
func (r *run) vars() *agent.RunVars {
	return &agent.RunVars{URL: r.setup.Server, Workspace: r.setup.Workspace.ID, Token: r.c.Token, Run: r.c.Run.ID, Dir: r.s.cfg.Dir}
}
