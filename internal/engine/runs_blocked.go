// Blocked by (W15): a requested run of a task waits while a task that
// blocks it is not done with: not closed (cause open), or closed (done)
// while its work may not be in its base yet: a run of it is at work,
// claimed or running (cause working), or its live worktree holds commits
// not in its base (not_merged) or is not known to hold none (not_known), or
// its work is not yet in the branch the waiting task goes into (elsewhere:
// merge_into.go). (A run of it only requested has done nothing yet,
// and starts only if still asked once claimed: it keeps nothing waiting.)
// A canceled blocker never keeps it waiting; one with no worktree and no
// run at work does until it is closed. Blocks that run in a circle keep no
// task of the circle waiting (relation.add refuses to close one). It is
// decided where the other waits are (starts.of, through standing.why), so
// it ends by itself once the blocker is done with.

package engine

import (
	"cmp"
	"context"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// blocker is the task that keeps a task's runs waiting: its key, and its
// project, whose readers alone may be told the key; and why it does (one
// of core.BlockedCauses).
type blocker struct {
	key, projectID string
	cause          string
	apart          *Apart // elsewhere: where its work is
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
	var waiting []core.Task
	for _, run := range runs {
		if w := st.tasks[run.ThreadID]; w.Task != nil {
			waiting = append(waiting, *w.Task)
		}
	}
	rels, blockers, err := blockersOf(r.ctx, r.db, waiting)
	if err != nil || len(rels) == 0 {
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
	cause := map[string]string{}
	var done []core.Task // closed blockers, waited for while their work may not be in
	for _, b := range blockers {
		switch cat := category[b.StatusID]; {
		case cat == core.CatCanceled:
		case b.DeletedAt == 0 && core.OpenCategory(cat):
			cause[b.ID] = core.BlockedOpen
		default: // closed: done, or in the trash
			done = append(done, b)
		}
	}
	waited, err := r.notMerged(done)
	if err != nil {
		return err
	}
	for _, b := range blockers {
		if reason, waits := waited[b.ID]; waits && cause[b.ID] == "" {
			cause[b.ID] = reason
		}
	}
	away, err := r.unreached(waiting, done, rels)
	if err != nil {
		return err
	}
	elsewhere := map[[2]string]*Apart{} // a blocker and the task it keeps waiting
	for _, u := range away {
		elsewhere[[2]string{u.tree.TaskID, u.waiting}] = &Apart{From: u.tree.Base, Into: u.branch}
	}
	why := func(rel core.Relation) string {
		if cause[rel.TaskID] == "" && elsewhere[[2]string{rel.TaskID, rel.RelatedTaskID}] != nil {
			return core.BlockedElsewhere
		}
		return cause[rel.TaskID]
	}
	if len(cause)+len(elsewhere) == 0 {
		return nil
	}
	byID := map[string]core.Task{}
	for _, b := range blockers {
		byID[b.ID] = b
	}
	// A block in a circle keeps nobody: its task reaches its blocker.
	var from []string
	for _, rel := range rels {
		if why(rel) != "" {
			from = append(from, rel.RelatedTaskID)
		}
	}
	reached, _, err := blocksReached(r.ctx, r.db, from, "")
	if err != nil {
		return err
	}
	first := func(a, b core.Task) int {
		return cmp.Or(cmp.Compare(a.ProjectID, b.ProjectID), cmp.Compare(a.Number, b.Number), cmp.Compare(a.ID, b.ID))
	}
	chosen := map[string]core.Relation{}
	for _, rel := range rels {
		if why(rel) == "" || reached[rel.RelatedTaskID][rel.TaskID] {
			continue
		}
		if was, has := chosen[rel.RelatedTaskID]; !has || first(byID[rel.TaskID], byID[was.TaskID]) < 0 {
			chosen[rel.RelatedTaskID] = rel
		}
	}
	for task, rel := range chosen {
		b := byID[rel.TaskID]
		by := blocker{key: b.Key, projectID: b.ProjectID, cause: why(rel)}
		if by.cause == core.BlockedElsewhere {
			by.apart = elsewhere[[2]string{rel.TaskID, rel.RelatedTaskID}]
		}
		st.blocks[task] = by
	}
	return nil
}

// blockersOf are the tasks that block the waiting ones, and what relates
// them. Those in the trash too: one there is closed. One gone is no longer
// related to anything.
func blockersOf(ctx context.Context, db store.DB, waiting []core.Task) ([]core.Relation, []core.Task, error) {
	var ids []string
	for _, t := range waiting {
		ids = append(ids, t.ID)
	}
	rels, err := store.ListIn[core.Relation](ctx, db, "related_task_id", ids, store.Eq("type", core.RelBlocks))
	if err != nil || len(rels) == 0 {
		return nil, nil, err
	}
	var from []string
	for _, rel := range rels {
		from = append(from, rel.TaskID)
	}
	blockers, err := store.ListIn[core.Task](ctx, db, "id", from)
	return rels, blockers, err
}

// notMerged is, of the closed tasks, by id, why the work of those whose
// work may not be in their base yet keeps a task waiting: a run of it at
// work (working), else its live worktree, made, holds commits not in its
// base (not_merged), else what its live worktree holds is not known
// (not_known: being made, or unknown).
func (r runReads) notMerged(tasks []core.Task) (map[string]string, error) {
	out := map[string]string{}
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
	for _, run := range open {
		out[taskOf[run.ThreadID]] = core.BlockedWorking
	}
	trees, err := store.ListIn[core.Worktree](r.ctx, r.db, "task_id", ids, store.Eq("end_state", ""))
	if err != nil {
		return nil, err
	}
	for _, w := range trees {
		if _, has := out[w.TaskID]; has {
			continue
		}
		switch w.Disk {
		case core.DiskMade:
			if w.Ahead > 0 {
				out[w.TaskID] = core.BlockedNotMerged
			}
		case core.DiskMaking, core.DiskUnknown:
			out[w.TaskID] = core.BlockedNotKnown
		}
	}
	return out, nil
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
