// A task's worktree as its claim prepares it (§5): observed under its
// locks before a run uses it, made with `worktree add -b` between the
// WorktreeStep none → making and making → made, its branch name taken
// back to the engine when git already has it, and set up again until a
// setup ran to its end.

package runner

import (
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
	"github.com/agrigoryan/quadit/internal/runner/locks"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// treePlace is the task's worktree as the claim holds it.
type treePlace struct {
	id        string
	path      string // <data>/agents/work/<id>
	branch    string
	base      string
	baseOID   string
	version   int64
	isolation string // "host" (linked worktree) or "container" (--shared clone)
	admin     string // its admin dir, where its turn and presence lie (host mode only)
}

// repoWait is how long a preparation waits for its repository's lock:
// the one wait it makes (§6.2).
const repoWait = time.Minute

// branchTries is how many names a preparation takes back at most.
const branchTries = 3

// prepareTree is a task's run in its worktree: the tree found made (its
// facts observed with the claim as owner, under turn(wt) T and
// presence(wt) shared T), or made (repository W; WorktreeStep none →
// making; worktree add -b; turn(wt) T and presence(wt) shared T in the
// new admin dir; making → made; the repository let go); then set up when
// its setup has not run to its end; then each attached source's
// presence. A tree making is observed first under the repository's lock:
// what is there decides.
func (c *claim) prepareTree(ctx context.Context) (ending, bool) {
	g, s := c.g, *c.place.main
	gt := g.Tree
	if !id.Valid(gt.ID) || !wire.TaskKeyForm.MatchString(g.Task.Key) || s.Common == "" || s.CommonID == "" {
		return failed(wire.ReasonStartFailed, "The task's worktree is not of a form Quadit makes one by, so it did not start.", "the tree's id, the task's key or the repository is not of its form"), false
	}
	iso := gt.Isolation
	if iso == "" && g.Container != nil {
		iso = "container"
	}
	t := &treePlace{id: gt.ID, path: c.r.path(dirWork, gt.ID), branch: gt.Branch, base: gt.Base, baseOID: gt.BaseOID, version: gt.Version, isolation: iso}
	c.place.tree = t
	if !c.validBranch(ctx, s, t.branch) {
		return failed(wire.ReasonStartFailed, "The task's branch name is not one git takes, so it did not start.", "the branch "+t.branch+" is not a valid name"), false
	}
	madeNow := false
	switch gt.Disk {
	case seam.DiskMade:
		if end, ok := c.useTree(ctx, s, t); !ok {
			return end, false
		}
	case seam.DiskNone, seam.DiskMaking:
		end, made, ok := c.makeTree(ctx, s, t, gt.Disk)
		if !ok {
			return end, false
		}
		madeNow = made
	default:
		return failed(wire.ReasonTreeUnknown, "What is on disk of the task's worktree is not known, so it did not start: a person inspects it first.", "the tree is "+string(gt.Disk)), false
	}
	// The folder the source is of its repository, in the worktree.
	sub := strings.Trim(strings.ReplaceAll(s.Subfolder, "\\", "/"), "/")
	if sub == "" {
		var err error
		sub, err = c.git(s.Path).Line(ctx, "rev-parse", "--show-prefix")
		if err != nil {
			return c.notReady(s, err)
		}
		sub = strings.TrimSuffix(sub, "/")
	}
	c.place.folder = t.path
	if sub != "" {
		resolved, err := place.ResolveSubfolder(t.path, sub)
		if err != nil {
			return failed(wire.ReasonStartFailed, fmt.Sprintf("The folder %s is not in the worktree of %s (%s), so the agent did not start.", sub, g.Task.Key, err.Error()),
				"the folder "+sub+" is not valid in its worktree"), false
		}
		c.place.folder = resolved
	}
	c.place.label = place.HomeLabel(c.home, c.place.folder)
	if madeNow || gt.Setup != seam.SetupDone {
		if end, ok := c.setUp(ctx, t); !ok {
			return end, false
		}
	}
	var wants []locks.Want
	var held []system.HeldLock
	for _, a := range c.place.attached {
		w, h, err := c.presenceOf(ctx, a)
		if err != nil {
			return c.notReady(a, err)
		}
		wants, held = append(wants, w), append(held, h)
	}
	if len(wants) > 0 {
		return c.take(ctx, wants, held, wire.ReasonSourceBusy)
	}
	return ending{}, true
}

// validBranch is whether git takes name as a branch's.
func (c *claim) validBranch(ctx context.Context, s seam.GrantSource, name string) bool {
	return strings.HasPrefix(name, "quadit/") && c.git(s.Path).OK(ctx, "check-ref-format", "--branch", name)
}

// treeLocks are turn(wt) T and presence(wt) shared T: in the tree's admin
// dir for a host worktree, or under <data>/agents/locks for a container
// --shared clone (so the container never sees or touches lock files).
func (c *claim) treeLocks(t *treePlace) ([]locks.Want, []system.HeldLock) {
	if t.isolation == "container" {
		turn, presence := locks.ContainerTree(c.r.path(dirLocks), t.id)
		return []locks.Want{{Path: turn, Mode: locks.Exclusive}, {Path: presence, Mode: locks.Shared}},
			[]system.HeldLock{{Path: turn, Mode: system.LockExclusive, Place: system.Place{Tree: t.id}}, {Path: presence, Mode: system.LockShared, Place: system.Place{Tree: t.id}}}
	}
	check := func() error {
		named, err := place.GitFileNames(t.path)
		if err != nil || named != t.admin {
			return errors.New("the worktree's .git does not name its admin dir")
		}
		return nil
	}
	turn, presence := locks.Turn(t.admin), locks.Presence(t.admin)
	return []locks.Want{{Path: turn, Mode: locks.Exclusive, Check: check}, {Path: presence, Mode: locks.Shared}},
		[]system.HeldLock{{Path: turn, Mode: system.LockExclusive, Place: system.Place{Tree: t.id}}, {Path: presence, Mode: system.LockShared, Place: system.Place{Tree: t.id}}}
}

// adminOf is the tree's admin dir, as its .git names it: under the
// source's common dir's worktrees/, or none.
func adminOf(t *treePlace, s seam.GrantSource) (string, error) {
	named, err := place.GitFileNames(t.path)
	switch {
	case err != nil:
		return "", err
	case named == "" || !place.WithinRoot(filepath.Join(s.Common, "worktrees"), named):
		return "", errors.New("the worktree's .git names no admin dir of its repository")
	}
	return filepath.Clean(named), nil
}

// useTree is a tree the engine has made: its turn and presence taken,
// then its facts read and Observed with the claim as owner. Only made
// goes on.
func (c *claim) useTree(ctx context.Context, s seam.GrantSource, t *treePlace) (ending, bool) {
	if t.isolation != "container" {
		admin, err := adminOf(t, s)
		if err != nil {
			return c.treeNotMade(err.Error())
		}
		t.admin = admin
	}
	wants, held := c.treeLocks(t)
	if end, ok := c.take(ctx, wants, held, wire.ReasonTreeBusy); !ok {
		return end, false
	}
	disk, err := c.observe(ctx, s, t)
	switch {
	case err != nil:
		return c.refused("the worktree's inspection", err), false
	case disk != seam.DiskMade:
		return c.treeNotMade("its facts are those of " + string(disk))
	}
	return ending{}, true
}

func (c *claim) treeNotMade(why string) (ending, bool) {
	if end, ok := c.endedYet(); !ok {
		return end, false
	}
	return failed(wire.ReasonTreeUnknown, "The task's worktree is not as Quadit made it ("+c.masked(why)+"), so the agent did not start: a person inspects it first.", "the tree is not made: "+why), false
}

// observe reads the tree's facts and has the engine decide them, with the
// claim as the row's owner.
func (c *claim) observe(ctx context.Context, s seam.GrantSource, t *treePlace) (seam.Disk, error) {
	r := c.r
	facts := place.ObserveWorktree(ctx, place.InspectInput{Git: r.gitRun(c.owner(), c.held()), ID: t.id, WorkDir: r.path(dirWork), WorkID: r.workID, RemovedDir: r.path(dirRemoved), RemovedID: r.removedID,
		Common: s.Common, CommonID: s.CommonID, Branch: t.branch, Isolation: t.isolation, Env: place.GitEnv(r.env)})
	if t.isolation != "container" && t.admin != "" && facts.AdminPath != "" && filepath.Clean(facts.AdminPath) != t.admin {
		facts.HeadOnBranch, facts.Why = place.Unknown, "the admin dir read is not the one locked"
	}
	var disk seam.Disk
	err := r.retry(ctx, "observed", func() error {
		var err error
		disk, err = r.eng.Observed(r.d.Fence, t.id, t.version, facts, c.ref.ClaimID)
		return err
	})
	return disk, err
}

// makeTree makes the tree under its repository's lock, the one wait. A
// tree left making is observed first: made is used, none made again,
// anything else refused. It says whether it made it now.
func (c *claim) makeTree(ctx context.Context, s seam.GrantSource, t *treePlace, disk seam.Disk) (ending, bool, bool) {
	r := c.r
	repo := locks.Repository(s.Common)
	h, err := r.locks.Acquire(ctx, repoWait, locks.Want{Path: repo, Mode: locks.Exclusive, Check: sourceCheck(s)})
	if err != nil {
		if end, ok := c.endedYet(); !ok {
			return end, false, false
		}
		if errors.Is(err, locks.ErrBusy) {
			return ending{busy: wire.ReasonSourceBusy, line: "busy: " + err.Error()}, false, false
		}
		end, _ := c.notReady(s, err)
		return end, false, false
	}
	defer h.Release()
	repoHeld := system.HeldLock{Path: repo, Mode: system.LockExclusive, Place: system.Place{Source: s.ID}}
	c.place.held = append(c.place.held, repoHeld)
	defer func() {
		c.place.held = deleteHeld(c.place.held, repo)
	}()
	from := seam.DiskNone
	if disk == seam.DiskMaking {
		got, err := c.observe(ctx, s, t)
		switch {
		case err != nil:
			return c.refused("the worktree's inspection", err), false, false
		case got == seam.DiskMade:
			if t.isolation != "container" {
				admin, err := adminOf(t, s)
				if err != nil {
					end, _ := c.treeNotMade(err.Error())
					return end, false, false
				}
				t.admin = admin
			}
			wants, held := c.treeLocks(t)
			end, ok := c.take(ctx, wants, held, wire.ReasonTreeBusy)
			return end, false, ok
		case got != seam.DiskNone:
			end, _ := c.treeNotMade("its facts are those of " + string(got))
			return end, false, false
		}
	}
	g := c.git(s.Path)
	if t.baseOID == "" {
		if s.AuthMissing {
			end, _ := c.notReady(s, errors.New("configured git authentication secret could not be loaded"))
			return end, false, false
		}
		b, err := c.freshBase(ctx, g, t.base, s)
		if err == nil {
			err = place.OwnBranch(ctx, g, b)
		}
		if err != nil {
			end, _ := c.notReady(s, err)
			return end, false, false
		}
		t.baseOID = b.Commit
	}
	for try := 1; ; try++ {
		if g.OK(ctx, "rev-parse", "--verify", "--quiet", "refs/heads/"+t.branch) {
			// Git has the name already: the engine gives another (§5.2).
			if try > branchTries {
				return failed(wire.ReasonStartFailed, "Git already had every branch name Quadit gave the task's worktree.", "branch names taken"), false, false
			}
			name, err := r.eng.BranchTaken(c.ref, t.id, t.branch)
			if err != nil {
				return c.refused("a new branch name", err), false, false
			}
			c.log.Line("tree", fmt.Sprintf("The branch %s was taken in git: the worktree is made on %s", t.branch, name))
			t.branch, from = name, seam.DiskNone
			if !c.validBranch(ctx, s, t.branch) {
				return failed(wire.ReasonStartFailed, "The task's branch name is not one git takes, so it did not start.", "the branch "+t.branch+" is not a valid name"), false, false
			}
			continue
		}
		if from == seam.DiskNone {
			if err := r.retry(ctx, "making", func() error {
				return r.eng.WorktreeStep(c.ref, t.id, seam.DiskNone, seam.DiskMaking, seam.TreeFacts{Branch: t.branch, BaseOID: t.baseOID})
			}); err != nil {
				return c.refused("the worktree's making", err), false, false
			}
			from = seam.DiskMaking
		}
		if t.isolation == "container" {
			// Container isolation (E46): create a --shared clone at work/<id> instead of
			// a linked git worktree so container hooks and config never reach the host repo.
			// Refuse if work/<id> already exists so pre-existing folders are never deleted.
			if _, err := os.Lstat(t.path); !place.IsGone(err) {
				if err == nil {
					return failed(wire.ReasonTreeUnknown, fmt.Sprintf("The worktree folder of %s already exists on disk, so Quadit did not overwrite it: a person inspects it first.", c.g.Task.Key), "container clone destination already exists"), false, false
				}
				return failed(wire.ReasonStartFailed, fmt.Sprintf("Quadit could not inspect the container worktree destination of %s: %s", c.g.Task.Key, c.masked(err.Error())), "container clone lstat: "+err.Error()), false, false
			}
			if _, err := g.Run(ctx, "clone", "--shared", "--no-checkout", "--no-recurse-submodules", "--", s.Path, t.path); err != nil {
				_ = os.RemoveAll(t.path)
				if end, ok := c.endedYet(); !ok {
					return end, false, false
				}
				words := c.masked(place.GitWords(err))
				return failed(wire.ReasonStartFailed, fmt.Sprintf("Quadit could not clone the container worktree of %s: %s", c.g.Task.Key, words), "container clone: "+words), false, false
			}
			cg := c.git(t.path)
			if _, err := cg.Run(ctx, "checkout", "-q", "-b", t.branch, t.baseOID); err != nil {
				_ = os.RemoveAll(t.path)
				if end, ok := c.endedYet(); !ok {
					return end, false, false
				}
				words := c.masked(place.GitWords(err))
				return failed(wire.ReasonStartFailed, fmt.Sprintf("Quadit could not check out %s in the container worktree: %s", t.branch, words), "container checkout: "+words), false, false
			}
			_, _ = cg.Run(ctx, "remote", "remove", "origin")
			break
		}
		if _, err := g.Run(ctx, "worktree", "add", "-b", t.branch, t.path, t.baseOID); err != nil {
			if g.OK(ctx, "rev-parse", "--verify", "--quiet", "refs/heads/"+t.branch) {
				if branchWasThere(err) && try <= branchTries {
					continue // git's own refusal: the branch was there before it made anything (§16 #27)
				}
				// Git made the branch and failed after (a checkout that
				// failed, its time out): what it left is observed, and
				// the tree's making stays unknown; no other name is made.
				if _, oerr := c.observe(ctx, s, t); oerr != nil && errors.Is(oerr, seam.ErrFence) {
					return ending{none: true, line: "the hold is lost"}, false, false
				}
				end, _ := c.treeNotMade("git made its branch " + t.branch + " and then failed: " + place.GitWords(err))
				return end, false, false
			}
			if end, ok := c.endedYet(); !ok {
				return end, false, false
			}
			words := c.masked(place.GitWords(err))
			return failed(wire.ReasonStartFailed, fmt.Sprintf("Quadit could not make the worktree of %s: %s", c.g.Task.Key, words), "its worktree: "+words), false, false
		}
		break
	}
	if t.isolation != "container" {
		admin, err := adminOf(t, s)
		if err != nil {
			end, _ := c.treeNotMade(err.Error())
			return end, false, false
		}
		t.admin = admin
	}
	wants, held := c.treeLocks(t)
	if end, ok := c.take(ctx, wants, held, wire.ReasonTreeBusy); !ok {
		return end, false, false
	}
	if err := r.retry(ctx, "made", func() error {
		return r.eng.WorktreeStep(c.ref, t.id, seam.DiskMaking, seam.DiskMade, seam.TreeFacts{Branch: t.branch, BaseOID: t.baseOID})
	}); err != nil {
		return c.refused("the worktree's making", err), false, false
	}
	c.log.Line("tree", fmt.Sprintf("Made a worktree on %s from %s at %s", t.branch, t.base, place.ShortCommit(t.baseOID)))
	return ending{}, true, true
}

func deleteHeld(held []system.HeldLock, path string) []system.HeldLock {
	out := held[:0]
	for _, h := range held {
		if h.Path != path {
			out = append(out, h)
		}
	}
	return out
}

// freshBase is where work that goes into the branch name starts from
// (place.StartOf): a fetch that fails is a notice.
func (c *claim) freshBase(ctx context.Context, g place.GitCall, name string, s seam.GrantSource) (place.Base, error) {
	g.AuthToken = s.AuthToken
	return place.StartOf(ctx, g, name, s.Base, func(name string, err error) {
		c.transcript.notice(fmt.Sprintf("Could not get the latest %s from origin, so the work starts from the last copy of it: %s", name, c.masked(place.GitWords(err))))
	})
}

// atEnd is the run's worktree as it ended (place.TreeAtEnd): its
// branch's commit, which the engine keeps as the tree's head (§6.7 row
// 13), with what the engine and the pages read beside it.
func (t *treePlace) atEnd(ctx context.Context, c *claim) *wire.Tree {
	r := c.r
	tree, err := place.TreeAtEnd(ctx, place.InventoryInput{
		Git:        r.gitRun(c.owner(), c.held()),
		Tree:       t.path,
		Branch:     t.branch,
		Env:        place.GitEnv(r.env),
		Standalone: t.isolation == "container",
		BaseOID:    t.baseOID,
	}, t.base)
	if err != nil {
		c.log.Line("end", "its worktree could not be read: "+c.masked(err.Error()))
		if tree.Head == "" {
			return nil
		}
	}
	return &tree
}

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
// .quadit/setup when it has one, to its end (§5.3): running is written
// before, done or failed after; a setup that failed, or found running,
// runs again before the next program.
func (c *claim) setUp(prep context.Context, t *treePlace) (ending, bool) {
	r := c.r
	state := func(s string) (ending, bool) {
		err := r.retry(prep, "setup", func() error {
			return r.eng.WorktreeStep(c.ref, t.id, seam.DiskMade, seam.DiskMade, seam.TreeFacts{Branch: t.branch, BaseOID: t.baseOID, Setup: s})
		})
		if err != nil {
			return c.refused("the worktree's setup", err), false
		}
		return ending{}, true
	}
	if end, ok := state(seam.SetupRunning); !ok {
		return end, false
	}
	inc, err := place.CopyIncluded(prep, c.git(c.place.main.Path), c.place.main.Path, t.path, place.MaxIncludeFiles)
	switch {
	case err != nil && prep.Err() == nil:
		c.transcript.notice("Could not copy the files .worktreeinclude names: " + c.masked(wire.OneLine(err.Error(), 200)))
	default:
		if inc.Copied > 0 {
			c.log.Line("tree", fmt.Sprintf("copied %s (%s) of .worktreeinclude from the main checkout", place.Plural(inc.Copied, "file", "files"), place.SizeWords(inc.Bytes)))
		}
		// Only what the agent has to work without is a matter for whoever reads its work.
		if len(inc.LeftOut) > 0 {
			c.transcript.notice(c.masked("Files .worktreeinclude names that were left out: " + strings.Join(inc.LeftOut, ", ")))
		}
	}
	if end, ok := c.endedYet(); !ok {
		return end, false
	}
	setup, err := setupProgram(t.path)
	if err != nil {
		words := c.masked(wire.OneLine(err.Error(), 200))
		if end, ok := state(seam.SetupFailed); !ok {
			return end, false
		}
		return failed(wire.ReasonStartFailed, fmt.Sprintf("The project's .quadit/setup cannot be run (%s), so the agent did not start. It is tried again next time.", words),
			".quadit/setup cannot be run: "+words), false
	}
	if setup == "" {
		return state(seam.SetupDone)
	}
	// It may take minutes, with nothing else to show for them.
	c.transcript.notice("Setting up the project with .quadit/setup")
	began := time.Now()
	lines, err := c.runSetup(prep, t, setup)
	took := time.Since(began)
	if errors.Is(err, errScriptCut) {
		if end, ok := c.endedYet(); !ok {
			return end, false
		}
	}
	if err != nil {
		if end, ok := state(seam.SetupFailed); !ok {
			return end, false
		}
		words := c.masked(err.Error())
		final := fmt.Sprintf("The project's .quadit/setup failed (%s), so the agent did not start. It is tried again next time.", words)
		if lines != "" {
			final += " Its last lines:\n" + lines
			c.log.Line("tree", ".quadit/setup's last lines: "+lines)
		}
		c.transcript.notice(".quadit/setup failed: " + words)
		return failed(wire.ReasonStartFailed, final, ".quadit/setup failed: "+words), false
	}
	if end, ok := state(seam.SetupDone); !ok {
		return end, false
	}
	c.log.Line("tree", fmt.Sprintf("ran .quadit/setup in %s s", strconv.Itoa(int(took.Round(time.Second).Seconds()))))
	return ending{}, true
}

// runSetup runs the worktree's .quadit/setup in it, with the claim's locks,
// which it and all it starts inherit. Its environment is the scripts' (§10)
// with the run's variables and the worktree's; it runs at most setupWithin,
// until prep ends.
func (c *claim) runSetup(prep context.Context, t *treePlace, setup string) (string, error) {
	s := scriptRun{file: setup, dir: t.path, within: c.r.t.setupWithin, owner: c.owner(),
		env:     append(c.scriptEnv(), treeVars(c.g.Task.Key, t.path, c.place.main.Path, c.g.Tree.Slot)...),
		inherit: c.place.files(), locks: c.held(), folders: c.place.folders(), started: c.addGroup, force: c.forceAsked}
	if c.g.Container != nil {
		s.container = &scriptContainer{name: "quadit-setup-" + c.ref.ClaimID, image: c.g.Container.Image,
			program: system.ContainerWorkDir + "/.quadit/setup", home: c.home}
		if common := c.place.main.Common; common != "" {
			s.container.objects = filepath.Join(common, "objects")
		}
	}
	return c.r.runScript(prep, s)
}

// treeVars are what a script run in a task's worktree, or in a copy of a
// version of it, is told of it (docs/agents.md, .quadit/setup).
func treeVars(task, dir, mainCheckout string, slot int) []string {
	return []string{"QUADIT_TASK=" + task, "QUADIT_WORKTREE=" + dir, "QUADIT_MAIN_CHECKOUT=" + mainCheckout, "QUADIT_SLOT=" + strconv.Itoa(slot)}
}

// vars are the run's variables: what its program and its setup are
// given of Quadit (§10).
func (c *claim) vars() *agent.RunVars {
	slot := ""
	if c.g.Tree != nil {
		slot = strconv.Itoa(c.g.Tree.Slot)
	}
	return &agent.RunVars{URL: c.r.d.RunURL, Workspace: c.g.Workspace, Token: c.g.Token, Run: c.ref.Run, Slot: slot, Quadit: c.r.d.Quadit}
}

// programEnv is the environment of the run's program (§10): for an api_key
// account, an isolated environment pinned to <data>/agents/homes/<account> with
// only this program's API key (E46); otherwise the host login environment.
func (c *claim) programEnv() []string {
	r := c.r
	if c.g.Agent.APIKey != "" {
		return agent.APIKeyEnv(c.prog, r.env, r.d.PassEnv, r.d.Quadit, c.vars(), c.home, c.g.Agent.APIKey)
	}
	return append(r.hostEnv(c.prog, c.g.Agent.Setup, c.vars(), c.home), c.prog.Env(c.g.Agent.Setup)...)
}

// hostEnv is the environment of prog working under the host's sign-in in
// setup: its home, and its folder in Quadit's own when it is given one.
func (r *Runner) hostEnv(prog agent.Program, setup string, vars *agent.RunVars, home string) []string {
	env := agent.WithHome(agent.ProgramEnv(prog, r.env, r.d.PassEnv, r.d.Quadit, vars), home)
	if agent.OwnFolder(prog, setup) {
		return agent.InFolder(prog, env, r.ownFolder(prog))
	}
	return env // it finds its folder as it would in the person's shell
}

// ownFolder is Quadit's own folder for prog: homes/<program>, beside the
// accounts'. One that is given it (agent.OwnFolder) keeps its settings,
// sign-in and sessions there.
func (r *Runner) ownFolder(prog agent.Program) string { return r.path(dirHomes, prog.Name()) }

// programFolder is where the run's program keeps its settings, sign-in and
// sessions: in the account's home for an api_key account, in Quadit's own
// folder, or in the person's.
func (c *claim) programFolder() string {
	if c.g.Agent.APIKey != "" || agent.OwnFolder(c.prog, c.g.Agent.Setup) {
		return c.madeFolder()
	}
	return agent.FolderIn(c.prog, c.r.hostEnv(c.prog, c.g.Agent.Setup, nil, c.home), c.home)
}

// madeFolder is the folder Quadit made for the run's program: in the
// account's home for an api_key account, else its own.
func (c *claim) madeFolder() string {
	if c.g.Agent.APIKey != "" {
		return filepath.Join(c.home, c.prog.Folder().Name)
	}
	return c.r.ownFolder(c.prog)
}

// probeEnv is the environment each program is probed in, in setup: its
// own, of no run, with the runner's home.
func (r *Runner) probeEnv(setup string) func(agent.Program) []string {
	return func(prog agent.Program) []string { return r.hostEnv(prog, setup, nil, r.d.Home) }
}

// scriptEnv is the environment of a worktree's setup (§10): the base as
// place.ScriptEnv keeps it (never a provider's key or sign-in), the run's
// variables and the run's home. The caller adds the worktree's.
func (c *claim) scriptEnv() []string {
	r := c.r
	return append(agent.WithHome(place.ScriptEnv(r.env, r.d.PassEnv, r.d.Quadit), c.home), c.vars().Env()...)
}

// branchWasThere is whether git refused worktree add -b because the
// branch was there already: its own words (its messages are C's), the
// one proof the branch is not of this call's making.
func branchWasThere(err error) bool {
	return strings.Contains(place.GitWords(err), "a branch named") && strings.Contains(place.GitWords(err), "already exists")
}
