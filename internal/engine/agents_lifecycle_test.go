package engine_test

import (
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestALiveTreeHoldsItsTaskAndProject: while a task's tree is live, its
// move, trash and archive, and its project's archive and trash, are
// refused worktree_live with the counts; once the tree is abandoned they
// go through.
func TestALiveTreeHoldsItsTaskAndProject(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		as := autoWorld(t, st, core.MergeAuto)
		as.end(core.RunDone) // the task left open: nothing merges it
		as.reaped()
		as.do(as.owner.ID, "project.create", M{"key": "OLD", "name": "Old"})
		for _, ch := range []struct {
			typ  string
			args M
		}{
			{"task.move", M{"id": as.key, "project": "OLD"}},
			{"task.delete", M{"id": as.key}},
			{"task.update", M{"id": as.key, "archived": true}},
			{"project.update", M{"id": "SVA", "archived": true}},
			{"project.delete", M{"id": "SVA"}},
		} {
			e := as.refused(engine.CodeWorktreeLive, as.owner.ID, ch.typ, ch.args)
			if n, ok := e.Counts.(engine.LiveCounts); !ok || n.Worktrees != 1 || n.Operations != 0 {
				t.Fatalf("%s refused with %+v", ch.typ, e.Counts)
			}
		}
		var tree core.Worktree
		as.ok("the tree", as.db().Get(as.ctx(), &tree, store.Eq("task_id", as.task(as.key).ID)))
		as.do(as.owner.ID, "worktree.abandon", M{"worktree": tree.ID, "expect": M{"version": tree.UpdatedSeq}})
		as.do(as.owner.ID, "task.update", M{"id": as.key, "archived": true})
		as.do(as.owner.ID, "project.delete", M{"id": "SVA"})
	})
}
