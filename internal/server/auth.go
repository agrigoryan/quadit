package server

// Sign-in with a password, sessions, and the signed-in person's own account.

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/plainjson"
	"github.com/agrigoryan/quadit/internal/store"
)

// authRoutes are the routes of the second step, password reset,
// registration and invitations, whose handlers are in auth_totp.go,
// auth_reset.go and auth_invites.go.
func (s *Server) authRoutes() []route {
	const w = "/api/v1/w/{ws}"
	return []route{
		{"GET /api/v1/auth/second-step", s.firstStepPassed(s.handleShowSecondSteps), "How a sign-in that waits for its second step may give it: {code, passkey}. A passkey is given by signing in with it.", "", "account"},
		{"POST /api/v1/auth/second-step", s.firstStepPassed(s.handleFinishSecondStep), "Finish signing in with an authenticator code or a recovery code. Body: {code}.", "", "account"},
		{"POST /api/v1/auth/totp/start", s.settingUpSecondStep(s.handleStartTwoStepSetup), "Begin setting up two-step codes; answers with the secret to scan.", "", "account"},
		{"POST /api/v1/auth/totp/enable", s.settingUpSecondStep(s.handleEnableTwoStep), "Turn two-step on with a first code. Body: {code}. Answers with recovery codes.", "", "account"},
		{"POST /api/v1/auth/totp/disable", s.signedIn(s.handleDisableTwoStep), "Turn two-step off. Body: {code} or {password}.", "", "account"},
		{"POST /api/v1/auth/recovery-codes", s.signedIn(s.handleRenewRecoveryCodes), "Make a new set of recovery codes. Body: {code}, a current code.", "", "account"},
		{"POST /api/v1/auth/reset/request", s.public(s.handleRequestPasswordReset), "Ask for a password reset by mail. Body: {email}.", "", "account"},
		{"POST /api/v1/auth/reset/confirm", s.public(s.handleConfirmPasswordReset), "Set a new password with the mailed token. Body: {token, password}.", "", "account"},
		{"POST /api/v1/auth/register", s.public(s.handleRegisterAccount), "Make an account, when open registration is on. Body: {name, email, password}.", "", "account"},
		{"GET /api/v1/auth/invite/{token}", s.public(s.handleShowInvite), "What an invitation is for.", "", "account"},
		{"POST /api/v1/auth/invite/{token}", s.public(s.handleAcceptInvite), "Accept an invitation, making an account if needed. Body: {name, email, password}.", "", "account"},
		{"GET " + w + "/invites", s.workspaceMember(s.handleListInvites), "Open invitations.", "", "admin"},
		{"POST " + w + "/invites", s.workspaceMember(s.handleCreateInvite), "Invite by link or email: {email, role, expires_days, max_uses, approval}. Allowed as member.add is; an approval for it has the args {user: email, role}.", "", "admin"},
		{"DELETE " + w + "/invites/{id}", s.workspaceMember(s.handleRevokeInvite), "Withdraw an invitation. Admins.", "", "admin"},
	}
}

const sessionLife = 30 * 24 * time.Hour

// Sign-in attempts are counted in windows of signInWindow: at most
// signInsPerIP from one address, and signInsPerEmail for one account.
const (
	signInWindow    = 15 * time.Minute
	signInsPerIP    = 30
	signInsPerEmail = 10
)

// accountRequestsPerHour is how many registrations, or requests for a reset
// link, one address may make in an hour.
const accountRequestsPerHour = 10

// confirmTries is how many times in signInWindow one person may give a
// password or a code to confirm who they are: the second step of a
// sign-in, and changes to the account's email, password and second step.
// One count for all of them, under "mfa:" and the person's id, so a stolen
// session gets no more guesses by spreading them.
const confirmTries = 8

// passwordsAtOnce is how many passwords the server hashes or checks at a
// time (auth.Passwords): 128 MB at most, and a sign-in waits a moment in a
// burst.
const passwordsAtOnce = 2

// throttle counts an attempt under a name and refuses when there were more
// than limit in the window. The count is in the database, so every server
// sharing it sees the same number. An attempt that cannot be counted is
// refused: a limit that cannot be checked lets nobody through.
func (s *Server) throttle(ctx context.Context, name string, limit int, window time.Duration) error {
	now, length := time.Now().Unix(), int64(window.Seconds())
	ends := (now/length + 1) * length
	hits, err := s.st.Incr(ctx, "rate_counters", "hits", 1, store.Eq("name", name), store.Eq("bucket", ends))
	if err != nil {
		return s.uncounted(name, err)
	}
	if hits == 1 { // the window's first attempt
		if err := clearEndedWindows(ctx, s.st, now); err != nil {
			s.log.Warn("old rate-limit windows not cleared; the next first attempt tries again", "err", err)
		}
	}
	if hits > int64(limit) {
		return &httpError{Status: 429, Code: "rate_limited", RetryAfter: int(ends - now), Message: "too many attempts; try again in a few minutes"}
	}
	return nil
}

// uncounted logs why an attempt could not be counted and refuses it.
func (s *Server) uncounted(name string, err error) error {
	kind, _, _ := strings.Cut(name, ":")
	s.log.Error("an attempt could not be counted, so it is refused", "limit", kind, "err", err)
	return &httpError{Status: 429, Code: "rate_limited", RetryAfter: uncountedRetry,
		Message: "attempts cannot be counted right now; try again in a few minutes"}
}

// uncountedRetry is how long, in seconds, a client is asked to wait when an
// attempt could not be counted.
const uncountedRetry = 60

// oneTime makes a short-lived secret and stores its hash with some data.
func (s *Server) oneTime(ctx context.Context, kind, userID string, data any, life time.Duration) (string, error) {
	token := auth.Random(32)
	now := time.Now()
	row := core.OneTimeToken{ID: id.New(), Kind: kind, TokenHash: auth.Hash(token), UserID: userID, CreatedAt: now.UnixMilli(), ExpiresAt: now.Add(life).UnixMilli()}
	if data != nil {
		row.Data = plainjson.Marshal(data)
	}
	return token, s.st.Insert(ctx, row)
}

// useOneTime spends a one-time secret. It works once and only while fresh: a
// secret that is unknown, stale or spent is a refusal (*engine.Error), and
// any other error is a failure to read or spend it.
func (s *Server) useOneTime(ctx context.Context, kind, token string) (core.OneTimeToken, error) {
	row, err := s.findOneTime(ctx, kind, token)
	if err != nil {
		return row, err
	}
	spent, err := spendOneTime(ctx, s.st, row)
	if err == nil && !spent {
		err = &engine.Error{Code: engine.CodeNotFound, Message: "this link was already used"}
	}
	return row, err
}

// findOneTime reads a one-time secret that is fresh and not spent yet,
// without spending it: unknown, stale or spent is a refusal (*engine.Error).
func (s *Server) findOneTime(ctx context.Context, kind, token string) (core.OneTimeToken, error) {
	var row core.OneTimeToken
	there, err := store.Find(ctx, s.st, &row, store.Eq("token_hash", auth.Hash(token)), store.Eq("kind", kind), store.Null("used_at"))
	if err != nil {
		return row, err
	}
	if !there || row.ExpiresAt < time.Now().UnixMilli() {
		return row, &engine.Error{Code: engine.CodeNotFound, Message: "this link is no longer valid; ask for a new one"}
	}
	return row, nil
}

// spendOneTime spends a one-time secret found with findOneTime in db,
// reporting false when it was spent meanwhile.
func spendOneTime(ctx context.Context, db store.DB, row core.OneTimeToken) (bool, error) {
	n, err := db.Update(ctx, "one_time_tokens", map[string]any{"used_at": time.Now().UnixMilli()}, store.Eq("id", row.ID), store.Null("used_at"))
	return n == 1, err
}

// startSession signs a person in on this browser. twoStep says the sign-in
// took both steps already: a passkey, or the desktop app's hand-off from a
// browser session that took two. After one step (a password, a provider's
// account) the session owes a second (stage mfa, which reaches only the
// firstStepPassed routes) when the person has one to give
// (secondStepOwed). A session this browser had is ended: a sign-in takes
// its place.
func (s *Server) startSession(x *c, u core.User, twoStep bool) error {
	sess, token, err := s.newSession(x, u, twoStep)
	if err != nil {
		return err
	}
	if err := s.storeSession(x.ctx(), x, s.st, sess); err != nil {
		return err
	}
	s.giveSession(x, sess, token)
	return nil
}

// newSession is the session startSession starts, and its token, not yet
// stored.
func (s *Server) newSession(x *c, u core.User, twoStep bool) (core.Session, string, error) {
	stage := core.SessionFull
	if !twoStep {
		owed, err := s.secondStepOwed(x.ctx(), u)
		if err != nil {
			return core.Session{}, "", err
		}
		if owed {
			stage = core.SessionMFA
		}
	}
	token := auth.Random(32)
	now := time.Now()
	ua := x.r.UserAgent()
	if len(ua) > 200 {
		ua = ua[:200]
	}
	return core.Session{ID: id.New(), TokenHash: auth.Hash(token), UserID: u.ID, Stage: stage, TwoStep: twoStep, IP: s.clientIP(x.r), UserAgent: ua,
		CreatedAt: now.UnixMilli(), LastSeenAt: now.UnixMilli(), ExpiresAt: now.Add(sessionLife).UnixMilli()}, token, nil
}

// storeSession writes a new session in db, ending the one this browser had.
func (s *Server) storeSession(ctx context.Context, x *c, db store.DB, sess core.Session) error {
	if ck, err := x.r.Cookie(sessionCookie); err == nil && ck.Value != "" {
		if _, err := db.Update(ctx, "sessions", map[string]any{"revoked_at": time.Now().UnixMilli()}, store.Eq("token_hash", auth.Hash(ck.Value)), store.Null("revoked_at")); err != nil {
			return err
		}
	}
	return db.Insert(ctx, sess)
}

// giveSession hands a stored session to this browser.
func (s *Server) giveSession(x *c, sess core.Session, token string) {
	http.SetCookie(x.w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: strings.HasPrefix(s.cfg.BaseURL, "https://"), Expires: time.UnixMilli(sess.ExpiresAt)})
	x.sess = &sess
}

// clearCookie takes the session cookie off this browser.
func (s *Server) clearCookie(x *c) {
	http.SetCookie(x.w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", HttpOnly: true, MaxAge: -1})
}

// handleShowSignInOptions tells the sign-in page what it can offer.
func (s *Server) handleShowSignInOptions(x *c) error {
	ctx := x.ctx()
	people, err := s.st.Count(ctx, "users", store.Eq("kind", core.KindPerson))
	if err != nil {
		return err
	}
	out := map[string]any{
		"setup_needed":                 people == 0,
		"password":                     s.settings.Bool(ctx, "auth.password", true),
		"passkeys":                     s.settings.Bool(ctx, "auth.passkeys", true),
		"registration":                 s.settings.Bool(ctx, "auth.registration", false),
		"anyone_can_create_workspaces": s.settings.Bool(ctx, "workspaces.anyone_can_create", true),
		"require_2fa":                  s.settings.Bool(ctx, "auth.require_2fa", false),
		"mail":                         s.mailReady(ctx),
		"version":                      s.cfg.Version,
		"name":                         s.installName(ctx),
		// The desktop app runs this server and sets it up itself.
		"setup_by_app": s.cfg.AppKey != "",
	}
	out["providers"] = s.providerList(ctx)
	return x.ok(out)
}

type setupBody struct {
	Name          string `json:"name"`
	Email         string `json:"email"`
	Password      string `json:"password"`
	WorkspaceName string `json:"workspace_name"`
	WorkspaceSlug string `json:"workspace_slug"`
}

// handleSetUpInstall makes the first person and the first workspace on a new
// install, and signs them in. It works once. On a server the desktop app
// runs, only that app may, with its key and the person's name alone
// (setUpByApp), so nothing else on the computer can make the first account.
func (s *Server) handleSetUpInstall(x *c) error {
	byApp := s.cfg.AppKey != ""
	if byApp && !s.isTheApp(x.r) {
		return errForbidden("this install is set up by the app that runs it")
	}
	var b setupBody
	if err := x.body(&b); err != nil {
		return err
	}
	ctx := x.ctx()
	// A quick answer, before a password is hashed for nothing: the set-up
	// itself refuses an install that has a person (engine.BootstrapArgs.Install).
	if n, err := s.st.Count(ctx, "users", store.Eq("kind", core.KindPerson)); err != nil || n > 0 {
		return &engine.Error{Code: engine.CodeConflict, Message: "this install is already set up; sign in instead"}
	}
	if b.WorkspaceSlug == "" {
		b.WorkspaceSlug = slugFrom(b.WorkspaceName)
	}
	setUp := s.setUpWithPassword
	if byApp {
		setUp = s.setUpByApp
	}
	ws, owner, err := setUp(ctx, b)
	if err != nil {
		return err
	}
	s.audit(x.r, ws.ID, owner, "install.setup", "workspace", ws.ID, nil)
	if err := s.startSession(x, owner, false); err != nil {
		return err
	}
	return x.json(201, map[string]any{"user": owner, "workspace": ws})
}

// setUpWithPassword makes the install's owner and first workspace from the
// set-up form: the owner signs in with their email and password, written in
// the same transaction, so a set-up never leaves an owner without it.
func (s *Server) setUpWithPassword(ctx context.Context, b setupBody) (core.Workspace, core.User, error) {
	var ws core.Workspace
	var owner core.User
	if strings.TrimSpace(b.Email) == "" {
		return ws, owner, &engine.Error{Code: engine.CodeInvalid, Field: "email", Message: "an email address is required: you sign in with it"}
	}
	if err := auth.CheckPasswordRules(b.Password); err != nil {
		return ws, owner, &engine.Error{Code: engine.CodeInvalid, Field: "password", Message: err.Error()}
	}
	hash, err := s.passwords.Hash(ctx, b.Password)
	if err != nil {
		return ws, owner, err
	}
	return s.eng.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: b.Name, OwnerEmail: b.Email, WorkspaceSlug: b.WorkspaceSlug, WorkspaceName: b.WorkspaceName,
		Install: true, Also: func(ctx context.Context, db store.DB, owner core.User) error {
			_, err := db.Update(ctx, "users", map[string]any{"password_hash": hash}, store.Eq("id", owner.ID))
			return err
		}})
}

func slugFrom(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 40 {
		out = strings.Trim(out[:40], "-")
	}
	if len(out) < 2 {
		out = "team"
	}
	return out
}

type loginBody struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// handleSignIn signs a person in with email and password. When they have a second
// step set up the session waits for it.
func (s *Server) handleSignIn(x *c) error {
	var b loginBody
	if err := x.body(&b); err != nil {
		return err
	}
	ctx := x.ctx()
	if on, err := s.settings.CheckedBool(ctx, "auth.password", true); err != nil {
		return err
	} else if !on {
		return errForbidden("signing in with a password is turned off on this install")
	}
	email := strings.ToLower(strings.TrimSpace(b.Email))
	if err := s.throttle(ctx, "login:ip:"+s.clientIP(x.r), signInsPerIP, signInWindow); err != nil {
		return err
	}
	if err := s.throttle(ctx, "login:email:"+email, signInsPerEmail, signInWindow); err != nil {
		return err
	}
	var u core.User
	there, err := store.Find(ctx, s.st, &u, store.Eq("email", email), store.Live)
	if err != nil {
		return err
	}
	// Checked whatever the account: with none, or none with a password,
	// the check takes as long and matches nothing.
	matches, err := s.passwords.Check(ctx, u.PasswordHash, b.Password)
	if err != nil {
		return err
	}
	if !there || u.Kind != core.KindPerson || !matches {
		s.audit(x.r, "", core.User{ID: u.ID, Name: email}, "signin.failed", "user", u.ID, nil)
		return errUnauthorized("wrong email or password")
	}
	if u.DisabledAt != 0 {
		return errUnauthorized("this account is disabled")
	}
	return s.finishSignIn(x, u, "password")
}

// finishSignIn starts the session after the first step and answers with
// the person, or with second_step when the session waits for it.
func (s *Server) finishSignIn(x *c, u core.User, method string) error {
	secondStep, err := s.signIn(x, u, method, method == "passkey") // a passkey whose device checked its holder is both steps at once (webauthn)
	if err != nil {
		return err
	}
	if secondStep {
		return x.ok(map[string]any{"second_step": true})
	}
	return x.ok(map[string]any{"user": u})
}

// signIn signs a person in on this browser once they have passed the first
// step by method (password, passkey, a provider's id, desktop, or app: the
// key of the app that runs this server), and
// records the sign-in. twoStep says that step was both (startSession). It
// reports whether the session still waits for the second step.
func (s *Server) signIn(x *c, u core.User, method string, twoStep bool) (secondStep bool, err error) {
	if err := s.startSession(x, u, twoStep); err != nil {
		return false, err
	}
	if x.sess.Stage == core.SessionMFA {
		return true, nil
	}
	s.audit(x.r, "", u, "signin", "user", u.ID, map[string]string{"method": method})
	if _, err := s.st.Update(x.ctx(), "users", map[string]any{"last_seen_at": time.Now().UnixMilli()}, store.Eq("id", u.ID)); err != nil {
		s.log.Warn("last seen not recorded at sign-in", "err", err) // the next request records it
	}
	return false, nil
}

// handleSignOut ends the browser's session. When the session cannot be
// ended the cookie is still cleared, and the answer says it failed.
func (s *Server) handleSignOut(x *c) error {
	if ck, err := x.r.Cookie(sessionCookie); err == nil {
		if _, err := s.st.Update(x.ctx(), "sessions", map[string]any{"revoked_at": time.Now().UnixMilli()}, store.Eq("token_hash", auth.Hash(ck.Value))); err != nil {
			s.clearCookie(x)
			return err
		}
		s.accessChanged()
	}
	s.clearCookie(x)
	return x.ok(map[string]any{"ok": true})
}

// accountName is what an authenticator app or a passkey lists an account
// as: its email address, or its name when it has none (an install's owner
// the desktop app made).
func accountName(u core.User) string {
	if u.Email == "" {
		return u.Name
	}
	return u.Email
}

type membership struct {
	ID     string    `json:"id"`
	Slug   string    `json:"slug"`
	Name   string    `json:"name"`
	Icon   string    `json:"icon,omitempty"`
	Role   core.Role `json:"role"`
	Handle string    `json:"handle"`
}

func (s *Server) memberships(ctx context.Context, userID string) ([]membership, error) {
	var ms []core.Member
	if err := s.st.List(ctx, &ms, store.Where(store.Eq("user_id", userID), store.Null("removed_at"))); err != nil {
		return nil, err
	}
	out := []membership{}
	for _, m := range ms {
		var ws core.Workspace
		// A workspace that was deleted is left out.
		there, err := store.Find(ctx, s.st, &ws, store.Eq("id", m.WorkspaceID), store.Live)
		if err != nil {
			return nil, err
		}
		if !there {
			continue
		}
		out = append(out, membership{ID: ws.ID, Slug: ws.Slug, Name: ws.Name, Icon: ws.Icon, Role: m.Role, Handle: m.Handle})
	}
	return out, nil
}

// handleShowAccount says who is signed in and which workspaces they are in.
func (s *Server) handleShowAccount(x *c) error {
	ws, err := s.memberships(x.ctx(), x.user.ID)
	if err != nil {
		return err
	}
	passkeys, err := s.st.Count(x.ctx(), "passkeys", store.Eq("user_id", x.user.ID))
	if err != nil {
		return err
	}
	return x.ok(map[string]any{"user": x.user, "workspaces": ws, "has_password": x.user.PasswordHash != "", "passkeys": passkeys})
}

type profileBody struct {
	Name     *string          `json:"name"`
	Avatar   *string          `json:"avatar"`
	Timezone *string          `json:"timezone"`
	Theme    *string          `json:"theme"`
	Locale   *string          `json:"locale"`
	Notify   *json.RawMessage `json:"notify"`
	// Transcript is how much of agents' work the person's timelines show.
	Transcript *string `json:"transcript"`
	// Email changes the sign-in address; Password must then be the current
	// password, when the account has one.
	Email    *string `json:"email"`
	Password string  `json:"password"`
}

// handleUpdateProfile changes the signed-in person's own profile.
func (s *Server) handleUpdateProfile(x *c) error {
	var b profileBody
	if err := x.body(&b); err != nil {
		return err
	}
	if !x.hasFullAccess() || x.user.Kind != core.KindPerson {
		return errForbidden("a profile is changed by its person: signed in, or with a personal token that is not narrowed")
	}
	ctx := x.ctx()
	set, memberSet, err := profileChanges(b)
	if err != nil {
		return err
	}
	if err := s.changeEmail(x, b, set); err != nil {
		return err
	}
	if len(set) == 0 {
		return s.handleShowAccount(x)
	}
	set["updated_at"] = time.Now().UnixMilli()
	if _, err := s.st.Update(ctx, "users", set, store.Eq("id", x.user.ID)); err != nil {
		return err
	}
	if len(memberSet) > 0 {
		if err := s.copyToMemberships(ctx, x.user.ID, memberSet); err != nil {
			return err
		}
	}
	if err := s.st.Get(ctx, &x.user, store.Eq("id", x.user.ID)); err != nil {
		return err
	}
	return s.handleShowAccount(x)
}

// profileChanges checks a profile change and gives the columns it sets on
// the person, and those of them also copied onto each membership. The
// email address is changeEmail's.
func profileChanges(b profileBody) (set, memberSet map[string]any, err error) {
	set, memberSet = map[string]any{}, map[string]any{}
	if b.Name != nil {
		name := strings.TrimSpace(*b.Name)
		if name == "" {
			return nil, nil, errBad("a name cannot be empty")
		}
		set["name"], memberSet["name"] = name, name
	}
	if b.Avatar != nil {
		set["avatar"], memberSet["avatar"] = *b.Avatar, *b.Avatar
	}
	if b.Timezone != nil {
		if _, err := time.LoadLocation(*b.Timezone); err != nil {
			return nil, nil, errBad("%q is not a time zone: use a name like Europe/Berlin", *b.Timezone)
		}
		set["timezone"] = *b.Timezone
	}
	if b.Theme != nil {
		if !slices.Contains([]string{"", "light", "dark", "system"}, *b.Theme) {
			return nil, nil, errBad("theme is light, dark or system")
		}
		set["theme"] = *b.Theme
	}
	if b.Locale != nil {
		set["locale"] = *b.Locale
	}
	if b.Transcript != nil {
		if !slices.Contains([]string{core.TranscriptAll, core.TranscriptQuiet, core.TranscriptMessages}, *b.Transcript) {
			return nil, nil, &engine.Error{Code: engine.CodeInvalid, Field: "transcript", Message: "transcript is all, quiet or messages"}
		}
		set["transcript"] = *b.Transcript
	}
	if b.Notify != nil {
		set["notify"] = *b.Notify
	}
	return set, memberSet, nil
}

// changeEmail checks a new sign-in address, confirmed with the current
// password, and adds it to set. The change is written to the audit log.
// Only a person signed in on a browser changes it: the address is where a
// password reset goes, so a token that could change it (on an account
// with no password to confirm with) could take the account.
func (s *Server) changeEmail(x *c, b profileBody, set map[string]any) error {
	if b.Email == nil || strings.EqualFold(strings.TrimSpace(*b.Email), x.user.Email) {
		return nil
	}
	if x.sess == nil {
		return &engine.Error{Code: engine.CodeForbidden, Field: "email", Message: "the sign-in address is changed by its person, signed in on a browser, not with a token"}
	}
	email := strings.ToLower(strings.TrimSpace(*b.Email))
	if !strings.Contains(email, "@") || strings.ContainsAny(email, " \t\n<>") {
		return &engine.Error{Code: engine.CodeInvalid, Field: "email", Message: "that is not an email address"}
	}
	if err := s.throttle(x.ctx(), "mfa:"+x.user.ID, confirmTries, signInWindow); err != nil {
		return err
	}
	if x.user.PasswordHash != "" {
		if ok, err := s.passwords.Check(x.ctx(), x.user.PasswordHash, b.Password); err != nil {
			return err
		} else if !ok {
			return &engine.Error{Code: engine.CodeForbidden, Field: "password", Message: "confirm with your current password"}
		}
	}
	if n, err := s.st.Count(x.ctx(), "users", store.Eq("email", email), store.Live); err != nil {
		return err
	} else if n > 0 {
		return &engine.Error{Code: engine.CodeConflict, Field: "email", Message: "another account uses this address"}
	}
	set["email"] = email
	s.audit(x.r, "", x.user, "email.changed", "user", x.user.ID, map[string]string{"from": x.user.Email, "to": email})
	return nil
}

// copyToMemberships copies a person's name and avatar onto each of their
// memberships, telling each workspace so open browsers show the change.
func (s *Server) copyToMemberships(ctx context.Context, userID string, memberSet map[string]any) error {
	ms, err := s.memberships(ctx, userID)
	if err != nil {
		return err
	}
	for _, m := range ms {
		err := s.eng.System(ctx, m.ID, userID, func(sys *engine.Sys) error {
			if _, err := sys.Tx().Update(ctx, "members", memberSet, store.Eq("user_id", userID)); err != nil {
				return err
			}
			changes := map[string]core.FieldChange{}
			for k, v := range memberSet {
				changes[k] = core.FieldChange{To: v}
			}
			return sys.Emit(engine.SysEvent{Type: "member.updated", Entity: "member", EntityID: userID, ScopeType: "workspace", ScopeID: m.ID,
				Data: core.EventData{ID: userID, Changes: changes}})
		})
		if err != nil {
			return err
		}
	}
	return nil
}

type passwordBody struct {
	Current string `json:"current"`
	New     string `json:"new"`
}

// handleChangePassword changes the signed-in person's password, confirmed
// with the current one, and signs out their other browsers.
func (s *Server) handleChangePassword(x *c) error {
	var b passwordBody
	if err := x.body(&b); err != nil {
		return err
	}
	if x.sess == nil {
		return errForbidden("a password is changed by its person, signed in")
	}
	ctx := x.ctx()
	if err := s.throttle(ctx, "mfa:"+x.user.ID, confirmTries, signInWindow); err != nil {
		return err
	}
	if x.user.PasswordHash != "" {
		if ok, err := s.passwords.Check(ctx, x.user.PasswordHash, b.Current); err != nil {
			return err
		} else if !ok {
			return &engine.Error{Code: engine.CodeForbidden, Field: "current", Message: "the current password is wrong"}
		}
	}
	if err := auth.CheckPasswordRules(b.New); err != nil {
		return &engine.Error{Code: engine.CodeInvalid, Field: "new", Message: err.Error()}
	}
	hash, err := s.passwords.Hash(ctx, b.New)
	if err != nil {
		return err
	}
	// Every other browser is signed out, in the same write: the password
	// does not change while they stay signed in.
	err = s.setPassword(ctx, x.user.ID, hash, store.Ne("id", x.sess.ID))
	if err != nil {
		return err
	}
	s.accessChanged()
	s.audit(x.r, "", x.user, "password.changed", "user", x.user.ID, nil)
	return x.ok(map[string]any{"ok": true})
}

// setPassword changes a person's password and, in the same write, ends
// their sessions; which narrows the sessions that end.
func (s *Server) setPassword(ctx context.Context, userID, hash string, which ...store.Cond) error {
	return s.st.Atomic(ctx, func(db store.DB) error { return setPasswordIn(ctx, db, userID, hash, which...) })
}

// setPasswordIn is setPassword in a write already begun.
func setPasswordIn(ctx context.Context, db store.DB, userID, hash string, which ...store.Cond) error {
	if _, err := db.Update(ctx, "users", map[string]any{"password_hash": hash}, store.Eq("id", userID)); err != nil {
		return err
	}
	where := append([]store.Cond{store.Eq("user_id", userID)}, which...)
	_, err := db.Update(ctx, "sessions", map[string]any{"revoked_at": time.Now().UnixMilli()}, append(where, store.Null("revoked_at"))...)
	return err
}

func (s *Server) handleListSessions(x *c) error {
	var ss []core.Session
	now := time.Now().UnixMilli()
	if err := s.st.List(x.ctx(), &ss, store.Q{Where: []store.Cond{store.Eq("user_id", x.user.ID), store.Null("revoked_at"), store.Gt("expires_at", now)}, Order: "-last_seen_at"}); err != nil {
		return err
	}
	type out struct {
		core.Session
		Current bool `json:"current"`
	}
	list := make([]out, len(ss))
	for i, se := range ss {
		list[i] = out{Session: se, Current: x.sess != nil && se.ID == x.sess.ID}
	}
	return x.ok(map[string]any{"sessions": list})
}

func (s *Server) handleRevokeSession(x *c) error {
	n, err := s.st.Update(x.ctx(), "sessions", map[string]any{"revoked_at": time.Now().UnixMilli()},
		store.Eq("id", x.r.PathValue("id")), store.Eq("user_id", x.user.ID))
	if err != nil {
		return err
	}
	s.accessChanged()
	if n == 0 {
		return errNotFound("session")
	}
	return x.ok(map[string]any{"ok": true})
}

type workspaceBody struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// handleCreateWorkspace makes another workspace on the install, owned by the
// person signed in.
func (s *Server) handleCreateWorkspace(x *c) error {
	var b workspaceBody
	if err := x.body(&b); err != nil {
		return err
	}
	if x.user.Kind != core.KindPerson || !x.hasFullAccess() {
		return errForbidden("a workspace is created by a person: signed in, or with a personal token that is not narrowed")
	}
	if !x.user.IsAdmin {
		if anyone, err := s.settings.CheckedBool(x.ctx(), "workspaces.anyone_can_create", true); err != nil {
			return err
		} else if !anyone {
			return errForbidden("only an install admin can create workspaces here")
		}
	}
	if b.Slug == "" {
		b.Slug = slugFrom(b.Name)
	}
	ws, _, err := s.eng.Bootstrap(x.ctx(), engine.BootstrapArgs{OwnerID: x.user.ID, WorkspaceSlug: b.Slug, WorkspaceName: b.Name})
	if err != nil {
		return err
	}
	s.audit(x.r, ws.ID, x.user, "workspace.created", "workspace", ws.ID, nil)
	return x.json(201, ws)
}
