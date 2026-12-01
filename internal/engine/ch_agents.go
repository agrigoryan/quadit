// agent.create and agent.update: agents, their helpers and their limits.

package engine

import (
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	// Members may make a sub-agent for a task; a standing agent needs an admin.
	register("agent.create", core.RoleMember, agentCreate)
	register("agent.update", core.RoleAdmin, agentUpdate)
}

type agentCreateArgs struct {
	ID          string     `json:"id"`
	Name        string     `json:"name" quadit:"required,handler"`
	Handle      string     `json:"handle"`
	Description string     `json:"description"`
	Avatar      string     `json:"avatar"`
	Role        string     `json:"role"`        // member (default) or admin
	Responsible string     `json:"responsible"` // the person who answers for it; default: the caller
	Scope       *scopeArgs `json:"scope"`
	// HandoffLimit is how many times a week the agent may pass work on to
	// another agent; 0 is no limit.
	HandoffLimit int `json:"handoff_limit"`
	// Task makes a sub-agent for one task: any agent or member may make one.
	// It is a member limited to that task's project and to its maker's own
	// limits, and it is suspended when the task is done or dropped.
	Task string `json:"task"`
}

// AsksFirst are the changes a new agent needs approval for unless told
// otherwise: those that cannot be taken back, and those that reach outside
// the workspace or change who can get in.
var AsksFirst = []string{
	"project.delete", "member.remove", "member.add", "workspace.update",
	"webhook.create", "webhook.update", "integration.create", "integration.update", "source.create", "source.update",
	"secret.set", "secret.delete", "secret.send",
}

// agentCreate makes an agent: a standing one, which an admin makes, or a
// helper for one task, which any member may.
func agentCreate(c *cx, a agentCreateArgs) error {
	uid, err := newID("id", a.ID)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(a.Name)
	if name == "" {
		return invalid("name", "an agent needs a name")
	}
	handle := a.Handle
	if handle == "" {
		if handle, err = c.freeHandle(handleFrom(name, "")); err != nil {
			return err
		}
	}
	if err := checkHandle(handle); err != nil {
		return err
	}
	role, err := c.roleArg(a.Role, core.KindAgent)
	if err != nil {
		return err
	}
	forTask, err := c.agentTask(a, role)
	if err != nil {
		return err
	}
	rm, err := c.agentResponsible(a, forTask)
	if err != nil {
		return err
	}
	scope, err := c.newAgentScope(a, forTask)
	if err != nil {
		return err
	}
	if err := checkHandoffLimit(a.HandoffLimit); err != nil {
		return err
	}
	u := core.User{ID: uid, Kind: core.KindAgent, Name: name, Description: a.Description, Avatar: a.Avatar, WorkspaceID: c.ws,
		ResponsibleID: rm.UserID, CreatedBy: c.actor.UserID, CreatedAt: c.at, UpdatedAt: c.at}
	if err := c.tx.Insert(c.ctx, u); err != nil {
		return alreadyInUse(err, "id", uid)
	}
	return c.addMember(core.Member{WorkspaceID: c.ws, UserID: uid, Role: role, Handle: handle, Kind: u.Kind, Name: u.Name,
		Avatar: u.Avatar, Title: a.Description, Scope: scope, HandoffLimit: a.HandoffLimit, CreatedAt: c.at, ResponsibleID: rm.UserID,
		DelegatedBy: delegatedBy(c, forTask), DelegatedTask: forTask.ID})
}

// agentTask finds the task a sub-agent is made for, and says whether the
// actor may make this agent at all: a helper for a task, within the limit
// on helpers, or with the admin role a standing agent.
func (c *cx) agentTask(a agentCreateArgs, role core.Role) (core.Task, error) {
	if a.Task == "" {
		if c.system || c.actor.Role.AtLeast(core.RoleAdmin) {
			return core.Task{}, nil
		}
		if err := c.refuseHelper("a helper made for a task cannot make agents; ask the agent that made you"); err != nil {
			return core.Task{}, err
		}
		return core.Task{}, forbidden("agent.create needs the admin role; you are a %s. To get help on one task, make a sub-agent for it: add \"task\": \"SVA-12\"", c.actor.Role)
	}
	forTask, err := c.task("task", a.Task)
	if err != nil {
		return forTask, err
	}
	// The helper works in the task's project, which its maker must reach:
	// nobody hands out more than they have.
	if err := c.mayWriteIn(forTask.ProjectID); err != nil {
		return forTask, err
	}
	if role != core.RoleMember {
		return forTask, invalid("role", "a sub-agent made for a task is a member")
	}
	// Help does not nest: a helper was made for one task and does not
	// hand it, or another, further down.
	if !c.system {
		if err := c.refuseHelper("a helper made for a task cannot make helpers of its own; ask the agent that made you"); err != nil {
			return forTask, err
		}
	}
	n, err := c.tx.Count(c.ctx, "members", store.Eq("delegated_task", forTask.ID), store.Null("suspended_at"), store.Null("removed_at"))
	if err != nil {
		return forTask, err
	}
	if n >= maxHelpers {
		return forTask, conflictErr("%s already has %d helpers at work; that is the most a task takes", forTask.Key, n)
	}
	return forTask, nil
}

// refuseHelper refuses, with the reason given, an actor that is a helper
// made for a task.
func (c *cx) refuseHelper(reason string) error {
	if c.actor.Kind != core.KindAgent {
		return nil
	}
	var me core.Member
	ok, err := store.Find(c.ctx, c.tx, &me, store.Eq("user_id", c.actor.UserID))
	if err != nil {
		return err
	}
	if ok && me.DelegatedTask != "" {
		return forbidden("%s", reason)
	}
	return nil
}

// agentResponsible finds the person who answers for a new agent. Someone
// answers for every agent: by default whoever answers for its maker (the
// maker, or the person an agent maker answers to). A helper made for a
// task always does: its maker holds its token, so naming another person
// would lend the helper that person's standing (standIn, a run woken).
func (c *cx) agentResponsible(a agentCreateArgs, forTask core.Task) (core.Member, error) {
	responsible, err := HelperAnswersTo(c.ctx, c.tx, c.actor)
	if err != nil {
		return core.Member{}, err
	}
	if a.Responsible != "" {
		named, err := c.optMember("responsible", a.Responsible)
		if err != nil {
			return core.Member{}, err
		}
		if forTask.ID != "" && named != responsible {
			return core.Member{}, invalid("responsible", "a helper made for a task answers to whoever answers for its maker; leave responsible out")
		}
		responsible = named
	}
	rm, err := c.memberRef("responsible", responsible)
	if err != nil {
		return rm, err
	}
	if rm.Kind != core.KindPerson {
		return rm, invalid("responsible", "the one responsible for an agent must be a person, not another agent")
	}
	return rm, nil
}

// newAgentScope is what a new agent may reach.
func (c *cx) newAgentScope(a agentCreateArgs, forTask core.Task) (*core.Scope, error) {
	scope, err := c.scopeArg(a.Scope, nil)
	if err != nil {
		return nil, err
	}
	// The person decides: unless its maker says otherwise (an explicit
	// needs_approval list, empty for none), a new agent asks before anything
	// that cannot be taken back or that reaches outside.
	if a.Scope == nil || a.Scope.NeedsApproval == nil {
		if scope == nil {
			scope = &core.Scope{}
		}
		scope.NeedsApproval = append([]string(nil), AsksFirst...)
	}
	scope = c.capScope(scope)
	if forTask.ID != "" {
		// Whatever was asked for, a sub-agent works in its task's project only.
		if scope == nil {
			scope = &core.Scope{}
		}
		scope.Projects = []string{forTask.ProjectID}
	}
	return scope, nil
}

// maxHelpers is how many sub-agents may be at work on one task at a time.
const maxHelpers = 3

func delegatedBy(c *cx, t core.Task) string {
	if t.ID == "" {
		return ""
	}
	return c.actor.UserID
}

// endDelegates suspends the sub-agents made for a task once it is done or
// dropped, and ends their tokens: they were made for that work only.
func (c *cx) endDelegates(t core.Task) error {
	var subs []core.Member
	if err := c.tx.List(c.ctx, &subs, store.Where(store.Eq("delegated_task", t.ID), store.Null("suspended_at"), store.Null("removed_at"))); err != nil {
		return err
	}
	for _, m := range subs {
		seq := c.tx.NextSeq()
		if _, err := c.tx.Update(c.ctx, "members", map[string]any{"suspended_at": c.at, "updated_seq": seq}, store.Eq("user_id", m.UserID)); err != nil {
			return err
		}
		if _, err := c.tx.Update(c.ctx, "api_tokens", map[string]any{"revoked_at": c.at}, store.Eq("user_id", m.UserID), store.Null("revoked_at")); err != nil {
			return err
		}
		if err := c.emit(event{seq: seq, typ: "member.updated", entity: "member", entityID: m.UserID, place: inWorkspace(c.ws), data: core.EventData{ID: m.UserID, UserID: m.UserID,
			Changes: map[string]core.FieldChange{"suspended_at": {To: c.at}}, Reason: "its task " + t.Key + " is closed"}}); err != nil {
			return err
		}
	}
	return nil
}

// capScope holds a scope handed out (to a member added or changed, to an
// agent made) to the actor's own reach: nobody hands out more than they
// have. The actor's reach is c.scope: its membership's, narrowed by the
// credential it acts with and by the member it acts for.
func (c *cx) capScope(scope *core.Scope) *core.Scope {
	mine := c.scope
	if c.system || len(mine.Projects) == 0 && !mine.ReadOnly && len(mine.NeedsApproval) == 0 {
		return scope
	}
	if scope == nil {
		scope = &core.Scope{}
	}
	if len(mine.Projects) > 0 {
		scope.Projects = intersectProjects(mine.Projects, ifEmpty(scope.Projects, mine.Projects))
	}
	scope.ReadOnly = scope.ReadOnly || mine.ReadOnly
	for _, t := range mine.NeedsApproval {
		if !slices.Contains(scope.NeedsApproval, t) {
			scope.NeedsApproval = append(scope.NeedsApproval, t)
		}
	}
	return scope
}

// ifEmpty is list, or instead when list is empty.
func ifEmpty(list, instead []string) []string {
	if len(list) == 0 {
		return instead
	}
	return list
}

type agentUpdateArgs struct {
	ID          string         `json:"id" quadit:"required,handler"`
	Name        Opt[string]    `json:"name"`
	Description Opt[string]    `json:"description"`
	Avatar      Opt[string]    `json:"avatar"`
	Responsible Opt[string]    `json:"responsible"`
	Scope       Opt[scopeArgs] `json:"scope"`
	// HandoffLimit is how many times a week the agent may pass work on to
	// another agent; 0 or null is no limit.
	HandoffLimit Opt[int] `json:"handoff_limit"`
}

// agentUpdate changes an agent: what is shown of it, what it may reach, and
// how often it may pass work on.
func agentUpdate(c *cx, a agentUpdateArgs) error {
	m, err := c.memberRef("id", a.ID)
	if err != nil {
		return err
	}
	if m.Kind != core.KindAgent {
		return invalid("id", "@%s is a person; people edit their own profile", m.Handle)
	}
	p := newPatch()
	userSet, err := c.agentProfile(p, a, &m)
	if err != nil {
		return err
	}
	if !c.system && c.actor.Kind == core.KindAgent && m.UserID == c.actor.UserID && (a.Scope.Set || a.HandoffLimit.Set) {
		return forbidden("an agent cannot change its own role or limits; the person responsible for it can")
	}
	if err := c.agentLimits(p, a, m); err != nil {
		return err
	}
	if len(userSet) > 0 {
		userSet["updated_at"] = c.at
		if _, err := c.tx.Update(c.ctx, "users", userSet, store.Eq("id", m.UserID)); err != nil {
			return err
		}
	}
	return c.saveMember(m, p)
}

// agentProfile applies what is shown of an agent: its name, description,
// picture and the person responsible for it. Those are kept on its account
// too; it returns what to write there.
func (c *cx) agentProfile(p *patch, a agentUpdateArgs, m *core.Member) (map[string]any, error) {
	userSet := map[string]any{}
	if err := p.name("name", a.Name, &m.Name); err != nil {
		return nil, err
	}
	if _, ok := p.set["name"]; ok {
		userSet["name"] = m.Name
	}
	if a.Description.Set {
		p.setText("title", a.Description, &m.Title)
		userSet["description"] = m.Title
	}
	if a.Avatar.Set {
		p.setText("avatar", a.Avatar, &m.Avatar)
		userSet["avatar"] = m.Avatar
	}
	if a.Responsible.Set {
		rm, err := c.memberRef("responsible", a.Responsible.V)
		if err != nil {
			return nil, err
		}
		if rm.Kind != core.KindPerson {
			return nil, invalid("responsible", "the one responsible for an agent must be a person")
		}
		userSet["responsible_id"] = rm.UserID
		p.changes["responsible_id"] = core.FieldChange{To: rm.UserID}
	}
	return userSet, nil
}

// agentLimits applies what an agent may reach, and how often it may pass
// work on.
func (c *cx) agentLimits(p *patch, a agentUpdateArgs, m core.Member) error {
	if a.Scope.Set {
		var sc *core.Scope
		if !a.Scope.Null {
			var err error
			if sc, err = c.scopeArg(&a.Scope.V, m.Scope); err != nil {
				return err
			}
		}
		sc = c.capScope(sc)
		p.set["scope"] = sc
		p.changes["scope"] = core.FieldChange{From: m.Scope, To: sc}
	}
	if err := checkHandoffLimit(a.HandoffLimit.V); err != nil {
		return err
	}
	p.setNumber("handoff_limit", a.HandoffLimit, &m.HandoffLimit)
	return nil
}
