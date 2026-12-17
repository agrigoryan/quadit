// status.create, status.update and status.delete.

package engine

import (
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/rank"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("status.create", core.RoleAdmin, statusCreate)
	register("status.update", core.RoleAdmin, statusUpdate)
	register("status.delete", core.RoleAdmin, statusDelete)
}

type statusCreateArgs struct {
	ID       string `json:"id"`
	Project  string `json:"project" quadit:"required,handler"`
	Name     string `json:"name" quadit:"required,handler"`
	Category string `json:"category" quadit:"required,handler"`
	Color    string `json:"color"`
	Rank     string `json:"rank"`
}

// statusCreate adds a status to a project's workflow.
func statusCreate(c *cx, a statusCreateArgs) error {
	sid, err := newID("id", a.ID)
	if err != nil {
		return err
	}
	project, err := c.project(a.Project)
	if err != nil {
		return err
	}
	if strings.TrimSpace(a.Name) == "" {
		return invalid("name", "a status needs a name")
	}
	if !core.ValidCategory(a.Category) {
		return oneOf("category", "category", a.Category, core.Categories)
	}
	rk := a.Rank
	if rk == "" {
		// A new status goes after the last one (by rank) of its category or
		// of one before it, and before the status ranked next, whatever its
		// category: the columns need not be in category order.
		all, err := c.statuses(project.ID)
		if err != nil {
			return err
		}
		order := map[string]int{}
		for i, k := range core.Categories {
			order[k] = i
		}
		prev, next := "", ""
		for _, s := range all {
			if order[s.Category] <= order[a.Category] {
				prev = s.Rank
			}
		}
		for _, s := range all {
			if s.Rank > prev {
				next = s.Rank
				break
			}
		}
		rk = rank.Between(prev, next)
	} else if !rank.Valid(rk) {
		return invalid("rank", "%q is not a rank", rk)
	}
	seq := c.tx.NextSeq()
	st := core.Status{ID: sid, WorkspaceID: c.ws, ProjectID: project.ID, Name: strings.TrimSpace(a.Name), Color: a.Color,
		Category: a.Category, Rank: rk, CreatedAt: c.at, UpdatedSeq: seq}
	if err := c.tx.Insert(c.ctx, st); err != nil {
		return alreadyInUse(err, "status name", st.Name)
	}
	return c.created(seq, "status", st.ID, inProject(project.ID), st)
}

type statusUpdateArgs struct {
	ID        string      `json:"id" quadit:"required"`
	Name      Opt[string] `json:"name"`
	Category  Opt[string] `json:"category"`
	Color     Opt[string] `json:"color"`
	Rank      Opt[string] `json:"rank"`
	IsDefault Opt[bool]   `json:"is_default"`
}

// statusUpdate changes a status; making it the default takes that from the
// one before.
func statusUpdate(c *cx, a statusUpdateArgs) error {
	st, err := loadLive[core.Status](c, "status", "id", a.ID)
	if err != nil {
		return err
	}
	p := newPatch()
	if err := p.name("name", a.Name, &st.Name); err != nil {
		return err
	}
	if a.Category.Set {
		if !core.ValidCategory(a.Category.V) {
			return oneOf("category", "category", a.Category.V, core.Categories)
		}
		p.setText("category", a.Category, &st.Category)
	}
	p.setText("color", a.Color, &st.Color)
	if err := p.rank(a.Rank, &st.Rank); err != nil {
		return err
	}
	if a.IsDefault.Set && a.IsDefault.V && !st.IsDefault {
		// One default per project: the old one steps down.
		all, err := c.statuses(st.ProjectID)
		if err != nil {
			return err
		}
		for _, o := range all {
			if o.IsDefault {
				op := newPatch()
				op.put("is_default", true, false)
				if err := c.save(op, target{table: "statuses", entity: "status", id: o.ID, place: inProject(st.ProjectID)}); err != nil {
					return err
				}
			}
		}
		p.put("is_default", false, true)
	}
	return alreadyInUse(c.save(p, target{table: "statuses", entity: "status", id: st.ID, place: inProject(st.ProjectID)}), "status name", st.Name)
}

type statusDeleteArgs struct {
	ID     string `json:"id" quadit:"required"`
	MoveTo string `json:"move_to"` // where its tasks go
}

// statusDelete puts a status in the trash, once its tasks are moved to
// another.
func statusDelete(c *cx, a statusDeleteArgs) error {
	st, err := loadLive[core.Status](c, "status", "id", a.ID)
	if err != nil {
		return err
	}
	var pr core.Project
	if err := c.tx.Get(c.ctx, &pr, store.Eq("id", st.ProjectID)); err != nil {
		return err
	}
	// Its tasks are those in the trash as well, which would otherwise come
	// back with a status that is gone.
	onIt := []store.TaskFilter{{StatusIDs: []string{st.ID}, Archived: true}, {StatusIDs: []string{st.ID}, InTrash: true}}
	n := 0
	for _, f := range onIt {
		count, err := c.tx.CountTasks(c.ctx, f)
		if err != nil {
			return err
		}
		n += count
	}
	if n > 0 || st.IsDefault {
		if err := c.moveOffStatus(st, pr, a.MoveTo, onIt, n); err != nil {
			return err
		}
	}
	if err := c.moveChatsOff(st, pr); err != nil {
		return err
	}
	return c.trash(target{table: "statuses", entity: "status", id: st.ID, place: inProject(pr.ID)})
}

// moveChatsOff moves the chats in status st, being deleted, to the
// project's first other open status: a chat's status is never shown, and
// what it says of the chat goes by archiving.
func (c *cx) moveChatsOff(st core.Status, pr core.Project) error {
	all, err := c.statuses(pr.ID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(all, func(s core.Status) bool { return s.ID != st.ID && core.OpenCategory(s.Category) })
	if i < 0 {
		i = slices.IndexFunc(all, func(s core.Status) bool { return s.ID != st.ID })
	}
	if i < 0 {
		return nil
	}
	for _, f := range []store.TaskFilter{{Chats: true, StatusIDs: []string{st.ID}, Archived: true}, {Chats: true, StatusIDs: []string{st.ID}, InTrash: true}} {
		if err := c.eachTask(f, func(t core.Task) error {
			tp := newPatch()
			c.setStatus(tp, &t, all[i])
			return c.saveOther(t, tp, core.EventData{})
		}); err != nil {
			return err
		}
	}
	return nil
}

// moveOffStatus moves the n tasks the filters select, those of a status
// being deleted, to another, which also takes over being the default when
// the deleted one was.
func (c *cx) moveOffStatus(st core.Status, pr core.Project, moveTo string, onIt []store.TaskFilter, n int) error {
	if moveTo == "" {
		return invalid("move_to", "%d tasks have this status: say where they go with move_to", n)
	}
	to, err := c.status(pr, "move_to", moveTo)
	if err != nil {
		return err
	}
	if to.ID == st.ID {
		return invalid("move_to", "move_to must be another status")
	}
	for _, f := range onIt {
		err := c.eachTask(f, func(t core.Task) error {
			tp := newPatch()
			c.setStatus(tp, &t, to)
			if err := c.saveOther(t, tp, core.EventData{}); err != nil || core.OpenCategory(to.Category) {
				return err
			}
			return c.settleClosedTask(t)
		})
		if err != nil {
			return err
		}
	}
	if !st.IsDefault {
		return nil
	}
	defaultPatch := newPatch()
	defaultPatch.put("is_default", false, true)
	return c.save(defaultPatch, target{table: "statuses", entity: "status", id: to.ID, place: inProject(pr.ID)})
}
