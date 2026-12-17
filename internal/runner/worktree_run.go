// A run in a folder of worktree mode: its place is the task's worktree,
// found, or made (W3–W7), set up once, and locked as one run at a time a
// task (W13).

package runner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// worktreePlace is where a run of the folder works in worktree mode: the
// task's worktree, the same subfolder in it as the folder is of its
// repository, locked by the worktree's own key. Nothing is made yet.
func (r *run) worktreePlace(folder LocalFolder) (LocalFolder, ending, bool) {
	c := r.c
	if folder.Repo == "" {
		return LocalFolder{}, failed(ReasonStartFailed, fmt.Sprintf("The folder %s on %s was added for worktrees by a Quadit that did not say its repository: quadit runner add %s FOLDER on %s adds it again.",
			folder.Label, r.setup.Name, c.Task.ProjectKey, r.setup.Name), "the folder "+folder.Label+" says no repository: add it again"), false
	}
	if !projectKeyForm.MatchString(c.Task.ProjectKey) || !taskKeyForm.MatchString(c.Task.Key) {
		return LocalFolder{}, failed(ReasonStartFailed, fmt.Sprintf("The task's key %q is not of a form Quadit names a worktree by, so it did not start on %s.", c.Task.Key, r.setup.Name),
			"the task's key is not of a form a worktree is named by"), false
	}
	path := worktreePath(r.s.cfg.Dir, c.Task.ProjectKey, c.Task.Key)
	r.wtPath = path
	start := path
	if folder.Sub != "" {
		start = filepath.Join(path, filepath.FromSlash(folder.Sub))
	}
	return LocalFolder{ProjectID: folder.ProjectID, Project: folder.Project, Path: start, Label: homeLabel(r.s.home, start), Identity: worktreeLockKey(path),
		Mode: ModeWorktree, Base: folder.Base, Repo: folder.Repo, Sub: folder.Sub}, ending{}, true
}

// prepareWorktree finds the task's worktree, or makes it, then sets it up
// when its setup has not run to its end yet; the worktree's lock held. A
// worktree that cannot be made or found fails the run: there is no
// other folder to work in (W5).
func (r *run) prepareWorktree(ctx context.Context) (ending, bool) {
	s, c := r.s, r.c
	fail := func(err error) (ending, bool) {
		words := r.masked(gitWords(err))
		return failed(ReasonStartFailed, fmt.Sprintf("Quadit could not make or find the worktree of %s on %s: %s", c.Task.Key, r.setup.Name, words), "its worktree: "+words), false
	}
	if err := s.gitReady(ctx); err != nil {
		return fail(err)
	}
	repoLock, end, ok := r.holdRepo(ctx)
	if !ok {
		return end, false
	}
	rec, made, err := r.findOrMake(ctx)
	repoLock.Close()
	if err != nil {
		if end, ok := r.endedYet(ctx); !ok {
			return end, false
		}
		return fail(err)
	}
	r.mu.Lock()
	r.wt = &rec
	r.mu.Unlock()
	if made {
		if err := os.Remove(setupOf(rec.Path)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fail(err)
		}
	}
	if readSetupState(rec.Path).State == setupDone {
		return ending{}, true
	}
	return r.setUp(ctx, rec)
}

// holdRepo takes the lock of the folder's repository, waiting while
// another run or the sweep holds it.
func (r *run) holdRepo(ctx context.Context) (*os.File, ending, bool) {
	key := repoLockKey(r.main.Repo)
	for {
		lock, err := folderLock(r.s.cfg.Dir, key)
		if err == nil {
			if err = tryLock(lock); err == nil {
				return lock, ending{}, true
			}
			lock.Close()
		}
		if !errors.Is(err, errLocked) {
			return nil, failed(ReasonStartFailed, "Quadit could not take the repository of "+r.main.Label+" on "+r.setup.Name+".", "the repository's lock: "+err.Error()), false
		}
		if end, ok := r.pauseWithin(ctx, r.s.times.folderPoll); !ok {
			return nil, end, false
		}
	}
}

// findOrMake finds the task's worktree, or makes it: from its branch when
// the branch is there (nothing of it is lost), else as a new branch from
// the base. It says whether it made it. The repository's lock is held.
func (r *run) findOrMake(ctx context.Context) (worktreeRecord, bool, error) {
	s, c := r.s, r.c
	path, repo := r.wtPath, r.main.Repo
	g := gitCall{dir: repo, env: s.env, hooksOff: true}
	rec, err := readWorktree(path)
	have := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return rec, false, fmt.Errorf("its record cannot be read (%w): quadit runner worktree remove %s --discard removes it", err, c.Task.Key)
	}
	if have && (rec.Machine != r.setup.MachineID || realPath(rec.Repo) != realPath(repo)) {
		return rec, false, fmt.Errorf("%s was made from another repository or on another computer: quadit runner worktree remove %s --discard removes it", rec.Label, c.Task.Key)
	}
	_, statErr := os.Lstat(path)
	if statErr == nil {
		if !isWorktreeOf(ctx, s.env, path, repo) {
			return rec, false, fmt.Errorf("%s is there and is no worktree of the repository of %s: Quadit leaves it as it is", homeLabel(s.home, path), r.main.Label)
		}
		if have {
			return rec, false, nil
		}
		// Its record lost: the worktree is found again as it is.
		branch, err := gitCall{dir: path, env: s.env}.line(ctx, "symbolic-ref", "-q", "--short", "HEAD")
		if err != nil {
			return rec, false, fmt.Errorf("%s is on no branch", homeLabel(s.home, path))
		}
		b, err := findBase(ctx, g, r.main.Base)
		if err != nil {
			return rec, false, err
		}
		if mb, err := g.line(ctx, "merge-base", b.commit, "refs/heads/"+branch); err == nil {
			b.commit = mb
		}
		rec = r.newWorktreeRecord(branch, b)
		if err := writeJSONFile(recordOf(path), rec); err != nil {
			return rec, false, err
		}
		r.transcript.notice(fmt.Sprintf("Found its worktree again on %s", branch))
		return rec, false, nil
	}
	if !errors.Is(statErr, fs.ErrNotExist) {
		return rec, false, statErr
	}
	// No worktree there: one deleted by hand is let go of first.
	letGoOfGone(ctx, g, path)
	branch := branchFor(c.Task.Key, c.Task.Title)
	switch {
	case have:
		branch = rec.Branch
	case ourBranch(c.Task.Key, c.Place.Branch):
		branch = c.Place.Branch
	}
	fromBranch := branchThere(ctx, g, branch)
	var b base
	if !fromBranch || !have {
		if hasOrigin(ctx, g) {
			if err := fetchOrigin(ctx, g); err != nil {
				if ctx.Err() != nil {
					return rec, false, err
				}
				r.transcript.notice("Could not fetch origin, so the base is as it was last fetched: " + r.masked(gitWords(err)))
			} else {
				s.fetched(repo)
			}
		}
		if b, err = findBase(ctx, g, r.main.Base); err != nil {
			return rec, false, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return rec, false, err
	}
	if fromBranch {
		_, err = g.run(ctx, "worktree", "add", "--lock", path, branch)
	} else {
		_, err = g.run(ctx, "worktree", "add", "--lock", "-b", branch, path, b.commit)
	}
	if err != nil {
		return rec, false, err
	}
	from := baseWords(b)
	switch {
	case have && fromBranch:
		r.transcript.notice(fmt.Sprintf("Its worktree was gone: made it again on %s, which keeps its commits", branch))
	case have:
		rec.BaseCommit = b.commit
		r.transcript.notice(fmt.Sprintf("Its worktree and its branch were gone: made them again, %s from %s at %s", branch, from, shortCommit(b.commit)))
	case fromBranch:
		if mb, err := g.line(ctx, "merge-base", b.commit, "refs/heads/"+branch); err == nil {
			b.commit = mb
		}
		rec = r.newWorktreeRecord(branch, b)
		r.transcript.notice(fmt.Sprintf("Made a worktree on %s, a branch of this task from before", branch))
	default:
		rec = r.newWorktreeRecord(branch, b)
		r.transcript.notice(fmt.Sprintf("Made a worktree on %s from %s at %s", branch, from, shortCommit(b.commit)))
	}
	if err := writeJSONFile(recordOf(path), rec); err != nil {
		return rec, true, err
	}
	return rec, true, nil
}

// baseWords say where a base is read from: origin/main, or main.
func baseWords(b base) string {
	if remote, ok := strings.CutPrefix(b.ref, "refs/remotes/"); ok {
		return remote
	}
	return b.name
}

// newWorktreeRecord is the record of the task's worktree made now.
func (r *run) newWorktreeRecord(branch string, b base) worktreeRecord {
	c := r.c
	return worktreeRecord{Format: worktreeFormat, Machine: r.setup.MachineID, ProjectID: c.Task.ProjectID, Project: c.Task.ProjectKey, Task: c.Task.ID, Key: c.Task.Key,
		Branch: branch, Base: b.name, BaseRef: b.ref, BaseCommit: b.commit, Path: r.wtPath, Repo: r.main.Repo, Sub: r.main.Sub, Folder: r.main.Identity,
		Label: homeLabel(r.s.home, r.wtPath), Slot: freeSlot(r.s.cfg.Dir, r.main.Identity, r.wtPath), Made: r.s.clock.Now().UTC().Format(time.RFC3339)}
}

// errSetupCut is a setup ended by a stop, the run lost, or the runner
// stopping: not a failure of the setup's own.
var errSetupCut = errors.New("the setup was cut short")

// setUp copies what .worktreeinclude names, then runs .quadit/setup when
// the base has it, to its end (W6). Done or failed is written down
// beside the worktree's record; a setup that failed is run again by the
// next run.
func (r *run) setUp(ctx context.Context, rec worktreeRecord) (ending, bool) {
	s := r.s
	inc, err := copyIncluded(ctx, gitCall{dir: rec.Repo, env: s.env}, rec.Repo, rec.Path)
	switch {
	case err != nil && ctx.Err() == nil:
		r.transcript.notice("Could not copy what .worktreeinclude names: " + r.masked(oneLine(err.Error(), 200)))
	case inc.copied > 0 || len(inc.leftOut) > 0:
		words := fmt.Sprintf("Copied %s of .worktreeinclude from the main checkout", plural(inc.copied, "file", "files"))
		if len(inc.leftOut) > 0 {
			words += "; left out: " + strings.Join(inc.leftOut, ", ")
		}
		r.transcript.notice(r.masked(words))
	}
	if !(gitCall{dir: rec.Path, env: s.env}).ok(ctx, "cat-file", "-e", rec.BaseCommit+":.quadit/setup") {
		if err := writeJSONFile(setupOf(rec.Path), setupState{State: setupDone, At: s.clock.Now().UTC().Format(time.RFC3339)}); err != nil {
			return failed(ReasonStartFailed, "Quadit could not write down the worktree's setup on "+r.setup.Name+": "+err.Error(), err.Error()), false
		}
		return ending{}, true
	}
	began := time.Now()
	lines, err := r.runSetup(ctx, rec)
	took := time.Since(began)
	if errors.Is(err, errSetupCut) {
		if end, ok := r.endedYet(ctx); !ok {
			return end, false
		}
	}
	state := setupState{State: setupDone, At: s.clock.Now().UTC().Format(time.RFC3339), Seconds: int(took.Seconds())}
	if err != nil {
		state.State = setupFailed
	}
	if werr := writeJSONFile(setupOf(rec.Path), state); werr != nil && err == nil {
		return failed(ReasonStartFailed, "Quadit could not write down the worktree's setup on "+r.setup.Name+": "+werr.Error(), werr.Error()), false
	}
	if err != nil {
		words := r.masked(err.Error())
		final := fmt.Sprintf("The worktree's .quadit/setup failed on %s (%s), so the agent did not start; the next run tries it again.", r.setup.Name, words)
		if lines = r.masked(lines); lines != "" {
			final += " Its last lines:\n" + lines
		}
		r.transcript.notice(".quadit/setup failed: " + words)
		return failed(ReasonStartFailed, final, ".quadit/setup failed: "+words), false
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

// runSetup runs the worktree's .quadit/setup in it, in a group of its
// own, with the run's environment and the worktree's four variables, at
// most setupWithin; it gives the last lines it printed.
func (r *run) runSetup(ctx context.Context, rec worktreeRecord) (string, error) {
	s := r.s
	// Its stop is the ladder's below, its whole group's: not the context's.
	cmd := exec.CommandContext(context.WithoutCancel(ctx), filepath.Join(rec.Path, ".quadit", "setup"))
	cmd.Dir = rec.Path
	cmd.Env = append(r.programEnv(), "QUADIT_TASK="+rec.Key, "QUADIT_SLOT="+strconv.Itoa(rec.Slot), "QUADIT_WORKTREE="+rec.Path, "QUADIT_MAIN_CHECKOUT="+rec.Repo)
	out := &tailBuffer{most: 16 << 10}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 2 * time.Second // what it left holding its output does not hold the run
	group, err := startGroup(cmd)
	if err != nil {
		return "", fmt.Errorf("it could not be started: %w", err)
	}
	defer group.release()
	ended := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(ended)
	}()
	timer := time.NewTimer(s.times.setupWithin)
	defer timer.Stop()
	var why error
	select {
	case <-ended:
	case <-timer.C:
		why = fmt.Errorf("it took longer than %s", s.times.setupWithin)
	case <-r.stopAsked:
		why = errSetupCut
	case <-r.lost:
		why = errSetupCut
	case <-ctx.Done():
		why = errSetupCut
	}
	if why != nil {
		s.times.ladders.ladder(group, s.times.ladders.infra, ended)
		<-ended
		return lastLines(out.String()), why
	}
	if waitErr != nil {
		return lastLines(out.String()), waitErr
	}
	return "", nil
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
	return &promptWorktree{Branch: r.wt.Branch, Base: baseWords(base{name: r.wt.Base, ref: r.wt.BaseRef}), Siblings: r.c.Place.Siblings}
}

// place is the run's worktree as its accept tells it; nil in place.
func (r *run) place() *Place {
	if r.wt == nil {
		return nil
	}
	return &Place{Mode: ModeWorktree, Branch: r.wt.Branch, Base: r.wt.Base, BaseCommit: r.wt.BaseCommit, Path: r.folder.Label}
}

// tree is what the run's worktree holds now; nil in place, or when it
// cannot be read.
func (r *run) tree(ctx context.Context) *Tree {
	r.mu.Lock()
	wt := r.wt
	r.mu.Unlock()
	if wt == nil {
		return nil
	}
	t, err := readTree(ctx, gitCall{dir: wt.Path, env: r.s.env}, "HEAD", wt.BaseRef, true)
	if err != nil {
		r.log.Line("end", "its worktree could not be read: "+err.Error())
		return nil
	}
	return &t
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

// programEnv is the environment of what the run starts: the program, and
// a worktree's setup.
func (r *run) programEnv() []string {
	s := r.s
	return append(programEnv(s.env, s.cfg.Quadit, &runVars{URL: r.setup.Server, Workspace: r.setup.Workspace.ID, Token: r.c.Token, Run: r.c.Run.ID}), r.prog.Env()...)
}
