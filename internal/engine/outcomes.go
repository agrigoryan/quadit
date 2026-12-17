// How a task a chat handed off turns out comes back to the chat (C10):
// when it is closed, when it starts waiting on a person (or a person is
// asked a decision on it), and when two runs on it in a row end not done.
// Each outcome is told once a row; facts only, as an activity line on
// the chat and an inbox item to its agent for the chat's person.

package engine

import (
	"cmp"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// outcomeCap is how many runs a chat's outcomes start in capWindow; past
// it the items wait for its next run, never dropped. claimOutcomesMost is
// how many outcomes one claim hands; the rest make the next run.
const (
	outcomeCap        = 12
	claimOutcomesMost = 20
)

// outcomeOnSave is what a task's save tells the chats that handed it off:
// closed (done or cancelled), or waiting on a person; and what it takes
// back: a task reopened may be told closed again, one no longer waiting
// on a person waiting again.
func (c *cx) outcomeOnSave(t core.Task, p *patch) error {
	if c.quiet || t.IsChat() {
		return nil
	}
	status, moved := p.changes["status_id"]
	waiting, waits := p.changes["waiting_on_id"]
	if !moved && !waits {
		return nil
	}
	rows, err := c.handoffsOn(t.ID)
	if err != nil || len(rows) == 0 {
		return err
	}
	if moved {
		var st core.Status
		if err := c.tx.Get(c.ctx, &st, store.Eq("id", t.StatusID)); err != nil {
			return err
		}
		switch st.Category {
		case core.CatDone:
			return c.tellOutcome(t, rows, core.HandoffOutcome{Outcome: core.OutcomeDone})
		case core.CatCanceled:
			return c.tellOutcome(t, rows, core.HandoffOutcome{Outcome: core.OutcomeCancelled})
		}
		if from, _ := status.From.(string); from != "" {
			var was core.Status
			if found, err := store.Find(c.ctx, c.tx, &was, store.Eq("id", from)); err != nil {
				return err
			} else if found && !core.OpenCategory(was.Category) {
				if err := c.untell(rows, core.OutcomeDone, core.OutcomeCancelled); err != nil {
					return err
				}
			}
		}
	}
	if !waits {
		return nil
	}
	if to, _ := waiting.To.(string); to != "" {
		if agent, err := c.isAgent(to); err != nil || agent {
			return err
		}
		return c.tellOutcome(t, rows, core.HandoffOutcome{Outcome: core.OutcomeWaiting})
	}
	return c.untell(rows, core.OutcomeWaiting)
}

// outcomeOfQuestion tells the chats that handed task t off that decision
// d was asked of a person on it.
func (c *cx) outcomeOfQuestion(t core.Task, d core.Decision) error {
	if c.quiet || t.IsChat() {
		return nil
	}
	if agent, err := c.isAgent(d.AskedID); err != nil || agent {
		return err
	}
	rows, err := c.handoffsOn(t.ID)
	if err != nil || len(rows) == 0 {
		return err
	}
	return c.tellOutcome(t, rows, core.HandoffOutcome{Outcome: core.OutcomeWaiting, Decision: d.Question})
}

// outcomeOfRun tells the chats that handed off the task of run, which
// just ended, that two runs on it in a row ended not done; a run done
// takes that back. Only runs that started count: one the program never
// took says nothing of the work.
func (c *cx) outcomeOfRun(run core.Run) error {
	if c.quiet || run.AcceptedAt == 0 && run.State != core.RunFailed {
		return nil
	}
	rows, err := c.handoffsOn(run.TaskID)
	if err != nil || len(rows) == 0 {
		return err
	}
	if run.State == core.RunDone {
		return c.untell(rows, core.OutcomeFailed)
	}
	var last []core.Run
	if err := c.tx.List(c.ctx, &last, store.Q{Where: []store.Cond{store.Eq("task_id", run.TaskID), store.In("state", core.EndedRunStates),
		store.Either(store.NotNull("accepted_at"), store.Eq("state", core.RunFailed))}, Order: "-updated_seq", Limit: 2}); err != nil {
		return err
	}
	if len(last) < 2 || slices.ContainsFunc(last, func(r core.Run) bool { return r.State == core.RunDone }) {
		return nil
	}
	var t core.Task
	if err := c.tx.Get(c.ctx, &t, store.Eq("id", run.TaskID)); err != nil {
		return err
	}
	return c.tellOutcome(t, rows, core.HandoffOutcome{Outcome: core.OutcomeFailed, Reason: cmp.Or(run.Reason, run.State)})
}

// handoffsOn is the hand-off rows of task taskID.
func (c *cx) handoffsOn(taskID string) ([]core.Handoff, error) {
	var rows []core.Handoff
	err := c.tx.List(c.ctx, &rows, store.Q{Where: []store.Cond{store.Eq("task_id", taskID)}, Order: "created_at,id"})
	return rows, err
}

// untell forgets, of rows, an outcome told that no longer stands, so that
// it is told again when it comes back.
func (c *cx) untell(rows []core.Handoff, outcomes ...string) error {
	for _, h := range rows {
		if !slices.Contains(outcomes, h.Outcome) {
			continue
		}
		if err := c.saveHandoff(h, map[string]any{"outcome": ""}, nil); err != nil {
			return err
		}
	}
	return nil
}

// tellOutcome tells each chat of rows that task t turned out as o says,
// once an outcome a row. A chat archived or in the trash is told nothing;
// nor is one whose person may no longer read the task's project. An
// outcome a run of the chat itself caused is the chat's own doing: it is
// kept as told, with no line and no item.
func (c *cx) tellOutcome(t core.Task, rows []core.Handoff, o core.HandoffOutcome) error {
	o.Task, o.Title, o.Assignee = t.Key, t.Title, t.AssigneeID
	if !c.system && c.origin == "" {
		o.By = c.actor.UserID
	}
	var trees []core.Worktree
	if err := c.tx.List(c.ctx, &trees, store.Q{Where: []store.Cond{store.Eq("task_id", t.ID)}, Order: "-created_at,id"}); err != nil {
		return err
	}
	slices.SortStableFunc(trees, func(a, b core.Worktree) int {
		return cmp.Compare(boolRank(a.RemovedAt != 0), boolRank(b.RemovedAt != 0))
	})
	if len(trees) > 0 && trees[0].Branch != "" {
		w := trees[0]
		o.Branch = w.Branch
		if w.ToldAt != 0 {
			o.Ahead, o.Pushed, o.Merged = &w.Ahead, &w.Pushed, &w.Merged
		}
	}
	for _, h := range rows {
		if h.Outcome == o.Outcome {
			continue
		}
		var chat core.Task
		if found, err := store.Find(c.ctx, c.tx, &chat, store.Eq("id", h.ChatID)); err != nil || !found {
			return err
		}
		if chat.DeletedAt != 0 || chat.ArchivedAt != 0 {
			continue
		}
		var person core.Member
		found, err := store.Find(c.ctx, c.tx, &person, store.Eq("user_id", chat.CreatedBy), store.Null("removed_at"))
		if err != nil {
			return err
		}
		if found && !person.Scope.MayRead(t.ProjectID) {
			continue
		}
		if c.run != nil && c.run.TaskID == chat.ID {
			if err := c.saveHandoff(h, map[string]any{"outcome": o.Outcome}, nil); err != nil {
				return err
			}
			continue
		}
		told := o
		if err := c.saveHandoff(h, map[string]any{"outcome": o.Outcome, "told_at": c.at}, &told); err != nil {
			return err
		}
		if err := c.tellChat(chat, h, told); err != nil {
			return err
		}
	}
	return nil
}

// saveHandoff writes fields to hand-off h and says so on its chat; with
// o, the event is the line that tells the chat that outcome.
func (c *cx) saveHandoff(h core.Handoff, fields map[string]any, o *core.HandoffOutcome) error {
	var chat core.Task
	if err := c.tx.Get(c.ctx, &chat, store.Eq("id", h.ChatID)); err != nil {
		return err
	}
	seq := c.tx.NextSeq()
	fields["updated_seq"] = seq
	if _, err := c.tx.Update(c.ctx, "handoffs", fields, store.Eq("id", h.ID)); err != nil {
		return err
	}
	if err := c.tx.Get(c.ctx, &h, store.Eq("id", h.ID)); err != nil {
		return err
	}
	if o != nil {
		if err := c.touchTask(chat.ID, seq); err != nil {
			return err
		}
	}
	return c.asEngine(func() error {
		return c.emit(event{seq: seq, typ: "handoff.updated", entity: "handoff", entityID: h.ID, place: inTask(chat),
			data: core.EventData{Row: h, Key: &chat.Key, Outcome: o}})
	})
}

// tellChat puts an outcome in the inbox of chat's agent, on the chat, for
// the chat's person: its run is theirs, an agent's asking (wakeForOutcome).
func (c *cx) tellChat(chat core.Task, h core.Handoff, o core.HandoffOutcome) error {
	n := taskNote(chat, about{entity: "handoff", id: h.ID, text: o.Task + " " + o.Title + ": " + o.Outcome}, true)
	key := noteKey(chat.AssigneeID, n)
	saved, told := c.selfNotify, c.notified[key]
	c.selfNotify, c.notified[key] = true, false
	err := c.notify(chat.AssigneeID, core.NoteHandoff, n)
	c.selfNotify, c.notified[key] = saved, told
	return err
}

// wakeForOutcome is the wake rule for an outcome item n on chat: it is
// for the chat's person and asks as an agent does; it waits, pending, for
// the conversation's open run, past the chat's cap of outcome runs, and
// while its person is not a current member (wantsOutcomeRun).
func (c *cx) wakeForOutcome(agent core.Member, n *core.Notification, chat core.Task) (*core.Run, error) {
	n.AskedBy = chat.CreatedBy
	if chat.DeletedAt != 0 || !agent.Scope.MayRead(chat.ProjectID) {
		n.AskedBy = ""
		return nil, nil
	}
	conv, err := c.conversation(agent.UserID, chat)
	if err != nil {
		return nil, err
	}
	v, wait, err := c.reads().decideOutcome(agent, conv, chat.CreatedBy)
	if err != nil || wait {
		return nil, err
	}
	run := c.newRun(conv, chat.CreatedBy, true, n.Seq, n.Type, v)
	if v.reason != "" {
		n.RunID = run.ID
	}
	return &run, nil
}

// decideOutcome is what an outcome item of conversation conv, for
// askedBy, starts: nothing yet (wait) while askedBy is not a current
// member, while outcomeCap runs of the conversation caused by outcomes
// were asked in the last capWindow, or while it has an open run; a
// not_started run for an agent with no program; else a requested run.
func (r runReads) decideOutcome(agent core.Member, conv core.Conversation, askedBy string) (verdict, bool, error) {
	current, err := r.currentMembers([]string{askedBy})
	if err != nil || !current[askedBy] {
		return verdict{}, true, err
	}
	if agent.Program == "" {
		return verdict{reason: core.RunNoProgram}, false, nil
	}
	n, err := r.db.Count(r.ctx, "runs", store.Eq("conversation_id", conv.ID), store.Eq("cause_type", core.NoteHandoff),
		store.Gte("requested_at", r.at-capWindow.Milliseconds()), store.Either(store.NotNull("claimed_at"), store.In("state", core.OpenRunStates)))
	if err != nil || n >= outcomeCap {
		return verdict{}, true, err
	}
	open, err := r.hasOpenRun(conv.ID)
	return verdict{}, open, err
}

// waitingOutcomes are, of items, the outcomes whose person is not a
// current member now: they wait, neither settled nor started.
func (r runReads) waitingOutcomes(items []core.Notification) (map[string]bool, error) {
	var askers []string
	for _, n := range items {
		if n.Type == core.NoteHandoff {
			askers = append(askers, n.AskedBy)
		}
	}
	out := map[string]bool{}
	if len(askers) == 0 {
		return out, nil
	}
	current, err := r.currentMembers(askers)
	for _, n := range items {
		if n.Type == core.NoteHandoff && !current[n.AskedBy] {
			out[n.ID] = true
		}
	}
	return out, err
}

// outcomeFacts are the facts each outcome item of items was told with,
// by item id, each with its people as handles: what the line that told
// it said (the hand-off's event just before the item).
func (c *cx) outcomeFacts(items []core.Notification) (map[string]*core.HandoffOutcome, error) {
	out := map[string]*core.HandoffOutcome{}
	var people []string
	for _, n := range items {
		if n.Type != core.NoteHandoff {
			continue
		}
		var evs []core.Event
		if err := c.tx.List(c.ctx, &evs, store.Q{Where: []store.Cond{store.Eq("entity_type", "handoff"), store.Eq("entity_id", n.EntityID),
			store.Eq("type", "handoff.updated"), store.Lt("seq", n.Seq)}, Order: "-seq", Limit: 1}); err != nil {
			return nil, err
		}
		if len(evs) == 0 {
			continue
		}
		data, _ := evs[0].Payload()
		if data.Outcome == nil {
			continue
		}
		out[n.ID] = data.Outcome
		people = append(people, data.Outcome.By, data.Outcome.Assignee)
	}
	members, err := store.ListIn[core.Member](c.ctx, c.tx, "user_id", people)
	if err != nil {
		return nil, err
	}
	handleOf := map[string]string{}
	for _, m := range members {
		handleOf[m.UserID] = "@" + m.Handle
	}
	for _, o := range out {
		o.By, o.Assignee = handleOf[o.By], handleOf[o.Assignee]
	}
	return out, nil
}
