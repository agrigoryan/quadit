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
)

// WorktreeState is a task's worktree on this computer, as it is now.
type WorktreeState struct {
	Key, Project, Branch, Base string
	Label                      string // its path, the home folder written ~
	Tree                       Tree
	Bytes                      int64
	Gone                       bool // its folder is not there (deleted by hand): the next run makes it again
	InUse                      bool // a run works in it
	Stuck                      bool // something of an earlier run may still run in it
	Unread                     string
}

// Words say the worktree's state: in use, what exists only there, or
// that it is clean.
func (w WorktreeState) Words() string {
	switch {
	case w.Unread != "":
		return "not read: " + w.Unread
	case w.Stuck:
		return "closed: something of an earlier run may still run in it"
	case w.InUse:
		return "in use, " + keptWords(w.Tree)
	case w.Gone:
		return "its folder is gone, " + keptWords(w.Tree)
	}
	return keptWords(w.Tree)
}

// Worktrees are the worktrees of this computer (machine) in the runner's
// folder dir, by task.
func Worktrees(ctx context.Context, dir, machine string) []WorktreeState {
	var out []WorktreeState
	for _, w := range worktreeRecords(dir) {
		if w.Machine != machine {
			continue
		}
		out = append(out, lookAtWorktree(ctx, dir, w))
	}
	slices.SortFunc(out, func(a, b WorktreeState) int { return strings.Compare(a.Key, b.Key) })
	return out
}

// lookAtWorktree is a worktree's state now.
func lookAtWorktree(ctx context.Context, dir string, w worktreeRecord) WorktreeState {
	st := WorktreeState{Key: w.Key, Project: w.Project, Branch: w.Branch, Base: w.Base, Label: w.Label}
	env := os.Environ()
	var err error
	if _, statErr := os.Lstat(w.Path); statErr == nil {
		st.Tree, err = readTree(ctx, gitCall{dir: w.Path, env: env}, "HEAD", w.BaseRef, true)
		st.Bytes = treeSize(w.Path, 10*time.Second)
	} else {
		st.Gone = true
		g := gitCall{dir: w.Repo, env: env}
		if branchThere(ctx, g, w.Branch) {
			st.Tree, err = readTree(ctx, g, "refs/heads/"+w.Branch, w.BaseRef, false)
		} else {
			st.Tree = Tree{Merged: true}
		}
	}
	if err != nil {
		st.Unread = gitWords(err)
	}
	key := worktreeLockKey(w.Path)
	_, st.Stuck, _ = stuckOver(dir, key)
	st.Stuck = st.Stuck || closedOn(dir, key)
	st.InUse = lockBusy(dir, key)
	return st
}

// closedOn is whether a run left closed keeps the folder of key closed.
func closedOn(dir, key string) bool {
	runs, _ := openRuns(dir)
	for _, k := range runs {
		var c closedRun
		if readJSONFile(k.closed(dir), &c) == nil && c.Folder == key {
			return true
		}
	}
	return false
}

// ErrWorktreeHolds is a worktree that holds what exists nowhere else: it
// is removed only with --discard.
var ErrWorktreeHolds = errors.New("it holds what exists nowhere else")

// RemoveWorktree removes the worktree of task key and its branch, as a
// person asks: refused while a run works in it, or something of one may
// still run there; refused, without discard, when it holds what exists
// nowhere else (say tells what first, with discard). The server learns it
// with the next sweep.
func RemoveWorktree(ctx context.Context, dir, machine, key string, discard bool, say func(string)) error {
	var found []worktreeRecord
	for _, w := range worktreeRecords(dir) {
		if w.Machine == machine && strings.EqualFold(w.Key, key) {
			found = append(found, w)
		}
	}
	switch len(found) {
	case 0:
		return fmt.Errorf("this computer holds no worktree of %s: quadit runner worktrees lists them", key)
	case 1:
	default:
		return fmt.Errorf("this computer holds %d worktrees of %s, in more than one project: remove them in git", len(found), key)
	}
	w := found[0]
	lock, err := takeLock(dir, worktreeLockKey(w.Path))
	if errors.Is(err, errLocked) {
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
	st := lookAtWorktree(ctx, dir, w)
	switch {
	case st.Stuck:
		return fmt.Errorf("something of an earlier run may still run in the worktree of %s (quadit runner status says what): nothing was removed", w.Key)
	case st.Unread != "":
		return fmt.Errorf("the worktree of %s cannot be read (%s): nothing was removed", w.Key, st.Unread)
	}
	if kept := keptFor(st.Tree); kept != "" {
		if !discard {
			return fmt.Errorf("%w: the worktree of %s has %s. quadit runner worktree remove %s --discard removes it all the same", ErrWorktreeHolds, w.Key, keptWords(st.Tree), w.Key)
		}
		say(fmt.Sprintf("lost with the worktree of %s: %s, on %s", w.Key, keptWords(st.Tree), w.Branch))
	}
	branchKept, err := removeWorktree(ctx, os.Environ(), w, discard)
	if err != nil {
		return fmt.Errorf("git did not remove the worktree of %s: %s", w.Key, gitWords(err))
	}
	if w.Task != "" {
		if err := addRemoved(ctx, dir, []string{w.Task}); err != nil {
			say("the server could not be told of it later: " + err.Error())
		}
	}
	if branchKept != "" {
		say(fmt.Sprintf("removed the worktree of %s; its branch %s stays: git keeps a branch not merged into what the main checkout is on", w.Key, branchKept))
		return nil
	}
	say(fmt.Sprintf("removed the worktree of %s and its branch %s", w.Key, w.Branch))
	return nil
}
