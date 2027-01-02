// What schedules (core.Schedule) do by themselves. When one is due, its
// message is posted in its chat as its person, and everything after that is
// what happens to any message of theirs: the wake rule asks the chat's
// agent, and the run waits where runs wait (a pause, a usage limit, a reply
// in progress). A schedule only keeps from adding to what already waits: it
// skips a time while its last message is not answered yet, and pauses
// itself once its runs keep failing.

package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// PostSchedules posts the messages of the schedules due now, in every
// workspace. Every server's clock calls it: a schedule's message and its
// next time are one write, so each time is posted once. Times missed while
// no server ran come to one message, late. One that fails is reported, and
// the others are posted all the same.
func (e *Engine) PostSchedules(ctx context.Context) error {
	var wss []core.Workspace
	if err := e.st.List(ctx, &wss, store.Where(store.Live)); err != nil {
		return err
	}
	var failed []error
	for _, ws := range wss {
		var due []core.Schedule
		if err := e.st.In(ws.ID).List(ctx, &due, store.Q{Where: dueBy(e.now().UnixMilli()), Order: "next_at,id"}); err != nil {
			failed = append(failed, err)
			continue
		}
		for _, s := range due {
			if err := e.runWrite(ctx, ws.ID, "schedule.post", func(c *cx) error { return c.postDue(s.ID) }); err != nil {
				failed = append(failed, fmt.Errorf("schedule %s of %s: %w", s.ID, ws.Slug, err))
			}
		}
	}
	return errors.Join(failed...)
}

// dueBy is the schedules due at now (ms). One paused has no next time.
func dueBy(now int64) []store.Cond {
	return []store.Cond{store.NotNull("next_at"), store.Lte("next_at", now), store.Live}
}

// postDue posts schedule sid's message, if it is still due, and moves it on
// to its next time; one with no time left is done, and goes. While nobody
// could answer it stays due, and posts once somebody can.
func (c *cx) postDue(sid string) error {
	var s core.Schedule
	if there, err := store.Find(c.ctx, c.tx, &s, append(dueBy(c.at), store.Eq("id", sid))...); err != nil || !there {
		return err // another server posted it, or it was changed meanwhile
	}
	var ch core.Chat
	if err := c.tx.Get(c.ctx, &ch, store.Eq("id", s.ChatID)); err != nil {
		return err
	}
	if can, err := c.canBeAnswered(s, ch); err != nil || !can {
		return err
	}
	if err := c.as(s.PersonID); err != nil {
		return err
	}
	p := newPatch()
	if asked, err := c.ask(s, ch, p); err != nil {
		return err
	} else if !asked {
		p.put("skipped_at", s.SkippedAt, s.NextAt)
	}
	if s.Timing.Kind == core.TimingOnce {
		return c.trash(scheduleRow(s, ch))
	}
	next, err := nextTime(s.Timing, time.UnixMilli(s.NextAt), time.UnixMilli(c.at))
	if err != nil {
		return err
	}
	p.put("next_at", s.NextAt, next.UnixMilli())
	return c.save(p, scheduleRow(s, ch))
}

// ask has the agent of chat ch do what schedule s says, by the actor, and
// notes it in p; false when its last message is still on its way to an
// answer. A last message left with no run to take it (the agent's program
// could not start) is asked again instead of said twice.
func (c *cx) ask(s core.Schedule, ch core.Chat, p *patch) (bool, error) {
	open, left, err := c.lastOf(s, ch)
	if err != nil || open {
		return false, err
	}
	if left != nil {
		conv, err := c.session(left.UserID, ChatWork(ch))
		if err != nil {
			return false, err
		}
		var before []core.Run
		if err := c.tx.List(c.ctx, &before, store.Q{Where: []store.Cond{store.Eq("session_id", conv.ID)}, Order: "-requested_at,-id", Limit: 1}); err != nil {
			return false, err
		}
		if len(before) > 0 {
			return true, c.startNext(conv, before[0])
		}
	}
	c.schedule = &s
	defer func() { c.schedule = nil }()
	p.put("posted_at", s.PostedAt, c.at)
	return true, c.applyNested("message.create", map[string]any{"chat": s.ChatID, "body": s.Body})
}

// canBeAnswered says whether schedule s's message in ch would be: its
// project is in use, its person may still work there, and an agent that can
// answers there.
func (c *cx) canBeAnswered(s core.Schedule, ch core.Chat) (bool, error) {
	if ch.ProjectID != "" {
		if there, err := store.Find(c.ctx, c.tx, &core.Project{}, store.Eq("id", ch.ProjectID), store.Live, store.Null("archived_at")); err != nil || !there {
			return false, err
		}
	}
	current, err := c.reads().currentMembers([]string{s.PersonID, ch.AgentID})
	if err != nil || !current[s.PersonID] || !current[ch.AgentID] {
		return false, err
	}
	var person, agent core.Member
	if err := c.tx.Get(c.ctx, &person, store.Eq("user_id", s.PersonID)); err != nil {
		return false, err
	}
	if !mayWorkIn(person, ch.ProjectID) {
		return false, nil
	}
	there, err := store.Find(c.ctx, c.tx, &agent, store.Eq("user_id", ch.AgentID), store.Null("removed_at"))
	return there && c.canChat(agent, ch) == nil, err
}

// lastOf says how schedule s's last message stands in chat ch: open while
// an open run carries it (a run's line, so one that goes on after a usage
// limit still does, the message deleted since or not) or will next; else
// left is what of it still asks an agent with no run on its way.
func (c *cx) lastOf(s core.Schedule, ch core.Chat) (open bool, left *core.Notification, err error) {
	var last []core.Message
	if err := c.tx.List(c.ctx, &last, store.Q{Where: []store.Cond{store.Eq("schedule_id", s.ID)}, Order: "-created_seq", Limit: 1}); err != nil || len(last) == 0 {
		return false, nil, err
	}
	var asks []core.Notification
	if err := c.tx.List(c.ctx, &asks, store.Where(store.Eq("entity_type", "message"), store.Eq("entity_id", last[0].ID), store.NotNull("asked_by"))); err != nil {
		return false, nil, err
	}
	var runs []core.Run
	if err := c.tx.List(c.ctx, &runs, store.Where(store.Eq("thread_id", ch.ThreadID), store.In("state", core.OpenRunStates))); err != nil {
		return false, nil, err
	}
	var waiting []core.Notification
	for _, n := range asks {
		if n.RunID == "" {
			waiting = append(waiting, n)
			continue
		}
		var on core.Run
		if err := c.tx.Get(c.ctx, &on, store.Eq("id", n.RunID)); err != nil {
			return false, nil, err
		}
		if slices.ContainsFunc(runs, func(r core.Run) bool { return core.LineOf(r) == core.LineOf(on) }) {
			return true, nil, nil
		}
	}
	if waiting, err = c.reads().stillAsking(waiting, ChatWork(ch), ch.ProjectID); err != nil || len(waiting) == 0 {
		return false, nil, err
	}
	return len(runs) > 0, &waiting[0], nil
}

// schedulesOf is the schedules whose messages run's line was given, or is
// to be as it is claimed (carryFor), and whether a person's own words were
// among them: not what a
// schedule posted, nor news of a task handed off, nor what was taken back
// before the run could read it.
func (r runReads) schedulesOf(run core.Run) (ids []string, asked bool, err error) {
	line := core.LineOf(run)
	byLine, err := r.lineItems([]string{line})
	if err != nil {
		return nil, false, err
	}
	items := byLine[line]
	if run.State == core.RunRequested {
		var conv core.AgentSession
		if err := r.db.Get(r.ctx, &conv, store.Eq("id", run.SessionID)); err != nil {
			return nil, false, err
		}
		waiting, err := r.pending(conv, run.AskedBy)
		if err != nil {
			return nil, false, err
		}
		if waiting, err = r.notStopped(waiting, conv.ID, rootOf(run)); err != nil {
			return nil, false, err
		}
		items = append(items, waiting...)
	}
	unsaid, err := r.unsaid(items)
	if err != nil {
		return nil, false, err
	}
	var messageIDs []string
	for _, n := range items {
		if n.EntityType == "message" {
			messageIDs = append(messageIDs, n.EntityID)
		}
	}
	messages, err := store.ListIn[core.Message](r.ctx, r.db, "id", messageIDs, store.Live)
	if err != nil {
		return nil, false, err
	}
	slices.SortFunc(messages, func(a, b core.Message) int { return cmp.Compare(a.CreatedSeq, b.CreatedSeq) })
	there := map[string]bool{}
	for _, m := range messages {
		there[m.ID] = true
		if m.ScheduleID != "" {
			ids = append(slices.DeleteFunc(ids, func(id string) bool { return id == m.ScheduleID }), m.ScheduleID)
		}
	}
	asked = slices.ContainsFunc(items, func(n core.Notification) bool {
		return !unsaid[n.ID] && (n.EntityType != "message" || there[n.EntityID])
	})
	return ids, asked, nil
}

// scheduleRunEnded counts, as run ends, how many runs in a row failed of
// the schedules it answered: one that comes to ScheduleFailuresMost pauses,
// and its person is told. A run that waits out a usage limit or a sign-in
// is not over yet, and one stopped, cut short or never started says nothing
// of the schedule.
func (c *cx) scheduleRunEnded(run core.Run) error {
	failed := run.State == core.RunFailed && !slices.Contains([]string{core.RunUsageLimit, core.RunNotSignedIn, core.RunInterrupted}, run.Reason)
	if !failed && run.State != core.RunDone {
		return nil
	}
	ids, _, err := c.reads().schedulesOf(run)
	if err != nil || len(ids) == 0 {
		return err
	}
	schedules, err := store.ListIn[core.Schedule](c.ctx, c.tx, "id", ids, store.Live)
	if err != nil {
		return err
	}
	var ch core.Chat
	if err := c.tx.Get(c.ctx, &ch, store.Eq("thread_id", run.ThreadID)); err != nil {
		return err
	}
	for _, s := range schedules {
		p := newPatch()
		failures := 0
		if failed {
			failures = s.Failures + 1
		}
		p.put("failures", s.Failures, failures)
		pauses := failures >= core.ScheduleFailuresMost && s.PausedAt == 0
		if pauses {
			p.put("paused_at", int64(0), c.at)
			p.put("paused_for", "", core.ScheduleFailed)
			p.put("next_at", s.NextAt, int64(0))
		}
		if err := c.asEngine(func() error { return c.save(p, scheduleRow(s, ch)) }); err != nil {
			return err
		}
		if pauses {
			// One item each: several schedules may pause by one run.
			delete(c.notified, noteKey(s.PersonID, core.Notification{ThreadID: run.ThreadID}))
			if err := c.notifyTask(s.PersonID, core.NoteSchedulePaused, ChatWork(ch), about{entity: "schedule", id: s.ID, text: s.Body}); err != nil {
				return err
			}
		}
	}
	return nil
}
