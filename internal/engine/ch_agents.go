// agent.create and agent.update: agents and their limits. Agents belong to
// the workspace: admins make and edit them, and an agent never does.

package engine

import (
	"errors"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("agent.create", core.RoleAdmin, agentCreate)
	register("agent.update", core.RoleAdmin, agentUpdate)
}

type agentCreateArgs struct {
	ID          string     `json:"id"`
	Name        string     `json:"name" quadit:"required,handler"`
	Handle      string     `json:"handle"`
	Description string     `json:"description"`
	Avatar      string     `json:"avatar"`
	Role        string     `json:"role"` // member (default) or admin
	Scope       *scopeArgs `json:"scope"`
	// HandoffLimit is how many times a week the agent may pass work on to
	// another agent; 0 is no limit.
	HandoffLimit int `json:"handoff_limit"`
	// Program is what the agents start for the agent (core.Programs);
	// Model, Effort and Instructions what it is given (checkAgentRun).
	Program      string `json:"program" quadit:"required,handler"`
	AccountID    string `json:"account_id"`
	Model        string `json:"model"`
	Effort       string `json:"effort"`
	Instructions string `json:"instructions"`
}

// AsksFirst are the changes a new agent needs approval for unless told
// otherwise: those that cannot be taken back, and those that reach outside
// the workspace or change who can get in.
var AsksFirst = []string{
	"project.delete", "member.remove", "member.add", "workspace.update",
	"webhook.create", "webhook.update", "integration.create", "integration.update", "source.create", "source.update",
	"secret.set", "secret.delete", "secret.send",
}

// agentCreate makes an agent.
func agentCreate(c *cx, a agentCreateArgs) error {
	if err := c.refuseAgent(); err != nil {
		return err
	}
	uid, err := c.claimID("id", "member", a.ID)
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
	scope, err := c.newAgentScope(a)
	if err != nil {
		return err
	}
	if err := checkHandoffLimit(a.HandoffLimit); err != nil {
		return err
	}
	if err := checkAgentRun(a.Program, a.Model, a.Effort, a.Instructions); err != nil {
		return err
	}
	accountID, err := c.resolveAgentAccount(a.AccountID, a.Program)
	if err != nil {
		return err
	}
	u := core.User{ID: uid, Kind: core.KindAgent, Name: name, Description: a.Description, Avatar: a.Avatar, WorkspaceID: c.ws,
		CreatedBy: c.actor.UserID, CreatedAt: c.at, UpdatedAt: c.at}
	if err := c.tx.Insert(c.ctx, u); err != nil {
		return alreadyInUse(err, "id", uid)
	}
	return c.addMember(core.Member{WorkspaceID: c.ws, UserID: uid, Role: role, Handle: handle, Kind: u.Kind, Name: u.Name,
		Avatar: u.Avatar, Title: a.Description, Scope: scope, HandoffLimit: a.HandoffLimit,
		Program: a.Program, AccountID: accountID, Model: a.Model, Effort: a.Effort, Instructions: a.Instructions, CreatedAt: c.at})
}

// checkAgentRun refuses what a computer could not start an agent as: a
// program it does not know, or a model, effort or instructions not of the
// forms core.AgentRunProblem gives, which computers hold runs to as well.
func checkAgentRun(program, model, effort, instructions string) error {
	if err := checkProgram(program); err != nil {
		return err
	}
	if field, why := core.AgentRunProblem(model, effort, instructions); field != "" {
		return invalid(field, "%s", why)
	}
	return nil
}

// checkProgram refuses a program the agents do not start.
func checkProgram(program string) error {
	if program == "" {
		return invalid("program", "an agent needs a program: one of %s", strings.Join(core.Programs, ", "))
	}
	if !slices.Contains(core.Programs, program) {
		return oneOf("program", "program", program, core.Programs)
	}
	return nil
}

// refuseAgent refuses an agent as the maker, editor or remover of an agent,
// whatever its role: agents are the workspace's, and its admins decide what
// they are.
func (c *cx) refuseAgent() error {
	if !c.system && c.actor.Kind == core.KindAgent {
		return forbidden("an agent cannot make or change agents; an admin of the workspace does")
	}
	return nil
}

// newAgentScope is what a new agent may reach.
func (c *cx) newAgentScope(a agentCreateArgs) (*core.Scope, error) {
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
	return c.capScope(scope), nil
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
	Scope       Opt[scopeArgs] `json:"scope"`
	// HandoffLimit is how many times a week the agent may pass work on to
	// another agent; 0 or null is no limit.
	HandoffLimit Opt[int] `json:"handoff_limit"`
	// Program changes what the agents start for the agent; it is never
	// taken away. Model, Effort and Instructions: null or "" for none.
	Program      Opt[string] `json:"program"`
	AccountID    Opt[string] `json:"account_id"`
	Model        Opt[string] `json:"model"`
	Effort       Opt[string] `json:"effort"`
	Instructions Opt[string] `json:"instructions"`
}

// agentUpdate changes an agent: what is shown of it, what it may reach, and
// how often it may pass work on.
func agentUpdate(c *cx, a agentUpdateArgs) error {
	if err := c.refuseAgent(); err != nil {
		return err
	}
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
	if err := c.agentLimits(p, a, m); err != nil {
		return err
	}
	oldAccount := m.AccountID
	if err := c.agentRun(p, a, &m); err != nil {
		return err
	}
	if len(userSet) > 0 {
		userSet["updated_at"] = c.at
		if _, err := c.tx.Update(c.ctx, "users", userSet, store.Eq("id", m.UserID)); err != nil {
			return err
		}
	}
	if m.AccountID != oldAccount {
		// Switching accounts changes the program's home directory, so bump
		// generation on ALL sessions (including pending fresh claims not yet
		// accepted) so no session from the old account can be resumed.
		var convs []core.AgentSession
		if err := c.tx.List(c.ctx, &convs, store.Where(store.Eq("agent_id", m.UserID))); err != nil {
			return err
		}
		for _, conv := range convs {
			if _, err := c.tx.Delete(c.ctx, "parked_sessions", store.Eq("session_id", conv.ID)); err != nil {
				return err
			}
			if _, err := c.tx.Update(c.ctx, "agent_sessions", map[string]any{
				"native_session": "",
				"session_state":  core.SessionNone,
				"program":        "",
				"folder":         "",
				"binding":        nil,
				"file_mark":      "",
				"plan":           nil,
				"generation":     conv.Generation + 1,
				"updated_seq":    c.tx.Seq(),
			}, store.Eq("id", conv.ID), store.Eq("generation", conv.Generation)); err != nil {
				return err
			}
		}
	}
	return c.saveMember(m, p)
}

// agentProfile applies what is shown of an agent: its name, description
// and picture. Those are kept on its account too; it returns what to write
// there.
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
	return userSet, nil
}

// resolveAgentAccount validates that an explicit account_id refers to a live
// account for program that belongs to the install or this workspace (writer
// holds: E46). Locking the account row FOR UPDATE serializes assignment against
// concurrent install-account deletion on Postgres.
func (c *cx) resolveAgentAccount(accountID, program string) (string, error) {
	if accountID == "" {
		return "", nil
	}
	if !id.Valid(accountID) {
		return "", notFound("account", accountID)
	}
	acc, err := c.tx.Install().LockAccount(c.ctx, accountID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return "", notFound("account", accountID)
		}
		return "", err
	}
	if acc.RemovedAt != 0 || (acc.WorkspaceID != "" && acc.WorkspaceID != c.ws) {
		return "", notFound("account", accountID)
	}
	if acc.Program != program {
		return "", invalid("account_id", "that account is for %s, not %s", acc.Program, program)
	}
	return acc.ID, nil
}

// agentRun applies what the agents start the agent as. An agent made
// before agents had a program keeps none until one is given.
func (c *cx) agentRun(p *patch, a agentUpdateArgs, m *core.Member) error {
	oldProgram := m.Program
	if a.Program.Set {
		if a.Program.Null {
			return invalid("program", "an agent's program can be changed, not taken away")
		}
		if err := checkProgram(a.Program.V); err != nil {
			return err
		}
	}
	p.setText("program", a.Program, &m.Program)
	p.setText("model", a.Model, &m.Model)
	p.setText("effort", a.Effort, &m.Effort)
	if a.Instructions.Set && a.Instructions.V != m.Instructions {
		// Instructions are for admins alone (core.Member): the event says
		// they changed, and neither what they were nor what they are.
		m.Instructions = a.Instructions.V
		p.set["instructions"] = m.Instructions
		p.changes["instructions"] = core.FieldChange{To: "(changed)"}
	}
	if a.AccountID.Set {
		want := ""
		if !a.AccountID.Null {
			want = a.AccountID.V
		}
		resolved, err := c.resolveAgentAccount(want, m.Program)
		if err != nil {
			return err
		}
		if resolved != m.AccountID {
			if resolved == "" {
				p.set["account_id"] = nil
			} else {
				p.set["account_id"] = resolved
			}
			p.changes["account_id"] = core.FieldChange{From: m.AccountID, To: resolved}
			m.AccountID = resolved
		}
	} else if a.Program.Set && m.Program != oldProgram && m.AccountID != "" {
		// Changing program without specifying a matching account resets to
		// the install's default host login for the new program.
		p.set["account_id"] = nil
		p.changes["account_id"] = core.FieldChange{From: m.AccountID, To: ""}
		m.AccountID = ""
	}
	if a.Program.Set || a.Model.Set || a.Effort.Set || a.Instructions.Set {
		return checkAgentRun(m.Program, m.Model, m.Effort, m.Instructions)
	}
	return nil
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
