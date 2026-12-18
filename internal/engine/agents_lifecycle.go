// The lifecycle guards of tasks and projects with worktrees (design note
// v3.2, 3.5, F34, Q7; ruling C19ad D).

package engine

import (
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// CodeWorktreeLive refuses a task's move, trash or archive, or a
// project's archive or trash, while a tree of it is live or an operation
// on one is open.
const CodeWorktreeLive = "worktree_live"

// LiveCounts are what a worktree_live refusal counts (Error.Counts).
type LiveCounts struct {
	Worktrees  int `json:"worktrees"`
	Operations int `json:"operations"`
}

// noLiveTree refuses act on task taskID, or on every task of project
// projectID when taskID is "", while a tree of it is live or an operation
// on one of its trees is open.
func (c *cx) noLiveTree(taskID, projectID, act string) error {
	of := store.Eq("task_id", taskID)
	if taskID == "" {
		of = store.Eq("project_id", projectID)
	}
	var trees []core.Worktree
	if err := c.tx.List(c.ctx, &trees, store.Where(of)); err != nil {
		return err
	}
	var n LiveCounts
	ids := make([]string, 0, len(trees))
	for _, t := range trees {
		ids = append(ids, t.ID)
		if t.Live() {
			n.Worktrees++
		}
	}
	if len(ids) > 0 {
		ops, err := c.tx.Count(c.ctx, "operations", store.In("worktree_id", ids), store.In("state", core.OpenOpStates))
		if err != nil {
			return err
		}
		n.Operations = ops
	}
	if n.Worktrees+n.Operations == 0 {
		return nil
	}
	return &Error{Code: CodeWorktreeLive, Counts: n,
		Message: act + " waits for its worktrees: merge, remove or abandon each live one, and let its operations end"}
}
