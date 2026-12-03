package server_test

import (
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestARecoveryCodeWorksWhenTheAppsSecretNoLongerOpens: after the install's
// secret is changed, the authenticator app's secret no longer decrypts, so
// no app code is taken; a recovery code still is, as the install guide
// says, so the person is not locked out, and sets the app up again.
func TestARecoveryCodeWorksWhenTheAppsSecretNoLongerOpens(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		var setup struct{ Secret string }
		s.call(t, s.owner, "", "POST", "/api/v1/auth/totp/start", M{}, 200, &setup)
		var enabled struct {
			Codes []string `json:"recovery_codes"`
		}
		s.call(t, s.owner, "", "POST", "/api/v1/auth/totp/enable", M{"code": auth.TOTPCode(setup.Secret, time.Now())}, 200, &enabled)

		other, _ := auth.NewSealer([]byte("the secret before it was changed, long enough"))
		sealed, _ := other.Seal(setup.Secret)
		if _, err := st.Update(t.Context(), "users", M{"totp_secret": sealed}, store.Eq("email", "owner@example.com")); err != nil {
			t.Fatal(err)
		}
		b := browser()
		s.call(t, b, "", "POST", "/api/v1/auth/login", M{"email": "owner@example.com", "password": "correct-horse-battery"}, 200, nil)
		s.call(t, b, "", "POST", "/api/v1/auth/second-step", M{"code": auth.TOTPCode(setup.Secret, time.Now())}, 401, nil)
		s.call(t, b, "", "POST", "/api/v1/auth/second-step", M{"code": enabled.Codes[0]}, 200, nil)
		s.call(t, b, "", "GET", "/api/v1/auth/me", nil, 200, nil)

		// Signed in so, the person turns the old app off, with their
		// password or another recovery code, and sets it up again.
		s.call(t, b, "", "POST", "/api/v1/auth/totp/disable", M{"code": enabled.Codes[1]}, 200, nil)
		var again struct{ Secret string }
		s.call(t, b, "", "POST", "/api/v1/auth/totp/start", M{}, 200, &again)
		s.call(t, b, "", "POST", "/api/v1/auth/totp/enable", M{"code": auth.TOTPCode(again.Secret, time.Now())}, 200, nil)
		b2 := browser()
		s.call(t, b2, "", "POST", "/api/v1/auth/login", M{"email": "owner@example.com", "password": "correct-horse-battery"}, 200, nil)
		s.call(t, b2, "", "POST", "/api/v1/auth/second-step", M{"code": auth.TOTPCode(again.Secret, time.Now())}, 200, nil)
	})
}
