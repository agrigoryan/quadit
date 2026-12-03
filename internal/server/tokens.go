package server

// API tokens: making, listing and revoking them.

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

type tokenBody struct {
	User        string   `json:"user"` // an agent's @handle, or "me"
	Name        string   `json:"name"`
	ReadOnly    bool     `json:"read_only"`
	Projects    []string `json:"projects"` // keys; empty = every project the member may use
	ExpiresDays int      `json:"expires_days"`
	// Secrets makes a token for a companion: it may receive the secrets
	// marked for use in an environment. Admins only.
	Secrets bool `json:"secrets"`
}

// handleCreateToken issues a token for oneself, or for an agent the caller
// may make one for (mayMakeTokenFor). The token is in the answer and nowhere
// else afterwards.
func (s *Server) handleCreateToken(x *c) error {
	var b tokenBody
	if err := x.body(&b); err != nil {
		return err
	}
	if x.actor.ReadOnly {
		return errForbidden("this credential is read-only")
	}
	// A client let in by OAuth holds a grant that ends; a token it made
	// would not end with it.
	if x.token != nil && x.token.Kind == core.TokenOAuth {
		return errForbidden("a client signed in with OAuth cannot make tokens; make one in Settings → API, signed in")
	}
	resolver := x.resolver(x.ctx())
	if b.User == "" {
		b.User = "me"
	}
	m, err := resolver.Member("user", b.User)
	if err != nil {
		return err
	}
	if err := mayMakeTokenFor(x, m); err != nil {
		return err
	}
	// A token for an agent writes with the agent's own reach, so only
	// someone who may write makes one that does.
	if m.UserID != x.member.UserID && !b.ReadOnly {
		if err := x.mayWrite(); err != nil {
			return errForbidden("you may only read here, so a token you make for @%s is read-only: ask for read_only", m.Handle)
		}
	}
	scopes, err := tokenScopes(x, resolver, b)
	if err != nil {
		return err
	}
	token, prefix := auth.NewAPIToken()
	now := time.Now()
	info := core.APIToken{ID: id.New(), WorkspaceID: x.ws.ID, UserID: m.UserID, Name: strings.TrimSpace(b.Name), TokenHash: auth.Hash(token), Prefix: prefix,
		Scopes: strings.Join(scopes, " "), Kind: core.TokenAPI, CreatedBy: x.member.UserID, CreatedAt: now.UnixMilli()}
	if info.Name == "" {
		info.Name = "token " + now.UTC().Format(time.DateOnly)
	}
	if b.ExpiresDays > 0 {
		info.ExpiresAt = now.AddDate(0, 0, b.ExpiresDays).UnixMilli()
	}
	// Stored only while its maker still stands, and still may make it as
	// they are now (a demotion, or a change to the agent, may have come
	// since the checks above), in a write a removal, suspension, disable or
	// role change waits for, or that waits for it.
	err = s.st.Write(x.ctx(), x.ws.ID, func(tx store.Tx) error {
		self, stands, err := standsIn(x.ctx(), tx, x.member.UserID)
		if err != nil || !stands {
			return cmp.Or(err, errForbidden("you may no longer act in this workspace"))
		}
		var target core.Member
		if there, err := store.Find(x.ctx(), tx, &target, store.Eq("user_id", m.UserID), store.Null("removed_at")); err != nil || !there || target.SuspendedAt != 0 {
			return cmp.Or(err, errForbidden("@%s no longer works in this workspace", m.Handle))
		}
		if err := x.mayStillMakeToken(self, target, b, scopes); err != nil {
			return err
		}
		return tx.Insert(x.ctx(), info)
	})
	if err != nil {
		return err
	}
	s.audit(x.r, x.ws.ID, x.user, "token.created", "token", info.ID, map[string]string{"for": m.Handle, "scopes": info.Scopes})
	return x.json(201, map[string]any{"token": token, "info": info, "note": "this is the only time the token is shown"})
}

// mayStillMakeToken refuses a token the caller, as self is now, may no
// longer make for target as it is now, or would now make with other
// scopes than asked: the checks of handleCreateToken, made again in the
// write that stores it.
func (x *c) mayStillMakeToken(self, target core.Member, b tokenBody, scopes []string) error {
	now := *x
	now.member = self
	if err := mayMakeTokenFor(&now, target); err != nil {
		return err
	}
	if target.UserID != self.UserID && !b.ReadOnly {
		if err := now.mayWrite(); err != nil {
			return errForbidden("you may only read here, so a token you make for @%s is read-only: ask for read_only", target.Handle)
		}
	}
	again, err := tokenScopes(&now, now.resolver(now.ctx()), b)
	if err != nil {
		return err
	}
	if !slices.Equal(again, scopes) {
		return errForbidden("what you may do here changed while the token was made; ask for it again")
	}
	return nil
}

// mayMakeTokenFor refuses a token the caller may not make for member m.
func mayMakeTokenFor(x *c, m core.Member) error {
	if m.UserID == x.member.UserID {
		if x.member.Kind == core.KindAgent && x.token != nil {
			return errForbidden("an agent cannot issue itself more tokens; ask an admin")
		}
		return nil
	}
	if m.Kind != core.KindAgent {
		return errForbidden("a person's tokens are made by that person")
	}
	// Anyone makes tokens for a sub-agent they made themselves, when it
	// answers to whom a helper of theirs must (one made before that was
	// held may name someone else, whose standing its maker would borrow).
	// Otherwise a person makes them for the agents they may let a client
	// work as by OAuth (oauthActors): every agent as an admin, else those
	// they answer for.
	if !x.member.Role.AtLeast(core.RoleAdmin) {
		var agent core.User
		if err := x.s.st.Get(x.ctx(), &agent, store.Eq("id", m.UserID)); err != nil {
			return err
		}
		answersTo, err := engine.HelperAnswersTo(x.ctx(), x.db, x.member)
		if err != nil {
			return err
		}
		madeByThem := m.DelegatedBy == x.member.UserID && agent.ResponsibleID == answersTo
		switch {
		case madeByThem:
		case x.member.Kind == core.KindAgent:
			return x.admin()
		case agent.ResponsibleID != x.member.UserID:
			return errForbidden("only an admin or the person responsible for @%s may make it a token", m.Handle)
		}
	}
	if x.member.Kind == core.KindAgent {
		return agentMayHandOut(x.member, m)
	}
	return nil
}

// agentMayHandOut refuses a token an agent would make for another agent
// that could do more than the agent itself: an agent hands out no more than
// it has, not a higher role, not projects beyond its own.
func agentMayHandOut(agent, m core.Member) error {
	if m.Role != agent.Role && m.Role.AtLeast(agent.Role) {
		return errForbidden("an agent cannot make a token for an agent with a higher role than its own")
	}
	mine := agent.Scope
	if mine == nil {
		return nil
	}
	theirs := m.Scope
	if theirs == nil {
		theirs = &core.Scope{}
	}
	if mine.ReadOnly && !theirs.ReadOnly {
		return errForbidden("an agent that may only read cannot make a token for one that may write")
	}
	if len(mine.Projects) == 0 {
		return nil
	}
	if len(theirs.Projects) == 0 {
		return errForbidden("@%s works in every project and you do not; you cannot make a token for it", m.Handle)
	}
	for _, p := range theirs.Projects {
		if !slices.Contains(mine.Projects, p) {
			return errForbidden("@%s works in projects you do not; you cannot make a token for it", m.Handle)
		}
	}
	return nil
}

// tokenScopes lists what a new token may do: read only, limited to
// projects, given secrets. A token made with a token keeps its limits.
func tokenScopes(x *c, resolver *engine.Resolver, b tokenBody) ([]string, error) {
	var scopes []string
	if b.ReadOnly || x.actor.ReadOnly {
		scopes = append(scopes, "read")
	}
	// A token made with a token limited to some projects keeps that limit.
	if len(b.Projects) == 0 && x.token != nil {
		for _, p := range x.actor.Projects {
			scopes = append(scopes, "project:"+p)
		}
	}
	if b.Secrets {
		if err := x.admin(); err != nil {
			return nil, err
		}
		if x.token != nil {
			return nil, errForbidden("a token for secrets is made by a signed-in admin, not with another token")
		}
		scopes = append(scopes, "secrets")
	}
	for _, ref := range b.Projects {
		p, err := resolver.Project(ref)
		if err != nil {
			return nil, err
		}
		if x.token != nil && len(x.actor.Projects) > 0 && !slices.Contains(x.actor.Projects, p.ID) {
			return nil, errForbidden("this token does not reach project %s, so it cannot make one that does", p.Key)
		}
		scopes = append(scopes, "project:"+p.ID)
	}
	return scopes, nil
}

// handleListTokens lists the live tokens the caller may revoke
// (tokenKeeper).
func (s *Server) handleListTokens(x *c) error {
	keeps, err := tokenKeeper(x)
	if err != nil {
		return err
	}
	var ts []core.APIToken
	if err := x.db.List(x.ctx(), &ts, store.Q{Where: []store.Cond{store.Null("revoked_at")}, Order: "-created_at,id"}); err != nil {
		return err
	}
	return x.ok(map[string]any{"tokens": slices.DeleteFunc(ts, func(t core.APIToken) bool { return !keeps(t) })})
}

// handleRevokeToken ends a token at once. A read-only credential revokes
// nothing: ending someone's access is a write.
func (s *Server) handleRevokeToken(x *c) error {
	if err := x.mayWrite(); err != nil {
		return err
	}
	var token core.APIToken
	if err := x.db.Get(x.ctx(), &token, store.Eq("id", x.r.PathValue("id")), store.Null("revoked_at")); err != nil {
		return err
	}
	keeps, err := tokenKeeper(x)
	if err != nil {
		return err
	}
	if !keeps(token) {
		return errForbidden("a token is revoked by its member, by whoever made it for an agent they answer for, or by an admin")
	}
	if _, err := x.db.Update(x.ctx(), "api_tokens", map[string]any{"revoked_at": time.Now().UnixMilli()}, store.Eq("id", token.ID)); err != nil {
		return err
	}
	s.accessChanged()
	s.audit(x.r, x.ws.ID, x.user, "token.revoked", "token", token.ID, nil)
	return x.ok(map[string]any{"ok": true})
}

// tokenKeeper says which tokens of the workspace the caller sees and may
// revoke: every one for an admin; otherwise their own, and those they made
// for an agent they answer for, so that whoever connected an agent can
// disconnect it.
func tokenKeeper(x *c) (func(core.APIToken) bool, error) {
	me := x.member.UserID
	if x.member.Role.AtLeast(core.RoleAdmin) {
		return func(core.APIToken) bool { return true }, nil
	}
	var agents []core.User
	if err := x.s.st.List(x.ctx(), &agents, store.Q{Where: []store.Cond{store.Eq("responsible_id", me)}}); err != nil {
		return nil, err
	}
	answersFor := map[string]bool{}
	for _, a := range agents {
		answersFor[a.ID] = true
	}
	return func(t core.APIToken) bool {
		return t.UserID == me || (t.CreatedBy == me && answersFor[t.UserID])
	}, nil
}
