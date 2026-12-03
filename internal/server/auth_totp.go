package server

// Two-step verification: authenticator codes and recovery codes, and the
// rule of when a session owes its second step.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// checkSecond accepts an authenticator code or a recovery code.
func (s *Server) checkSecond(ctx context.Context, u core.User, code string) bool {
	code = strings.TrimSpace(code)
	if u.TOTPSecret == "" || code == "" {
		return false
	}
	// An app's secret that does not decrypt (the install's secret was
	// changed) takes no app code; a recovery code is checked all the same,
	// so the person is not locked out.
	secret, err := s.sealer.Open(u.TOTPSecret)
	if step, ok := auth.CheckTOTP(secret, code, time.Now()); err == nil && ok {
		// A code works once: remember the step it was used in.
		mark := core.OneTimeToken{ID: id.New(), Kind: core.OneTimeTOTPUsed, TokenHash: auth.Hash(fmt.Sprintf("totp:%s:%d", u.ID, step)), UserID: u.ID,
			CreatedAt: time.Now().UnixMilli(), ExpiresAt: time.Now().Add(5 * time.Minute).UnixMilli()}
		return s.st.Insert(ctx, mark) == nil
	}
	n, err := s.st.Update(ctx, "recovery_codes", map[string]any{"used_at": time.Now().UnixMilli()},
		store.Eq("user_id", u.ID), store.Eq("code_hash", auth.Hash(strings.ToLower(code))), store.Null("used_at"))
	return err == nil && n == 1
}

// hasSecondStep reports whether a person has a second step to give: an
// authenticator app, or a passkey while the install takes passkeys.
func (s *Server) hasSecondStep(ctx context.Context, u core.User) (bool, error) {
	if u.TOTPAt != 0 {
		return true, nil
	}
	if !s.settings.Bool(ctx, "auth.passkeys", true) {
		return false, nil
	}
	n, err := s.st.Count(ctx, "passkeys", store.Eq("user_id", u.ID))
	return n > 0, err
}

// secondStepOwed reports whether a sign-in of one step (a password, an
// outside account) owes a second: when the person has an authenticator
// app, or, where the install requires two steps, any second step at all.
// A passkey is then the second step (handleShowSecondSteps).
func (s *Server) secondStepOwed(ctx context.Context, u core.User) (bool, error) {
	if u.TOTPAt != 0 {
		return true, nil
	}
	if !s.settings.Bool(ctx, "auth.require_2fa", false) {
		return false, nil
	}
	return s.hasSecondStep(ctx, u)
}

// holdToTwoSteps refuses a session, wherever it goes, when the install
// requires two steps and its sign-in took one. What counts is how this
// session signed in, not what the account has set up: a person who has a
// second step owes it now (the session goes back to waiting for it, and
// the answer is the 401 a half-signed-in session gets); a person with none
// is sent to set one up, and let through only on the routes that do that
// (toSetUpSecondStep). A session that already owes its second step
// (sessionMayAct) or was made to take a picture (the request that made it
// was held here already) is not this rule's.
func (s *Server) holdToTwoSteps(ctx context.Context, x *c) error {
	if x.needs == firstStep || x.sess.Stage != core.SessionFull || x.sess.TwoStep {
		return nil
	}
	// Fails closed: when the rule or the second steps cannot be read, the answer is no.
	required, err := s.settings.CheckedBool(ctx, "auth.require_2fa", false)
	if err != nil || !required {
		return err
	}
	has, err := s.hasSecondStep(ctx, x.user)
	if err != nil {
		return err
	}
	if !has {
		if x.needs == toSetUpSecondStep {
			return nil
		}
		return &httpError{Status: 403, Code: "second_step_required", Message: "this install requires two-step verification: set it up in your profile first"}
	}
	if _, err := s.st.Update(ctx, "sessions", map[string]any{"stage": core.SessionMFA}, store.Eq("id", x.sess.ID)); err != nil {
		return err
	}
	return &httpError{Status: 401, Code: "second_step", Message: "this install requires two-step verification: finish signing in with your second step"}
}

// owesSecondStep reports whether err refuses a signed-in session for its
// second step: one it owes (sessionMayAct, holdToTwoSteps), or one it has
// to set up first where the install requires it.
func owesSecondStep(err error) bool {
	he, ok := errors.AsType[*httpError](err)
	return ok && (he.Code == "second_step" || he.Code == "second_step_required")
}

// tookTwoSteps marks the session as signed in with two steps, once the
// person in it set up their first second step: setting it up is that step.
// Someone who had one already gives it to sign in, not a new one.
func (s *Server) tookTwoSteps(ctx context.Context, x *c, hadOne bool) error {
	if hadOne || x.sess == nil {
		return nil
	}
	_, err := s.st.Update(ctx, "sessions", map[string]any{"two_step": true}, store.Eq("id", x.sess.ID))
	return err
}

// handleShowSecondSteps says how a session that owes its second step may
// give it: a code from the app, a passkey, or both.
func (s *Server) handleShowSecondSteps(x *c) error {
	ctx := x.ctx()
	passkey := false
	if s.settings.Bool(ctx, "auth.passkeys", true) {
		n, err := s.st.Count(ctx, "passkeys", store.Eq("user_id", x.user.ID))
		if err != nil {
			return err
		}
		passkey = n > 0
	}
	return x.ok(map[string]any{"code": x.user.TOTPAt != 0, "passkey": passkey})
}

type codeBody struct {
	Code     string `json:"code"`
	Password string `json:"password"`
}

// handleFinishSecondStep finishes a sign-in that is waiting for its second step.
func (s *Server) handleFinishSecondStep(x *c) error {
	var b codeBody
	if err := x.body(&b); err != nil {
		return err
	}
	if x.sess == nil || x.sess.TwoStep {
		return x.ok(map[string]any{"user": x.user})
	}
	ctx := x.ctx()
	if err := s.throttle(ctx, "mfa:"+x.user.ID, confirmTries, signInWindow); err != nil {
		return err
	}
	if !s.checkSecond(ctx, x.user, b.Code) {
		s.audit(x.r, "", x.user, "signin.second_step_failed", "user", x.user.ID, nil)
		return errUnauthorized("that code is not right; codes change every 30 seconds")
	}
	if _, err := s.st.Update(ctx, "sessions", map[string]any{"stage": core.SessionFull, "two_step": true}, store.Eq("id", x.sess.ID)); err != nil {
		return err
	}
	s.audit(x.r, "", x.user, "signin", "user", x.user.ID, map[string]string{"method": "password+code"})
	return x.ok(map[string]any{"user": x.user})
}

// handleStartTwoStepSetup makes a new secret for the person to add to their app. It is
// not in force until they prove the app works with handleEnableTwoStep.
func (s *Server) handleStartTwoStepSetup(x *c) error {
	if x.sess == nil {
		return errForbidden("two-step verification is set up by its person, signed in")
	}
	if x.user.TOTPAt != 0 {
		return &engine.Error{Code: engine.CodeConflict, Message: "two-step verification is already on; turn it off first to set up a new app"}
	}
	secret := auth.NewTOTPSecret()
	sealed, err := s.sealer.Seal(secret)
	if err != nil {
		return err
	}
	if _, err := s.st.Update(x.ctx(), "users", map[string]any{"totp_secret": sealed}, store.Eq("id", x.user.ID)); err != nil {
		return err
	}
	issuer := s.installName(x.ctx())
	return x.ok(map[string]any{"secret": secret, "url": auth.TOTPURL(issuer, accountName(x.user), secret)})
}

func (s *Server) newRecoveryCodes(ctx context.Context, userID string) ([]string, error) {
	codes := auth.NewRecoveryCodes()
	err := s.st.Atomic(ctx, func(db store.DB) error {
		if _, err := db.Delete(ctx, "recovery_codes", store.Eq("user_id", userID)); err != nil {
			return err
		}
		for _, code := range codes {
			if err := db.Insert(ctx, core.RecoveryCode{ID: id.New(), UserID: userID, CodeHash: auth.Hash(code), CreatedAt: time.Now().UnixMilli()}); err != nil {
				return err
			}
		}
		return nil
	})
	return codes, err
}

// handleEnableTwoStep turns two-step verification on once a code from the app
// checks out, and returns the recovery codes, shown this once.
func (s *Server) handleEnableTwoStep(x *c) error {
	var b codeBody
	if err := x.body(&b); err != nil {
		return err
	}
	ctx := x.ctx()
	if x.sess == nil || x.user.TOTPSecret == "" || x.user.TOTPAt != 0 {
		return errBad("start the setup first")
	}
	secret, err := s.sealer.Open(x.user.TOTPSecret)
	if err != nil {
		return err
	}
	if _, ok := auth.CheckTOTP(secret, b.Code, time.Now()); !ok {
		return &engine.Error{Code: engine.CodeInvalid, Field: "code", Message: "that code is not right; check the time on your phone and try the next code"}
	}
	hadOne, err := s.hasSecondStep(ctx, x.user)
	if err != nil {
		return err
	}
	if _, err := s.st.Update(ctx, "users", map[string]any{"totp_at": time.Now().UnixMilli()}, store.Eq("id", x.user.ID)); err != nil {
		return err
	}
	if err := s.tookTwoSteps(ctx, x, hadOne); err != nil {
		return err
	}
	codes, err := s.newRecoveryCodes(ctx, x.user.ID)
	if err != nil {
		return err
	}
	s.audit(x.r, "", x.user, "second_step.enabled", "user", x.user.ID, nil)
	return x.ok(map[string]any{"recovery_codes": codes})
}

// handleDisableTwoStep turns two-step verification off, confirmed with a
// current code or the password.
func (s *Server) handleDisableTwoStep(x *c) error {
	var b codeBody
	if err := x.body(&b); err != nil {
		return err
	}
	ctx := x.ctx()
	if x.sess == nil {
		return errForbidden("two-step verification is changed by its person, signed in")
	}
	if err := s.throttle(ctx, "mfa:"+x.user.ID, confirmTries, signInWindow); err != nil {
		return err
	}
	confirmed := s.checkSecond(ctx, x.user, b.Code)
	if !confirmed && x.user.PasswordHash != "" {
		var err error
		if confirmed, err = s.passwords.Check(ctx, x.user.PasswordHash, b.Password); err != nil {
			return err
		}
	}
	if !confirmed {
		return &engine.Error{Code: engine.CodeForbidden, Field: "code", Message: "confirm with a current code or your password"}
	}
	err := s.removeSecondStep(ctx, x.user.ID, "this install requires two-step verification; add a passkey before turning codes off", func(db store.DB) error {
		_, err := db.Update(ctx, "users", map[string]any{"totp_at": 0, "totp_secret": ""}, store.Eq("id", x.user.ID))
		return err
	})
	if err != nil {
		return err
	}
	// Without the app's secret the codes let nobody in; they go on the
	// next setup if not now.
	if _, err := s.st.Delete(ctx, "recovery_codes", store.Eq("user_id", x.user.ID)); err != nil {
		s.log.Warn("recovery codes not removed with two-step verification", "err", err)
	}
	s.audit(x.r, "", x.user, "second_step.disabled", "user", x.user.ID, nil)
	return x.ok(map[string]any{"ok": true})
}

// removeSecondStep takes away one of a person's second steps with remove,
// and refuses it, writing nothing, where the install requires two and the
// person would be left with none; message says what to do instead. It is
// one write that first writes the person's account row, so two removals at
// once take turns, and the second sees what the first left.
func (s *Server) removeSecondStep(ctx context.Context, userID, message string, remove func(store.DB) error) error {
	required, err := s.settings.CheckedBool(ctx, "auth.require_2fa", false)
	if err != nil {
		return err
	}
	passkeysCount := s.settings.Bool(ctx, "auth.passkeys", true) // as hasSecondStep counts them
	return s.st.Atomic(ctx, func(db store.DB) error {
		if _, err := db.Update(ctx, "users", map[string]any{"updated_at": time.Now().UnixMilli()}, store.Eq("id", userID)); err != nil {
			return err
		}
		if err := remove(db); err != nil || !required {
			return err
		}
		var u core.User
		if err := db.Get(ctx, &u, store.Eq("id", userID)); err != nil {
			return err
		}
		if u.TOTPAt != 0 {
			return nil
		}
		if passkeysCount {
			passkeys, err := db.Count(ctx, "passkeys", store.Eq("user_id", userID))
			if err != nil || passkeys > 0 {
				return err
			}
		}
		return errForbidden("%s", message)
	})
}

// handleRenewRecoveryCodes replaces the recovery codes with ten new ones.
func (s *Server) handleRenewRecoveryCodes(x *c) error {
	var b codeBody
	if err := x.body(&b); err != nil {
		return err
	}
	if x.sess == nil || x.user.TOTPAt == 0 {
		return errBad("two-step verification is not on")
	}
	if err := s.throttle(x.ctx(), "mfa:"+x.user.ID, confirmTries, signInWindow); err != nil {
		return err
	}
	if !s.checkSecond(x.ctx(), x.user, b.Code) {
		return &engine.Error{Code: engine.CodeForbidden, Field: "code", Message: "confirm with a current code"}
	}
	codes, err := s.newRecoveryCodes(x.ctx(), x.user.ID)
	if err != nil {
		return err
	}
	return x.ok(map[string]any{"recovery_codes": codes})
}
