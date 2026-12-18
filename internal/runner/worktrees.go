// The worktrees as a person looks at them, and removes one: quadit runner
// worktrees, quadit runner worktree remove.

package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// WorktreeState is a task's worktree on this computer, as it is now.
type WorktreeState struct {
	Key, Project, Branch, Base string
	Label                      string    // its path, the home folder written ~
	Tree                       wire.Tree // what its branch holds; pushed as last fetched
	Bytes                      int64
	Ignored                    int   // the files in it git ignores, which go with it when it is removed
	IgnoredBytes               int64 // their size
	Gone                       bool  // its folder is not there (deleted by hand): the next run makes it again
	InUse                      bool  // a run works in it
	Stuck                      bool  // something of an earlier run may still run in it
	Off                        string
	Unread                     string
}

// Words say the worktree's state: in use, what exists only there, or
// that it is clean; and what git ignores in it, which goes with it.
func (w WorktreeState) Words() string {
	var words string
	switch {
	case w.Unread != "" && w.Off != "":
		words = w.Off + "; not all read: " + w.Unread
	case w.Unread != "":
		words = "not read: " + w.Unread
	case w.Stuck:
		words = "closed: something of an earlier run may still run in it"
	case w.Off != "":
		words = "kept: " + w.Off + ", " + place.KeptWords(w.Tree)
	case w.InUse:
		words = "in use, " + place.KeptWords(w.Tree)
	case w.Gone:
		words = "its folder is gone, " + place.KeptWords(w.Tree)
	default:
		words = place.KeptWords(w.Tree)
	}
	if w.Ignored > 0 {
		words += "; " + place.IgnoredWords(w.Ignored, w.IgnoredBytes) + " go with it when it is removed"
	}
	return words
}

// Worktrees are the worktrees of this computer (machine) in the runner's
// folder dir, by task.
func Worktrees(ctx context.Context, dir, machine string) []WorktreeState {
	var out []WorktreeState
	for _, w := range place.WorktreeRecords(dir) {
		if w.Machine != machine {
			continue
		}
		out = append(out, lookAtWorktree(dir, w, place.LookAt(ctx, os.Environ(), w, true), false))
	}
	slices.SortFunc(out, func(a, b WorktreeState) int { return strings.Compare(a.Key, b.Key) })
	return out
}

// lookAtWorktree is a worktree's state now, from the look l; lockHeld is
// the caller holding its lock (not in use for that).
func lookAtWorktree(dir string, w place.WorktreeRecord, l place.WorktreeLook, lockHeld bool) WorktreeState {
	st := WorktreeState{Key: w.Key, Project: w.Project, Branch: w.Branch, Base: w.Base, Label: w.Label, Tree: l.Tree, Bytes: l.Bytes,
		Ignored: l.Ignored, IgnoredBytes: l.IgnoredBytes, Gone: l.Gone, Off: l.Off}
	if l.Unread != nil {
		st.Unread = place.GitWords(l.Unread)
	}
	key := place.WorktreeLockKey(w.Path)
	_, st.Stuck, _ = stuckOver(dir, key)
	st.Stuck = st.Stuck || closedOn(dir, key)
	st.InUse = !lockHeld && lockBusy(dir, key)
	return st
}

// closedOn is whether a run left closed keeps the folder of key closed.
func closedOn(dir, key string) bool {
	runs, _ := openRuns(dir)
	for _, k := range runs {
		var c closedRun
		if system.ReadJSONFile(k.closed(dir), &c) == nil && c.Folder == key {
			return true
		}
	}
	return false
}

// ErrWorktreeHolds is a worktree that holds what exists nowhere else: it
// is removed only with --discard.
var ErrWorktreeHolds = errors.New("it holds what exists nowhere else")

// RemoveWorktree removes the worktree of a task and its branch, as a
// person asks; task is its key, or its id (matched with the records' task
// ids alone: a project's key may have changed since). Refused while a run works in it, or something of one may
// still run there; refused for a worktree git does not have as Quadit
// made it, also with discard. Without discard it is refused when it holds
// what exists nowhere else (W10, pushed confirmed with origin now); with
// discard, say tells all that goes with it first. What git ignores there
// goes with it either way, and is said. Its record is read again under
// its locks; sizes are of the look before. The server learns it with the
// next sweep.
func RemoveWorktree(ctx context.Context, dir, machine, task string, discard bool, say func(string)) error {
	byKey := wire.TaskKeyForm.MatchString(strings.ToUpper(task))
	var found []place.WorktreeRecord
	for _, w := range place.WorktreeRecords(dir) {
		if w.Machine == machine && (byKey && strings.EqualFold(w.Key, task) || !byKey && w.Task == task) {
			found = append(found, w)
		}
	}
	switch len(found) {
	case 0:
		return fmt.Errorf("this computer holds no worktree of %s: quadit runner worktrees lists them", task)
	case 1:
	default:
		return fmt.Errorf("this computer holds %d worktrees of %s, in more than one project: remove them in git", len(found), task)
	}
	w := found[0]
	env := os.Environ()
	before := place.LookAt(ctx, env, w, true)
	hooks, err := place.NoHooksDir(dir)
	if err != nil {
		return err
	}
	lock, err := takeLock(dir, place.WorktreeLockKey(w.Path))
	if errors.Is(err, system.ErrLocked) {
		return fmt.Errorf("a run works in the worktree of %s now: nothing was removed", w.Key)
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	repo, err := waitRepoLock(ctx, dir, w.Repo, 30*time.Second)
	if err != nil {
		return fmt.Errorf("the repository of %s is busy (%w): nothing was removed", w.Key, err)
	}
	defer repo.Close()
	if now, err := place.ReadWorktree(w.Path); err != nil || now != w {
		return fmt.Errorf("the record of the worktree of %s changed meanwhile: nothing was removed; look again", w.Key)
	}
	l := place.LookAt(ctx, env, w, false)
	st := lookAtWorktree(dir, w, l, true)
	if st.Stuck {
		return fmt.Errorf("something of an earlier run may still run in the worktree of %s (quadit runner status says what): nothing was removed", w.Key)
	}
	// Nothing but the repository's own worktree of its branch is removed,
	// also with --discard: refused before anything is said.
	if err := place.Registration(ctx, place.GitCall{Dir: w.Repo, Env: env}, w.Path, w.Branch); err != nil && (!errors.Is(err, place.ErrNotRegistered) || !l.Gone) {
		if errors.Is(err, place.ErrNotRegistered) {
			err = errors.New("git has no worktree of this repository there")
		}
		return fmt.Errorf("the worktree of %s is not as Quadit made it (%s): nothing was removed, also with --discard; put it back, or remove it with git", w.Key, place.GitWords(err))
	}
	if !discard {
		if kept := l.Kept(); kept != "" {
			return fmt.Errorf("%w: the worktree of %s is %s. quadit runner worktree remove %s --discard removes it all the same", ErrWorktreeHolds, w.Key, l.Words(), w.Key)
		}
		if !l.Tree.Merged {
			if ok, why := place.PushedNow(ctx, place.GitCall{Dir: w.Repo, Env: env}, l.Tree.Head); !ok {
				return fmt.Errorf("%w: the worktree of %s has %s, not confirmed pushed now (%s). quadit runner worktree remove %s --discard removes it all the same",
					ErrWorktreeHolds, w.Key, place.KeptWords(l.Tree), why, w.Key)
			}
		}
	} else {
		say(discardWords(w, l, before))
	}
	keep := ""
	if !discard {
		keep = branchUntilPushed(ctx, place.GitCall{Dir: w.Repo, Env: env}, l)
	}
	branchKept, err := removeWorktree(ctx, env, hooks, dir, w, discard, keep)
	if err != nil {
		return fmt.Errorf("git did not remove the worktree of %s: %s", w.Key, place.GitWords(err))
	}
	if before.Ignored > 0 && !discard {
		say(fmt.Sprintf("with the worktree of %s went %s", w.Key, place.IgnoredWords(before.Ignored, before.IgnoredBytes)))
	}
	if keep != "" {
		say(fmt.Sprintf("removed the worktree of %s; %s", w.Key, untilPushedWords(w)))
		return nil
	}
	if branchKept != "" {
		say(fmt.Sprintf("removed the worktree of %s; its branch %s stays: git keeps a branch not merged into what the main checkout is on", w.Key, branchKept))
		return nil
	}
	say(fmt.Sprintf("removed the worktree of %s and its branch %s", w.Key, w.Branch))
	return nil
}

// discardWords say all a discard removes: the worktree's files not
// committed, what git ignores there, and what its branch holds beyond its
// base; and what of that could not be read.
func discardWords(w place.WorktreeRecord, l, before place.WorktreeLook) string {
	var parts []string
	if l.Off != "" {
		parts = append(parts, l.Off)
	}
	if l.Tree.Dirty > 0 {
		parts = append(parts, place.Plural(l.Tree.Dirty, "file", "files")+" not committed")
	}
	if before.Ignored > 0 {
		parts = append(parts, place.IgnoredWords(before.Ignored, before.IgnoredBytes))
	}
	switch {
	case l.Tree.Head == "" && l.Unread != nil:
		parts = append(parts, fmt.Sprintf("its branch %s, which could not be read (%s)", w.Branch, place.GitWords(l.Unread)))
	case l.Tree.Head == "":
		parts = append(parts, "its branch "+w.Branch+", which is gone already")
	case l.Unread != nil:
		parts = append(parts, fmt.Sprintf("its branch %s at %s, whose commits beyond its base are not known (%s)", w.Branch, place.ShortCommit(l.Tree.Head), place.GitWords(l.Unread)))
	case l.Tree.Merged && l.Base.Ahead > 0:
		// Its commits stay in the local base; they are on this computer
		// only until it is pushed.
		parts = append(parts, fmt.Sprintf("its branch %s, all of it in its base, your local %s, %s ahead of origin's and on this computer only until it is pushed", w.Branch, w.Base, place.Plural(l.Base.Ahead, "commit", "commits")))
	case l.Tree.Merged:
		parts = append(parts, fmt.Sprintf("its branch %s, all of it in its base", w.Branch))
	default:
		pushed := "not pushed"
		if l.Tree.Pushed {
			pushed = "pushed as last fetched"
		}
		parts = append(parts, fmt.Sprintf("its branch %s with %s not in its base, %s", w.Branch, place.Plural(l.Tree.Ahead, "commit", "commits"), pushed))
	}
	return fmt.Sprintf("removing the worktree of %s at %s, and with it: %s", w.Key, w.Label, strings.Join(parts, "; "))
}
