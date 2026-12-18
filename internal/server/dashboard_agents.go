// Agents: what each is doing right now (/agents, and the dashboard's agents
// part).

package server

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
)

// agentState is what one agent is doing, as /agents and the dashboard show it.
type agentState struct {
	Handle string `json:"handle"`
	Name   string `json:"name"`
	UserID string `json:"user_id"`
	// State: working, waiting (all its open work waits on someone else),
	// has_work (something waits on it and it is not working), idle.
	State    string `json:"state"`
	Task     string `json:"task,omitempty"`
	Doing    string `json:"doing,omitempty"`
	Since    string `json:"since,omitempty"`
	WaitsOn  string `json:"waits_on,omitempty"`
	LastSeen string `json:"last_seen,omitempty"`
	LastDid  string `json:"last_action,omitempty"`
	Open     int    `json:"open_tasks"`
	Queue    int    `json:"waiting_on_it"`
}

// agentStates says what every agent is doing right now. With projects,
// every agent is still listed, but what it is shown doing (working, on
// what, its last action) is only what it does in those projects.
func (who *viewer) agentStates(ctx context.Context, tasks []core.Task, names *nameLookup, projects []string) ([]agentState, error) {
	w, err := who.agentWork(ctx, tasks, names, projects)
	if err != nil {
		return nil, err
	}
	var out []agentState
	for _, m := range names.members {
		if m.Kind != core.KindAgent || m.RemovedAt != 0 || m.SuspendedAt != 0 {
			continue // a suspended agent is not idle: it is not there
		}
		out = append(out, w.stateOf(m))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Handle < out[j].Handle })
	return out, nil
}

// agentWork is what agentStates reads once and then looks at for each
// agent: the open tasks, the runs under way, and the open questions. It is
// one run of work, made and used up inside viewer.agentStates, which is
// why it holds a ctx.
type agentWork struct {
	who   *viewer
	ctx   context.Context
	names *nameLookup
	now   time.Time
	tasks []core.Task
	keyOf map[core.ThreadID]core.Task // the same tasks, by thread
	runs  []core.Run
	asked []core.Decision
	// keys are the keys of the projects the agents are seen in; nil when
	// that is the whole workspace.
	keys map[string]bool
}

// agentWork reads it, for the open tasks given, in the projects given (or
// the whole workspace).
func (who *viewer) agentWork(ctx context.Context, tasks []core.Task, names *nameLookup, projects []string) (*agentWork, error) {
	w := &agentWork{who: who, ctx: ctx, names: names, now: who.now(), tasks: tasks, keyOf: map[core.ThreadID]core.Task{}}
	// A run a computer has claimed or runs is work under way.
	if err := who.db.List(ctx, &w.runs, store.Q{Where: []store.Cond{store.In("state", []string{core.RunClaimed, core.RunRunning})}}); err != nil {
		return nil, err
	}
	slices.SortFunc(w.runs, func(a, b core.Run) int {
		return cmp.Or(cmp.Compare(b.ClaimedAt, a.ClaimedAt), cmp.Compare(a.ID, b.ID))
	})
	w.runs = onThread(func(run core.Run) core.ThreadID { return run.ThreadID })(ctx, who, w.runs)
	if len(projects) > 0 {
		w.keys = map[string]bool{}
		for _, projectID := range projects {
			w.keys[names.projects[projectID].Key] = true
		}
		w.runs = keep(w.runs, func(run core.Run) bool { return slices.Contains(projects, run.ProjectID) })
	}
	for _, t := range tasks {
		w.keyOf[t.ThreadID] = t
	}
	// Open questions asked of someone wait on them too, even when the task
	// itself names another.
	if err := who.db.List(ctx, &w.asked, store.Where(store.Eq("state", core.StateOpen), store.NotNull("asked_id"), store.Live)); err != nil {
		return nil, err
	}
	return w, nil
}

// actsIn reports whether a last action ("comment.create SVA-12") was on a
// task of the projects with these keys: it names one, and none elsewhere.
func actsIn(action string, keys map[string]bool) bool {
	found := taskKeyIn.FindAllStringSubmatch(action, -1)
	for _, match := range found {
		if !keys[match[1]] {
			return false
		}
	}
	return len(found) > 0
}

// stateOf says what one agent is doing: working (it holds a task, or a run of
// it is under way), has_work (something waits on it), waiting (all its open work
// waits on others), or idle.
func (w *agentWork) stateOf(m core.Member) agentState {
	a := agentState{Handle: "@" + m.Handle, Name: m.Name, UserID: m.UserID, State: "idle", LastSeen: formatTime(m.LastSeenAt), LastDid: w.lastAction(m)}

	// The open tasks: what waits on it, what is its own, which of those wait
	// on someone else, and the task it holds (which makes it working).
	var mine, waitsOnOthers int
	for _, t := range w.tasks {
		if !core.OpenCategory(w.names.statuses[t.StatusID].Category) {
			continue
		}
		if t.WaitingOnID == m.UserID {
			a.Queue++
		}
		if t.AssigneeID != m.UserID {
			continue
		}
		mine++
		if t.WaitingOnID != "" && t.WaitingOnID != m.UserID {
			waitsOnOthers++
			a.WaitsOn = w.names.handle(t.WaitingOnID)
		}
		if t.LeaseHolderID == m.UserID && t.LeaseUntil > w.now.UnixMilli() && a.Task == "" {
			a.State, a.Task, a.Doing = "working", t.Key, t.Title
		}
	}
	a.Open = mine

	// Open questions asked of it wait on it too, on tasks that do not
	// already.
	for _, question := range w.asked {
		if t, ok := w.keyOf[question.ThreadID]; ok && question.AskedID == m.UserID && t.WaitingOnID != m.UserID {
			a.Queue++
		}
	}

	// A run under way makes it working, on the run's task.
	for _, run := range w.runs {
		if run.AgentID == m.UserID {
			a.State, a.Since = "working", formatTime(run.ClaimedAt)
			if t, ok := w.keyOf[run.ThreadID]; ok {
				a.Task, a.Doing = t.Key, t.Title
			}
			break
		}
	}

	switch {
	case a.State == "working":
	case a.Queue > 0:
		a.State = "has_work"
	case mine > 0 && waitsOnOthers == mine:
		a.State = "waiting"
	}
	if a.State != "waiting" {
		a.WaitsOn = ""
	}
	return a
}

// lastAction is the agent's last action as the caller may see it: only
// when it was on a task of the projects the agents are seen in.
func (w *agentWork) lastAction(m core.Member) string {
	shown := []core.Member{m}
	w.who.hideActions(w.ctx, shown)
	if w.keys != nil && !actsIn(shown[0].LastAction, w.keys) {
		return ""
	}
	return shown[0].LastAction
}

// handleListAgents is the live view of agents: who is doing what, who is
// waiting.
func (s *Server) handleListAgents(x *c) error {
	names, err := x.names(x.ctx())
	if err != nil {
		return err
	}
	tasks, err := x.everyTask(x.ctx(), x.readable(store.TaskFilter{Open: true}))
	if err != nil {
		return err
	}
	agents, err := x.agentStates(x.ctx(), tasks, names, nil)
	if err != nil {
		return err
	}
	if x.wantText() {
		return x.text(lines(agents, func(a agentState) string {
			line := fmt.Sprintf("%s  %s", a.Handle, strings.ReplaceAll(a.State, "_", " "))
			if a.Task != "" {
				line += " on " + a.Task
			}
			if a.WaitsOn != "" {
				line += " on " + a.WaitsOn
			}
			return line + fmt.Sprintf("  open=%d queue=%d", a.Open, a.Queue)
		}, "no agents"))
	}
	waits, err := x.runsWaiting(x.ctx())
	if err != nil {
		return err
	}
	return x.ok(map[string]any{"agents": agents, "waits_for": waits})
}

// runsWaiting says why each queued run the viewer may see waits, by run
// id, worked out now: what the Agents page says under each.
func (who *viewer) runsWaiting(ctx context.Context) (map[string]engine.WaitsFor, error) {
	var runs []core.Run
	if err := who.db.List(ctx, &runs, store.Where(store.Eq("state", core.RunRequested))); err != nil {
		return nil, err
	}
	runs = onThread(func(run core.Run) core.ThreadID { return run.ThreadID })(ctx, who, runs)
	waits, err := engine.RunsWaitFor(ctx, who.db, runs, who.now().UnixMilli())
	return who.seenWaits(waits), err
}

// seenWaits is waits as the viewer may see them: the key of a task that
// blocks one's task, and the computer its work is waited on, only for who
// may read that task's project.
func (who *viewer) seenWaits(waits map[string]engine.WaitsFor) map[string]engine.WaitsFor {
	for runID, w := range waits {
		if w.Reason == core.WaitsBlocked && !who.canProject(w.TaskProject()) {
			w.Task, w.Computer, w.ComputerID = "", "", ""
			waits[runID] = w
		}
	}
	return waits
}

// dashboardAgents is what every agent is doing, from the open tasks the
// dashboard covers. Narrowed to one project, that is what each agent does
// there.
func (who *viewer) dashboardAgents(ctx context.Context, scope dashboardScope) ([]agentState, error) {
	var open []core.Task
	for _, t := range scope.tasks {
		if core.OpenCategory(scope.names.statuses[t.StatusID].Category) {
			open = append(open, t)
		}
	}
	var only []string
	if scope.oneProject {
		only = scope.covers.projects
	}
	return who.agentStates(ctx, open, scope.names, only)
}
