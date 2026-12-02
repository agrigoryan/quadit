// Who sends a change, and the person an agent works for.

package engine

import (
	"context"
	"encoding/json"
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
	// limited to projects is not). Only such a change may give a source a
	// repository on the server's disk or its private network.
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
	if !ok || m.SuspendedAt != 0 {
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
// came from; a task a person holds is worked for nobody else.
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
	return t.AskedBy, nil
}

// isAgent reports whether a member, or one who was, is an agent.
func (c *cx) isAgent(userID string) (bool, error) {
	var m core.Member
	ok, err := store.Find(c.ctx, c.tx, &m, store.Eq("user_id", userID))
	return ok && m.Kind == core.KindAgent, err
}

// standIns are the changes an agent may make below the role they need, on
// the role of the person responsible for it, and the arguments it may send
// with them besides id. They change how a thing is named and shown, never
// how it works: a project's key, settings, archiving and deletion stay
// with admins.
var standIns = map[string][]string{
	"project.update": {"name", "icon", "color", "description", "lead"},
}

// standIn lets an agent below the role a change needs make it all the same
// when it is one of standIns, sent with only the arguments listed there,
// and the person responsible for the agent could make it now: still a
// member, not suspended nor disabled, of the role, and not read-only.
// scope is narrowed to that person's projects. Anything else is refused as
// the role check refuses it.
func (b *batch) standIn(ch Change, h handler, scope *core.Scope) error {
	refused := forbidden("%s needs the %s role; you are a %s", ch.Type, h.min, b.member.Role)
	allowed, ok := standIns[ch.Type]
	// A helper made for a task never stands in: whoever made it holds its
	// token, and one made before helpers had to answer to their maker may
	// name someone else (agentResponsible).
	if !ok || b.member.Kind != core.KindAgent || b.member.DelegatedTask != "" {
		return refused
	}
	var args map[string]json.RawMessage
	if len(ch.Args) > 0 && json.Unmarshal(ch.Args, &args) != nil {
		return refused
	}
	// The names are compared as sent: the arguments are read into their
	// struct ignoring case, so "Key" is the key and must be refused too.
	for name := range args {
		if name != "id" && !slices.Contains(allowed, name) {
			return forbidden("%s with %s needs the %s role; an agent may send it with %s only, when the person responsible for it has that role",
				ch.Type, name, h.min, strings.Join(allowed, ", "))
		}
	}
	var agent, person core.User
	if err := b.tx.Get(b.ctx, &agent, store.Eq("id", b.member.UserID)); err != nil {
		return err
	}
	if agent.ResponsibleID == "" {
		return refused
	}
	account, err := store.Find(b.ctx, b.tx, &person, store.Eq("id", agent.ResponsibleID), store.Live)
	if err != nil {
		return err
	}
	var responsible core.Member
	there, err := store.Find(b.ctx, b.tx, &responsible, store.Eq("user_id", agent.ResponsibleID), store.Null("removed_at"))
	if err != nil {
		return err
	}
	if !account || !there || person.DisabledAt != 0 {
		return forbidden("%s needs the %s role; the person responsible for you no longer has access here", ch.Type, h.min)
	}
	return holdTo(responsible, "who answers for you", ch.Type, h, scope)
}

// HelperAnswersTo is the person a helper made for a task by maker answers
// to: the maker, when a person, or the person the maker answers to, when
// an agent; "" when that agent's account is gone.
func HelperAnswersTo(ctx context.Context, db store.DB, maker core.Member) (string, error) {
	if maker.Kind != core.KindAgent {
		return maker.UserID, nil
	}
	var u core.User
	ok, err := store.Find(ctx, db, &u, store.Eq("id", maker.UserID), store.Live)
	if !ok {
		return "", err
	}
	return u.ResponsibleID, nil
}
