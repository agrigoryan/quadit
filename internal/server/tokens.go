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
	// Secrets makes a token that may receive the secrets marked for use in
	// an environment (quadit run --secret). Admins only.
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
	scopes, err := tokenScopes(x, resolver, b, m.UserID != x.member.UserID)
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
	again, err := tokenScopes(&now, now.resolver(now.ctx()), b, target.UserID != self.UserID)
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
	if x.member.Kind == core.KindAgent {
		return errForbidden("an agent cannot make a token for an agent; an admin of the workspace does")
	}
	return x.admin()
}

// tokenScopes lists what a new token may do: read only, limited to
// projects, given secrets. A token made with a token keeps its limits, and
// one made for another member (an agent) reaches no further than its maker
// does: their membership's projects, narrowed by their credential's.
func tokenScopes(x *c, resolver *engine.Resolver, b tokenBody, forOther bool) ([]string, error) {
	var scopes []string
	var limit []string // the projects the token is held to; none: every one
	readOnly := x.actor.ReadOnly
	if x.token != nil {
		limit = x.actor.Projects
	}
	if forOther {
		reach := engine.Effective(x.member, x.actor)
		limit, readOnly = reach.Projects, readOnly || reach.ReadOnly
	}
	if b.ReadOnly || readOnly {
		scopes = append(scopes, "read")
	}
	if len(b.Projects) == 0 {
		for _, p := range limit {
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
		if len(limit) > 0 && !slices.Contains(limit, p.ID) {
			if !forOther {
				return nil, errForbidden("this token does not reach project %s, so it cannot make one that does", p.Key)
			}
			return nil, errForbidden("you do not reach project %s, so a token you make cannot", p.Key)
		}
		scopes = append(scopes, "project:"+p.ID)
	}
	return scopes, nil
}

// handleListTokens lists the live tokens the caller may revoke
// (tokenKeeper).
func (s *Server) handleListTokens(x *c) error {
	keeps := tokenKeeper(x)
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
	keeps := tokenKeeper(x)
	if !keeps(token) {
		return errForbidden("a token is revoked by its member or by an admin")
	}
	if _, err := x.db.Update(x.ctx(), "api_tokens", map[string]any{"revoked_at": time.Now().UnixMilli()}, store.Eq("id", token.ID)); err != nil {
		return err
	}
	s.accessChanged()
	s.audit(x.r, x.ws.ID, x.user, "token.revoked", "token", token.ID, nil)
	return x.ok(map[string]any{"ok": true})
}

// tokenKeeper says which tokens of the workspace the caller sees and may
// revoke: every one for an admin, otherwise their own. A computer's token is
// none of them: it is its computer's, made and ended with it (runners.go);
// nor is a run's, made and ended with its run (engine.ClaimRun).
func tokenKeeper(x *c) func(core.APIToken) bool {
	admin := x.member.Role.AtLeast(core.RoleAdmin)
	return func(t core.APIToken) bool {
		return t.Kind != core.TokenRunner && t.Kind != core.TokenRun && (admin || t.UserID == x.member.UserID)
	}
}
