// Blocked by (W15): a requested run of a task waits while a task that
// blocks it is not done with: not closed (cause open), or closed (done)
// while its work may not be in its base yet: a run of it is at work,
// claimed or running (cause working), or a computer's worktree of it, not
// removed, holds commits not in its base (not_merged) or has not told what
// it holds since a run took it (not_known). (A run of it only requested has done nothing yet,
// and starts only if still asked once claimed: it keeps nothing waiting.)
// A canceled blocker never keeps it waiting; one with no worktree and no
// run at work does until it is closed. Blocks that run in a circle keep no
// task of the circle waiting (relation.add refuses to close one). It is
// decided where the other waits are (offer.why, through standing.why), so
// it ends by itself once the blocker is done with.

package engine

import (
	"cmp"
	"context"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// blocker is the task that keeps a task's runs waiting: its key, and its
// project, whose readers alone may be told the key and the computer; why
// it does (one of core.BlockedCauses); and, closed, the name and the id of
// the computer whose worktree or run of it it waits for, when that
// computer stands.
type blocker struct {
	key, projectID string
	cause          string
	computer       string
	computerID     string
}

// blockWalkMost is how many tasks a walk along blocks reaches at most:
// relation.add refuses a blocks past it, and a wait's walk stops there
// (a circle longer than that keeps its tasks waiting).
const blockWalkMost = 1000

// readBlocks reads into st, for the tasks of runs, the task that keeps
// each waiting, if any: of several, the same one each time (the first by
// project, then number).
func (r runReads) readBlocks(st *standing, runs []core.Run) error {
	st.blocks = map[string]blocker{}
	var taskIDs []string
	for _, run := range runs {
		if w := st.tasks[run.ThreadID]; w.Task != nil {
			taskIDs = append(taskIDs, w.ID)
		}
	}
	rels, err := store.ListIn[core.Relation](r.ctx, r.db, "related_task_id", taskIDs, store.Eq("type", core.RelBlocks))
	if err != nil || len(rels) == 0 {
		return err
	}
	var blockerIDs []string
	for _, rel := range rels {
		blockerIDs = append(blockerIDs, rel.TaskID)
	}
	// Those in the trash too: one there is closed. One gone is no longer
	// related to anything.
	blockers, err := store.ListIn[core.Task](r.ctx, r.db, "id", blockerIDs)
	if err != nil {
		return err
	}
	var statusIDs []string
	for _, b := range blockers {
		statusIDs = append(statusIDs, b.StatusID)
	}
	statuses, err := store.ListIn[core.Status](r.ctx, r.db, "id", statusIDs)
	if err != nil {
		return err
	}
	category := map[string]string{}
	for _, s := range statuses {
		category[s.ID] = s.Category
	}
	blocking := map[string]core.Task{}
	cause := map[string]string{}
	var done []core.Task // closed blockers, waited for while their work may not be in
	for _, b := range blockers {
		switch cat := category[b.StatusID]; {
		case cat == core.CatCanceled:
		case b.DeletedAt == 0 && core.OpenCategory(cat):
			blocking[b.ID], cause[b.ID] = b, core.BlockedOpen
		default: // closed: done, or in the trash
			done = append(done, b)
		}
	}
	waited, err := r.notMerged(done)
	if err != nil {
		return err
	}
	computerOf := map[string]string{}
	for _, b := range blockers {
		if w, waits := waited[b.ID]; waits && cause[b.ID] == "" {
			blocking[b.ID], cause[b.ID], computerOf[b.ID] = b, w.cause, w.computer
		}
	}
	if len(blocking) == 0 {
		return nil
	}
	// A block in a circle keeps nobody: its task reaches its blocker.
	var from []string
	for _, rel := range rels {
		if _, ok := blocking[rel.TaskID]; ok {
			from = append(from, rel.RelatedTaskID)
		}
	}
	reached, _, err := blocksReached(r.ctx, r.db, from, "")
	if err != nil {
		return err
	}
	names, err := r.computerNames(computerOf)
	if err != nil {
		return err
	}
	first := func(a, b core.Task) int {
		return cmp.Or(cmp.Compare(a.ProjectID, b.ProjectID), cmp.Compare(a.Number, b.Number), cmp.Compare(a.ID, b.ID))
	}
	chosen := map[string]core.Task{}
	for _, rel := range rels {
		b, ok := blocking[rel.TaskID]
		if !ok || reached[rel.RelatedTaskID][b.ID] {
			continue
		}
		if was, has := chosen[rel.RelatedTaskID]; !has || first(b, was) < 0 {
			chosen[rel.RelatedTaskID] = b
		}
	}
	for task, b := range chosen {
		bl := blocker{key: b.Key, projectID: b.ProjectID, cause: cause[b.ID]}
		if id := computerOf[b.ID]; names[id] != "" {
			bl.computer, bl.computerID = names[id], id
		}
		st.blocks[task] = bl
	}
	return nil
}

// waited is why a closed task's work may not be in its base yet (one of
// core.BlockedCauses but open), and the computer it is waited on.
type waited struct{ cause, computer string }

// notMerged is, of the closed tasks, by id, those whose work may not be in
// their base yet, each with why and the computer it waits for ("" for
// none): a run of it at work (working), else a worktree that holds commits
// not in its base (not_merged), else one that has not told what it holds
// since a run took it (not_known).
func (r runReads) notMerged(tasks []core.Task) (map[string]waited, error) {
	out := map[string]waited{}
	if len(tasks) == 0 {
		return out, nil
	}
	var ids []string
	var threads []core.ThreadID
	taskOf := map[core.ThreadID]string{}
	for _, t := range tasks {
		ids, threads, taskOf[t.ThreadID] = append(ids, t.ID), append(threads, t.ThreadID), t.ID
	}
	open, err := store.ListIn[core.RunHead](r.ctx, r.db, "thread_id", threads, store.In("state", []string{core.RunClaimed, core.RunRunning}))
	if err != nil {
		return nil, err
	}
	slices.SortFunc(open, func(a, b core.RunHead) int {
		return cmp.Or(cmp.Compare(a.RequestedAt, b.RequestedAt), cmp.Compare(a.ID, b.ID))
	})
	for _, run := range open {
		if _, has := out[taskOf[run.ThreadID]]; !has {
			out[taskOf[run.ThreadID]] = waited{core.BlockedWorking, run.RunnerID}
		}
	}
	trees, err := store.ListIn[core.Worktree](r.ctx, r.db, "task_id", ids, store.Null("removed_at"))
	if err != nil {
		return nil, err
	}
	slices.SortFunc(trees, func(a, b core.Worktree) int {
		return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	// One known to hold commits not in its base before one not told yet.
	for _, known := range []bool{true, false} {
		for _, w := range trees {
			if _, has := out[w.TaskID]; has || !w.Unmerged() || w.Known() != known {
				continue
			}
			out[w.TaskID] = waited{map[bool]string{true: core.BlockedNotMerged, false: core.BlockedNotKnown}[known], w.RunnerID}
		}
	}
	return out, nil
}

// computerNames is the name of each computer of ids that stands (not
// removed), by id.
func (r runReads) computerNames(ids map[string]string) (map[string]string, error) {
	var runnerIDs []string
	for _, id := range ids {
		if id != "" {
			runnerIDs = append(runnerIDs, id)
		}
	}
	names := map[string]string{}
	runners, err := store.ListIn[core.Runner](r.ctx, r.db, "id", runnerIDs, store.Null("removed_at"))
	for _, rn := range runners {
		names[rn.ID] = rn.Name
	}
	return names, err
}

// blocksReached walks blocks from each of the tasks from, a step at a
// time, and says which tasks each reaches (the tasks it blocks, those they
// block, and on), at most blockWalkMost in all; whole is false when the
// walk stopped there. A walk for one task looking for another (seek) stops
// once it reaches it.
func blocksReached(ctx context.Context, db store.DB, from []string, seek string) (reached map[string]map[string]bool, whole bool, err error) {
	reached = map[string]map[string]bool{}
	at := map[string][]string{} // a task reached → the tasks it was reached from
	for _, f := range from {
		if reached[f] == nil {
			reached[f] = map[string]bool{}
			at[f] = append(at[f], f)
		}
	}
	count := 0
	for len(at) > 0 {
		rels, err := store.ListIn[core.Relation](ctx, db, "task_id", sortedKeys(setOf(at)), store.Eq("type", core.RelBlocks))
		if err != nil {
			return nil, false, err
		}
		next := map[string][]string{}
		for _, rel := range rels {
			for _, f := range at[rel.TaskID] {
				if reached[f][rel.RelatedTaskID] {
					continue
				}
				if count == blockWalkMost {
					return reached, false, nil
				}
				count++
				reached[f][rel.RelatedTaskID] = true
				if rel.RelatedTaskID == seek {
					return reached, true, nil
				}
				next[rel.RelatedTaskID] = append(next[rel.RelatedTaskID], f)
			}
		}
		at = next
	}
	return reached, true, nil
}

// setOf is the keys of a map, as a set.
func setOf[V any](m map[string]V) map[string]bool {
	out := make(map[string]bool, len(m))
	for k := range m {
		out[k] = true
	}
	return out
}
