package server_test

import (
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// oauthGrant is what an MCP client holds once a person let it in.
type oauthGrant struct {
	Access    string `json:"access_token"`
	Refresh   string `json:"refresh_token"`
	ExpiresIn int    `json:"expires_in"`
}

// consentOption is one name the consent page offers a client to work as.
var consentOption = regexp.MustCompile(`<option value="([^"]+)">([^<]+)</option>`)

// consentOptions opens the consent page for a new client as the person
// signed in on hc, and gives what it offers (label -> value), and how to
// finish the flow with one of them.
func consentOptions(t *testing.T, s *site, hc *http.Client) (offered map[string]string, finish func(as string) oauthGrant) {
	t.Helper()
	offered, approve := consentFlow(t, s, hc)
	return offered, func(as string) oauthGrant {
		t.Helper()
		var g oauthGrant
		approve(as)(200, &g)
		return g
	}
}

// consentFlow is consentOptions in two steps: approve answers the consent
// page, and gives how to trade the code for a pair, expecting want.
func consentFlow(t *testing.T, s *site, hc *http.Client) (offered map[string]string, approve func(as string) (exchange func(want int, out *oauthGrant))) {
	t.Helper()
	return consentFlowProving(t, s, hc, "a-long-random-verifier-string-for-pkce-0123456789")
}

// consentFlowProving is consentFlow whose client proves its code with
// verifier.
func consentFlowProving(t *testing.T, s *site, hc *http.Client, verifier string) (offered map[string]string, approve func(as string) (exchange func(want int, out *oauthGrant))) {
	t.Helper()
	redirect := "http://localhost:9999/callback"
	var cl struct {
		ID string `json:"client_id"`
	}
	s.call(t, nil, "", "POST", "/oauth/register", M{"client_name": "C", "redirect_uris": []string{redirect}}, 201, &cl)
	sum := sha256.Sum256([]byte(verifier))
	page, err := hc.Get(s.url + "/oauth/authorize?" + url.Values{"response_type": {"code"}, "client_id": {cl.ID}, "redirect_uri": {redirect},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}}.Encode())
	if err != nil {
		t.Fatal(err)
	}
	html, _ := io.ReadAll(page.Body)
	page.Body.Close()
	offered = map[string]string{}
	for _, m := range consentOption.FindAllStringSubmatch(string(html), -1) {
		offered[m[2]] = m[1]
	}
	request := regexp.MustCompile(`name="request" value="([^"]+)"`).FindStringSubmatch(string(html))
	if request == nil {
		t.Fatalf("no consent page: %s", html)
	}
	return offered, func(as string) func(int, *oauthGrant) {
		t.Helper()
		done, err := notFollowing(hc).PostForm(s.url+"/oauth/authorize", url.Values{"request": {request[1]}, "as": {as}, "answer": {"allow"}})
		if err != nil {
			t.Fatal(err)
		}
		done.Body.Close()
		loc, _ := url.Parse(done.Header.Get("Location"))
		return func(want int, out *oauthGrant) {
			t.Helper()
			var into any
			if out != nil {
				into = out
			}
			s.tokenCall(t, url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")}, "client_id": {cl.ID},
				"redirect_uri": {redirect}, "code_verifier": {verifier}}, want, into)
		}
	}
}

// agentOffered is the value of the option for the agent with handle, or "".
func agentOffered(offered map[string]string, handle string) string {
	for label, value := range offered {
		if strings.Contains(label, "@"+handle+")") {
			return value
		}
	}
	return ""
}

// TestAClientLetInAsAnAgentStandsOnlyWhileItsPersonMay: a person lets a
// client work as the agent they answer for; once they are removed the
// grant's refresh is refused, and the API token they made for the agent
// ends with them. A person who may only read is not offered the agent.
func TestAClientLetInAsAnAgentStandsOnlyWhileItsPersonMay(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		bea, beaID := s.invitedPerson(t)
		s.change(t, s.owner, "", "agent.create", M{"name": "Bea's helper", "handle": "beas-helper", "responsible": beaID, "scope": M{"needs_approval": []string{}}})
		var made struct{ Token string }
		s.call(t, bea, "", "POST", w+"/tokens", M{"user": "@beas-helper", "name": "cli"}, 201, &made)
		offered, finish := consentOptions(t, s, bea)
		as := agentOffered(offered, "beas-helper")
		if as == "" {
			t.Fatalf("Bea is not offered her agent: %v", offered)
		}
		grant := finish(as)
		var again oauthGrant
		s.tokenCall(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {grant.Refresh}}, 200, &again)

		// Read-only now: the agent is not offered, and a token she makes for
		// it may only read.
		s.change(t, s.owner, "", "member.update", M{"id": "@bea", "scope": M{"read_only": true}})
		if offered, _ := consentOptions(t, s, bea); agentOffered(offered, "beas-helper") != "" {
			t.Errorf("read-only Bea is offered her agent: %v", offered)
		}
		s.call(t, bea, "", "POST", w+"/tokens", M{"user": "@beas-helper", "name": "esc"}, 403, nil)
		var readToken struct{ Token string }
		s.call(t, bea, "", "POST", w+"/tokens", M{"user": "@beas-helper", "name": "reads", "read_only": true}, 201, &readToken)
		s.call(t, nil, readToken.Token, "POST", w+"/changes", M{"id": id.New(), "type": "task.create", "args": M{"project": "SVA", "title": "x"}}, 403, nil)
		// And the grant she made stands no longer either.
		s.tokenCall(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {again.Refresh}}, 400, nil)

		// Removed: what she made for the agent ends.
		s.change(t, s.owner, "", "member.update", M{"id": "@bea", "scope": M{"read_only": false}})
		_, finish = consentOptions(t, s, bea)
		grant = finish(as)
		s.change(t, s.owner, "", "member.remove", M{"id": "@bea"})
		s.call(t, nil, made.Token, "GET", w+"/me", nil, 401, nil)
		s.call(t, nil, grant.Access, "GET", w+"/me", nil, 401, nil)
		s.tokenCall(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {grant.Refresh}}, 400, nil)
	})
}

// TestWhatAPersonMadeForAgentsEndsWithTheirStanding: suspending a member,
// or disabling their account, ends the tokens they made for agents, while
// the agent's other tokens and the suspended member's own are kept.
func TestWhatAPersonMadeForAgentsEndsWithTheirStanding(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		bea, beaID := s.invitedPerson(t)
		s.change(t, s.owner, "", "agent.create", M{"name": "Bea's helper", "handle": "beas-helper", "responsible": beaID})
		mint := func(hc *http.Client, user string) string {
			var made struct{ Token string }
			s.call(t, hc, "", "POST", w+"/tokens", M{"user": user, "name": "t"}, 201, &made)
			return made.Token
		}
		byBea, ownersAgentToken, beasOwn := mint(bea, "@beas-helper"), mint(s.owner, "@beas-helper"), mint(bea, "me")
		s.change(t, s.owner, "", "member.update", M{"id": "@bea", "suspended": true})
		s.call(t, nil, byBea, "GET", w+"/me", nil, 401, nil)
		s.call(t, nil, ownersAgentToken, "GET", w+"/me", nil, 200, nil)
		s.change(t, s.owner, "", "member.update", M{"id": "@bea", "suspended": false})
		s.call(t, nil, beasOwn, "GET", w+"/me", nil, 200, nil)

		again := mint(bea, "@beas-helper")
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/users/"+beaID, M{"disabled": true}, 200, nil)
		s.call(t, nil, again, "GET", w+"/me", nil, 401, nil)
		s.call(t, nil, ownersAgentToken, "GET", w+"/me", nil, 200, nil)
	})
}

// TestAClientIsSentBackOnlyToTheWebOrItsOwnApp: a client registers redirect
// URIs of https, http on the person's own machine, or its app's own scheme,
// as Cursor registers cursor://… beside https and localhost ones; never a
// scheme the browser runs or reads itself, nor one with a fragment or a
// name and password. One to an app's scheme asks for S256 PKCE by name, and
// the consent page's form may post there.
func TestAClientIsSentBackOnlyToTheWebOrItsOwnApp(t *testing.T) {
	t.Parallel()
	s := newSite(t, testdb.SQLite(t))
	for _, u := range []string{"javascript:alert(1)//", "JavaScript://x/%0aalert(1)", "data:text/html,x", "vbscript:x", "blob:https://x/y", "about:blank",
		"http://evil.example/cb", "file:///etc/passwd", "/relative", "cursor://anysphere.cursor-mcp/cb#x", "https://u:p@client.example/cb", "cursor://u@x/cb",
		"ms-windows-store://pdp/?ProductId=x", "MS-Settings://display", "ms-msdt://x", "search-ms://query=x", "shell://x", "mailto://x", "tel://1",
		"itms-services://?action=download", "x-apple.systempreferences://x", "smb://host/share", "steam://run/1", "intent://x/cb", "ssh://host/x"} {
		s.call(t, nil, "", "POST", "/oauth/register", M{"client_name": "C", "redirect_uris": []string{u}}, 400, nil)
	}
	for _, u := range []string{"https://client.example/cb", "http://localhost:9999/cb", "http://127.0.0.1:1/cb", "http://[::1]:2/cb", "com.example.app:/oauth/cb",
		"vscode://publisher.ext/cb", "some-app-we-never-heard-of://cb"} {
		s.call(t, nil, "", "POST", "/oauth/register", M{"client_name": "C", "redirect_uris": []string{u}}, 201, nil)
	}
	app := "cursor://anysphere.cursor-mcp/oauth/callback"
	var cl struct {
		ID string `json:"client_id"`
	}
	s.call(t, nil, "", "POST", "/oauth/register", M{"client_name": "Cursor", "redirect_uris": []string{app, "https://cursor.example/cb", "http://localhost:4567/cb"}}, 201, &cl)
	authorize := func(method string) *http.Response {
		t.Helper()
		q := url.Values{"response_type": {"code"}, "client_id": {cl.ID}, "redirect_uri": {app}, "code_challenge": {"E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGW3Sj4o4Q"}}
		if method != "" {
			q.Set("code_challenge_method", method)
		}
		resp, err := s.owner.Get(s.url + "/oauth/authorize?" + q.Encode())
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	if resp := authorize(""); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("an app's scheme without S256 named: %d", resp.StatusCode)
	}
	resp := authorize("S256")
	if csp := resp.Header.Get("Content-Security-Policy"); resp.StatusCode != http.StatusOK || !strings.Contains(csp, "form-action 'self' cursor:") {
		t.Errorf("the consent page for an app's scheme: %d, %q", resp.StatusCode, csp)
	}
}

// TestCallsThatNeedNoSignInAreLimitedPerAddress: the token endpoint and
// GitHub's hook are limited per address as the other calls without a
// sign-in are, so guessing at them is slowed.
func TestCallsThatNeedNoSignInAreLimitedPerAddress(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.call(t, s.owner, "", "PUT", "/api/v1/admin/settings/limits.api_per_minute", 10, 200, nil)
		for _, path := range []string{"/oauth/token", "/hooks/github/nothing"} {
			limited := false
			for range 12 {
				resp, err := http.PostForm(s.url+path, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"guess"}})
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				limited = limited || resp.StatusCode == http.StatusTooManyRequests
			}
			if !limited {
				t.Errorf("%s was never limited", path)
			}
		}
	})
}

// TestAGrantEndsAWhileAfterItWasMadeHoweverOftenRenewed: each refresh
// gives a new pair that carries on when the person let the client in, and
// past the grant's lifetime from then a refresh is refused, so the person
// is asked again.
func TestAGrantEndsAWhileAfterItWasMadeHoweverOftenRenewed(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		offered, finish := consentOptions(t, s, s.owner)
		var as string
		for _, v := range offered {
			as = v
		}
		grant := finish(as)
		var renewed oauthGrant
		s.tokenCall(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {grant.Refresh}}, 200, &renewed)
		var pairs []core.APIToken
		if err := st.List(t.Context(), &pairs, store.Q{Where: []store.Cond{store.Eq("kind", core.TokenOAuth)}}); err != nil {
			t.Fatal(err)
		}
		if len(pairs) != 2 || pairs[0].GrantedAt == 0 || pairs[0].GrantedAt != pairs[1].GrantedAt {
			t.Fatalf("the renewed pair does not carry when the grant was made: %+v", pairs)
		}
		// 91 days on, the newest pair a day old: renewing it is refused.
		day := int64(24 * time.Hour / time.Millisecond)
		now := time.Now().UnixMilli()
		if _, err := st.Update(t.Context(), "api_tokens", M{"granted_at": now - 91*day, "created_at": now - day}, store.Eq("kind", core.TokenOAuth)); err != nil {
			t.Fatal(err)
		}
		s.tokenCall(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {renewed.Refresh}}, 400, nil)

		// A pair renewed an hour before the grant ends ends with it, and
		// says so, however long a pair lasts otherwise.
		_, finish = consentOptions(t, s, s.owner)
		grant = finish(as)
		if _, err := st.Update(t.Context(), "api_tokens", M{"granted_at": now - 90*day + int64(time.Hour/time.Millisecond)}, store.Eq("refresh_hash", auth.Hash(grant.Refresh))); err != nil {
			t.Fatal(err)
		}
		s.tokenCall(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {grant.Refresh}}, 200, &renewed)
		var last core.APIToken
		if err := st.Get(t.Context(), &last, store.Eq("refresh_hash", auth.Hash(renewed.Refresh))); err != nil {
			t.Fatal(err)
		}
		if renewed.ExpiresIn > 3600 || renewed.ExpiresIn < 3500 || last.ExpiresAt > last.GrantedAt+90*day {
			t.Errorf("the last pair of a grant lasts %d s, to %d, past the grant's end %d", renewed.ExpiresIn, last.ExpiresAt, last.GrantedAt+90*day)
		}
	})
}

// TestAClientLetInByOAuthMakesNoTokens: a token made with an OAuth grant
// would outlive the grant, so the grant cannot make one.
func TestAClientLetInByOAuthMakesNoTokens(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		offered, finish := consentOptions(t, s, s.owner)
		if len(offered) != 1 {
			t.Fatalf("the owner, with no agents, is offered %v", offered)
		}
		for _, as := range offered {
			grant := finish(as)
			s.call(t, nil, grant.Access, "POST", w+"/tokens", M{"user": "me"}, 403, nil)
		}
	})
}

// TestACodeIsTradedOnlyWhileItsPersonStands: a person lets a client in as
// their agent and is removed before the client trades the code: no pair is
// issued, as none would be left for the removal to end.
func TestACodeIsTradedOnlyWhileItsPersonStands(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		bea, beaID := s.invitedPerson(t)
		s.change(t, s.owner, "", "agent.create", M{"name": "Bea's helper", "handle": "beas-helper", "responsible": beaID})
		offered, approve := consentFlow(t, s, bea)
		exchange := approve(agentOffered(offered, "beas-helper"))
		s.change(t, s.owner, "", "member.remove", M{"id": "@bea"})
		exchange(400, nil)
		if n, err := st.Count(t.Context(), "api_tokens", store.Eq("kind", core.TokenOAuth)); err != nil || n != 0 {
			t.Fatalf("%d pairs were issued (%v)", n, err)
		}
	})
}

// TestAClientProvesItsCodeWithAVerifierOfTheRightShape: a challenge that is
// not a SHA-256 in base64url is refused at the start, and a code is traded
// only for a verifier of 43 to 128 of the characters RFC 7636 allows, so
// one made from an empty verifier (or none sent) never passes.
func TestAClientProvesItsCodeWithAVerifierOfTheRightShape(t *testing.T) {
	t.Parallel()
	s := newSite(t, testdb.SQLite(t))
	redirect := "http://localhost:4567/cb"
	var cl struct {
		ID string `json:"client_id"`
	}
	s.call(t, nil, "", "POST", "/oauth/register", M{"client_name": "Native", "redirect_uris": []string{redirect}}, 201, &cl)
	for _, challenge := range []string{"x", strings.Repeat("A", 44), strings.Repeat("A", 42) + "+"} {
		q := url.Values{"response_type": {"code"}, "client_id": {cl.ID}, "redirect_uri": {redirect}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}}
		resp, err := s.owner.Get(s.url + "/oauth/authorize?" + q.Encode())
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("the challenge %q was taken: %d", challenge, resp.StatusCode)
		}
	}
	for _, verifier := range []string{"", "short", strings.Repeat("a", 129), strings.Repeat("a", 42) + " "} {
		offered, approve := consentFlowProving(t, s, s.owner, verifier)
		var self string
		for label, value := range offered {
			if strings.HasSuffix(label, "(yourself)") {
				self = value
			}
		}
		approve(self)(http.StatusBadRequest, nil)
	}
}
