// What would happen now if a person addressed an agent: the outlook of a
// task, a chat or a task not made yet, by the wake rule's rows and what
// the install's agents offer (runs_offer.go).

package engine

import (
	"context"
	"maps"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// Outlook is what would happen now if a person addressed an agent on a
// task: "starts", "queued" behind the conversation's open run, "none" when
// the item would ask the agent nothing (it may not read the task's
// project), or why it would wait or not start: no_asker for an agent
// asking outside any run, no_program, or a reason a requested run waits,
// with its facts (WaitsFor, the blocking task's key among them, for that
// task's project's readers alone: TaskProject).
type Outlook struct {
	Outlook string `json:"outlook"`
	Task    string `json:"task,omitempty"`
	Cause   string `json:"cause,omitempty"`
	Until   int64  `json:"until,omitempty"`
	// Mode is, when it starts, the mode of the source it would start in:
	// in place, or in the task's own worktree.
	Mode        string `json:"mode,omitempty"`
	taskProject string
}

// TaskProject is the project of the task Task names, "" for none.
func (o Outlook) TaskProject() string { return o.taskProject }

// What an outlook says beside the reasons.
const (
	OutlookStarts     = "starts"
	OutlookQueued     = "queued"
	OutlookNone       = "none"
	OutlookTaskClosed = "task_closed" // the task is closed: addressing the agent starts nothing
)

// Outlooks are what an outlook says beside the reasons, every one: the web
// app has words for each (cmd/webtypes writes them out for it).
var Outlooks = []string{OutlookStarts, OutlookQueued, OutlookNone, OutlookTaskClosed}

// RunOutlook says what would happen at now (ms) if someone addressed
// agent on task t, for askedBy ("" for nobody: an agent outside any run),
// an agent asking or not, by the wake rule's rows (decide) and what the
// install's agents offer (starts.of).
func (e *Engine) RunOutlook(ctx context.Context, db store.DB, agent core.Member, askedBy string, byAgent bool, t Work, now int64) (Outlook, error) {
	if !agent.Scope.MayRead(t.ProjectID) || t.DeletedAt != 0 {
		return Outlook{Outlook: OutlookNone}, nil
	}
	if t.IsChat() {
		if t.ArchivedAt != 0 {
			return Outlook{Outlook: OutlookTaskClosed}, nil
		}
	} else {
		var status core.Status
		if err := db.Get(ctx, &status, store.Eq("id", t.StatusID)); err != nil {
			return Outlook{}, err
		}
		if !core.OpenCategory(status.Category) {
			return Outlook{Outlook: OutlookTaskClosed}, nil
		}
	}
	return e.runOutlook(ctx, db, agent, askedBy, byAgent, t, true, now)
}

// NewTaskOutlook says what would happen at now (ms) if a task were made in
// project p for agent, for askedBy as RunOutlook has it: RunOutlook's
// answer for a task not yet made, which has no conversation and the
// project's first status (task_closed when that is not open, or the
// project is archived).
func (e *Engine) NewTaskOutlook(ctx context.Context, db store.DB, agent core.Member, askedBy string, byAgent bool, p core.Project, now int64) (Outlook, error) {
	if !agent.Scope.MayRead(p.ID) || p.DeletedAt != 0 {
		return Outlook{Outlook: OutlookNone}, nil
	}
	// A project archived makes no task; one whose first status is not
	// open makes a closed one: either starts nothing.
	if p.ArchivedAt != 0 {
		return Outlook{Outlook: OutlookTaskClosed}, nil
	}
	first, err := NewResolver(ctx, db, agent, now).defaultStatus(p)
	if err != nil || !core.OpenCategory(first.Category) {
		return Outlook{Outlook: OutlookTaskClosed}, err
	}
	t := TaskWork(core.Task{ID: id.New(), ThreadID: core.ThreadID(id.New()), WorkspaceID: p.WorkspaceID, ProjectID: p.ID, StatusID: first.ID})
	return e.runOutlook(ctx, db, agent, askedBy, byAgent, t, false, now)
}

// NewChatOutlook says what would happen at now (ms) if a person started
// a projectless chat (or wrote to their standing chat) with agent.
func (e *Engine) NewChatOutlook(ctx context.Context, db store.DB, agent core.Member, askedBy string, byAgent bool, workspaceID string, now int64) (Outlook, error) {
	ch := core.Chat{ID: core.ChatID(id.New()), ThreadID: core.ThreadID(id.New()), WorkspaceID: workspaceID, AgentID: agent.UserID, CreatedBy: askedBy}
	return e.runOutlook(ctx, db, agent, askedBy, byAgent, ChatWork(ch), false, now)
}

// runOutlook is RunOutlook past the task's own state; t is made or not.
func (e *Engine) runOutlook(ctx context.Context, db store.DB, agent core.Member, askedBy string, byAgent bool, t Work, made bool, now int64) (Outlook, error) {
	r := runReads{ctx: ctx, db: db, at: now}
	conv := core.AgentSession{ThreadID: t.ThreadID, AgentID: agent.UserID}
	if made {
		if _, err := store.Find(ctx, db, &conv, store.Eq("thread_id", t.ThreadID), store.Eq("agent_id", agent.UserID)); err != nil {
			return Outlook{}, err
		}
	}
	run := core.Run{WorkspaceID: t.WorkspaceID, AskedBy: askedBy, AgentID: agent.UserID, ThreadID: t.ThreadID, ProjectID: t.ProjectID}
	st, err := r.readStanding([]core.Run{run})
	if err != nil {
		return Outlook{}, err
	}
	if err := r.readBlocks(&st, []core.Run{run}); err != nil {
		return Outlook{}, err
	}
	if !made {
		// The task would stand as it is made.
		st.tasks[t.ThreadID] = t
	}
	// Whether the asker may give the agent work comes before anything
	// that would start or queue; a task that blocks this one, after
	// whether a run would start at all (decide), before its queue.
	w := st.waitsOn(run)
	if askedBy != "" && w.Reason != "" && w.Reason != core.WaitsBlocked {
		return Outlook{Outlook: w.Reason}, nil
	}
	v := verdict{reason: core.RunNoAsker}
	if askedBy != "" {
		var err error
		if v, err = r.decide(agent, conv, askedBy, byAgent); err != nil {
			return Outlook{}, err
		}
	}
	switch {
	case v.reason != "":
		return Outlook{Outlook: v.reason, Until: v.lifts}, nil
	case w.Reason == core.WaitsBlocked:
		return Outlook{Outlook: w.Reason, Task: w.Task, Cause: w.Cause, taskProject: w.taskProject}, nil
	case v.open:
		return Outlook{Outlook: OutlookQueued}, nil
	}
	facts := starts{now: r.at, looks: map[string]look{run.ID: {agent: agent, conv: conv, chat: t.IsChat()}}, st: st,
		asking: map[string]bool{run.ID: true}} // what would be written asks, by the time it is sent
	if facts.offer, err = e.readOffer(r, slices.Collect(maps.Values(st.tasks))); err != nil {
		return Outlook{}, err
	}
	pl, w := facts.of(run)
	o := Outlook{Outlook: w.Reason, Task: w.Task, Cause: w.Cause, Until: w.Until, taskProject: w.taskProject}
	if w.Reason == "" {
		o.Outlook, o.Mode = OutlookStarts, pl.mode
	}
	return o, nil
}
