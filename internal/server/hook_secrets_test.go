package server_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestHookSecretsAreKeptSealed: a webhook's secret, and the secret GitHub
// signs an integration's calls with, are stored sealed, and still sign.
// Ones kept from before they were sealed (marked plain by the upgrade, or
// by restoring an older archive) sign as they are, and are sealed when a
// server starts.
func TestHookSecretsAreKeptSealed(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := t.Context()
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		stored := func(table, id string) string {
			t.Helper()
			if table == "webhooks" {
				var h core.Webhook
				if err := st.Get(ctx, &h, store.Eq("id", id)); err != nil {
					t.Fatal(err)
				}
				return h.Secret
			}
			var in core.Integration
			if err := st.Get(ctx, &in, store.Eq("id", id)); err != nil {
				t.Fatal(err)
			}
			// What a sync writes holds no secret: it cannot write an old one back.
			if strings.Contains(string(in.State), "hook_secret") {
				t.Errorf("an integration's state holds its hook secret: %s", in.State)
			}
			return in.HookSecret
		}
		sealed := func(t *testing.T, what, v, plain string) {
			t.Helper()
			if !strings.HasPrefix(v, "v1:") || strings.Contains(v, plain) {
				t.Errorf("%s is stored as %q", what, v)
			}
		}

		fresh, legacy := newReceiver(t, "fresh-secret"), newReceiver(t, "legacy-secret")
		hook := s.change(t, s.owner, "", "webhook.create", M{"name": "fresh", "url": fresh.srv.URL, "secret": "fresh-secret", "event_types": []string{"task.created"}})["ref"].(string)
		old := s.change(t, s.owner, "", "webhook.create", M{"name": "legacy", "url": legacy.srv.URL, "secret": "x", "event_types": []string{"task.created"}})["ref"].(string)
		if _, err := st.Update(ctx, "webhooks", M{"secret": "plain:legacy-secret"}, store.Eq("id", old)); err != nil {
			t.Fatal(err)
		}
		sealed(t, "a new webhook's secret", stored("webhooks", hook), "fresh-secret")
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Boss fight"})
		for _, r := range []*receiver{fresh, legacy} {
			eventually(t, "a signed delivery", func() bool { return len(r.signed()) > 0 })
			if slices.Contains(r.signed(), false) {
				t.Errorf("a delivery was not signed with its webhook's secret: %v", r.signed())
			}
		}

		in := s.change(t, s.owner, "", "integration.create", M{"kind": "github", "secret": "ghp_secret", "config": M{"repo": "acme/game"}})["ref"].(string)
		var shown struct{ URL, Secret string }
		s.call(t, s.owner, "", "GET", w+"/integrations/"+in+"/webhook", nil, 200, &shown)
		sealed(t, "a GitHub hook secret", stored("integrations", in), shown.Secret)
		if _, err := st.Update(ctx, "integrations", M{"hook_secret": "plain:older", "state": json.RawMessage(`{"since":"2026-11-30T00:00:00Z"}`)}, store.Eq("id", in)); err != nil {
			t.Fatal(err)
		}
		gitHubSends := func(secret string) int {
			t.Helper()
			body := `{"zen":"hi"}`
			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write([]byte(body))
			req, _ := http.NewRequest(http.MethodPost, shown.URL, strings.NewReader(body))
			req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			return resp.StatusCode
		}
		if got := gitHubSends("older"); got == http.StatusUnauthorized {
			t.Error("a call signed with a hook secret kept from before was refused")
		}

		// A server starting seals what was kept plain; it signs the same.
		secondServer(t, st)
		eventually(t, "the kept secrets to be sealed", func() bool {
			return strings.HasPrefix(stored("webhooks", old), "v1:") && strings.HasPrefix(stored("integrations", in), "v1:")
		})
		var after core.Integration
		if err := st.Get(ctx, &after, store.Eq("id", in)); err != nil || !strings.Contains(string(after.State), "2026-11-30") {
			t.Errorf("sealing the hook secret changed what the integration keeps between syncs: %s (%v)", after.State, err)
		}
		s.call(t, s.owner, "", "GET", w+"/integrations/"+in+"/webhook", nil, 200, &shown)
		if shown.Secret != "older" {
			t.Errorf("the GitHub hook secret is shown as %q once sealed", shown.Secret)
		}
		if got := gitHubSends("older"); got == http.StatusUnauthorized {
			t.Error("a call signed with the sealed hook secret was refused")
		}
		if got := gitHubSends("newer"); got != http.StatusUnauthorized {
			t.Errorf("a call signed with another secret got %d", got)
		}
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Sky"})
		eventually(t, "a second delivery", func() bool { return len(legacy.signed()) > 1 })
		if slices.Contains(legacy.signed(), false) {
			t.Errorf("a delivery was not signed once its secret was sealed: %v", legacy.signed())
		}
	})
}

// TestAChangeIsRememberedByAKeyedHash: what a change id is remembered by,
// to answer a retry, is a hash keyed with the install's secret, so a copy
// of the database cannot test guesses of a secret a change carried. One
// remembered before by a plain hash is keyed when the server starts, if
// its change carries a secret; a retry of either is still answered as the
// change it repeats.
func TestAChangeIsRememberedByAKeyedHash(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		plainHash := func(typ, args string) string {
			sum := sha256.Sum256([]byte(typ + "\n\n" + args))
			return hex.EncodeToString(sum[:])
		}
		send := func(changeID, typ, args string, want int) {
			t.Helper()
			s.call(t, s.owner, "", "POST", w+"/changes", []byte(`{"id":"`+changeID+`","type":"`+typ+`","args":`+args+`}`), want, nil)
		}
		hashOf := func(changeID string) string {
			t.Helper()
			var ch core.AppliedChange
			if err := st.Get(t.Context(), &ch, store.Eq("id", changeID)); err != nil {
				t.Fatal(err)
			}
			return ch.ArgsHash
		}
		vault, label := `{"name":"K","value":"guessable"}`, `{"name":"bug"}`
		now, before, plainBefore := id.New(), id.New(), id.New()
		send(now, "secret.set", vault, 200)
		if h := hashOf(now); h == plainHash("secret.set", vault) || !strings.HasPrefix(h, "k1:") {
			t.Errorf("a change is remembered by %q", h)
		}
		send(now, "secret.set", vault, 200)

		// Two remembered before this version, by the plain hash.
		send(before, "secret.set", `{"name":"L","value":"guessable"}`, 200)
		send(plainBefore, "label.create", label, 200)
		for changeID, hash := range map[string]string{before: plainHash("secret.set", `{"name":"L","value":"guessable"}`), plainBefore: plainHash("label.create", label)} {
			if _, err := st.Update(t.Context(), "changes", M{"args_hash": hash}, store.Eq("id", changeID)); err != nil {
				t.Fatal(err)
			}
		}
		secondServer(t, st)
		deadline := time.Now().Add(5 * time.Second)
		for !strings.HasPrefix(hashOf(before), "k1:") {
			if time.Now().After(deadline) {
				t.Fatalf("a change with a secret is still remembered by %q", hashOf(before))
			}
			time.Sleep(20 * time.Millisecond)
		}
		send(before, "secret.set", `{"name":"L","value":"guessable"}`, 200)
		send(plainBefore, "label.create", label, 200)
		send(before, "secret.set", `{"name":"L","value":"another"}`, 409)
	})
}
