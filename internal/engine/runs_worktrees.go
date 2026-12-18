// Where a run works in its project's source: the claim says the source's
// mode, in a worktree source the task's branch and the tasks beside it.
// The worktrees themselves are rows the agents write (design note v3.2,
// 2.5, 3.6).

package engine

import (
	"cmp"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// claimPlace is how run works in its project's source src for its task or
// chat t (ClaimPlace).
func (c *cx) claimPlace(run core.Run, src core.ProjectSource, t Work) (ClaimPlace, error) {
	place := ClaimPlace{Mode: placeMode(t.IsChat(), src.Mode), Siblings: []Sibling{}}
	if place.Mode != core.FolderWorktree {
		return place, nil
	}
	place.Base = src.Base
	// The task's worktree of this source, a live one before an ended one.
	var own []core.Worktree
	if err := c.tx.List(c.ctx, &own, store.Q{Where: []store.Cond{store.Eq("task_id", t.ID), store.Eq("source_id", src.ID)},
		Order: "-generation,id"}); err != nil {
		return place, err
	}
	slices.SortStableFunc(own, func(a, b core.Worktree) int {
		return cmp.Compare(boolRank(!a.Live()), boolRank(!b.Live()))
	})
	if len(own) > 0 {
		place.Branch, place.Base = own[0].Branch, cmp.Or(own[0].Base, place.Base)
	}
	var err error
	place.Siblings, err = c.siblings(run, t.ID)
	return place, err
}

// siblings are the other open tasks of run's project that others work on
// now (Sibling): those with a live worktree of the project, and those with
// an open run, the latest active first, at most
// siblingsMost, each title cut to siblingTitleMost letters. taskID is the
// run's own task (its chat's id, which is no task).
func (c *cx) siblings(run core.Run, taskID string) ([]Sibling, error) {
	var live []core.Worktree
	if err := c.tx.List(c.ctx, &live, store.Where(store.Eq("project_id", run.ProjectID), store.Eq("end_state", ""), store.Ne("task_id", taskID))); err != nil {
		return nil, err
	}
	var open []core.RunHead
	if err := c.tx.List(c.ctx, &open, store.Q{Where: []store.Cond{store.Eq("project_id", run.ProjectID), store.In("state", core.OpenRunStates),
		store.Ne("thread_id", run.ThreadID)}, Order: "-requested_at,id"}); err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	for _, w := range live {
		ids[w.TaskID] = true
	}
	agentOf := map[core.ThreadID]string{} // thread → the agent its latest open run is of
	var threads []core.ThreadID
	for _, r := range open {
		threads = append(threads, r.ThreadID)
		if agentOf[r.ThreadID] == "" {
			agentOf[r.ThreadID] = r.AgentID
		}
	}
	if len(ids) == 0 && len(threads) == 0 {
		return []Sibling{}, nil
	}
	// Those of the project now: a task moved away is not a sibling, nor
	// is a chat (no task is on a chat's thread).
	tasks, err := store.ListIn[core.Task](c.ctx, c.tx, "id", sortedKeys(ids), store.Eq("project_id", run.ProjectID), store.Live)
	if err != nil {
		return nil, err
	}
	byThread, err := store.ListIn[core.Task](c.ctx, c.tx, "thread_id", threads, store.Eq("project_id", run.ProjectID), store.Live)
	if err != nil {
		return nil, err
	}
	for _, t := range byThread {
		if !ids[t.ID] {
			ids[t.ID] = true
			tasks = append(tasks, t)
		}
	}
	statuses, err := store.ListIn[core.Status](c.ctx, c.tx, "project_id", []string{run.ProjectID})
	if err != nil {
		return nil, err
	}
	closed := map[string]bool{}
	for _, s := range statuses {
		closed[s.ID] = !core.OpenCategory(s.Category)
	}
	tasks = slices.DeleteFunc(tasks, func(t core.Task) bool { return closed[t.StatusID] })
	slices.SortFunc(tasks, func(a, b core.Task) int {
		return cmp.Or(cmp.Compare(b.ActivitySeq, a.ActivitySeq), cmp.Compare(a.ID, b.ID))
	})
	tasks = tasks[:min(len(tasks), siblingsMost)]

	// Each one's branch, of its live worktree (a task has one at most).
	branchOf := map[string]string{}
	for _, w := range live {
		branchOf[w.TaskID] = w.Branch
	}
	var people []string
	for _, t := range tasks {
		if agentOf[t.ThreadID] == "" && t.AssigneeID != "" {
			agentOf[t.ThreadID] = t.AssigneeID
		}
		people = append(people, agentOf[t.ThreadID])
	}
	members, err := store.ListIn[core.Member](c.ctx, c.tx, "user_id", people)
	if err != nil {
		return nil, err
	}
	handleOf := map[string]string{}
	for _, m := range members {
		if m.Kind == core.KindAgent {
			handleOf[m.UserID] = "@" + m.Handle
		}
	}
	out := make([]Sibling, len(tasks))
	for i, t := range tasks {
		out[i] = Sibling{Key: t.Key, Title: cutRunes(t.Title, siblingTitleMost), Agent: handleOf[agentOf[t.ThreadID]], Branch: branchOf[t.ID]}
	}
	return out, nil
}

// siblingTitleMost is how many letters of a sibling's title a claim says.
const siblingTitleMost = 200

// sortedKeys is the keys of a set, sorted.
func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
