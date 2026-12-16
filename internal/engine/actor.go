// Who sends a change, and the person an agent works for.

package engine

import (
	"slices"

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

// checkAsker holds an agent, on a task a person gave to an agent, to that
// person's access: the work runs as the one who asked for it, not with the
// agent's wider access. It is checked where a write to the task is recorded,
// so it covers every kind of change to the task.
func (c *cx) checkAsker(taskID string) error {
	if c.system || c.actor.Kind != core.KindAgent || c.askerOK == nil || c.askerOK[taskID] {
		return nil
	}
	var t core.Task
	if ok, err := store.Find(c.ctx, c.tx, &t, store.Eq("id", taskID)); !ok {
		return err // nil when the task is gone: there is nothing to hold to
	}
	c.askerOK[taskID] = true
	if t.AskedBy == "" || t.AskedBy == c.actor.UserID {
		return nil
	}
	var m core.Member
	ok, err := store.Find(c.ctx, c.tx, &m, store.Eq("user_id", t.AskedBy))
	if err != nil {
		return err
	}
	var u core.User
	if ok && m.SuspendedAt == 0 && m.RemovedAt == 0 {
		if ok, err = store.Find(c.ctx, c.tx, &u, store.Eq("id", t.AskedBy)); err != nil {
			return err
		}
	}
	if !ok || m.SuspendedAt != 0 || m.RemovedAt != 0 || u.DisabledAt != 0 || u.DeletedAt != 0 {
		return forbidden("%s was given to an agent by someone who no longer has access here; a person has to assign it again", t.Key)
	}
	least := handlers[c.change.Type].min
	if !m.Role.AtLeast(least) {
		return forbidden("%s needs the %s role; @%s, who asked for the work on %s, is a %s", c.change.Type, least, m.Handle, t.Key, m.Role)
	}
	if m.Scope != nil {
		if m.Scope.ReadOnly {
			return forbidden("@%s, who asked for the work on %s, may only read", m.Handle, t.Key)
		}
		if len(m.Scope.Projects) > 0 {
			if !slices.Contains(m.Scope.Projects, t.ProjectID) {
				return forbidden("@%s, who asked for the work on %s, has no access to its project", m.Handle, t.Key)
			}
			c.scope.Projects = intersectProjects(c.scope.Projects, m.Scope.Projects)
		}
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
