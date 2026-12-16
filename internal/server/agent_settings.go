package server

// GET /agents/{id}/settings: what a computer starts an agent as, for the
// admins who decide it. An agent's instructions are read here and nowhere
// else: they are in no row a member's copy holds, and in no event.

import "github.com/agrigoryan/quadit/internal/core"

func (s *Server) agentSettingsRoutes() []route {
	return []route{
		{"GET /api/v1/w/{ws}/agents/{id}/settings", s.workspaceMember(s.handleShowAgentSettings), "What a computer starts an agent as: its program, model, effort and instructions. Admins, signed in or with a person's token.", "", "admin"},
	}
}

// handleShowAgentSettings answers an agent's run settings to an admin who
// is a person: agents are the workspace's, and its admins decide what they
// are (as they alone make and change them).
func (s *Server) handleShowAgentSettings(x *c) error {
	if err := x.admin(); err != nil {
		return err
	}
	if x.member.Kind != core.KindPerson {
		return errForbidden("an agent's settings are read by the admins who decide them")
	}
	m, err := x.resolver(x.ctx()).Member("id", x.r.PathValue("id"))
	if err != nil {
		return err
	}
	if m.Kind != core.KindAgent {
		return errNotFound("agent")
	}
	return x.ok(map[string]any{"id": m.UserID, "handle": m.Handle, "program": m.Program, "model": m.Model, "effort": m.Effort, "instructions": m.Instructions})
}
