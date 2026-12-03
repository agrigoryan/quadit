package server

// This server as the OAuth 2.1 authorization server of MCP clients.

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// MCP clients sign a person in with OAuth 2.1: the client registers itself,
// sends the person here to approve it for one workspace, and gets a token
// that acts as that person there. The token is an ordinary API token of
// kind "oauth", so it shows in the token list and is revoked the same way.

// oauthServerRoutes are the routes of the sign-in server MCP clients use.
func (s *Server) oauthServerRoutes() []route {
	return []route{
		{"GET /.well-known/oauth-protected-resource", s.handleDescribeProtectedResource, "Where an MCP client signs its user in (RFC 9728).", "", "mcp"},
		{"GET /.well-known/oauth-protected-resource/mcp", s.handleDescribeProtectedResource, "The same, at the address some clients ask.", "", "mcp"},
		{"GET /.well-known/oauth-authorization-server", s.handleDescribeAuthorizationServer, "The sign-in server's own description (RFC 8414).", "", "mcp"},
		{"POST /oauth/register", s.public(s.handleRegisterOAuthClient), "An MCP client registers itself (RFC 7591).", "", "mcp"},
		{"GET /oauth/authorize", s.public(s.handleShowConsentPage), "The consent page a person sees: which client, and which agent it will work as.", "", "mcp"},
		{"POST /oauth/authorize", s.public(s.handleAnswerConsentPage), "The person's answer on the consent page.", "", "mcp"},
		{"POST /oauth/token", s.publicHTTP(s.handleIssueOAuthToken), "Exchange a code, or a refresh token, for an access token (with PKCE).", "", "mcp"},
	}
}

func (s *Server) handleDescribeProtectedResource(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"resource": s.cfg.BaseURL + "/mcp", "authorization_servers": []string{s.cfg.BaseURL},
		"bearer_methods_supported": []string{"header"}})
}

func (s *Server) handleDescribeAuthorizationServer(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	b := s.cfg.BaseURL
	json.NewEncoder(w).Encode(map[string]any{"issuer": b, "authorization_endpoint": b + "/oauth/authorize", "token_endpoint": b + "/oauth/token",
		"registration_endpoint": b + "/oauth/register", "response_types_supported": []string{"code"},
		"grant_types_supported": []string{"authorization_code", "refresh_token"}, "code_challenge_methods_supported": []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"}, "scopes_supported": []string{"read", "write"}})
}

// handleRegisterOAuthClient lets a client introduce itself (RFC 7591).
func (s *Server) handleRegisterOAuthClient(x *c) error {
	var b struct {
		Name         string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	if err := s.smallBody(x.w, x.r, 1<<16); err != nil {
		return errBad("the registration: %v", err)
	}
	if err := json.NewDecoder(x.r.Body).Decode(&b); err != nil {
		return errBad("send the client's name and redirect_uris as JSON")
	}
	if len(b.RedirectURIs) == 0 {
		return errBad("redirect_uris is required")
	}
	for _, u := range b.RedirectURIs {
		if !redirectTaken(u) {
			return errBad("redirect URI %q must be https, http on this computer (localhost, 127.0.0.1 or [::1]), or the app's own scheme, with no fragment or user name", u)
		}
	}
	if err := s.throttle(x.ctx(), "oauth-register:"+s.clientIP(x.r), 30, time.Hour); err != nil {
		return err
	}
	client := core.OAuthClient{ID: "qc_" + auth.Random(16), Name: strings.TrimSpace(b.Name), RedirectURIs: b.RedirectURIs, CreatedAt: time.Now().UnixMilli()}
	if client.Name == "" {
		client.Name = "An MCP client"
	}
	if err := s.st.Insert(x.ctx(), client); err != nil {
		return err
	}
	return x.json(201, map[string]any{"client_id": client.ID, "client_name": client.Name, "redirect_uris": client.RedirectURIs,
		"token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}})
}

type authRequest struct {
	ClientID    string `json:"client_id"`
	RedirectURI string `json:"redirect_uri"`
	State       string `json:"state"`
	Challenge   string `json:"challenge"`
	Scope       string `json:"scope"`
	UserID      string `json:"user_id"`
	WorkspaceID string `json:"workspace_id"`
	// ActAs is whose name the client works under: an agent the approver
	// answers for, or the approver.
	ActAs string `json:"act_as"`
}

// oauthActor is one name a client can be let in under.
type oauthActor struct {
	Value string // workspace id, a colon, the member's user id
	Label string
	Agent bool
}

// oauthActors lists, per workspace the person is in, the agents they may let
// a client work as (those they answer for; every agent for an admin), and
// themselves. A client works as an agent with the agent's reach, so a
// person who may only read there lets it work as themselves alone, and one
// whose membership is suspended not at all.
func (s *Server) oauthActors(ctx context.Context, u core.User) ([]struct {
	Name   string
	Actors []oauthActor
}, error) {
	wss, err := s.memberships(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	var out []struct {
		Name   string
		Actors []oauthActor
	}
	for _, ws := range wss {
		var self core.Member
		if err := s.st.In(ws.ID).Get(ctx, &self, store.Eq("user_id", u.ID), store.Null("removed_at")); err != nil {
			return nil, err
		}
		if self.SuspendedAt != 0 {
			continue
		}
		var members []core.Member
		if err := s.st.In(ws.ID).List(ctx, &members, store.Q{Where: []store.Cond{store.Eq("kind", core.KindAgent), store.Null("removed_at"), store.Null("suspended_at")}, Order: "name"}); err != nil {
			return nil, err
		}
		withResponsible(ctx, s.st, s.log, members)
		group := struct {
			Name   string
			Actors []oauthActor
		}{Name: ws.Name}
		mayWrite := !engine.Effective(self, engine.Actor{}).ReadOnly
		for _, m := range members {
			if mayWrite && (m.ResponsibleID == u.ID || ws.Role.AtLeast(core.RoleAdmin)) {
				group.Actors = append(group.Actors, oauthActor{Value: ws.ID + ":" + m.UserID, Label: m.Name + " (agent, @" + m.Handle + ")", Agent: true})
			}
		}
		group.Actors = append(group.Actors, oauthActor{Value: ws.ID + ":" + u.ID, Label: u.Name + " (yourself)"})
		out = append(out, group)
	}
	return out, nil
}

var consentPage = template.Must(template.New("consent").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1"><title>Allow access</title>
<style>
body{font:16px/1.5 system-ui,sans-serif;background:#f6f6f7;color:#18181b;display:grid;place-items:center;min-height:100vh;margin:0}
@media(prefers-color-scheme:dark){body{background:#111113;color:#ededef}.card{background:#1b1b1f!important;border-color:#2e2e33!important}select{background:#111113;color:inherit;border-color:#2e2e33}}
.card{background:#fff;border:1px solid #e4e4e7;border-radius:12px;padding:28px;max-width:420px;width:calc(100% - 48px)}
h1{font-size:19px;margin:0 0 8px}p{margin:8px 0;color:#71717a}b{color:inherit}
select{width:100%;font:inherit;padding:8px;border-radius:8px;border:1px solid #d4d4d8;margin:8px 0 16px}
.row{display:flex;gap:10px;justify-content:flex-end;margin-top:12px}
button{font:inherit;padding:8px 16px;border-radius:8px;border:1px solid #d4d4d8;background:transparent;color:inherit;cursor:pointer}
button.go{background:#4f46e5;border-color:#4f46e5;color:#fff}
</style></head><body><form class="card" method="post" action="/oauth/authorize">
<h1>Let {{.Client}} in?</h1>
<p><b>{{.Client}}</b> will be able to read and change tasks, decisions and docs under the name you pick.
Pick an agent, so that what it does is shown as the agent's work and not as yours.
You can take this back at any time in Settings, under tokens.</p>
<label for="as">It works as</label>
<select id="as" name="as">{{range .Groups}}<optgroup label="{{.Name}}">{{range .Actors}}<option value="{{.Value}}">{{.Label}}</option>{{end}}</optgroup>{{end}}</select>
{{if not .HasAgent}}<p>You have no agent to offer yet. An admin makes one in Settings, under Agents; until then it can only work as you.</p>{{end}}
<input type="hidden" name="request" value="{{.Request}}">
<div class="row"><button name="answer" value="deny">Cancel</button><button class="go" name="answer" value="allow">Allow</button></div>
</form></body></html>`))

// redirectTaken reports whether a client may be sent back to address: an
// https one; http on the person's own machine, where a desktop client
// listens; or an app's own scheme (cursor://…, com.example.app:/…), which
// only that app answers (appRedirect). Not a scheme a browser runs or
// reads itself (javascript:, data:, file:, …), nor one the system answers
// (osHandler), and none with a fragment, or a name and password, in it.
func redirectTaken(address string) bool {
	u, err := url.Parse(address)
	if err != nil || strings.Contains(address, "#") || u.User != nil || u.Opaque != "" || u.Scheme == "" {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return u.Host != ""
	case "http":
		h := u.Hostname()
		return h == "localhost" || h == "127.0.0.1" || h == "::1"
	case "javascript", "vbscript", "data", "file", "blob", "about", "filesystem", "view-source", "ws", "wss", "ftp":
		return false
	}
	return !osHandler(strings.ToLower(u.Scheme))
}

// osHandler reports whether scheme is one the system or a common program
// answers, not a client's own: Windows' ms-… family and its shell and
// search, mail, calls, Apple's store and settings, network shares, remote
// shells, Android intents, game launchers. A client registered with one
// would have even Cancel launch it. The list refuses what is known rather
// than allows only what is known, so a client's own scheme that nobody
// here has heard of (Cursor's cursor:, once) still works.
func osHandler(scheme string) bool {
	if strings.HasPrefix(scheme, "ms-") || strings.HasPrefix(scheme, "x-apple") || strings.HasPrefix(scheme, "itms") {
		return true
	}
	switch scheme {
	case "search", "search-ms", "shell", "hcp", "mk", "its", "res", "microsoft-edge", "msteams", "onenote",
		"mailto", "tel", "sms", "callto", "facetime", "facetime-audio", "skype", "sip", "webcal",
		"smb", "afp", "nfs", "cifs", "ssh", "sftp", "telnet", "vnc", "rdp", "ldap", "ldaps", "gopher", "news", "nntp", "irc", "magnet", "jar", "jnlp",
		"intent", "android-app", "market", "chrome", "chrome-extension", "edge", "steam", "applescript", "help", "macappstore", "launch":
		return true
	}
	return false
}

// appRedirect reports whether a redirect URI that redirectTaken takes goes
// to an app's own scheme rather than the web. Another app on the computer
// may claim the same scheme, so the client must prove it began the flow:
// it asks for S256 PKCE by name.
func appRedirect(address string) bool {
	u, err := url.Parse(address)
	return err == nil && !strings.EqualFold(u.Scheme, "https") && !strings.EqualFold(u.Scheme, "http")
}

// formTarget is what the consent page's form-action allows besides the
// page itself: the redirect URI's origin, or for an app's own scheme the
// scheme.
func formTarget(redirect string) string {
	if appRedirect(redirect) {
		u, _ := url.Parse(redirect)
		return strings.ToLower(u.Scheme) + ":"
	}
	return originOf(redirect)
}

// handleShowConsentPage shows the person what a client is asking for. Someone not
// signed in is sent to sign in and comes back here.
func (s *Server) handleShowConsentPage(x *c) error {
	q := x.r.URL.Query()
	ctx := x.ctx()
	var client core.OAuthClient
	there, err := store.Find(ctx, s.st, &client, store.Eq("id", q.Get("client_id")))
	if err != nil {
		return err
	}
	if !there {
		return errBad("unknown client; the client must register first")
	}
	if !slices.Contains(client.RedirectURIs, q.Get("redirect_uri")) {
		return errBad("that redirect URI is not one the client registered")
	}
	// One registered before the rule (javascript:, a fragment) is held to it too.
	if !redirectTaken(q.Get("redirect_uri")) {
		return errBad("the redirect URI must be https, http on this computer, or the app's own scheme, with no fragment or user name; register the client again with one")
	}
	if q.Get("response_type") != "code" || q.Get("code_challenge") == "" || (q.Get("code_challenge_method") != "S256" && q.Get("code_challenge_method") != "") {
		return errBad("this server takes response_type=code with a S256 code_challenge")
	}
	if !pkceChallenge.MatchString(q.Get("code_challenge")) {
		return errBad("code_challenge is a SHA-256 in unpadded base64url, 43 characters (RFC 7636)")
	}
	if appRedirect(q.Get("redirect_uri")) && q.Get("code_challenge_method") != "S256" {
		return errBad("a client sent back to its app's own scheme sends code_challenge_method=S256")
	}
	// Not signed in in this browser, or the second step owed: the sign-in
	// page, then here again. Signed in but refused (a second step to set up
	// first, where the install requires one): the refusal.
	err = s.identify(x.ctx(), x)
	if he, ok := errors.AsType[*httpError](err); (ok && he.Status == http.StatusUnauthorized) || (err == nil && (x.sess == nil || x.user.Kind != core.KindPerson)) {
		http.Redirect(x.w, x.r, "/login?next="+url.QueryEscape(x.r.URL.RequestURI()), http.StatusFound)
		return nil
	}
	if err != nil {
		return err
	}
	groups, err := s.oauthActors(ctx, x.user)
	if err != nil {
		return err
	}
	if len(groups) == 0 {
		return errBad("you are not in any workspace yet")
	}
	hasAgent := false
	for _, g := range groups {
		for _, a := range g.Actors {
			hasAgent = hasAgent || a.Agent
		}
	}
	req := authRequest{ClientID: client.ID, RedirectURI: q.Get("redirect_uri"), State: q.Get("state"), Challenge: q.Get("code_challenge"), Scope: q.Get("scope"), UserID: x.user.ID}
	token, err := s.oneTime(ctx, core.OneTimeOAuthConsent, x.user.ID, req, approvalLife)
	if err != nil {
		return err
	}
	x.w.Header().Set("Content-Type", "text/html; charset=utf-8")
	x.w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self' "+formTarget(req.RedirectURI))
	return consentPage.Execute(x.w, map[string]any{"Client": client.Name, "User": x.user.Name, "Groups": groups, "HasAgent": hasAgent, "Request": token})
}

// handleAnswerConsentPage takes the person's answer and sends the browser back to the
// client with a one-time code.
func (s *Server) handleAnswerConsentPage(x *c) error {
	ctx := x.ctx()
	if err := s.smallBody(x.w, x.r, 1<<16); err != nil {
		return errBad("the form: %v", err)
	}
	if err := x.r.ParseForm(); err != nil {
		return errBad("bad form")
	}
	if err := s.identify(x.ctx(), x); err != nil || x.sess == nil {
		return errUnauthorized("sign in first")
	}
	spent, err := s.useOneTime(ctx, core.OneTimeOAuthConsent, x.r.PostForm.Get("request"))
	if _, refused := errors.AsType[*engine.Error](err); err != nil && !refused {
		return err
	}
	if err != nil || spent.UserID != x.user.ID {
		return errBad("this request has expired; start again from the client")
	}
	var req authRequest
	if err := json.Unmarshal(spent.Data, &req); err != nil {
		return err
	}
	back, err := url.Parse(req.RedirectURI)
	if err != nil {
		return err
	}
	q := back.Query()
	if req.State != "" {
		q.Set("state", req.State)
	}
	if x.r.PostForm.Get("answer") != "allow" {
		q.Set("error", "access_denied")
	} else {
		// "as" names the workspace and who the client works as; a plain
		// "workspace" means as the person themselves.
		req.WorkspaceID, req.ActAs = x.r.PostForm.Get("workspace"), x.user.ID
		if as := x.r.PostForm.Get("as"); as != "" {
			req.WorkspaceID, req.ActAs, _ = strings.Cut(as, ":")
		}
		groups, err := s.oauthActors(ctx, x.user)
		if err != nil {
			return err
		}
		allowed := false
		for _, g := range groups {
			for _, a := range g.Actors {
				allowed = allowed || a.Value == req.WorkspaceID+":"+req.ActAs
			}
		}
		if !allowed {
			return errBad("you cannot let a client work as that member there")
		}
		code, err := s.oneTime(ctx, core.OneTimeOAuthCode, x.user.ID, req, 5*time.Minute)
		if err != nil {
			return err
		}
		q.Set("code", code)
		s.audit(x.r, req.WorkspaceID, x.user, "oauth.approved", "client", req.ClientID, map[string]string{"works_as": req.ActAs})
	}
	back.RawQuery = q.Encode()
	http.Redirect(x.w, x.r, back.String(), http.StatusFound)
	return nil
}

// How long an MCP client's tokens last, and how long a person has to
// answer a consent page, or to sign in at an outside provider. A refresh
// token lasts refreshLife unused, and gives a new pair, but the grant
// itself ends grantLife after the person let the client in, however often
// it was renewed: then they are asked again. That is as long as a refresh
// token alone may wait, so no grant outlives what one unused credential
// could, and three times a browser session's, which a person renews by
// signing in without being asked to consent to anything.
const (
	accessLife   = 8 * time.Hour
	refreshLife  = 90 * 24 * time.Hour
	grantLife    = refreshLife
	approvalLife = 15 * time.Minute
)

// handleIssueOAuthToken trades a code, or a refresh token, for an access token.
func (s *Server) handleIssueOAuthToken(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	// A refusal is 400; a failure on this side is server_error, 500.
	fail := func(code, desc string) {
		status := http.StatusBadRequest
		if code == "server_error" {
			status = http.StatusInternalServerError
		}
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": desc})
	}
	if err := s.smallBody(w, r, 1<<16); err != nil {
		fail("invalid_request", "the form: "+err.Error())
		return
	}
	if err := r.ParseForm(); err != nil {
		fail("invalid_request", "send a form")
		return
	}
	form := r.PostForm
	// issue makes a pair for a client working as userID, let in by the
	// person approvedBy at grantedAt, in one write with spend, which uses
	// up what it is traded for: the pair is stored only if the approver
	// still stands (mayLetActAs) and spend used it up, and either undoes
	// the other. A removal, suspension or disable waits for the write, or
	// it for them.
	issue := func(userID, approvedBy, workspaceID, clientID, scope string, grantedAt int64, spend func(store.Tx) (bool, error)) {
		access, prefix := auth.NewAPIToken()
		refresh := "qr_" + auth.Random(32)
		now := time.Now()
		scopes := ""
		if scope == "read" {
			scopes = "read"
		}
		var client core.OAuthClient
		if err := s.st.Get(ctx, &client, store.Eq("id", clientID)); err != nil {
			s.log.Warn("oauth token: the client's name is not known; the token gets a plain one", "err", err)
		}
		// A pair lasts accessLife, and not past the grant's end.
		expires := min(now.Add(accessLife).UnixMilli(), grantedAt+grantLife.Milliseconds())
		if expires <= now.UnixMilli() {
			fail("invalid_grant", "this client was let in more than 90 days ago; sign in again to let it in anew")
			return
		}
		issued := core.APIToken{ID: id.New(), WorkspaceID: workspaceID, UserID: userID, Name: firstNonEmpty(client.Name, "MCP client"), TokenHash: auth.Hash(access), Prefix: prefix,
			Scopes: scopes, Kind: core.TokenOAuth, ClientID: clientID, RefreshHash: auth.Hash(refresh), CreatedBy: approvedBy, CreatedAt: now.UnixMilli(),
			GrantedAt: grantedAt, ExpiresAt: expires}
		refusal := ""
		err := s.st.Write(ctx, workspaceID, func(tx store.Tx) error {
			stands, err := mayLetActAs(ctx, tx, approvedBy, userID)
			if err != nil || !stands {
				refusal = "whoever let this client in may no longer let it work as this member; sign in again"
				return cmp.Or(err, errRefused)
			}
			spent, err := spend(tx)
			if err != nil || !spent {
				refusal = "the code or refresh token is not valid or was already used; sign in again"
				return cmp.Or(err, errRefused)
			}
			return tx.Insert(ctx, issued)
		})
		switch {
		case errors.Is(err, errRefused):
			fail("invalid_grant", refusal)
			return
		case err != nil:
			s.log.Error("oauth token: no pair was issued", "err", err)
			fail("server_error", "the token could not be issued; try again")
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": (expires - now.UnixMilli()) / 1000,
			"refresh_token": refresh, "scope": firstNonEmpty(scope, "read write")})
	}
	switch form.Get("grant_type") {
	case "authorization_code":
		code, err := s.findOneTime(ctx, core.OneTimeOAuthCode, form.Get("code"))
		if _, refused := errors.AsType[*engine.Error](err); err != nil && !refused {
			s.log.Error("oauth token: the code could not be read", "err", err)
			fail("server_error", "the code could not be read; try again")
			return
		}
		if err != nil {
			fail("invalid_grant", "the code is not valid or was already used")
			return
		}
		var req authRequest
		if err := json.Unmarshal(code.Data, &req); err != nil {
			s.log.Error("oauth token: the stored request does not read", "err", err)
			fail("server_error", "the code could not be read")
			return
		}
		if !pkceVerifier.MatchString(form.Get("code_verifier")) {
			fail("invalid_grant", "code_verifier is 43 to 128 letters, digits and - . _ ~ (RFC 7636)")
			return
		}
		sum := sha256.Sum256([]byte(form.Get("code_verifier")))
		if req.ClientID != form.Get("client_id") || req.RedirectURI != form.Get("redirect_uri") || base64.RawURLEncoding.EncodeToString(sum[:]) != req.Challenge {
			fail("invalid_grant", "the client, redirect URI or code verifier does not match the request")
			return
		}
		// The grant was made when the person let the client in, as the code was made.
		issue(firstNonEmpty(req.ActAs, req.UserID), req.UserID, req.WorkspaceID, req.ClientID, req.Scope, code.CreatedAt,
			func(tx store.Tx) (bool, error) { return spendOneTime(ctx, tx, code) })
	case "refresh_token":
		var old core.APIToken
		there, err := store.Find(ctx, s.st, &old, store.Eq("refresh_hash", auth.Hash(form.Get("refresh_token"))), store.Null("revoked_at"))
		if err != nil {
			s.log.Error("oauth token: the refresh token could not be read", "err", err)
			fail("server_error", "the refresh token could not be read; try again")
			return
		}
		if !there ||
			old.CreatedAt < time.Now().Add(-refreshLife).UnixMilli() || (form.Get("client_id") != "" && form.Get("client_id") != old.ClientID) {
			fail("invalid_grant", "the refresh token is not valid; sign in again")
			return
		}
		if old.GrantedAt < time.Now().Add(-grantLife).UnixMilli() {
			fail("invalid_grant", "this client was let in more than 90 days ago; sign in again to let it in anew")
			return
		}
		scope := ""
		if old.Scopes == "read" {
			scope = "read"
		}
		// A refresh token works once: the old pair ends as the new one
		// starts. The revoke only takes a pair that is still live, so of
		// two refreshes racing with one token exactly one spends it.
		issue(old.UserID, old.CreatedBy, old.WorkspaceID, old.ClientID, scope, old.GrantedAt, func(tx store.Tx) (bool, error) {
			n, err := tx.Update(ctx, "api_tokens", map[string]any{"revoked_at": time.Now().UnixMilli()}, store.Eq("id", old.ID), store.Null("revoked_at"))
			return n == 1, err
		})
	default:
		fail("unsupported_grant_type", "use authorization_code or refresh_token")
	}
}

// errRefused ends a write that found what it was asked to do is not
// allowed, as opposed to one that failed.
var errRefused = errors.New("refused")

// mayLetActAs reports, inside a write to a workspace, whether the person
// approverID may let a client work as actorID there now, as the consent
// page would offer it (oauthActors): their account is live and not
// disabled, they are a member not suspended, and actorID is themselves, or
// an agent there they answer for, or any agent when they run the
// workspace, as long as they may write. A grant made before the person
// was recorded names the agent itself, and does not stand: its client
// signs in again.
func mayLetActAs(ctx context.Context, tx store.Tx, approverID, actorID string) (bool, error) {
	self, stands, err := standsIn(ctx, tx, approverID)
	if err != nil || !stands || self.Kind != core.KindPerson {
		return false, err
	}
	if actorID == approverID {
		return true, nil
	}
	var agent core.Member
	there, err := store.Find(ctx, tx, &agent, store.Eq("user_id", actorID), store.Eq("kind", core.KindAgent), store.Null("removed_at"), store.Null("suspended_at"))
	if err != nil || !there || engine.Effective(self, engine.Actor{}).ReadOnly {
		return false, err
	}
	if self.Role.AtLeast(core.RoleAdmin) {
		return true, nil
	}
	var agentUser core.User
	if err := tx.Get(ctx, &agentUser, store.Eq("id", actorID)); err != nil {
		return false, err
	}
	return agentUser.ResponsibleID == approverID, nil
}

// standsIn reports, inside a write to a workspace, whether userID may act
// there now: their account is live and not disabled, and they are a member
// not suspended. It gives their membership. The account's row is written
// first, so that a disable of it waits for this write, or this write for
// it and then sees it; a removal or suspension is a write to the workspace,
// which runs one at a time with this one.
func standsIn(ctx context.Context, tx store.Tx, userID string) (core.Member, bool, error) {
	var self core.Member
	var u core.User
	there, err := store.Find(ctx, tx, &u, store.Eq("id", userID), store.Live)
	if err != nil || !there || u.DisabledAt != 0 {
		return self, false, err
	}
	if n, err := tx.Update(ctx, "users", map[string]any{"updated_at": u.UpdatedAt}, store.Eq("id", userID), store.Null("disabled_at")); err != nil || n == 0 {
		return self, false, err
	}
	there, err = store.Find(ctx, tx, &self, store.Eq("user_id", userID), store.Null("removed_at"))
	return self, there && self.SuspendedAt == 0, err
}

// The shapes RFC 7636 gives PKCE: an S256 challenge is a SHA-256 in
// unpadded base64url, and a verifier 43 to 128 of its unreserved
// characters, so none is empty or made of a guessable few.
var (
	pkceChallenge = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	pkceVerifier  = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
)
