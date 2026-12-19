// milestone.create, milestone.update, milestone.delete and milestone.restore.

package engine

import (
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("milestone.create", core.RoleMember, milestoneCreate)
	register("milestone.update", core.RoleMember, milestoneUpdate)
	register("milestone.delete", core.RoleMember, milestoneDelete)
	register("milestone.restore", core.RoleMember, milestoneRestore)
}

type milestoneCreateArgs struct {
	ID          string `json:"id"`
	Epic        string `json:"epic" quadit:"required,handler"`
	Name        string `json:"name" quadit:"required,handler"`
	Description string `json:"description"`
	TargetOn    string `json:"target_on"`
	Rank        string `json:"rank"`
}

// milestoneCreate adds a milestone to an epic.
func milestoneCreate(c *cx, a milestoneCreateArgs) error {
	mid, err := c.claimID("id", "milestone", a.ID)
	if err != nil {
		return err
	}
	e, err := c.readableEpic("epic", a.Epic)
	if err != nil {
		return err
	}
	if strings.TrimSpace(a.Name) == "" {
		return invalid("name", "a milestone needs a name")
	}
	if err := checkDate("target_on", a.TargetOn); err != nil {
		return err
	}
	rk := a.Rank
	if rk == "" {
		if rk, err = nextRank[core.Milestone](c, store.Eq("epic_id", e.ID)); err != nil {
			return err
		}
	}
	seq := c.tx.NextSeq()
	m := core.Milestone{ID: mid, WorkspaceID: c.ws, EpicID: e.ID, Name: strings.TrimSpace(a.Name), Description: a.Description,
		TargetOn: a.TargetOn, Rank: rk, CreatedAt: c.at, UpdatedSeq: seq}
	if err := c.tx.Insert(c.ctx, m); err != nil {
		return alreadyInUse(err, "id", mid)
	}
	if err := c.created(seq, "milestone", m.ID, inEpic(e), m); err != nil {
		return err
	}
	return c.notifyEpicWatchers(core.NoteEpicChanged, e, epicNote(e, "milestone", m.ID, "Milestone added: "+milestoneLabel(m)))
}

// milestoneLabel is a milestone as its epic's watchers are told of it: its
// name, and its date when it has one.
func milestoneLabel(m core.Milestone) string {
	if m.TargetOn == "" {
		return m.Name
	}
	return m.Name + " (" + m.TargetOn + ")"
}

type milestoneUpdateArgs struct {
	ID          string      `json:"id" quadit:"required"`
	Name        Opt[string] `json:"name"`
	Description Opt[string] `json:"description"`
	TargetOn    Opt[string] `json:"target_on"`
	Rank        Opt[string] `json:"rank"`
}

func (c *cx) milestoneEpic(ref string) (core.Milestone, core.Epic, error) {
	m, err := loadLive[core.Milestone](c, "milestone", "id", ref)
	if err != nil {
		return m, core.Epic{}, err
	}
	var e core.Epic
	return m, e, c.tx.Get(c.ctx, &e, store.Eq("id", m.EpicID))
}

func milestoneUpdate(c *cx, a milestoneUpdateArgs) error {
	m, e, err := c.milestoneEpic(a.ID)
	if err != nil {
		return err
	}
	p := newPatch()
	if err := p.name("name", a.Name, &m.Name); err != nil {
		return err
	}
	p.setText("description", a.Description, &m.Description)
	if err := p.date("target_on", a.TargetOn, &m.TargetOn); err != nil {
		return err
	}
	if err := p.rank(a.Rank, &m.Rank); err != nil {
		return err
	}
	if err := c.save(p, target{table: "milestones", entity: "milestone", id: m.ID, place: inEpic(e)}); err != nil {
		return err
	}
	moved, ok := p.changes["target_on"]
	if !ok {
		return nil
	}
	return c.notifyEpicWatchers(core.NoteEpicChanged, e, epicNote(e, "milestone", m.ID, "Milestone "+m.Name+": "+orNone(moved.From)+" → "+orNone(moved.To)))
}

func milestoneDelete(c *cx, a idArgs) error {
	m, e, err := c.milestoneEpic(a.ID)
	if err != nil {
		return err
	}
	err = c.eachTask(store.TaskFilter{MilestoneID: m.ID, Archived: true}, func(t core.Task) error {
		tp := newPatch()
		tp.put("milestone_id", t.MilestoneID, "")
		return c.saveOther(t, tp, core.EventData{})
	})
	if err != nil {
		return err
	}
	if err := c.trash(target{table: "milestones", entity: "milestone", id: m.ID, place: inEpic(e)}); err != nil {
		return err
	}
	return c.notifyEpicWatchers(core.NoteEpicChanged, e, epicNote(e, "milestone", m.ID, "Milestone removed: "+m.Name))
}

// milestoneRestore takes a milestone back out of the trash, once its epic
// is out of it. Its tasks are not put back in it: the caller sends
// task.update for those.
func milestoneRestore(c *cx, a idArgs) error {
	m, err := loadAny[core.Milestone](c, "milestone", "id", a.ID)
	if err != nil {
		return err
	}
	c.ref = m.ID
	if m.DeletedAt == 0 {
		return nil // not in the trash: nothing to do
	}
	var e core.Epic
	if err := c.tx.Get(c.ctx, &e, store.Eq("id", m.EpicID)); err != nil {
		return err
	}
	if e.DeletedAt != 0 {
		return conflictErr("its epic %s is in the trash; restore the epic first", e.Name)
	}
	return c.untrash(target{table: "milestones", entity: "milestone", id: m.ID, place: inEpic(e)})
}
