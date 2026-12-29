// What schedules (core.Schedule) do by themselves. When one is due, its
// message is posted in its chat as its person, and everything after that is
// what happens to any message of theirs: the wake rule asks the chat's
// agent, and the run waits where runs wait (a pause, a usage limit, a reply
// in progress). A schedule only keeps from adding to what already waits: it
// skips a time while its last message is not answered yet, and pauses
// itself once its runs keep failing.

package engine

import (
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
	busy, err := c.beingAnswered(s, ch)
	if err != nil {
		return err
	}
	if busy {
		p.put("skipped_at", s.SkippedAt, s.NextAt)
	} else if err := c.post(s, p); err != nil {
		return err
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

// post writes schedule s's message in its chat, by the actor, and notes it
// in p.
func (c *cx) post(s core.Schedule, p *patch) error {
	c.schedule = &s
	defer func() { c.schedule = nil }()
	p.put("posted_at", s.PostedAt, c.at)
	return c.applyNested("message.create", map[string]any{"chat": s.ChatID, "body": s.Body})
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

// beingAnswered says whether schedule s's last message still waits for its
// answer: an open run in chat ch carries it (a run's line, so one that goes
// on after a usage limit still does, the message deleted since or not), or
// will next.
func (c *cx) beingAnswered(s core.Schedule, ch core.Chat) (bool, error) {
	var last []core.Message
	if err := c.tx.List(c.ctx, &last, store.Q{Where: []store.Cond{store.Eq("schedule_id", s.ID)}, Order: "-created_seq", Limit: 1}); err != nil || len(last) == 0 {
		return false, err
	}
	var open []core.Run
	if err := c.tx.List(c.ctx, &open, store.Where(store.Eq("thread_id", ch.ThreadID), store.In("state", core.OpenRunStates))); err != nil || len(open) == 0 {
		return false, err
	}
	var asks []core.Notification
	if err := c.tx.List(c.ctx, &asks, store.Where(store.Eq("entity_type", "message"), store.Eq("entity_id", last[0].ID), store.NotNull("asked_by"))); err != nil {
		return false, err
	}
	for _, n := range asks {
		if n.RunID == "" {
			if last[0].DeletedAt != 0 {
				continue // taken back before a run took it
			}
			return true, nil
		}
		var on core.Run
		if err := c.tx.Get(c.ctx, &on, store.Eq("id", n.RunID)); err != nil {
			return false, err
		}
		if slices.ContainsFunc(open, func(r core.Run) bool { return core.LineOf(r) == core.LineOf(on) }) {
			return true, nil
		}
	}
	return false, nil
}

// schedulesOf is the schedules whose messages run's line was given, and
// whether a person's own words were among what it was given: not what a
// schedule posted, nor news of a task handed off, nor what was taken back
// before the run could read it.
func (c *cx) schedulesOf(run core.Run) (ids []string, asked bool, err error) {
	line := core.LineOf(run)
	items, err := c.reads().lineItems([]string{line})
	if err != nil {
		return nil, false, err
	}
	var messageIDs, actorIDs []string
	for _, n := range items[line] {
		actorIDs = append(actorIDs, n.ActorID)
		if n.EntityType == "message" {
			messageIDs = append(messageIDs, n.EntityID)
		}
	}
	messages, err := store.ListIn[core.Message](c.ctx, c.tx, "id", messageIDs, store.Live)
	if err != nil {
		return nil, false, err
	}
	people, err := store.ListIn[core.Member](c.ctx, c.tx, "user_id", actorIDs, store.Eq("kind", core.KindPerson))
	if err != nil {
		return nil, false, err
	}
	said := map[string]core.Message{}
	for _, m := range messages {
		said[m.ID] = m
		if m.ScheduleID != "" && !slices.Contains(ids, m.ScheduleID) {
			ids = append(ids, m.ScheduleID)
		}
	}
	for _, n := range items[line] {
		m, there := said[n.EntityID]
		if n.Type == core.NoteHandoff || n.EntityType == "message" && (!there || m.ScheduleID != "") {
			continue
		}
		asked = asked || slices.ContainsFunc(people, func(p core.Member) bool { return p.UserID == n.ActorID })
	}
	return ids, asked, nil
}

// scheduleRunEnded counts, as run ends, how many runs in a row failed of
// the schedules it answered: one that comes to ScheduleFailuresMost pauses,
// and its person is told. A run that waits out a usage limit or a sign-in
// is not over yet, and one stopped or never started says nothing of the
// schedule.
func (c *cx) scheduleRunEnded(run core.Run) error {
	failed := run.State == core.RunFailed && run.Reason != core.RunUsageLimit && run.Reason != core.RunNotSignedIn
	if !failed && run.State != core.RunDone {
		return nil
	}
	ids, _, err := c.schedulesOf(run)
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
