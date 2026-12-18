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
	// Token is the id of the run's token the change is made with: only
	// that token, unrevoked and of the run's present claim, acts (RunReach).
	Token string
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

// RunReach is what a run's token acts with: the run, while its claim
// holds at now (ms; ClaimHolds, as for its computer's reports), not asked
// to stop, and is the agent's (agentID); the token itself (tokenID), not
// revoked and made for the run's present claim (a token of a claim that
// lapsed, when another claim took the run since, acts no more); and the
// person it is for, a current member (not removed or suspended, their
// account neither disabled nor gone); and the run may still go on (goOn).
// Anything else is refused: the run's
// writes and reads are that person's to allow, and a person no longer here
// allows none. What the token then acts as is RunMember.
func RunReach(ctx context.Context, db store.DB, runID, agentID, tokenID string, now int64) (core.Run, core.Member, error) {
	var run core.Run
	var asker core.Member
	there, err := store.Find(ctx, db, &run, store.Eq("id", runID), store.Eq("agent_id", agentID), store.Null("stop_requested_at"))
	if err != nil {
		return run, asker, err
	}
	if there = there && ClaimHolds(run, now); there {
		var tok core.APIToken
		if there, err = store.Find(ctx, db, &tok, store.Eq("id", tokenID), store.Eq("run_id", run.ID), store.Null("revoked_at"), store.Gte("created_at", run.ClaimedAt)); err != nil {
			return run, asker, err
		}
	}
	if !there {
		return run, asker, forbidden("this run's token works only while its run is under way, and it has ended, was stopped or was claimed again")
	}
	// The claim is the hold's as it is now (P2): a run of an earlier fence
	// is no longer the agents' own, wherever they run now.
	if hold, err := heldBy(ctx, db.Install()); err != nil {
		return run, asker, err
	} else if hold.Fence != run.Fence || hold.Binding != run.Binding {
		return run, asker, &Error{Code: CodeAgentsElsewhere, Message: "the agents that ran this run stopped or moved: its token works no longer"}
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
	// A run that may no longer go on (goOn) does nothing, here or elsewhere.
	if goOn, err := (runReads{ctx: ctx, db: db, at: now}).goOn(run); err != nil || !goOn {
		return run, asker, cmpErr(err, forbidden("this run may no longer go on: its task, its project or its agent's reach there changed"))
	}
	return run, asker, nil
}

// RunMember is the member a run acts as, for what it reads and what it
// changes alike: its agent, with the lowest of the agent's role, its
// person's (asker) and member, so that a run never acts as an admin
// whoever asked; and its person's reach within the agent's: the projects
// both may read, read-only when either is. It is the one place that says
// so: the engine holds a run's changes to it, the server its reads.
func RunMember(agent, asker core.Member) core.Member {
	m := agent
	for _, r := range []core.Role{asker.Role, core.RoleMember} {
		if !r.AtLeast(m.Role) {
			m.Role = r
		}
	}
	var scope core.Scope
	if agent.Scope != nil {
		scope = *agent.Scope
		scope.Projects = slices.Clone(agent.Scope.Projects)
		scope.NeedsApproval = slices.Clone(agent.Scope.NeedsApproval)
	}
	if asker.Scope != nil {
		scope.ReadOnly = scope.ReadOnly || asker.Scope.ReadOnly
		if len(asker.Scope.Projects) > 0 {
			scope.Projects = intersectProjects(scope.Projects, asker.Scope.Projects)
		}
	}
	m.Scope = &scope
	return m
}

// holdToRun refuses a change of type typ made with a run's token that no
// run makes: a run administers no one, so it changes no member or agent.
// Its role and reach are RunMember's.
func holdToRun(typ string) error {
	if strings.HasPrefix(typ, "member.") || strings.HasPrefix(typ, "agent.") {
		return forbidden("%s is not a run's to make: a run's token administers no member or agent", typ)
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
