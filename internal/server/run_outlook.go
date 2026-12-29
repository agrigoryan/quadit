package server

// What would happen if the caller addressed an agent on a task now, or
// made a task for it: the line a composer shows under what is being
// written.

import (
	"errors"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
)

func (s *Server) runOutlookRoutes() []route {
	const w = "/api/v1/w/{ws}"
	return []route{
		{"GET " + w + "/tasks/{ref}/run-outlook", s.workspaceMember(s.handleRunOutlook), "What would happen now if you addressed an agent on this task: {outlook, task, cause, until, mode}. outlook is starts (mode: in_place or worktree, where it would start), queued (behind its open run), none (it may not read the task), task_closed (the task is closed), no_asker (an agent's words outside a run start nothing), or why a run would wait: agent_off, no_program, no_longer_asked (you may not give it work here: you or your credential may only read, or the agent's work would be for no one who may), blocked (task: the key of a task that blocks this one, left out when you may not read its project; cause: open, it is not closed, or not_merged, its work may not be in its base yet), no_source, source_not_ready, source_changing, agents_off, agents_elsewhere (another server runs the agents), paused, quiet (the agents were just taken), not_installed (its program is not on the machine that runs the agents), not_signed_in, no_account_key (its account has no API key that can be read), account_held (until), busy, source_busy, tree_busy, tree_unknown, tree_foreign, tree_lost or merge_unresolved.", "agent: @handle or id", "orient"},
		{"GET " + w + "/chats/run-outlook", s.workspaceMember(s.handleNewChatOutlook), "What would happen now if you started a chat without a project (or wrote to your standing chat) with an agent: the task run-outlook's answer. For people.", "agent: @handle or id", "orient"},
		{"GET " + w + "/chats/{ref}/run-outlook", s.workspaceMember(s.handleChatRunOutlook), "What would happen now if you wrote to an agent in this chat: the task run-outlook's answer, for the chat.", "agent: @handle or id (optional; defaults to the chat's agent)", "orient"},
		{"GET " + w + "/projects/{key}/run-outlook", s.workspaceMember(s.handleNewTaskOutlook), "What would happen now if you made a task in this project for an agent: the task run-outlook's answer, {outlook, task, cause, until, mode}, for a task not yet made: task_closed when the project is archived or its first status is not open. For people: an agent asks a task's.", "agent: @handle or id", "orient"},
	}
}

// handleRunOutlook answers the outlook for the agent agent= names.
func (s *Server) handleRunOutlook(x *c) error {
	t, err := x.taskByRef(x.ctx(), x.r.PathValue("ref"))
	if err != nil {
		return err
	}
	return x.outlookOf(t.ProjectID, engine.TaskWork(t))
}

// outlookOf answers what a message on work, in project projectID, would
// start for the agent agent= names.
func (x *c) outlookOf(projectID string, work engine.Work) error {
	return x.outlookOfAgent(projectID, work, x.r.URL.Query().Get("agent"))
}

// outlookOfAgent is outlookOf with an explicit agent reference.
func (x *c) outlookOfAgent(projectID string, work engine.Work, agentRef string) error {
	agent, askedBy, byAgent, asks, err := x.outlookAskerWith(projectID, agentRef)
	if err != nil {
		return err
	}
	if !asks {
		return x.ok(engine.Outlook{Outlook: core.WaitsNoLongerAsked})
	}
	o, err := x.s.eng.RunOutlook(x.ctx(), x.db, agent, askedBy, byAgent, work, x.s.now().UnixMilli())
	if err != nil {
		return err
	}
	// The task that blocks this one is named only to its project's
	// readers.
	if o.Outlook == core.WaitsBlocked && !x.canProject(o.TaskProject()) {
		o.Task = ""
	}
	return x.ok(o)
}

// handleNewChatOutlook answers the outlook of a projectless or standing
// chat with the agent agent= names.
func (s *Server) handleNewChatOutlook(x *c) error {
	if x.member.Kind == core.KindAgent {
		return errForbidden("what a chat not made yet would start is for people")
	}
	agent, askedBy, byAgent, asks, err := x.outlookAsker("")
	if err != nil {
		return err
	}
	if !asks {
		return x.ok(engine.Outlook{Outlook: core.WaitsNoLongerAsked})
	}
	o, err := s.eng.NewChatOutlook(x.ctx(), x.db, agent, askedBy, byAgent, x.ws.ID, s.now().UnixMilli())
	if err != nil {
		return err
	}
	return x.ok(o)
}

// handleNewTaskOutlook answers the outlook of a task made in the project
// for the agent agent= names.
func (s *Server) handleNewTaskOutlook(x *c) error {
	if x.member.Kind == core.KindAgent {
		return errForbidden("what a task not made yet would start is for people: an agent asks the outlook of a task (GET …/tasks/{ref}/run-outlook)")
	}
	// A project that is not there and one the caller may not see are
	// answered alike, from what was asked alone.
	ref := x.r.PathValue("key")
	project, err := x.resolver(x.ctx()).Project(ref)
	if err == nil && !x.canProject(project.ID) {
		err = &engine.Error{Code: engine.CodeNotFound, Field: "project"}
	}
	var e *engine.Error
	if errors.As(err, &e) && e.Code == engine.CodeNotFound {
		return errNotFound("project " + ref)
	}
	if err != nil {
		return err
	}
	agent, askedBy, byAgent, asks, err := x.outlookAsker(project.ID)
	if err != nil {
		return err
	}
	if !asks {
		return x.ok(engine.Outlook{Outlook: core.WaitsNoLongerAsked})
	}
	o, err := s.eng.NewTaskOutlook(x.ctx(), x.db, agent, askedBy, byAgent, project, s.now().UnixMilli())
	if err != nil {
		return err
	}
	return x.ok(o)
}

// outlookAsker reads the agent agent= names and whom words to it in
// project would be for: the caller, or in a run, its person. asks is false
// when the caller may only read there, by their membership or by the
// credential used: they ask the agent for nothing.
func (x *c) outlookAsker(projectID string) (agent core.Member, askedBy string, byAgent, asks bool, err error) {
	return x.outlookAskerWith(projectID, x.r.URL.Query().Get("agent"))
}

func (x *c) outlookAskerWith(projectID, agentRef string) (agent core.Member, askedBy string, byAgent, asks bool, err error) {
	agent, err = x.resolver(x.ctx()).Member("agent", agentRef)
	if err != nil {
		return agent, "", false, false, err
	}
	if agent.Kind != core.KindAgent || agent.SuspendedAt != 0 {
		return agent, "", false, false, &engine.Error{Code: engine.CodeInvalid, Field: "agent", Message: "agent names an agent of this workspace"}
	}
	if eff := engine.Effective(x.member, x.actor); eff.ReadOnly || !eff.MayRead(projectID) || !x.member.Role.AtLeast(core.RoleMember) {
		return agent, "", false, false, nil
	}
	askedBy, byAgent = x.member.UserID, x.member.Kind == core.KindAgent
	if byAgent {
		askedBy = ""
		if x.actor.Run != "" {
			var run core.Run
			if err := x.db.Get(x.ctx(), &run, store.Eq("id", x.actor.Run)); err != nil {
				return agent, "", false, false, err
			}
			askedBy = run.AskedBy
		}
	}
	return agent, askedBy, byAgent, true, nil
}
