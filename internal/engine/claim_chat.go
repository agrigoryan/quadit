// What a claim of a chat's run carries beside its items: the work in
// progress of its project (C12) and, for a fresh session, the chat's
// history (C13).

package engine

import (
	"cmp"
	"slices"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// WorkItem is one task of the work in progress a chat's claim carries:
// its key and title, its assignee's handle, its state in a word (working,
// queued, waiting, open, done, or the outcome word for canceled), its branch when a worktree of
// it has one, and whether this chat handed it off.
type WorkItem struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	Assignee string `json:"assignee"`
	State    string `json:"state"`
	Branch   string `json:"branch,omitempty"`
	FromChat bool   `json:"from_chat,omitempty"`
}

// Work states, in a word.
const (
	WorkWorking   = "working"
	WorkQueued    = "queued"
	WorkWaiting   = "waiting"
	WorkOpen      = "open"
	WorkDone      = "done"
	WorkCancelled = core.OutcomeCancelled
)

// claimWorkMost is the most tasks of work in progress a claim names, and
// claimHistoryMost the most messages of history.
const (
	claimWorkMost    = 20
	claimHistoryMost = 40
)

// workInProgress is the work in progress of chat's project as its run
// may read it (RunMember: both its person and its agent read it): the tasks the chat handed off, newest first, then
// the project's other tasks given to agents that are open or have an
// open run, latest active first; at most claimWorkMost, and whether more
// were left out. A chat is not work.
func (c *cx) workInProgress(run core.Run, chat core.Chat) ([]WorkItem, int, error) {
	members, err := store.ListIn[core.Member](c.ctx, c.tx, "user_id", []string{run.AskedBy, run.AgentID}, store.Null("removed_at"))
	if err != nil {
		return nil, 0, err
	}
	var person, agent *core.Member
	for i, m := range members {
		switch m.UserID {
		case run.AskedBy:
			person = &members[i]
		case run.AgentID:
			agent = &members[i]
		}
	}
	if person == nil || agent == nil {
		return nil, 0, nil
	}
	reader := RunMember(*agent, *person)
	var rows []core.Handoff
	if err := c.tx.List(c.ctx, &rows, store.Q{Where: []store.Cond{store.Eq("thread_id", chat.ThreadID)}, Order: "-created_at,id"}); err != nil {
		return nil, 0, err
	}
	fromChat := map[string]bool{}
	var ids []string
	for _, h := range rows {
		fromChat[h.TaskID] = true
		ids = append(ids, h.TaskID)
	}
	var open []core.RunHead
	openConds := []store.Cond{store.In("state", core.OpenRunStates)}
	if chat.ProjectID != "" {
		openConds = append(openConds, store.Eq("project_id", chat.ProjectID))
	}
	if err := c.tx.List(c.ctx, &open, store.Where(openConds...)); err != nil {
		return nil, 0, err
	}
	threadState := map[core.ThreadID]string{}
	var threads []core.ThreadID
	for _, r := range open {
		if r.State == core.RunRequested {
			threadState[r.ThreadID] = cmp.Or(threadState[r.ThreadID], WorkQueued)
		} else {
			threadState[r.ThreadID] = WorkWorking
		}
		threads = append(threads, r.ThreadID)
	}
	runState := map[string]string{}
	working, err := store.ListIn[core.Task](c.ctx, c.tx, "thread_id", threads)
	if err != nil {
		return nil, 0, err
	}
	for _, t := range working {
		runState[t.ID] = threadState[t.ThreadID]
		ids = append(ids, t.ID)
	}
	agentIDs, err := c.agentIDs()
	if err != nil {
		return nil, 0, err
	}
	var statuses []core.Status
	if chat.ProjectID != "" {
		statuses, err = store.ListIn[core.Status](c.ctx, c.tx, "project_id", []string{chat.ProjectID})
	} else {
		err = c.tx.List(c.ctx, &statuses, store.Q{})
	}
	if err != nil {
		return nil, 0, err
	}
	var openIDs []string
	for _, s := range statuses {
		if core.OpenCategory(s.Category) {
			openIDs = append(openIDs, s.ID)
		}
	}
	var assigned []core.Task
	assignedConds := []store.Cond{store.In("status_id", openIDs), store.In("assignee_id", agentIDs), store.Live}
	if chat.ProjectID != "" {
		assignedConds = append(assignedConds, store.Eq("project_id", chat.ProjectID))
	}
	if err := c.tx.List(c.ctx, &assigned, store.Where(assignedConds...)); err != nil {
		return nil, 0, err
	}
	for _, t := range assigned {
		ids = append(ids, t.ID)
	}
	tasks, err := store.ListIn[core.Task](c.ctx, c.tx, "id", ids, store.Live)
	if err != nil {
		return nil, 0, err
	}
	tasks = slices.DeleteFunc(tasks, func(t core.Task) bool { return !reader.Scope.MayRead(t.ProjectID) })
	slices.SortFunc(tasks, func(a, b core.Task) int {
		if d := cmp.Compare(boolRank(!fromChat[a.ID]), boolRank(!fromChat[b.ID])); d != 0 {
			return d
		}
		if fromChat[a.ID] {
			return cmp.Or(cmp.Compare(b.CreatedSeq, a.CreatedSeq), cmp.Compare(a.ID, b.ID))
		}
		return cmp.Or(cmp.Compare(b.ActivitySeq, a.ActivitySeq), cmp.Compare(a.ID, b.ID))
	})
	more := max(len(tasks)-claimWorkMost, 0)
	tasks = tasks[:min(len(tasks), claimWorkMost)]

	var taskIDs, people, statusIDs []string
	for _, t := range tasks {
		taskIDs, people, statusIDs = append(taskIDs, t.ID), append(people, t.AssigneeID, t.WaitingOnID), append(statusIDs, t.StatusID)
	}
	named, err := store.ListIn[core.Member](c.ctx, c.tx, "user_id", people)
	if err != nil {
		return nil, 0, err
	}
	memberOf := map[string]core.Member{}
	for _, m := range named {
		memberOf[m.UserID] = m
	}
	all, err := store.ListIn[core.Status](c.ctx, c.tx, "id", statusIDs)
	if err != nil {
		return nil, 0, err
	}
	category := map[string]string{}
	for _, s := range all {
		category[s.ID] = s.Category
	}
	trees, err := store.ListIn[core.Worktree](c.ctx, c.tx, "task_id", taskIDs, store.Eq("end_state", ""))
	if err != nil {
		return nil, 0, err
	}
	branch := map[string]string{}
	for _, w := range trees {
		branch[w.TaskID] = w.Branch // a task has one live tree at most
	}
	out := make([]WorkItem, len(tasks))
	for i, t := range tasks {
		state := runState[t.ID]
		switch {
		case category[t.StatusID] == core.CatDone:
			state = WorkDone
		case category[t.StatusID] == core.CatCanceled:
			state = WorkCancelled
		case state != "":
		case t.WaitingOnID != "" && memberOf[t.WaitingOnID].Kind != core.KindAgent:
			state = WorkWaiting
		default:
			state = WorkOpen
		}
		who := ""
		if m, ok := memberOf[t.AssigneeID]; ok {
			who = "@" + m.Handle
		}
		out[i] = WorkItem{Key: t.Key, Title: cutRunes(auth.BlankTokens(t.Title), siblingTitleMost), Assignee: who, State: state, Branch: branch[t.ID], FromChat: fromChat[t.ID]}
	}
	return out, more, nil
}

// agentIDs are the ids of the workspace's agents.
func (c *cx) agentIDs() ([]string, error) {
	var agents []core.Member
	if err := c.tx.List(c.ctx, &agents, store.Where(store.Eq("kind", core.KindAgent))); err != nil {
		return nil, err
	}
	ids := make([]string, len(agents))
	for i, m := range agents {
		ids[i] = m.UserID
	}
	return ids, nil
}

// noteTypeOf is the item type a message is handed as: a result's, or a
// comment's.
func noteTypeOf(cm core.Message) string {
	if cm.Kind == core.MessageResult {
		return core.NoteResult
	}
	return core.NoteComment
}
