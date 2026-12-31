// How a task a chat handed off turns out comes back to the chat (C10,
// C10a): when it is closed, when it starts waiting on a person (or a
// person is asked a decision on it), when two runs on it in a row
// failed, and when a run ended done and left it open. Each condition is
// told once while it stands and cleared by itself; facts only, as an
// activity line on the chat and an inbox item to the agent that answers
// there now, for the person whose run handed the task off.

package engine

import (
	"cmp"
	"slices"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// outcomeCap is how many runs a chat's outcomes start in capWindow; past
// it the items wait for its next run, never dropped. claimOutcomesMost is
// how many outcomes one claim hands; the rest make the next run.
const (
	outcomeCap        = 40
	claimOutcomesMost = 20
)

// outcomeOnSave is what a task's save tells the chats that handed it off,
// and what it takes back, each condition by itself: closed (done or
// canceled), taken back when it opens again; waiting on a person, taken
// back when it waits on an agent or on no one. The task is read as saved.
func (c *cx) outcomeOnSave(t core.Task, p *patch) error {
	if c.quiet {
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
	if err := c.tx.Get(c.ctx, &t, store.Eq("id", t.ID)); err != nil {
		return err
	}
	if moved {
		to, _ := status.To.(string)
		var st core.Status
		if err := c.tx.Get(c.ctx, &st, store.Eq("id", to)); err != nil {
			return err
		}
		switch st.Category {
		case core.CatDone:
			// One held for its review is told once that passed (settleDone).
			if held, err := c.heldForReview(t); err != nil || held {
				if err != nil {
					return err
				}
				break
			}
			err = c.tellOutcome(t, rows, core.HandoffOutcome{Outcome: core.OutcomeDone}, nil, core.OutcomeCancelled)
		case core.CatCanceled:
			err = c.tellOutcome(t, rows, core.HandoffOutcome{Outcome: core.OutcomeCancelled}, nil, core.OutcomeDone)
		default:
			err = c.untell(rows, core.OutcomeDone, core.OutcomeCancelled)
		}
		if err != nil {
			return err
		}
	}
	if !waits {
		return nil
	}
	person, err := c.isPerson(waiting.To)
	if err != nil {
		return err
	}
	if person {
		on, _ := waiting.To.(string)
		return c.tellOutcome(t, rows, core.HandoffOutcome{Outcome: core.OutcomeWaiting, On: on}, nil)
	}
	return c.untell(rows, core.OutcomeWaiting)
}

// isPerson reports whether userID, a patch's value, is a member who is
// not an agent.
func (c *cx) isPerson(userID any) (bool, error) {
	id, _ := userID.(string)
	if id == "" {
		return false, nil
	}
	var m core.Member
	found, err := store.Find(c.ctx, c.tx, &m, store.Eq("user_id", id))
	return found && m.Kind != core.KindAgent, err
}

// outcomeOfQuestion tells the chats that handed task t off that decision
// d was asked of a person on it.
func (c *cx) outcomeOfQuestion(t core.Task, d core.Decision) error {
	if c.quiet {
		return nil
	}
	if person, err := c.isPerson(d.AskedID); err != nil || !person {
		return err
	}
	rows, err := c.handoffsOn(t.ID)
	if err != nil || len(rows) == 0 {
		return err
	}
	return c.tellOutcome(t, rows, core.HandoffOutcome{Outcome: core.OutcomeWaiting, On: d.AskedID, Decision: d.Question}, nil)
}

// outcomeOfRun tells the chats that handed off the task of run, which
// just ended (its tree stored), what it leaves: two runs in a row that
// failed (of those done or failed: one a person stopped, that was cut
// short, or that never was claimed, says nothing of the work), a done run taking that back; and a run that left
// the task open and waiting on no person, once a run (the task's next run
// to start takes it back: outcomeRunStarts): a done one, and one that
// posted a result however it ended (failed, stopped, at a limit). Each
// outcome names the run's agent, and its branch is the run's.
func (c *cx) outcomeOfRun(run core.Run) error {
	if c.quiet || run.ReviewID != "" {
		return nil
	}
	var t core.Task
	if found, err := store.Find(c.ctx, c.tx, &t, store.Eq("thread_id", run.ThreadID)); err != nil || !found || t.DeletedAt != 0 {
		return err // a chat's run, or a task gone: no task handed off
	}
	rows, err := c.handoffsOn(t.ID)
	if err != nil || len(rows) == 0 {
		return err
	}
	switch {
	case run.State == core.RunFailed && run.Reason != core.RunInterrupted:
		var last []core.Run
		if err := c.tx.List(c.ctx, &last, store.Q{Where: []store.Cond{store.Eq("thread_id", run.ThreadID), store.Null("review_id"),
			store.In("state", []string{core.RunDone, core.RunFailed}), store.Ne("reason", core.RunInterrupted)}, Order: "-updated_seq", Limit: 2}); err != nil {
			return err
		}
		if len(last) == 2 && !slices.ContainsFunc(last, func(r core.Run) bool { return r.State != core.RunFailed }) {
			return c.tellOutcome(t, rows, core.HandoffOutcome{Outcome: core.OutcomeFailed, By: run.AgentID, Reason: run.Reason}, &run)
		}
	case run.State == core.RunDone:
		if err := c.untell(rows, core.OutcomeFailed); err != nil {
			return err
		}
	}
	result, err := c.postedResult(run)
	if err != nil || (run.State != core.RunDone && !result) {
		return err
	}
	if left, err := c.leftOpen(t); err != nil || !left {
		return err
	}
	return c.tellOutcome(t, rows, core.HandoffOutcome{Outcome: core.OutcomeLeftOpen, By: run.AgentID, Result: result}, &run)
}

// leftOpen reports whether task t is open and waits on no person: what a
// chat is told as left open.
func (c *cx) leftOpen(t core.Task) (bool, error) {
	if open, err := c.isOpen(t); err != nil || !open {
		return false, err
	}
	person, err := c.isPerson(t.WaitingOnID)
	return !person, err
}

// isOpen reports whether task t is neither done nor canceled.
func (c *cx) isOpen(t core.Task) (bool, error) {
	var st core.Status
	err := c.tx.Get(c.ctx, &st, store.Eq("id", t.StatusID))
	return core.OpenCategory(st.Category), err
}

// outcomeOfResult tells the chats that handed task t off of a result just
// posted on it while no run works on it (one posted by hand, or by a run
// of another task): left open, with a result, at once, once a result. A
// result a run of the task posts is told as that run ends (outcomeOfRun).
func (c *cx) outcomeOfResult(t core.Task) error {
	if c.quiet {
		return nil
	}
	rows, err := c.handoffsOn(t.ID)
	if err != nil || len(rows) == 0 {
		return err
	}
	working, err := c.tx.Count(c.ctx, "runs", store.Eq("thread_id", t.ThreadID), store.In("state", []string{core.RunClaimed, core.RunRunning}))
	if err != nil || working > 0 {
		return err
	}
	if err := c.tx.Get(c.ctx, &t, store.Eq("id", t.ID)); err != nil {
		return err
	}
	if left, err := c.leftOpen(t); err != nil || !left {
		return err
	}
	// Each result is told: one told before is no longer the news.
	if err := c.untell(rows, core.OutcomeLeftOpen); err != nil {
		return err
	}
	if rows, err = c.handoffsOn(t.ID); err != nil {
		return err
	}
	return c.tellOutcome(t, rows, core.HandoffOutcome{Outcome: core.OutcomeLeftOpen, Result: true}, nil)
}

// postedResult reports whether run posted a result on its task: one by
// its agent there, written after its program took the prompt and still
// there.
func (c *cx) postedResult(run core.Run) (bool, error) {
	var evs []core.Event
	if err := c.tx.List(c.ctx, &evs, store.Q{Where: []store.Cond{store.Eq("entity_type", "run"), store.Eq("entity_id", run.ID),
		store.Eq("type", "run.updated")}, Order: "seq"}); err != nil {
		return false, err
	}
	since := int64(-1)
	for _, ev := range evs {
		data, _ := ev.Payload()
		if _, ok := data.Changes["accepted_at"]; ok {
			since = ev.Seq
		}
	}
	if since < 0 {
		return false, nil
	}
	n, err := c.tx.Count(c.ctx, "messages", store.Eq("thread_id", run.ThreadID), store.Eq("author_id", run.AgentID), store.Eq("kind", core.MessageResult),
		store.Gt("created_seq", since), store.Live)
	return n > 0, err
}

// outcomeRunStarts takes back, of the chats that handed off the task of
// run, which just started, that the task was left open: the run is at it
// again.
func (c *cx) outcomeRunStarts(run core.Run) error {
	if c.quiet {
		return nil
	}
	var t core.Task
	if found, err := store.Find(c.ctx, c.tx, &t, store.Eq("thread_id", run.ThreadID)); err != nil || !found {
		return err // a chat's run: no task handed off
	}
	rows, err := c.handoffsOn(t.ID)
	if err != nil || len(rows) == 0 {
		return err
	}
	return c.untell(rows, core.OutcomeLeftOpen)
}

// handoffsOn is the hand-off rows of task taskID.
func (c *cx) handoffsOn(taskID string) ([]core.Handoff, error) {
	var rows []core.Handoff
	err := c.tx.List(c.ctx, &rows, store.Q{Where: []store.Cond{store.Eq("task_id", taskID)}, Order: "created_at,id"})
	return rows, err
}

// untell forgets, of rows, the conditions told that no longer stand, so
// that each is told again when it comes back; the others stay told.
func (c *cx) untell(rows []core.Handoff, outcomes ...string) error {
	for _, h := range rows {
		told := slices.DeleteFunc(slices.Clone(h.Told), func(o string) bool { return slices.Contains(outcomes, o) })
		if len(told) == len(h.Told) {
			continue
		}
		if err := c.saveHandoff(h, map[string]any{"told": told}, nil); err != nil {
			return err
		}
	}
	return nil
}

// chatHears reports whether chat's agent may hear, for askedBy, of a task
// of project projectID: both are members, and read that project, as a run
// of the chat for that person would (RunMember). Otherwise nothing of the
// task reaches the chat.
func (c *cx) chatHears(chat core.Chat, askedBy, projectID string) (bool, error) {
	members, err := store.ListIn[core.Member](c.ctx, c.tx, "user_id", []string{askedBy, chat.AgentID}, store.Null("removed_at"))
	if err != nil {
		return false, err
	}
	var person, agent *core.Member
	for i, m := range members {
		switch m.UserID {
		case askedBy:
			person = &members[i]
		case chat.AgentID:
			agent = &members[i]
		}
	}
	if person == nil || agent == nil {
		return false, nil
	}
	return RunMember(*agent, *person).Scope.MayRead(projectID), nil
}

// tellOutcome tells each chat of rows that task t turned out as o says,
// once while the condition stands; clears are the conditions that end as
// it does (a task closed done is no longer canceled). A chat whose agent
// may not hear of the task (chatHears) is told nothing. An outcome a run of the chat itself caused is the
// chat's own doing: it is kept as told, with no line and no item. The
// facts are taken now: the task's, who caused it (o.By, else the change's
// actor), and the branch of run's worktree when run is given, else of
// the task's latest.
func (c *cx) tellOutcome(t core.Task, rows []core.Handoff, o core.HandoffOutcome, run *core.Run, clears ...string) error {
	o.Task, o.Title, o.Assignee = t.Key, auth.BlankTokens(t.Title), t.AssigneeID
	o.Decision = auth.BlankTokens(o.Decision)
	if o.By == "" && !c.system && c.origin == "" {
		o.By = c.actor.UserID
	}
	if err := c.outcomeTree(t, run, &o); err != nil {
		return err
	}
	if e, err := c.checkedBy(t); err != nil {
		return err
	} else if e != nil && (o.Outcome == core.OutcomeDone || o.Outcome == core.OutcomeLeftOpen && len(e.Goal.Check.Results) > 0) {
		// Left open with its verdicts said, the chat closes it itself.

		o.Goal = e.ID
	}
	for _, h := range rows {
		told := slices.DeleteFunc(slices.Clone(h.Told), func(o string) bool { return slices.Contains(clears, o) })
		if slices.Contains(told, o.Outcome) {
			if len(told) < len(h.Told) {
				if err := c.saveHandoff(h, map[string]any{"told": told}, nil); err != nil {
					return err
				}
			}
			continue
		}
		told = append(told, o.Outcome)
		var chat core.Chat
		if found, err := store.Find(c.ctx, c.tx, &chat, store.Eq("thread_id", h.ThreadID)); err != nil || !found {
			if err != nil {
				return err
			}
			continue
		}
		if hears, err := c.chatHears(chat, h.AskedBy, t.ProjectID); err != nil || !hears {
			if err != nil {
				return err
			}
			continue
		}
		if c.run != nil && c.run.ThreadID == chat.ThreadID {
			if err := c.saveHandoff(h, map[string]any{"told": told, "outcome": o.Outcome}, nil); err != nil {
				return err
			}
			continue
		}
		toldNow := o
		if err := c.saveHandoff(h, map[string]any{"told": told, "outcome": o.Outcome, "told_at": c.at}, &toldNow); err != nil {
			return err
		}
		if err := c.tellChat(chat, h, toldNow); err != nil {
			return err
		}
	}
	return nil
}

// outcomeTree puts in o the branch of task t and what its worktree holds:
// of run's worktree when run is given and worked in one, else of the
// task's latest worktree, a live one first. What it holds is said once it
// was seen; merged, once it ended merged.
func (c *cx) outcomeTree(t core.Task, run *core.Run, o *core.HandoffOutcome) error {
	var trees []core.Worktree
	if err := c.tx.List(c.ctx, &trees, store.Q{Where: []store.Cond{store.Eq("task_id", t.ID)}, Order: "-generation,id"}); err != nil {
		return err
	}
	slices.SortStableFunc(trees, func(a, b core.Worktree) int {
		return cmp.Compare(boolRank(!a.Live()), boolRank(!b.Live()))
	})
	if run != nil && core.ModeOf(run.Place) == core.FolderWorktree && run.Place.Branch != "" {
		i := slices.IndexFunc(trees, func(w core.Worktree) bool { return w.Branch == run.Place.Branch })
		if i > 0 {
			trees[0] = trees[i]
		}
	}
	if len(trees) == 0 {
		return nil
	}
	w := trees[0]
	o.Branch = w.Branch
	if merged := w.EndState == core.TreeMerged; w.SeenAt != 0 || merged {
		o.Ahead, o.Merged = &w.Ahead, &merged
	}
	return nil
}

// saveHandoff writes fields to hand-off h and says so on its chat; with
// o, the event is the line that tells the chat that outcome.
func (c *cx) saveHandoff(h core.Handoff, fields map[string]any, o *core.HandoffOutcome) error {
	var chat core.Chat
	if err := c.tx.Get(c.ctx, &chat, store.Eq("thread_id", h.ThreadID)); err != nil {
		return err
	}
	if told, ok := fields["told"].([]string); ok && len(told) == 0 {
		fields["told"] = nil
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
		if err := c.touchWork(ChatWork(chat), seq); err != nil {
			return err
		}
	}
	key := chat.Key()
	return c.asEngine(func() error {
		return c.emit(event{seq: seq, typ: "handoff.updated", entity: "handoff", entityID: h.ID, place: inChat(chat),
			data: core.EventData{Row: h, Key: &key, Outcome: o}})
	})
}

// tellChat puts an outcome in the inbox of chat's agent, on the chat, for
// the hand-off's person: its run is theirs, an agent's asking
// (wakeForOutcome).
func (c *cx) tellChat(chat core.Chat, h core.Handoff, o core.HandoffOutcome) error {
	n := taskNote(ChatWork(chat), about{entity: "handoff", id: h.ID, text: o.Task + " " + o.Title + ": " + o.Outcome}, true)
	key := noteKey(chat.AgentID, n)
	saved, told := c.selfNotify, c.notified[key]
	c.selfNotify, c.notified[key] = true, false
	err := c.notify(chat.AgentID, core.NoteHandoff, n)
	c.selfNotify, c.notified[key] = saved, told
	return err
}

// wakeForOutcome is the wake rule for an outcome item n on chat: it is
// for the hand-off's person and asks as an agent does; it waits, pending, for
// the conversation's open run, past the chat's cap of outcome runs, and
// while its person is not a current member (wantsOutcomeRun).
func (c *cx) wakeForOutcome(agent core.Member, n *core.Notification, chat Work) (*core.Run, error) {
	if !chat.IsChat() || chat.Chat.AgentID != agent.UserID || !agent.Scope.MayRead(chat.ProjectID) {
		return nil, nil
	}
	var h core.Handoff
	if err := c.tx.Get(c.ctx, &h, store.Eq("id", n.EntityID)); err != nil {
		return nil, err
	}
	n.AskedBy = h.AskedBy
	conv, err := c.session(agent.UserID, chat)
	if err != nil {
		return nil, err
	}
	v, wait, err := c.reads().decideOutcome(agent, conv, h.AskedBy)
	if err != nil || wait {
		return nil, err
	}
	run := c.newRun(conv, chat.ProjectID, h.AskedBy, true, n.Seq, n.Type, v)
	if v.reason != "" {
		n.RunID = run.ID
	}
	return &run, nil
}

// decideOutcome is what an outcome item of conversation conv, for
// askedBy, starts: nothing yet (wait) while askedBy is not a current
// member, while outcomeCap runs of the conversation caused by outcomes
// were asked in the last capWindow, or capOfAgent runs an agent asked of
// the agent in all (capReached), or while it has an open run (the clock
// looks again: reconsiderOutcomes); a
// not_started run for an agent with no program; else a requested run.
func (r runReads) decideOutcome(agent core.Member, conv core.AgentSession, askedBy string) (verdict, bool, error) {
	current, err := r.currentMembers([]string{askedBy})
	if err != nil || !current[askedBy] {
		return verdict{}, true, err
	}
	if agent.Program == "" {
		return verdict{reason: core.RunNoProgram}, false, nil
	}
	since, counted := store.Gte("requested_at", r.at-capWindow.Milliseconds()), store.Either(store.NotNull("claimed_at"), store.In("state", core.OpenRunStates))
	n, err := r.db.Count(r.ctx, "runs", store.Eq("session_id", conv.ID), store.Eq("cause_type", core.NoteHandoff), since, counted)
	if err != nil || n >= outcomeCap {
		return verdict{}, true, err
	}
	// The agent's own cap holds too: an outcome's run is an agent's asking.
	if n, err = r.db.Count(r.ctx, "runs", store.Eq("agent_id", agent.UserID), store.Eq("by_agent", true), since, counted); err != nil || n >= capOfAgent {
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

// heardOutcomes is items without the outcomes a run of agent for askedBy
// may not hear of (C10a): the task the hand-off is of is gone, or neither
// in a project the run reads (RunMember) now.
func (c *cx) heardOutcomes(items []core.Notification, agent core.Member, askedBy string) ([]core.Notification, error) {
	var rowIDs []string
	for _, n := range items {
		if n.Type == core.NoteHandoff {
			rowIDs = append(rowIDs, n.EntityID)
		}
	}
	if len(rowIDs) == 0 {
		return items, nil
	}
	var asker core.Member
	found, err := store.Find(c.ctx, c.tx, &asker, store.Eq("user_id", askedBy), store.Null("removed_at"))
	if err != nil {
		return nil, err
	}
	reader := RunMember(agent, asker)
	rows, err := store.ListIn[core.Handoff](c.ctx, c.tx, "id", rowIDs)
	if err != nil {
		return nil, err
	}
	var taskIDs []string
	for _, h := range rows {
		taskIDs = append(taskIDs, h.TaskID)
	}
	tasks, err := store.ListIn[core.Task](c.ctx, c.tx, "id", taskIDs, store.Live)
	if err != nil {
		return nil, err
	}
	projectOf := map[string]string{}
	for _, t := range tasks {
		projectOf[t.ID] = t.ProjectID
	}
	heard := map[string]bool{}
	for _, h := range rows {
		if p, ok := projectOf[h.TaskID]; ok && found && reader.Scope.MayRead(p) {
			heard[h.ID] = true
		}
	}
	return slices.DeleteFunc(items, func(n core.Notification) bool { return n.Type == core.NoteHandoff && !heard[n.EntityID] }), nil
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
		data.Outcome.Title, data.Outcome.Decision = auth.BlankTokens(data.Outcome.Title), auth.BlankTokens(data.Outcome.Decision)
		out[n.ID] = data.Outcome
		people = append(people, data.Outcome.By, data.Outcome.On, data.Outcome.Assignee, data.Outcome.Reviewer)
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
		o.By, o.On, o.Assignee, o.Reviewer = handleOf[o.By], handleOf[o.On], handleOf[o.Assignee], handleOf[o.Reviewer]
	}
	return out, nil
}
