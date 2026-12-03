package server_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/server"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// withGitHub turns sign-in with GitHub on, against fakeGitHub, which signs
// in as octocat.
func withGitHub(t *testing.T, s *site) {
	t.Helper()
	var seen []string
	gh := fakeGitHub(t, &seen)
	s.call(t, s.owner, "", "PUT", "/api/v1/admin/settings/auth.github", M{"enabled": true, "client_id": "Iv1.abc", "client_secret": "s3cret",
		"auth_url": gh.URL + "/login/oauth/authorize", "token_url": gh.URL + "/login/oauth/access_token", "api_url": gh.URL}, 200, nil)
}

// octocatAccount makes GitHub's octocat a member with no password, who
// came in by an invitation and signs in with GitHub.
func octocatAccount(t *testing.T, s *site) *http.Client {
	t.Helper()
	var inv struct{ Link string }
	s.call(t, s.owner, "", "POST", w+"/invites", M{"email": "octo@example.com"}, 201, &inv)
	token := inv.Link[strings.LastIndex(inv.Link, "/")+1:]
	b := browser()
	resp, err := b.Get(s.url + "/api/v1/auth/oauth/github/start?invite=" + token)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	s.call(t, b, "", "POST", "/api/v1/auth/invite/"+token, nil, 200, nil)
	return b
}

// notFollowing is hc stopping at each redirect, to read where it leads.
func notFollowing(hc *http.Client) *http.Client {
	stops := *hc
	stops.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &stops
}

// location is where a GET of address is redirected to.
func location(t *testing.T, hc *http.Client, address string) string {
	t.Helper()
	resp, err := hc.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.Header.Get("Location")
}

type signedInAs struct {
	User struct{ ID, Email string } `json:"user"`
}

// TestASignInFinishesOnlyInTheBrowserThatStartedIt: someone who starts a
// sign-in in their own browser and hands the provider's way back to another
// browser does not sign that browser in to their account (login CSRF).
func TestASignInFinishesOnlyInTheBrowserThatStartedIt(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		withGitHub(t, s)
		octocatAccount(t, s)
		attacker := notFollowing(browser())
		callback := location(t, attacker, location(t, attacker, s.url+"/api/v1/auth/oauth/github/start"))
		var before, after signedInAs
		s.call(t, s.owner, "", "GET", "/api/v1/auth/me", nil, 200, &before)
		if back := location(t, notFollowing(s.owner), callback); !strings.HasPrefix(back, "/login?error=") {
			t.Errorf("the victim's browser was sent to %q", back)
		}
		s.call(t, s.owner, "", "GET", "/api/v1/auth/me", nil, 200, &after)
		if after.User.ID != before.User.ID {
			t.Fatalf("the victim's browser is signed in as %s", after.User.Email)
		}
		// The browser that starts one finishes it.
		callback = location(t, attacker, location(t, attacker, s.url+"/api/v1/auth/oauth/github/start"))
		if back := location(t, attacker, callback); strings.HasPrefix(back, "/login") {
			t.Fatalf("the browser that started the sign-in was sent to %q", back)
		}
	})
}

// TestTwoSignInsStartedInOneBrowserEachFinish: a person starts signing in
// with a provider in two tabs; each finishes, in either order, as each
// keeps its own tie to the browser.
func TestTwoSignInsStartedInOneBrowserEachFinish(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		withGitHub(t, s)
		octocatAccount(t, s)
		b := notFollowing(browser())
		first := location(t, b, location(t, b, s.url+"/api/v1/auth/oauth/github/start"))
		second := location(t, b, location(t, b, s.url+"/api/v1/auth/oauth/github/start"))
		for _, callback := range []string{first, second} {
			if back := location(t, b, callback); strings.HasPrefix(back, "/login") {
				t.Fatalf("a sign-in started in this browser was sent to %q", back)
			}
		}

		// Over https the tie is a cookie of this host alone (__Host-), which
		// a site beside it on the same domain cannot set.
		secure := startSite(t, st, nil, func(cfg *server.Config) { cfg.BaseURL = "https://quadit.example" })
		resp, err := notFollowing(browser()).Get(secure.url + "/api/v1/auth/oauth/github/start")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		set := resp.Header.Get("Set-Cookie")
		if !strings.HasPrefix(set, "__Host-quadit_oauth_") || !strings.Contains(set, "Path=/;") || !strings.Contains(set, "Secure") || strings.Contains(set, "Domain") {
			t.Errorf("over https the sign-in's cookie is %q", set)
		}
	})
}

// TestAProviderIsConnectedOnlyToWhoIsSignedInWhereItFinishes: a person who
// starts connecting a provider and hands the provider's page to someone
// else does not get that someone's provider account connected to theirs
// (link CSRF): the sign-in finishes only where it started, and connects to
// the account signed in there.
func TestAProviderIsConnectedOnlyToWhoIsSignedInWhereItFinishes(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		withGitHub(t, s)
		bea, beaID := s.invitedPerson(t)
		toProvider := location(t, notFollowing(bea), s.url+"/api/v1/auth/oauth/github/start?link=1")
		victim := browser() // signed in to GitHub as octocat, not to Quadit
		resp, err := victim.Get(toProvider)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		var identities struct{ Identities []any }
		s.call(t, bea, "", "GET", "/api/v1/auth/identities", nil, 200, &identities)
		if len(identities.Identities) != 0 {
			t.Fatalf("octocat's GitHub was connected to Bea (%s): %v", beaID, identities.Identities)
		}
		// Bea's own browser connects her own.
		bea2 := notFollowing(bea)
		callback := location(t, bea2, location(t, bea2, s.url+"/api/v1/auth/oauth/github/start?link=1"))
		if back := location(t, bea2, callback); strings.HasPrefix(back, "/login") {
			t.Fatalf("connecting in Bea's own browser was sent to %q", back)
		}
		s.call(t, bea, "", "GET", "/api/v1/auth/identities", nil, 200, &identities)
		if len(identities.Identities) != 1 {
			t.Fatalf("Bea's own browser connected %d accounts", len(identities.Identities))
		}
	})
}

// TestASignInGoesBackOnlyToAPathOfTheApp: next and invite cannot send the
// browser to another site after signing in (/\host is another site to a
// browser).
func TestASignInGoesBackOnlyToAPathOfTheApp(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		withGitHub(t, s)
		octocatAccount(t, s)
		for _, q := range []string{"next=" + url.QueryEscape(`/\evil.example/x`), "next=" + url.QueryEscape("/x\t/evil.example"), "next=" + url.QueryEscape("//evil.example"),
			"invite=" + url.QueryEscape(`../\evil.example/x`), "invite=" + url.QueryEscape(`x/../../\evil.example`)} {
			b := notFollowing(browser())
			back := location(t, b, location(t, b, location(t, b, s.url+"/api/v1/auth/oauth/github/start?"+q)))
			if back != "/" {
				t.Errorf("%s: sent to %q", q, back)
			}
		}
		b := notFollowing(browser())
		if back := location(t, b, location(t, b, location(t, b, s.url+"/api/v1/auth/oauth/github/start?next=%2Fgames%2Finbox"))); back != "/games/inbox" {
			t.Errorf("a path of the app: sent to %q", back)
		}
	})
}

// TestATokenCannotChangeTheSignInAddress: a full personal token of an
// account with no password (one that signs in with GitHub) cannot change
// where a password reset is sent, which would let its holder take the
// account; the person signed in on a browser can.
func TestATokenCannotChangeTheSignInAddress(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		withGitHub(t, s)
		octo := octocatAccount(t, s)
		var token struct{ Token string }
		s.call(t, octo, "", "POST", w+"/tokens", M{"user": "me", "name": "cli"}, 201, &token)
		s.call(t, nil, token.Token, "PATCH", "/api/v1/auth/me", M{"email": "attacker@evil.example"}, 403, nil)
		s.call(t, nil, token.Token, "PATCH", "/api/v1/auth/me", M{"name": "Octo"}, 200, nil)
		var me signedInAs
		s.call(t, octo, "", "PATCH", "/api/v1/auth/me", M{"email": "octo@new.example"}, 200, &me)
		if me.User.Email != "octo@new.example" {
			t.Fatalf("signed in, the address became %q", me.User.Email)
		}
	})
}

// TestAProviderIsConnectedOnlyFromASessionSignedInInFull: connecting a
// provider starts and finishes only in a browser signed in in full. One
// signed out, or holding only a session made to take a picture of a page,
// is told to sign in, and is not signed in by the provider instead.
func TestAProviderIsConnectedOnlyFromASessionSignedInInFull(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		withGitHub(t, s)
		_, beaID := s.invitedPerson(t)
		signedOut := notFollowing(browser())
		if to := location(t, signedOut, s.url+"/api/v1/auth/oauth/github/start?link=1"); !strings.HasPrefix(to, "/login?error=") {
			t.Errorf("connecting from a browser signed out was sent to %q", to)
		}
		picture := browser()
		secret := auth.Random(32)
		if err := st.Insert(t.Context(), core.Session{ID: id.New(), TokenHash: auth.Hash(secret), UserID: beaID, Stage: core.SessionRender,
			CreatedAt: time.Now().UnixMilli(), ExpiresAt: time.Now().Add(time.Minute).UnixMilli()}); err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(s.url)
		picture.Jar.SetCookies(u, []*http.Cookie{{Name: "quadit_session", Value: secret}})
		if to := location(t, notFollowing(picture), s.url+"/api/v1/auth/oauth/github/start?link=1"); !strings.HasPrefix(to, "/login?error=") {
			t.Errorf("connecting from a session made to take a picture was sent to %q", to)
		}
	})
}

// TestABrowserKeepsTheTiesOfOnlyAFewSignIns: each sign-in started leaves
// the browser a cookie that ties it there; starting many does not pile
// them up past a few (they go with every request, and too many make it
// too large to be let through), and one called off at the provider is
// taken back.
func TestABrowserKeepsTheTiesOfOnlyAFewSignIns(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		withGitHub(t, s)
		octocatAccount(t, s)
		b := notFollowing(browser())
		ties := func() int {
			u, _ := url.Parse(s.url + "/api/v1/auth/oauth/github/callback")
			n := 0
			for _, ck := range b.Jar.Cookies(u) {
				if strings.Contains(ck.Name, "quadit_oauth_") {
					n++
				}
			}
			return n
		}
		var last string
		for range 10 {
			last = location(t, b, s.url+"/api/v1/auth/oauth/github/start")
		}
		if n := ties(); n > 3 {
			t.Errorf("after ten starts the browser holds %d ties", n)
		}
		// The newest still finishes.
		if back := location(t, b, location(t, b, last)); strings.HasPrefix(back, "/login") {
			t.Fatalf("the newest sign-in was sent to %q", back)
		}

		toProvider, err := url.Parse(location(t, b, s.url+"/api/v1/auth/oauth/github/start"))
		if err != nil {
			t.Fatal(err)
		}
		before := ties()
		location(t, b, s.url+"/api/v1/auth/oauth/github/callback?error=access_denied&state="+url.QueryEscape(toProvider.Query().Get("state")))
		if n := ties(); n != before-1 {
			t.Errorf("a sign-in called off leaves %d ties of %d", n, before)
		}
	})
}
