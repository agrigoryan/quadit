// What waits for a chat's agent when another is chosen: messages and
// outcomes nobody took up, and the run asked for them, go to the agent
// that answers there now. A reply in progress is left to end; what it
// leaves unanswered follows then (end).

package engine

import (
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// passAll passes on what waits for agent before in chat ch, whose agent it
// was until now: its run not started yet, one that waits to go on in its
// session among them, what it was cut short at, and its pending items.
func (c *cx) passAll(ch core.Chat, before string) error {
	var conv core.AgentSession
	if there, err := store.Find(c.ctx, c.tx, &conv, store.Eq("thread_id", ch.ThreadID), store.Eq("agent_id", before), store.Null("review_id")); err != nil || !there {
		return err // it was never asked anything here
	}
	if err := c.passQuestions(ch, before); err != nil {
		return err
	}
	last, err := c.lastRun(conv.ID)
	if err != nil {
		return err
	}
	if err := c.waitsNoMore(ch.ThreadID, ""); err != nil {
		return err
	}
	if last.State != core.RunRequested {
		return c.passOn(ch, conv, last, cutShort(last))
	}
	if _, err := c.end(&last, []string{core.RunRequested}, ending{state: core.RunNotStarted, reason: core.RunNoLongerAsked,
		summary: "another agent answers here now; asked again of it", askedAgain: true}); err != nil {
		return err
	}
	return c.passOn(ch, conv, last, true)
}

// passQuestions puts the open questions in chat ch asked of agent before
// to its agent now.
func (c *cx) passQuestions(ch core.Chat, before string) error {
	var open []core.Decision
	if err := c.tx.List(c.ctx, &open, store.Where(store.Eq("thread_id", ch.ThreadID), store.Eq("asked_id", before), store.Eq("state", core.StateOpen), store.Live)); err != nil {
		return err
	}
	key := ch.Key()
	for _, d := range open {
		p := newPatch()
		p.putRef("asked_id", d.AskedID, ch.AgentID)
		p.set["updated_at"] = c.at
		if err := c.save(p, target{table: "decisions", entity: "decision", id: d.ID, place: inChat(ch), extra: core.EventData{Key: &key}}); err != nil {
			return err
		}
	}
	return nil
}

// passOn gives the agent of chat ch the items that wait for the agent of
// conversation from, and starts what they ask (startNext). With
// unanswered, what the line of run was asked goes too: run ended before it
// answered. What asks nothing any more is settled with run.
func (c *cx) passOn(ch core.Chat, from core.AgentSession, run core.Run, unanswered bool) error {
	if unanswered {
		line := core.LineOf(run)
		items, err := c.reads().lineItems([]string{line})
		if err != nil {
			return err
		}
		if err := c.updateItems(items[line], map[string]any{"run_id": nil}); err != nil {
			return err
		}
	}
	waiting, err := c.reads().pending(from, "")
	if err != nil || len(waiting) == 0 {
		return err
	}
	var mentions []core.Notification
	for _, n := range waiting {
		if n.Type == core.NoteMentioned {
			mentions = append(mentions, n)
		}
	}
	// A message that named the agent of before is, to this one, a message.
	if err := c.updateItems(mentions, map[string]any{"type": core.NoteComment}); err != nil {
		return err
	}
	if err := c.updateItems(waiting, map[string]any{"user_id": ch.AgentID}); err != nil {
		return err
	}
	to, err := c.session(ch.AgentID, ChatWork(ch))
	if err != nil {
		return err
	}
	return c.startNext(to, run)
}

// updateItems writes set to items.
func (c *cx) updateItems(items []core.Notification, set map[string]any) error {
	ids := make([]string, len(items))
	for i, n := range items {
		ids[i] = n.ID
	}
	_, err := store.UpdateIn(c.ctx, c.tx, "notifications", set, "id", ids)
	return err
}

// lastRun is the latest run of conversation convID: its open one when it
// has one, zero when it never had any.
func (c *cx) lastRun(convID string) (core.Run, error) {
	var open core.Run
	if there, err := store.Find(c.ctx, c.tx, &open, store.Eq("session_id", convID), store.In("state", core.OpenRunStates)); err != nil || there {
		return open, err
	}
	var last []core.Run
	err := c.tx.List(c.ctx, &last, store.Q{Where: []store.Cond{store.Eq("session_id", convID)}, Order: "-requested_at,-id", Limit: 1})
	if err != nil || len(last) == 0 {
		return core.Run{}, err
	}
	return last[0], nil
}

// passedChat is the chat run is on when another agent answers there now:
// what the run leaves is that agent's.
func (c *cx) passedChat(run core.Run) (core.Chat, bool, error) {
	var ch core.Chat
	there, err := store.Find(c.ctx, c.tx, &ch, store.Eq("thread_id", run.ThreadID))
	return ch, there && ch.AgentID != run.AgentID, err
}
