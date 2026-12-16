// Who sends a change, and the person an agent works for.

package engine

import (
	"context"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// Actor is who sends a change, and how the credential they used narrows
// what their role allows.
type Actor struct {
	UserID   string
	ReadOnly bool
	Projects []string // project ids the credential is limited to; nil = no limit
	// InstallAdmin says the change comes from a person who runs the
	// install, with a credential of their own that is not narrowed: what
	// the server's admin routes ask (a token for a client, read-only or
	// limited to projects is not). Only such a change sets a repository
	// source up (sourceSetter).
	InstallAdmin bool
	// Run is the run whose token the change is made with: every change is
	// then held to the person the run is for (RunReach, holdToRun), and
	// counted on the run.
	Run string
}

// intersectProjects returns the project ids allowed by both lists; an empty list
// allows everything.
func intersectProjects(a, b []string) []string {
	if len(a) == 0 {
		return b
	}
	var out []string
	for _, x := range b {
		if slices.Contains(a, x) {
			out = append(out, x)
		}
	}
	if len(out) == 0 {
		out = NoProjects() // both lists exist but share nothing
	}
	return out
}

// NoProjects is a project limit that lets in no project. It is a list that
// matches none, because an empty limit lets in every project.
func NoProjects() []string { return []string{"none"} }

// RunReach is what a run's token acts with: the run, while it is claimed
// or running, not asked to stop, and is the agent's (agentID), and the
// person it is for, a
// current member (not removed or suspended, their account neither disabled
// nor gone). Anything else is refused: the run's writes and reads are that
// person's to allow, and a person no longer here allows none.
func RunReach(ctx context.Context, db store.DB, runID, agentID string) (core.Run, core.Member, error) {
	var run core.Run
	var asker core.Member
	there, err := store.Find(ctx, db, &run, store.Eq("id", runID), store.In("state", []string{core.RunClaimed, core.RunRunning}), store.Eq("agent_id", agentID),
		store.Null("stop_requested_at"))
	if err != nil {
		return run, asker, err
	}
	if !there {
		return run, asker, forbidden("this run's token works only while its run is under way, and it has ended or was stopped")
	}
	present, err := store.Find(ctx, db, &asker, store.Eq("user_id", run.AskedBy), store.Null("removed_at"), store.Null("suspended_at"))
	if err != nil {
		return run, asker, err
	}
	var u core.User
	if present {
		if present, err = store.Find(ctx, db, &u, store.Eq("id", run.AskedBy), store.Null("disabled_at"), store.Live); err != nil {
			return run, asker, err
		}
	}
	if !present {
		return run, asker, forbidden("this run is for someone who no longer has access here; a person has to ask again")
	}
	return run, asker, nil
}

// holdToRun holds a change of type typ, made with a run's token, to the
// person the run is for (asker): their role must allow it, they must be
// able to write, and their projects bound the agent's. A run administers
// no one: it changes no member or agent.
func holdToRun(asker core.Member, typ string, h handler, scope *core.Scope) error {
	if strings.HasPrefix(typ, "member.") || strings.HasPrefix(typ, "agent.") {
		return forbidden("%s is not a run's to make: a run's token administers no member or agent", typ)
	}
	if !asker.Role.AtLeast(h.min) {
		return forbidden("%s needs the %s role; @%s, whom this run is for, is a %s", typ, h.min, asker.Handle, asker.Role)
	}
	if asker.Scope == nil {
		return nil
	}
	if asker.Scope.ReadOnly {
		return forbidden("@%s, whom this run is for, may only read", asker.Handle)
	}
	if len(asker.Scope.Projects) > 0 {
		scope.Projects = intersectProjects(scope.Projects, asker.Scope.Projects)
	}
	return nil
}

// askedBy works out who a task is worked for once its assignee is set: the
// person who gave it to an agent. An agent passing it on keeps the person it
// came from; a task a person holds is worked for nobody else. It is always
// a person: an agent kept there (a row from before this rule) is dropped.
func (c *cx) askedBy(t core.Task) (string, error) {
	if t.AssigneeID == "" {
		return "", nil
	}
	to, err := c.memberRef("assignee", t.AssigneeID)
	if err != nil || to.Kind != core.KindAgent {
		return "", err
	}
	switch {
	case c.asker != "":
		return c.asker, nil
	case c.run != nil:
		return c.run.AskedBy, nil
	case !c.system && c.actor.Kind != core.KindAgent:
		return c.actor.UserID, nil
	}
	if agent, err := c.isAgent(t.AskedBy); err != nil || agent {
		return "", err
	}
	return t.AskedBy, nil
}

// isAgent reports whether a member, or one who was, is an agent.
func (c *cx) isAgent(userID string) (bool, error) {
	var m core.Member
	ok, err := store.Find(c.ctx, c.tx, &m, store.Eq("user_id", userID))
	return ok && m.Kind == core.KindAgent, err
}
