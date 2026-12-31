// cx, what a handler works with, and the events it records.

package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

const (
	// taskPage is how many tasks eachTask reads at a time.
	taskPage = 500
	// msPerMinute turns minutes into the Unix milliseconds times are kept
	// in (cx.at and every stored time).
	msPerMinute = 60_000
)

// cx is what a handler works with: one change, one actor, one transaction.
type cx struct {
	*Resolver // ctx, actor, at, and finding things by name
	e         *Engine
	tx        store.Tx
	ws        string
	scope     core.Scope
	// installAdmin is the actor's Actor.InstallAdmin: the credential is an
	// install admin's own and not narrowed.
	installAdmin bool
	change       Change
	events       []core.Event
	// ref and key are the change's answer (Result.Ref, Result.Key): created,
	// save and trash set ref to the row they write; a handler sets key.
	ref, key string
	// answer is a runner's report's answer other than done, kept with it
	// for its replay (onReport): reportSuperseded.
	answer   string
	subRef   string // the ref of the last change run with sub
	notified map[string]bool
	// system is set while the engine itself acts (rules, roll-overs): role
	// and scope checks are skipped.
	system bool
	// selfNotify lets a notification reach the actor, for rules.
	selfNotify bool
	// pendFor, when set, makes an agent's item one for that person that
	// waits for the conversation's next run and starts none (wakeFor).
	pendFor string
	// asksFor, when set, is the person an agent's item asks for, as if they
	// wrote it: what a review found (sendBack), and the check of a goal
	// (checkDue).
	asksFor string
	// root, when set, is the line of work what the change asks belongs to
	// (core.Run.Root), where the change itself cannot tell (rootHere).
	root string
	// goesOn is the line of work that, stopped in circles, goes on now
	// (lineGoesOn).
	goesOn string
	// settling is set while a review is given up (dropReview): the end of
	// its run settles nothing, its caller does.
	settling bool
	// proposing is set while goal.propose opens its decision: nothing else
	// may ask a person to agree to a goal.
	proposing bool
	// origin, when set, is stamped on every event the write emits, so the
	// rule that caused a change is known and rules do not set each other off.
	origin string
	// quiet is set for a change that tells nobody (Change.Quiet).
	quiet bool
	// noNews is set for a change that puts nothing in an inbox: the undo of
	// a change made a moment ago (takeBackNews).
	noNews bool
	// asker is the member named with "for": the one this change is made for.
	asker string
	// run is the run the change is made for: by its token, or its reply.
	run *core.Run
	// schedule is the schedule whose message is being posted (post): the
	// message names it, and asks the agent for its person.
	schedule *core.Schedule
	// warnings are what the change did that its caller may not have meant
	// (Result.Warnings).
	warnings []string
	// approved is set once the change was approved whole (checkApproval):
	// what it makes of other types inside it is covered too. approvedBy
	// is who gave that approval.
	approved   bool
	approvedBy string
	// templateFiles are the files of the template a new task is made from,
	// while its decision is opened: the template holds them, so whoever
	// uses it may attach them (attachable).
	templateFiles map[string]bool
}

// warn tells the caller, with the change's answer, of something the change
// did that they may not have meant.
func (c *cx) warn(format string, a ...any) {
	c.warnings = append(c.warnings, fmt.Sprintf(format, a...))
}

// place is where in the workspace an event belongs: its scope (a task, a
// page, a project, the workspace), the project whose access decides who
// may see it ("" for none), and an optional default audience (for private
// chat threads with no project).
type place struct {
	scopeType, scopeID, projectID string
	audience                      string
}

// inTask places an event in a task.
func inTask(t core.Task) place {
	return place{scopeType: "task", scopeID: t.ID, projectID: t.ProjectID}
}

// inDoc places an event in a page.
func inDoc(d core.Doc) place { return place{scopeType: "doc", scopeID: d.ID, projectID: d.ProjectID} }

// inEpic places an event in an epic: its own, its milestones', and those
// of the comments and links on it.
func inEpic(e core.Epic) place {
	return place{scopeType: "epic", scopeID: e.ID, projectID: e.ProjectID}
}

// inProject places an event in a project.
func inProject(projectID string) place {
	return place{scopeType: "project", scopeID: projectID, projectID: projectID}
}

// inWorkspace places an event in the workspace as a whole.
func inWorkspace(wsID string) place { return place{scopeType: "workspace", scopeID: wsID} }

// inProjectOrWorkspace places an event in a project, or in the workspace
// when projectID is "".
func (c *cx) inProjectOrWorkspace(projectID string) place {
	if projectID != "" {
		return inProject(projectID)
	}
	return inWorkspace(c.ws)
}

// event is one event a change records.
type event struct {
	seq      int64  // its position in the feed, from this transaction
	typ      string // what happened: "task.updated"
	entity   string // the kind of thing it happened to: "task"
	entityID string
	place    place
	audience string // the one member who may see it; "" for all who may see its place
	data     core.EventData
	by       string // whom it is told as done by, when not the actor
}

// eachTask calls fn with every task the filter selects, however many there
// are. They are read a page at a time in id order, each page starting
// after the last task of the one before, so fn may change a task, even so
// that the filter no longer selects it, and no task is missed or met twice.
// The filter's sort and limit are its own.
func (c *cx) eachTask(f store.TaskFilter, fn func(t core.Task) error) error {
	f.Sort, f.Limit, f.Offset = "", taskPage, 0
	for {
		page, err := c.tx.Tasks(c.ctx, f)
		if err != nil {
			return err
		}
		for _, t := range page {
			if err := fn(t); err != nil {
				return err
			}
		}
		if len(page) < taskPage {
			return nil
		}
		f.After = []any{page[len(page)-1].ID}
	}
}

// mayWriteIn refuses a write in a project the change's credential does not
// reach: what emit checks, for a handler that must know before it says
// anything of what is there.
func (c *cx) mayWriteIn(projectID string) error {
	if projectID != "" && !c.system && len(c.scope.Projects) > 0 && !slices.Contains(c.scope.Projects, projectID) {
		return forbidden("your access does not include this project")
	}
	return nil
}

// emit records an event, after checking that the actor may write where it
// belongs.
func (c *cx) emit(e event) error {
	if err := c.mayWriteIn(e.place.projectID); err != nil {
		return err
	}
	// Every event says which rule caused it, whether it was only brought in, and which change it takes back.
	e.data.Rule, e.data.Quiet, e.data.Undoes = c.origin, c.quiet, c.change.Undoes
	raw, err := json.Marshal(e.data)
	if err != nil {
		return err
	}
	ev := core.Event{
		WorkspaceID: c.ws, Seq: e.seq, At: c.at, ActorID: cmp.Or(e.by, c.actor.UserID), ChangeID: c.change.ID,
		Type: e.typ, EntityType: e.entity, EntityID: e.entityID, ScopeType: e.place.scopeType, ScopeID: e.place.scopeID,
		ProjectID: e.place.projectID, AudienceID: cmp.Or(e.audience, e.place.audience), Data: raw,
	}
	if err := c.tx.Emit(c.ctx, ev); err != nil {
		return err
	}
	c.events = append(c.events, ev)
	return nil
}

// created emits "<entity>.created" carrying the whole new row, and makes
// the row the change's answer (c.ref).
func (c *cx) created(seq int64, entity, entityID string, where place, row any) error {
	c.ref = entityID
	return c.emit(event{seq: seq, typ: entity + ".created", entity: entity, entityID: entityID, place: where, data: core.EventData{Row: row}})
}

// newID returns given if the caller made an id, else a fresh one.
func newID(field, given string) (string, error) {
	if given == "" {
		return id.New(), nil
	}
	if !id.Valid(given) {
		return "", invalid(field, "%q is not a valid id: use a lower-case UUID, or leave it out", given)
	}
	return given, nil
}

// claimID validates or mints an id and reserves it in entity_ids for the
// workspace (R2), refusing any id already used by any entity kind or purged
// owner in this workspace.
func (c *cx) claimID(field, kind, given string) (string, error) {
	cid, err := newID(field, given)
	if err != nil {
		return "", err
	}
	if err := ClaimID(c.ctx, c.tx, c.ws, kind, cid); err != nil {
		return "", alreadyInUse(err, field, cid)
	}
	return cid, nil
}

// ClaimID reserves id cid for kind in workspace ws (R2). Returns
// store.ErrConflict when the id is already taken in ws.
func ClaimID(ctx context.Context, db store.DB, ws, kind, cid string) error {
	return db.Insert(ctx, core.EntityID{WorkspaceID: ws, ID: cid, Kind: kind})
}
