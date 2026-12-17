// relation.add and relation.remove: relations between tasks.

package engine

import (
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("relation.add", core.RoleMember, relationAdd)
	register("relation.remove", core.RoleMember, relationRemove)
}

type relationArgs struct {
	ID    string `json:"id"`
	Task  string `json:"task" quadit:"required,handler"`
	Type  string `json:"type"` // blocks, blocked_by, relates, duplicates
	Other string `json:"other" quadit:"required,handler"`
}

// relationAdd relates two tasks (one blocks the other, …), and tells the
// followers of both.
func relationAdd(c *cx, a relationArgs) error {
	rid, err := newID("id", a.ID)
	if err != nil {
		return err
	}
	t, err := c.task("task", a.Task)
	if err != nil {
		return err
	}
	o, err := c.task("other", a.Other)
	if err != nil {
		return err
	}
	if err := c.notAChat(t, "task"); err != nil {
		return err
	}
	if err := c.notAChat(o, "other"); err != nil {
		return err
	}
	if t.ID == o.ID {
		return invalid("other", "a task cannot relate to itself")
	}
	typ := a.Type
	switch typ {
	case "blocked_by":
		t, o, typ = o, t, core.RelBlocks
	case core.RelBlocks, core.RelDuplicates:
	case "", core.RelRelates:
		typ = core.RelRelates
		if o.ID < t.ID { // one row per pair, whichever side adds it
			t, o = o, t
		}
	default:
		return oneOf("type", "relation type", a.Type, []string{core.RelBlocks, "blocked_by", core.RelRelates, core.RelDuplicates})
	}
	var there core.Relation
	found, err := store.Find(c.ctx, c.tx, &there, store.Eq("task_id", t.ID), store.Eq("related_task_id", o.ID), store.Eq("type", typ))
	if err != nil {
		return err
	}
	if found {
		c.ref = there.ID // already there: the answer is the one there
		return nil
	}
	if typ == core.RelBlocks {
		if err := c.closesNoCircle(t, o); err != nil {
			return err
		}
	}
	r := core.Relation{ID: rid, WorkspaceID: c.ws, TaskID: t.ID, RelatedTaskID: o.ID, Type: typ, CreatedBy: c.actor.UserID, CreatedAt: c.at}
	if err := c.tx.Insert(c.ctx, r); err != nil {
		return alreadyInUse(err, "id", rid)
	}
	c.ref = r.ID
	seq := c.tx.NextSeq()
	for _, tid := range []string{t.ID, o.ID} {
		if err := c.touchTask(tid, seq); err != nil {
			return err
		}
	}
	if err := c.emit(event{seq: seq, typ: "relation.created", entity: "relation", entityID: r.ID, place: inTask(t), data: core.EventData{Row: r, Key: &t.Key, OtherKey: o.Key}}); err != nil {
		return err
	}
	return c.related(o, t, r, false)
}

// closesNoCircle refuses t blocks o when o already blocks t, itself or
// through other tasks (whatever their projects): each would wait for the
// other for ever. The walk from o reaches blockWalkMost tasks at most; one
// that goes further is refused too, as it cannot be told safe.
func (c *cx) closesNoCircle(t, o core.Task) error {
	reached, whole, err := blocksReached(c.ctx, c.tx, []string{o.ID}, t.ID)
	switch {
	case err != nil:
		return err
	case reached[o.ID][t.ID]:
		return conflictErr("%s already blocks %s, itself or through other tasks: with %s blocking %s too, neither could ever start", o.Key, t.Key, t.Key, o.Key)
	case !whole:
		return conflictErr("%s blocks more than %d tasks, itself or through others: too many to tell that %s blocking it closes no circle", o.Key, blockWalkMost, t.Key)
	}
	return nil
}

// related tells those who follow the other end of a relation. The relation's
// own event belongs to one task (r.TaskID); this one belongs to the other
// (t, at r.RelatedTaskID), so a feed narrowed to either task has it. An
// event belongs to one project, so a member who may read only t is not
// given the relation's own event: this one names the relation, its type
// and the far end (other_id, other_key), which is all a copy needs to add
// or drop the relation's row; the feed blanks the far end for a reader who
// may not read it, as /list/relations does.
func (c *cx) related(t, other core.Task, r core.Relation, removed bool) error {
	return c.emit(event{seq: c.tx.NextSeq(), typ: "task.related", entity: "task", entityID: t.ID, place: inTask(t),
		data: core.EventData{ID: t.ID, Key: &t.Key, OtherID: other.ID, OtherKey: other.Key, Relation: r.ID, RelationType: r.Type, Removed: &removed}})
}

// relationRemove takes a relation between two tasks away.
func relationRemove(c *cx, a idArgs) error {
	r, err := loadLive[core.Relation](c, "relation", "id", a.ID)
	if err != nil {
		return err
	}
	if _, err := c.tx.Delete(c.ctx, "task_relations", store.Eq("id", r.ID)); err != nil {
		return err
	}
	var t core.Task
	if err := c.tx.Get(c.ctx, &t, store.Eq("id", r.TaskID)); err != nil {
		return err
	}
	if err := c.emitDeleted("relation", r.ID, inTask(t)); err != nil {
		return err
	}
	var o core.Task
	if ok, err := store.Find(c.ctx, c.tx, &o, store.Eq("id", r.RelatedTaskID)); !ok {
		return err // nil when the other task is gone for good
	}
	seq := c.tx.Seq()
	for _, tid := range []string{t.ID, o.ID} {
		if err := c.touchTask(tid, seq); err != nil {
			return err
		}
	}
	return c.related(o, t, r, true)
}
