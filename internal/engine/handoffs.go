package engine

import (
	"errors"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// countTaskMade counts one more task made by the change's run, and
// refuses it past core.RunTasksMost: a run, a chat's or a task's, that
// would make more asks its person first. A change made outside a run is
// not counted.
func (c *cx) countTaskMade() error {
	if c.run == nil {
		return nil
	}
	var run core.Run
	if err := c.tx.Get(c.ctx, &run, store.Eq("id", c.run.ID)); err != nil {
		return err
	}
	if run.TasksMade >= core.RunTasksMost {
		return conflictErr("this run made %d tasks already, the most one run makes: ask the person before making more", run.TasksMade)
	}
	_, err := c.tx.Incr(c.ctx, "runs", "tasks_made", 1, store.Eq("id", run.ID))
	return err
}

// handOff records that the change's run handed task t off (how: made it,
// or assigned it to someone): to the run's chat when the run is a chat's;
// and, for a task it made, to the chat that handed off the run's own task
// directly (one level down: a task made by a run of a grandchild is no
// chat's). A task handed off by a chat once stays so: the first row
// stands.
func (c *cx) handOff(t core.Task, how string) error {
	if c.run == nil || c.origin != "" || c.system {
		return nil
	}
	from, err := c.work(c.run.ThreadID)
	if err != nil {
		return err
	}
	// The chats, each with the person its outcome is for: an inherited
	// hand-off stays that of the one who asked in the chat.
	type asked struct {
		thread core.ThreadID
		by     string
	}
	var chats []asked
	switch {
	case from.IsChat():
		chats = append(chats, asked{from.ThreadID, c.run.AskedBy})
	case how == core.HandoffCreated:
		var rows []core.Handoff
		if err := c.tx.List(c.ctx, &rows, store.Where(store.Eq("task_id", from.ID))); err != nil {
			return err
		}
		for _, h := range rows {
			if direct, err := c.directHandoff(h, ""); err != nil {
				return err
			} else if direct {
				chats = append(chats, asked{h.ThreadID, h.AskedBy})
			}
		}
	}
	for _, chat := range chats {
		thread := chat.thread
		there, err := store.Find(c.ctx, c.tx, &core.Handoff{}, store.Eq("thread_id", thread), store.Eq("task_id", t.ID))
		if err != nil || there {
			if err != nil {
				return err
			}
			continue
		}
		var ch core.Chat
		if err := c.tx.Get(c.ctx, &ch, store.Eq("thread_id", thread)); err != nil {
			return err
		}
		hid, err := c.claimID("id", "handoff", "")
		if err != nil {
			return err
		}
		seq := c.tx.NextSeq()
		h := core.Handoff{ID: hid, WorkspaceID: c.ws, ThreadID: thread, TaskID: t.ID, RunID: c.run.ID, AskedBy: chat.by, How: how, CreatedAt: c.at, UpdatedSeq: seq}
		if err := c.tx.Insert(c.ctx, h); err != nil {
			return err
		}
		// The row is the engine's bookkeeping, written whatever the run
		// reaches: a worker in another project hands on the chat's row.
		key := ch.Key()
		if err := c.asEngine(func() error {
			return c.emit(event{seq: seq, typ: "handoff.created", entity: "handoff", entityID: h.ID, place: inChat(ch), data: core.EventData{Row: h, Key: &key, OtherKey: t.Key}})
		}); err != nil {
			return err
		}
	}
	return nil
}

// directHandoff reports whether hand-off h was made by a run of its chat
// itself, not inherited from a task the chat handed off; with an agent
// given, by a run of that agent's.
func (c *cx) directHandoff(h core.Handoff, agentID string) (bool, error) {
	if h.RunID == "" {
		return false, nil
	}
	var run core.Run
	found, err := store.Find(c.ctx, c.tx, &run, store.Eq("id", h.RunID))
	return found && run.ThreadID == h.ThreadID && (agentID == "" || run.AgentID == agentID), err
}

// wakesItself reports whether the change's assignment of task t to its
// own actor starts a run of it: an agent that, inside a run, assigns
// another task than that run's to itself is told of it as of any
// assignment, so the work it hands itself starts (a workspace with one
// agent hands work to itself). Outside a run, on the run's own task, by
// taking the task: nothing starts.
func (c *cx) wakesItself(t core.Task, assignee string) bool {
	return assignee == c.actor.UserID && c.actor.Kind == core.KindAgent && c.run != nil && t.ThreadID != c.run.ThreadID &&
		c.origin == "" && !c.system && c.change.Type != "task.take"
}

// fieldOf is err, a refusal of a nested change, said of field of the
// change that made it.
func fieldOf(err error, field string) error {
	var e *Error
	if errors.As(err, &e) && e.Field != "" {
		e.Field = field
	}
	return err
}
