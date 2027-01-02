package server

// The install's agents and a project's source, as people read and set
// them (runners design v3.2, 4.1): the admin's read and settings, "run
// agents here", a request to the host by its id, a workspace's view of the
// host, and a project's source. A route that needs the host writes a
// request and answers 202 with it; the page follows the request.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/plainjson"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

// AgentsHost is this process's part in the agents (internal/app): this
// machine's host id, whether it was started to hold them, whether it
// holds them now, and the rebind.
type AgentsHost interface {
	HostID() string
	CanHold() bool
	Holding() bool
	// Here moves the agents to this machine against the hold as seen:
	// engine.ErrLockBusy (holder_alive) or engine.ErrHoldChanged.
	Here(ctx context.Context, seenHost string, seenFence int64) error
	// Wake tells the runner running here that work was queued; Await waits
	// for an operation's outcome from it (an error at once when none runs
	// here: the operation's row is read instead).
	Wake()
	Await(ctx context.Context, op string) (seam.Outcome, error)
}

func (s *Server) agentsHostRoutes() []route {
	const w = "/api/v1/w/{ws}"
	return []route{
		{"GET /api/v1/admin/agents", s.signedIn(s.installAdmin(s.handleShowAgents)), "The install's agents: on or off, how many at once, paused, which machine holds them, its programs and sign-ins, what is open, quarantines and recent requests to the host.", "", "install"},
		{"PATCH /api/v1/admin/agents", s.signedIn(s.installAdmin(s.handleUpdateAgents)), "Change the install's agents: {enabled?, parallel?, paused?, new_workspaces_allowed?, continue_interrupted?, setup?: clean or personal}. Another setup has the programs looked at again. Answers as GET.", "", "install"},
		{"GET /api/v1/admin/agents/workspaces", s.signedIn(s.installAdmin(s.handleListAgentWorkspaces)), "Every workspace's grant of the install's agents: allowed, ceiling, roots, enabled, parallel, runs under way and sources outside roots.", "", "install"},
		{"PATCH /api/v1/admin/agents/workspaces/{id}", s.signedIn(s.installAdmin(s.handleUpdateAgentWorkspace)), "Change one workspace's agent grant: {allowed?, ceiling?, roots?}. Answers with the updated grant row.", "", "install"},
		{"POST /api/v1/admin/agents/accounts", s.signedIn(s.installAdmin(s.handleCreateInstallAccount)), "Add an install-level API-key account for a program: {program, name, api_key}. Answers 201 with the account (never the key).", "", "install"},
		{"PATCH /api/v1/admin/agents/accounts/{id}", s.signedIn(s.installAdmin(s.handleUpdateInstallAccount)), "Rename an install-level API-key account or rotate its key: {name?, api_key?}. Answers with the account.", "", "install"},
		{"DELETE /api/v1/admin/agents/accounts/{id}", s.signedIn(s.installAdmin(s.handleDeleteInstallAccount)), "Remove an install-level API-key account; refused 409 in_use while any agent uses it.", "", "install"},
		{"POST /api/v1/admin/agents/here", s.signedIn(s.installAdmin(s.handleRunAgentsHere)), "Run the agents on this server's machine: {understood: true, seen: {host_id, fence}}. 409 holder_alive while the old holder's connection lives, hold_changed when the hold moved since it was seen.", "", "install"},
		{"POST /api/v1/admin/agents/check", s.signedIn(s.installAdmin(s.handleCheckAgents)), "Ask the machine that runs the agents to look for its programs again: 202 {request}.", "", "install"},
		{"POST /api/v1/admin/agents/sign-in", s.signedIn(s.installAdmin(s.handleSignProgramIn)), "Start a program's own sign-in on the machine that runs the agents, for a person at that machine to finish in their browser: {program}. 202 {request}, answered once it ended: {signed_in}.", "", "install"},
		{"GET /api/v1/host-requests/{id}", s.signedIn(s.handleShowHostRequest), "One request to the machine that runs the agents: for its asker, an install admin, and a project's admins for a project's request.", "", "install"},
		{"GET " + w + "/agents/host", s.workspaceMember(s.handleShowAgentsHost), "The install's agents as a member sees them: on, paused, how many at once, programs and sign-ins, and whether the caller can start a sign-in from here. No paths.", "", "orient"},
		{"GET " + w + "/agents/plans", s.workspaceMember(s.handleShowPlans), "How much of the plan behind each program's sign-in is used: its limits in percent, when each resets, and when they were read. Numbers older than five minutes are read anew, for the next call to find (reading).", "", "orient"},
		{"GET " + w + "/agents/accounts", s.workspaceMember(s.handleListWorkspaceAccounts), "API-key accounts usable by agents in this workspace (workspace-owned and install-level). Never returns key values.", "", "orient"},
		{"POST " + w + "/agents/accounts", s.workspaceMember(s.handleCreateWorkspaceAccount), "Add a workspace-owned API-key account for a program: {program, name, api_key}. Workspace person admins with full access only.", "", "admin"},
		{"PATCH " + w + "/agents/accounts/{id}", s.workspaceMember(s.handleUpdateWorkspaceAccount), "Rename a workspace-owned API-key account or rotate its key: {name?, api_key?}. Workspace person admins with full access only.", "", "admin"},
		{"DELETE " + w + "/agents/accounts/{id}", s.workspaceMember(s.handleDeleteWorkspaceAccount), "Remove a workspace-owned API-key account; refused 409 in_use while any agent uses it.", "", "admin"},
		{"GET " + w + "/projects/{key}/source", s.workspaceMember(s.handleShowSource), "A project's source: where its code is on the machine that runs the agents, its newest request, what uses it, and its worktrees.", "", "admin"},
		{"PUT " + w + "/projects/{key}/source", s.workspaceMember(s.handleSetSource), "Set a project's source: {expect: {id, rev} | null, path, mode, base?, merge?, push?, abandon?: [tree ids]}. A change of policy: {source}; a change of place: 202 {request}; or 409 source_changed, in_use, worktrees_live.", "", "admin"},
		{"DELETE " + w + "/projects/{key}/source", s.workspaceMember(s.handleClearSource), "Clear a project's source: {expect, abandon?}. 202 {request}.", "", "admin"},
		{"POST " + w + "/projects/{key}/source/repin", s.workspaceMember(s.handleRepinSource), "Re-pin a source whose folder changed: {expect, abandon?}. 202 {request}.", "", "admin"},
		{"POST " + w + "/projects/{key}/source/check", s.workspaceMember(s.handleCheckSource), "Ask the machine to check the source again: {expect}. {source}.", "", "admin"},
	}
}

// agentsHost is the process's part in the agents; a stand-in that holds
// nothing when the server was given none.
func (s *Server) agentsHost() AgentsHost {
	if s.cfg.Agents != nil {
		return s.cfg.Agents
	}
	return noAgents{}
}

type noAgents struct{}

// NoAgents is the part of a server that may never hold the agents (one on
// Postgres not told to): it holds nothing, and answers a run's calls
// agents_elsewhere.
func NoAgents() AgentsHost { return noAgents{} }

func (noAgents) HostID() string { return "" }
func (noAgents) CanHold() bool  { return false }
func (noAgents) Holding() bool  { return false }
func (noAgents) Wake()          {}
func (noAgents) Await(context.Context, string) (seam.Outcome, error) {
	return seam.Outcome{}, errors.New("this server runs no agents")
}
func (noAgents) Here(context.Context, string, int64) error {
	return &engine.Error{Code: engine.CodeForbidden, Message: "this server was not started to run agents"}
}

func (s *Server) handleShowAgents(x *c) error {
	a := s.agentsHost()
	out, err := s.eng.ReadAgents(x.ctx(), a.HostID(), a.Holding(), a.CanHold())
	if err != nil {
		return err
	}
	out.CanSignIn = s.canSignIn(x)
	out.PassEnv = append([]string{}, s.cfg.AgentsPassEnv...) // a list, empty or not
	return x.ok(out)
}

func (s *Server) handleUpdateAgents(x *c) error {
	var ch engine.AgentsChange
	if err := x.body(&ch); err != nil {
		return err
	}
	if err := s.eng.SetAgents(x.ctx(), x.user.ID, ch); err != nil {
		return err
	}
	if ch.Parallel != nil {
		if seqs, err := s.eng.NotifyInstallParallel(x.ctx(), x.user.ID); err == nil {
			for wsID, seq := range seqs {
				s.hub.Notify(wsID, seq)
			}
		}
	}
	s.audit(x.r, "", x.user, "agents.updated", "agents", "", ch)
	s.agentsHost().Wake() // turned on, un-paused, more at once: a grant may follow
	return s.handleShowAgents(x)
}

func (s *Server) handleListAgentWorkspaces(x *c) error {
	grants, err := s.eng.ReadWorkspaceGrants(x.ctx())
	if err != nil {
		return err
	}
	return x.ok(grants)
}

func (s *Server) handleUpdateAgentWorkspace(x *c) error {
	var ch engine.WorkspaceGrantChange
	if err := x.body(&ch); err != nil {
		return err
	}
	wsID := x.r.PathValue("id")
	grant, seq, err := s.eng.SetWorkspaceGrant(x.ctx(), wsID, x.user.ID, s.cfg.DataDir, ch)
	if err != nil {
		return err
	}
	s.audit(x.r, "", x.user, "agents.workspace.updated", "workspace_agents", wsID, ch)
	s.hub.Notify(wsID, seq)
	s.agentsHost().Wake() // allowed or ceiling raised: a grant may follow
	return x.ok(grant)
}

func (s *Server) handleCreateInstallAccount(x *c) error {
	var a engine.AccountCreateArgs
	if err := x.body(&a); err != nil {
		return err
	}
	acc, err := s.eng.CreateAccount(x.ctx(), "", x.user.ID, a)
	if err != nil {
		return err
	}
	s.audit(x.r, "", x.user, "agents.account.created", "account", acc.ID, map[string]any{"program": acc.Program, "name": acc.Name})
	s.agentsHost().Wake()
	return x.json(http.StatusCreated, acc)
}

func (s *Server) handleUpdateInstallAccount(x *c) error {
	var a engine.AccountUpdateArgs
	if err := x.body(&a); err != nil {
		return err
	}
	accID := x.r.PathValue("id")
	acc, err := s.eng.UpdateAccount(x.ctx(), "", accID, x.user.ID, a)
	if err != nil {
		return err
	}
	s.audit(x.r, "", x.user, "agents.account.updated", "account", acc.ID, map[string]any{"name": acc.Name, "key_rotated": a.APIKey != nil})
	s.agentsHost().Wake()
	return x.ok(acc)
}

func (s *Server) handleDeleteInstallAccount(x *c) error {
	accID := x.r.PathValue("id")
	if err := s.eng.DeleteAccount(x.ctx(), "", accID, x.user.ID); err != nil {
		return err
	}
	s.audit(x.r, "", x.user, "agents.account.deleted", "account", accID, nil)
	x.w.WriteHeader(http.StatusNoContent)
	return nil
}

func (x *c) requireWorkspaceAgentsAdmin() error {
	if !x.member.Role.AtLeast(core.RoleAdmin) {
		return errForbidden("only workspace admins can manage workspace agent accounts")
	}
	if x.member.Kind == core.KindAgent || x.actor.Run != "" {
		return errForbidden("an agent cannot manage workspace agent accounts")
	}
	if x.limited() || x.readOnly || (x.member.Scope != nil && (len(x.member.Scope.Projects) > 0 || x.member.Scope.ReadOnly)) {
		return errForbidden("only a workspace admin with full access can manage workspace agent accounts")
	}
	return nil
}

func (s *Server) handleListWorkspaceAccounts(x *c) error {
	accounts, err := s.eng.ReadWorkspaceAccounts(x.ctx(), x.ws.ID)
	if err != nil {
		return err
	}
	return x.ok(accounts)
}

func (s *Server) handleCreateWorkspaceAccount(x *c) error {
	if err := x.requireWorkspaceAgentsAdmin(); err != nil {
		return err
	}
	var a engine.AccountCreateArgs
	if err := x.body(&a); err != nil {
		return err
	}
	acc, err := s.eng.CreateAccount(x.ctx(), x.ws.ID, x.user.ID, a)
	if err != nil {
		return err
	}
	s.audit(x.r, x.ws.ID, x.user, "workspace.agents.account.created", "account", acc.ID, map[string]any{"program": acc.Program, "name": acc.Name})
	s.agentsHost().Wake()
	return x.json(http.StatusCreated, acc)
}

func (s *Server) handleUpdateWorkspaceAccount(x *c) error {
	if err := x.requireWorkspaceAgentsAdmin(); err != nil {
		return err
	}
	var a engine.AccountUpdateArgs
	if err := x.body(&a); err != nil {
		return err
	}
	accID := x.r.PathValue("id")
	acc, err := s.eng.UpdateAccount(x.ctx(), x.ws.ID, accID, x.user.ID, a)
	if err != nil {
		return err
	}
	s.audit(x.r, x.ws.ID, x.user, "workspace.agents.account.updated", "account", acc.ID, map[string]any{"name": acc.Name, "key_rotated": a.APIKey != nil})
	s.agentsHost().Wake()
	return x.ok(acc)
}

func (s *Server) handleDeleteWorkspaceAccount(x *c) error {
	if err := x.requireWorkspaceAgentsAdmin(); err != nil {
		return err
	}
	accID := x.r.PathValue("id")
	if err := s.eng.DeleteAccount(x.ctx(), x.ws.ID, accID, x.user.ID); err != nil {
		return err
	}
	s.audit(x.r, x.ws.ID, x.user, "workspace.agents.account.deleted", "account", accID, nil)
	x.w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) handleRunAgentsHere(x *c) error {
	var b struct {
		Understood bool `json:"understood"`
		Seen       struct {
			HostID *string `json:"host_id"`
			Fence  int64   `json:"fence"`
		} `json:"seen"`
	}
	if err := x.body(&b); err != nil {
		return err
	}
	if !b.Understood {
		return errBad("say understood: true: the agents stop on the machine that runs them now")
	}
	a := s.agentsHost()
	if !a.CanHold() {
		return errForbidden("this server was not started to run agents")
	}
	seen := ""
	if b.Seen.HostID != nil {
		seen = *b.Seen.HostID
	}
	err := a.Here(x.ctx(), seen, b.Seen.Fence)
	switch {
	case errors.Is(err, engine.ErrLockBusy):
		return &engine.Error{Code: engine.CodeHolderAlive, Message: "the machine that runs the agents is still connected: stop Quadit there, or wait until its connection to the database is gone"}
	case errors.Is(err, engine.ErrHoldChanged):
		return &engine.Error{Code: engine.CodeHoldChanged, Message: "the agents moved since the page was read: read it again"}
	case err != nil:
		return err
	}
	s.audit(x.r, "", x.user, "agents.rebound", "agents", "", map[string]any{"host_id": a.HostID()})
	return x.ok(map[string]any{})
}

func (s *Server) handleCheckAgents(x *c) error {
	q, err := s.eng.AskHost(x.ctx(), x.user.ID, core.RequestProbe, struct{}{})
	if err != nil {
		return err
	}
	return x.json(http.StatusAccepted, map[string]any{"request": engine.ViewRequest(q)})
}

// canSignIn says that a program's sign-in started now would open in the
// caller's own browser: they may start one, and are at the computer whose
// programs they are.
func (s *Server) canSignIn(x *c) bool {
	return x.isInstallAdmin() && s.agentsHost().Holding() && fromThisComputer(x.r)
}

func (s *Server) handleSignProgramIn(x *c) error {
	var args seam.SignInArgs
	if err := x.body(&args); err != nil {
		return err
	}
	if !slices.Contains(core.Programs, args.Program) {
		return errBad("give the program to sign in: %s", strings.Join(core.Programs, ", "))
	}
	if !s.canSignIn(x) {
		return errForbidden("a program is signed in from a browser on the computer that runs the agents: open Quadit there, or type its sign-in command in a terminal there")
	}
	q, err := s.eng.AskHost(x.ctx(), x.user.ID, core.RequestSignIn, args)
	if err != nil {
		return err
	}
	s.audit(x.r, "", x.user, "agents.sign_in.started", "agents", "", args)
	s.agentsHost().Wake() // a person waits for it
	return x.json(http.StatusAccepted, map[string]any{"request": engine.ViewRequest(q)})
}

// handleShowHostRequest answers a request to its asker, an install admin,
// and, for a project's, an admin of its workspace who reaches the project.
func (s *Server) handleShowHostRequest(x *c) error {
	q, there, err := s.eng.HostRequest(x.ctx(), x.r.PathValue("id"))
	if err != nil {
		return err
	}
	if !there {
		return errNotFound("request")
	}
	admin := s.requestAdmin(x, q)
	if !admin && (q.AskedBy == "" || q.AskedBy != x.user.ID || x.user.Kind != core.KindPerson) {
		return errNotFound("request")
	}
	return x.ok(map[string]any{"request": engine.ViewRequestFor(q, admin)})
}

// requestAdmin says the caller reads q as an admin, paths and all: an
// install admin, or an admin of the workspace of a project's request.
// Its asker reads it too, without them once no longer one.
func (s *Server) requestAdmin(x *c, q core.HostRequest) bool {
	if x.isInstallAdmin() {
		return true
	}
	project := q.ProjectID
	if q.Kind == core.RequestTreeInspect && q.WorkspaceID != "" {
		// A tree's: its project's admins, as for a source's.
		var args seam.TreeArgs
		var tree core.Worktree
		if json.Unmarshal(q.Args, &args) == nil && id.Valid(args.Tree) {
			if there, err := store.Find(x.ctx(), s.st.In(q.WorkspaceID), &tree, store.Eq("id", args.Tree)); err == nil && there {
				project = tree.ProjectID
			}
		}
	}
	if q.WorkspaceID == "" || project == "" || x.user.Kind != core.KindPerson {
		return false
	}
	// A member now (neither removed nor suspended: members have no
	// deleted_at, S29), an admin, whose scope reaches the project.
	var m core.Member
	if there, err := store.Find(x.ctx(), s.st.In(q.WorkspaceID), &m, store.Eq("user_id", x.user.ID), store.Null("removed_at"),
		store.Null("suspended_at")); err != nil || !there {
		return false
	}
	if !m.Role.AtLeast(core.RoleAdmin) || m.Scope != nil && m.Scope.Projects != nil && !slices.Contains(m.Scope.Projects, project) {
		return false
	}
	return x.hasFullAccess()
}

// handleShowAgentsHost is the host as a member sees it: no paths.
func (s *Server) handleShowAgentsHost(x *c) error {
	a, err := s.eng.ReadAgents(x.ctx(), "", false, false)
	if err != nil {
		return err
	}
	type program struct {
		Program string `json:"program"`
		Found   bool   `json:"found"`
		Version string `json:"version"`
		// Models are those it offers, none while no list was read.
		Models []core.Model `json:"models"`
		// CheckedAt is null until it was looked for.
		CheckedAt *int64 `json:"checked_at"`
	}
	type login struct {
		Program   string `json:"program"`
		SignedIn  bool   `json:"signed_in"`
		HeldUntil *int64 `json:"held_until"`
		Looking   bool   `json:"looking"`
	}
	var programs []program
	for _, p := range a.Programs {
		programs = append(programs, program{p.Program, p.Found, p.Version, p.Models, p.CheckedAt})
	}
	var logins []login
	for _, l := range a.Logins {
		logins = append(logins, login{l.Program, l.SignedIn, l.HeldUntil, l.Looking})
	}
	// Where the agents run, as a member may know it: here, on another
	// machine (agents_elsewhere), or nowhere yet.
	where := "none"
	switch host := s.agentsHost(); {
	case a.Hold.HostID == nil:
	case host.Holding() || *a.Hold.HostID == host.HostID():
		where = "here"
	default:
		where = engine.CodeAgentsElsewhere
	}
	return x.ok(map[string]any{"enabled": a.Enabled, "paused": a.Paused, "parallel": a.Parallel, "programs": programs, "logins": logins,
		"where": where, "setup": a.Setup, "can_sign_in": s.canSignIn(x)})
}

func (s *Server) handleShowPlans(x *c) error {
	plans, asked, err := s.eng.ReadPlans(x.ctx())
	if err != nil {
		return err
	}
	if asked {
		s.agentsHost().Wake()
	}
	return x.ok(map[string]any{"plans": plans})
}

// sourceProject is the project of a source route, readable by the caller.
func (s *Server) sourceProject(x *c) (core.Project, error) {
	p, err := x.resolver(x.ctx()).Project(x.r.PathValue("key"))
	if err != nil {
		return p, err
	}
	if !x.canProject(p.ID) {
		return p, errNotFound("project")
	}
	return p, nil
}

func (s *Server) handleShowSource(x *c) error {
	p, err := s.sourceProject(x)
	if err != nil {
		return err
	}
	admin := x.projectAdmin(p.ID)
	out, err := s.eng.ReadProjectSource(x.ctx(), x.ws.ID, p.ID, admin, x.isInstallAdmin(), x.canProject)
	if err != nil {
		return err
	}
	if out.Request != nil && !admin && out.Request.AskedBy != x.user.ID {
		out.Request = nil
	}
	return x.ok(out)
}

// sourceChange applies a source change as the caller, and answers the
// source (a change written at once) or 202 with the request.
func (s *Server) sourceChange(x *c, typ string, body map[string]any) error {
	p, err := s.sourceProject(x)
	if err != nil {
		return err
	}
	body["project"] = p.ID
	res, err := s.eng.Apply(x.ctx(), x.ws.ID, x.actor, engine.Change{ID: id.New(), Type: typ, Args: plainjson.Marshal(body)})
	if err != nil {
		return err
	}
	if res.Key == "request" {
		q, _, err := s.eng.HostRequest(x.ctx(), res.Ref)
		if err != nil {
			return err
		}
		return x.json(http.StatusAccepted, map[string]any{"request": engine.ViewRequest(q)})
	}
	out, err := s.eng.ReadProjectSource(x.ctx(), x.ws.ID, p.ID, true, x.isInstallAdmin(), x.canProject)
	if err != nil {
		return err
	}
	return x.ok(map[string]any{"source": out.Source})
}

// sourceBody reads a source route's body into a map, the fields it may
// carry named.
func sourceBody(x *c, fields ...string) (map[string]any, error) {
	var raw map[string]json.RawMessage
	if x.r.ContentLength != 0 {
		if err := x.body(&raw); err != nil {
			return nil, err
		}
	}
	out := map[string]any{}
	for k, v := range raw {
		if !slices.Contains(fields, k) {
			return nil, errBad("request body: %s is not a field of this request (%v)", k, fields)
		}
		out[k] = v
	}
	return out, nil
}

func (s *Server) handleSetSource(x *c) error {
	b, err := sourceBody(x, "expect", "kind", "path", "url", "secret_id", "subfolder", "mode", "base", "merge", "push", "abandon")
	if err != nil {
		return err
	}
	return s.sourceChange(x, "project.source.set", b)
}

func (s *Server) handleClearSource(x *c) error {
	b, err := sourceBody(x, "expect", "abandon")
	if err != nil {
		return err
	}
	return s.sourceChange(x, "project.source.clear", b)
}

func (s *Server) handleRepinSource(x *c) error {
	b, err := sourceBody(x, "expect", "abandon")
	if err != nil {
		return err
	}
	return s.sourceChange(x, "project.source.repin", b)
}

func (s *Server) handleCheckSource(x *c) error {
	b, err := sourceBody(x, "expect")
	if err != nil {
		return err
	}
	return s.sourceChange(x, "project.source.check", b)
}
