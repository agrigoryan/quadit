package server

// What would happen if the caller addressed an agent on a task now: the
// line a composer shows under what is being written.

import (
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
)

func (s *Server) runOutlookRoutes() []route {
	const w = "/api/v1/w/{ws}"
	return []route{
		{"GET " + w + "/tasks/{ref}/run-outlook", s.workspaceMember(s.handleRunOutlook), "What would happen now if you addressed an agent on this task: {outlook, computer, until, offline}. outlook is starts (on computer), queued (behind its run there), none (it may not read the task), task_closed (the task is closed), no_longer_asked (you may not give it work here: you or your credential may only read, or the agent's work would be for no one who may), no_asker (an agent's words outside a run start nothing), no_program (the agent has none chosen), run_cap, no_progress, or why a run would wait: no_computer, no_folder, not_installed (its program is not on the computer), not_signed_in, offline (offline: [{name, seen_at}], each computer that would take it), paused, account_held (until), busy, folder_busy.", "agent: @handle or id", "orient"},
	}
}

// handleRunOutlook answers the outlook for the agent agent= names.
func (s *Server) handleRunOutlook(x *c) error {
	t, err := x.taskByRef(x.ctx(), x.r.PathValue("ref"))
	if err != nil {
		return err
	}
	agent, err := x.resolver(x.ctx()).Member("agent", x.r.URL.Query().Get("agent"))
	if err != nil {
		return err
	}
	if agent.Kind != core.KindAgent || agent.SuspendedAt != 0 {
		return &engine.Error{Code: engine.CodeInvalid, Field: "agent", Message: "agent names an agent of this workspace"}
	}
	// A caller who may only read here, by their membership or by the
	// credential used, asks the agent for nothing.
	if eff := engine.Effective(x.member, x.actor); eff.ReadOnly || !eff.MayRead(t.ProjectID) || !x.member.Role.AtLeast(core.RoleMember) {
		return x.ok(engine.Outlook{Outlook: core.WaitsNoLongerAsked})
	}
	// Whom the words would be for: the caller, or in a run, its person.
	askedBy, byAgent := x.member.UserID, x.member.Kind == core.KindAgent
	if byAgent {
		askedBy = ""
		if x.actor.Run != "" {
			var run core.Run
			if err := x.db.Get(x.ctx(), &run, store.Eq("id", x.actor.Run)); err != nil {
				return err
			}
			askedBy = run.AskedBy
		}
	}
	o, err := engine.RunOutlook(x.ctx(), x.db, agent, askedBy, byAgent, t, s.now().UnixMilli())
	if err != nil {
		return err
	}
	return x.ok(o)
}
