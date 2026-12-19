// epic.create, epic.update, epic.delete and epic.restore.

package engine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("epic.create", core.RoleMember, epicCreate)
	register("epic.update", core.RoleMember, epicUpdate)
	register("epic.delete", core.RoleMember, epicDelete)
	register("epic.restore", core.RoleMember, epicRestore)
}

type epicCreateArgs struct {
	ID          string `json:"id"`
	Project     string `json:"project" quadit:"required,handler"`
	Name        string `json:"name" quadit:"required,handler"`
	Description string `json:"description"`
	State       string `json:"state"`
	Priority    int    `json:"priority"` // 0 none, 1 urgent … 4 low, as a task's
	Lead        string `json:"lead"`
	Color       string `json:"color"`
	Icon        string `json:"icon"`
	StartOn     string `json:"start_on"`
	TargetOn    string `json:"target_on"`
	Rank        string `json:"rank"`
}

// epicCreate adds an epic to a project.
func epicCreate(c *cx, a epicCreateArgs) error {
	eid, err := c.claimID("id", "epic", a.ID)
	if err != nil {
		return err
	}
	project, err := c.project(a.Project)
	if err != nil {
		return err
	}
	if strings.TrimSpace(a.Name) == "" {
		return invalid("name", "an epic needs a name")
	}
	if a.State == "" {
		a.State = core.EpicPlanned
	}
	if !slices.Contains(core.EpicStates, a.State) {
		return oneOf("state", "epic state", a.State, core.EpicStates)
	}
	if !priorityOK(a.Priority) {
		return invalid("priority", priorityHelp)
	}
	lead, err := c.optMember("lead", a.Lead)
	if err != nil {
		return err
	}
	if err := checkDate("start_on", a.StartOn); err != nil {
		return err
	}
	if err := checkDate("target_on", a.TargetOn); err != nil {
		return err
	}
	if a.Icon, err = c.icon("icon", a.Icon); err != nil {
		return err
	}
	rk := a.Rank
	if rk == "" {
		if rk, err = nextRank[core.Epic](c, store.Eq("project_id", project.ID)); err != nil {
			return err
		}
	}
	seq := c.tx.NextSeq()
	e := core.Epic{ID: eid, WorkspaceID: c.ws, ProjectID: project.ID, Name: strings.TrimSpace(a.Name), Description: a.Description, State: a.State,
		Priority: a.Priority, LeadID: lead, Color: a.Color, Icon: a.Icon, StartOn: a.StartOn, TargetOn: a.TargetOn, Rank: rk,
		CreatedBy: c.actor.UserID, CreatedAt: c.at, UpdatedAt: c.at, UpdatedSeq: seq}
	if e.State == core.EpicDone {
		e.CompletedAt = c.at
	}
	if err := c.insertOwned(&e); err != nil {
		return err
	}
	if err := c.watch(c.actor.UserID, "epic", e.ID); err != nil {
		return err
	}
	if err := c.index(store.SearchDoc{Kind: "epic", EntityID: e.ID, ScopeType: "epic", ScopeID: e.ID, ProjectID: project.ID, Title: e.Name, Body: e.Description}); err != nil {
		return err
	}
	return c.created(seq, "epic", e.ID, inEpic(e), e)
}

type epicUpdateArgs struct {
	ID          string      `json:"id" quadit:"required"`
	Name        Opt[string] `json:"name"`
	Description Opt[string] `json:"description"`
	State       Opt[string] `json:"state"`
	Priority    Opt[int]    `json:"priority"`
	Lead        Opt[string] `json:"lead"`
	Color       Opt[string] `json:"color"`
	Icon        Opt[string] `json:"icon"`
	StartOn     Opt[string] `json:"start_on"`
	TargetOn    Opt[string] `json:"target_on"`
	Rank        Opt[string] `json:"rank"`
}

// epicUpdate changes what is given of an epic. Marking it done stamps
// completed_at, and moving it out of done clears that.
func epicUpdate(c *cx, a epicUpdateArgs) error {
	e, err := loadLive[core.Epic](c, "epic", "id", a.ID)
	if err != nil {
		return err
	}
	p := newPatch()
	if err := p.name("name", a.Name, &e.Name); err != nil {
		return err
	}
	p.setText("description", a.Description, &e.Description)
	if a.State.Set {
		if !slices.Contains(core.EpicStates, a.State.V) {
			return oneOf("state", "epic state", a.State.V, core.EpicStates)
		}
		was := e.State
		p.setText("state", a.State, &e.State)
		if e.State == core.EpicDone && was != core.EpicDone {
			p.put("completed_at", e.CompletedAt, c.at)
		} else if e.State != core.EpicDone && e.CompletedAt != 0 {
			p.put("completed_at", e.CompletedAt, int64(0))
		}
	}
	if a.Priority.Set {
		if a.Priority.Null || !priorityOK(a.Priority.V) {
			return invalid("priority", priorityHelp)
		}
		p.setNumber("priority", a.Priority, &e.Priority)
	}
	if a.Lead.Set {
		lead := ""
		if !a.Lead.Null {
			if lead, err = c.optMember("lead", a.Lead.V); err != nil {
				return err
			}
		}
		p.put("lead_id", e.LeadID, lead)
	}
	p.setText("color", a.Color, &e.Color)
	if err := c.iconArg("icon", &a.Icon, e.Icon); err != nil {
		return err
	}
	p.setText("icon", a.Icon, &e.Icon)
	if err := p.date("start_on", a.StartOn, &e.StartOn); err != nil {
		return err
	}
	if err := p.date("target_on", a.TargetOn, &e.TargetOn); err != nil {
		return err
	}
	if err := p.rank(a.Rank, &e.Rank); err != nil {
		return err
	}
	if !p.empty() {
		p.set["updated_at"] = c.at
	}
	if err := c.save(p, target{table: "epics", entity: "epic", id: e.ID, place: inEpic(e)}); err != nil {
		return err
	}
	if err := c.tellEpicChanged(e, p.changes); err != nil {
		return err
	}
	return c.index(store.SearchDoc{Kind: "epic", EntityID: e.ID, ScopeType: "epic", ScopeID: e.ID, ProjectID: e.ProjectID, Title: e.Name, Body: e.Description})
}

// epicDelete puts an epic in the trash; its tasks stay, without it.
func epicDelete(c *cx, a idArgs) error {
	e, err := loadLive[core.Epic](c, "epic", "id", a.ID)
	if err != nil {
		return err
	}
	// Its tasks stay, without an epic.
	err = c.eachTask(store.TaskFilter{EpicIDs: []string{e.ID}, Archived: true}, func(t core.Task) error {
		tp := newPatch()
		tp.put("epic_id", t.EpicID, "")
		tp.put("milestone_id", t.MilestoneID, "")
		return c.saveOther(t, tp, core.EventData{})
	})
	if err != nil {
		return err
	}
	// Its comments are found while it is there to open.
	comments, err := c.epicComments(e)
	if err != nil {
		return err
	}
	for _, cm := range comments {
		if err := c.tx.Unindex(c.ctx, cm.ID); err != nil {
			return err
		}
	}
	if err := c.tx.Unindex(c.ctx, e.ID); err != nil {
		return err
	}
	return c.trash(target{table: "epics", entity: "epic", id: e.ID, place: inEpic(e)})
}

// epicRestore takes an epic back out of the trash and back into search. Its
// tasks are not put back in it: the caller sends task.update for those.
func epicRestore(c *cx, a idArgs) error {
	e, err := loadAny[core.Epic](c, "epic", "id", a.ID)
	if err != nil {
		return err
	}
	c.ref = e.ID
	if e.DeletedAt == 0 {
		return nil // not in the trash: nothing to do
	}
	if err := c.untrash(target{table: "epics", entity: "epic", id: e.ID, place: inEpic(e)}); err != nil {
		return err
	}
	comments, err := c.epicComments(e)
	if err != nil {
		return err
	}
	for _, cm := range comments {
		if err := c.index(epicCommentEntry(e, cm)); err != nil {
			return err
		}
	}
	return c.index(store.SearchDoc{Kind: "epic", EntityID: e.ID, ScopeType: "epic", ScopeID: e.ID, ProjectID: e.ProjectID, Title: e.Name, Body: e.Description})
}

// epicComments are the live comments on an epic.
func (c *cx) epicComments(e core.Epic) ([]core.Message, error) {
	var comments []core.Message
	err := c.tx.List(c.ctx, &comments, store.Where(store.Eq("thread_id", e.ThreadID), store.Live))
	return comments, err
}

// epicNews are the fields of an epic whose changes its watchers are told
// of, with the word for each, in the order they are told.
var epicNews = []struct{ col, word string }{{"state", "State"}, {"start_on", "Start"}, {"target_on", "Target"}, {"lead_id", "Lead"}}

// tellEpicChanged tells the epic's watchers which of the changes made to
// it they hear of, in one item: "State: planned → active; Lead: none → @ann".
func (c *cx) tellEpicChanged(e core.Epic, changes map[string]core.FieldChange) error {
	var said []string
	for _, field := range epicNews {
		change, ok := changes[field.col]
		if !ok {
			continue
		}
		from, err := c.newsValue(field.col, change.From)
		if err != nil {
			return err
		}
		to, err := c.newsValue(field.col, change.To)
		if err != nil {
			return err
		}
		said = append(said, field.word+": "+from+" → "+to)
	}
	if len(said) == 0 {
		return nil
	}
	return c.notifyEpicWatchers(core.NoteEpicChanged, e, epicNote(e, "epic", e.ID, strings.Join(said, "; ")))
}

// newsValue is how an epic's field reads in what its watchers are told: a
// lead by @handle, nothing as "none".
func (c *cx) newsValue(col string, v any) (string, error) {
	if v == nil || col != "lead_id" {
		return orNone(v), nil
	}
	var m core.Member
	found, err := store.Find(c.ctx, c.tx, &m, store.Eq("user_id", v))
	if err != nil || !found {
		return "a former member", err
	}
	return "@" + m.Handle, nil
}

// orNone is a value as a watcher reads it, "none" when it is not set.
func orNone(v any) string {
	if v == nil || v == "" {
		return "none"
	}
	return fmt.Sprint(v)
}

// epicNote is the inbox item of something in an epic: the entity (the epic,
// a milestone, a comment) and the text to show from it.
func epicNote(e core.Epic, entity, entityID, text string) core.Notification {
	return core.Notification{ThreadID: e.ThreadID, EntityType: entity, EntityID: entityID, Title: e.Name, Snippet: text}
}
