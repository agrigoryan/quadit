// Blocked by (W15): a requested run of a task waits while a task that
// blocks it is not done with: not closed, or closed (done) with a
// worktree, not removed, that holds commits not in its base. A cancelled
// blocker never keeps it waiting; one with no worktree does until it is
// closed. It is decided where the other waits are (offer.why, through
// standing.why), so it ends by itself once the blocker is done with.

package engine

import (
	"cmp"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// blocker is the task that keeps a task's runs waiting: its key, and its
// project, whose readers alone may be told the key.
type blocker struct {
	key, projectID string
}

// readBlocks reads into st, for the tasks of runs, the task that keeps
// each waiting, if any: of several, the same one each time.
func (r runReads) readBlocks(st *standing, runs []core.Run) error {
	st.blocks = map[string]blocker{}
	var taskIDs []string
	for _, run := range runs {
		taskIDs = append(taskIDs, run.TaskID)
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
	trees, err := store.ListIn[core.Worktree](r.ctx, r.db, "task_id", blockerIDs, store.Null("removed_at"))
	if err != nil {
		return err
	}
	unmerged := map[string]bool{}
	for _, w := range trees {
		unmerged[w.TaskID] = unmerged[w.TaskID] || w.Unmerged()
	}
	blocks := map[string]bool{}
	for _, b := range blockers {
		switch cat := category[b.StatusID]; {
		case cat == core.CatCanceled:
		case b.DeletedAt == 0 && core.OpenCategory(cat):
			blocks[b.ID] = true
		default: // closed: done, or in the trash
			blocks[b.ID] = unmerged[b.ID]
		}
	}
	slices.SortFunc(blockers, func(a, b core.Task) int {
		return cmp.Or(cmp.Compare(a.ProjectID, b.ProjectID), cmp.Compare(a.Number, b.Number), cmp.Compare(a.ID, b.ID))
	})
	for _, b := range blockers {
		if !blocks[b.ID] {
			continue
		}
		for _, rel := range rels {
			if _, has := st.blocks[rel.RelatedTaskID]; rel.TaskID == b.ID && !has {
				st.blocks[rel.RelatedTaskID] = blocker{key: b.Key, projectID: b.ProjectID}
			}
		}
	}
	return nil
}
