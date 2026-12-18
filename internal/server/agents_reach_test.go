package server_test

import (
	"net/http"
	"net/netip"
	"testing"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/server"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestASourcesAdminFieldsAreAPersonsAlone (A4): a source's canonical place
// and base ref are read by a person who is an admin of the project, not
// by an admin agent through its own token.
func TestASourcesAdminFieldsAreAPersonsAlone(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Alpha", "handle": "alpha", "role": "admin"})
		var tok struct {
			Token string `json:"token"`
		}
		s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "@alpha"}, 201, &tok)
		s.readyAgents(t, "SVA")
		type read struct {
			Source *struct {
				Canonical string `json:"canonical"`
				BaseRef   string `json:"base_ref"`
			}
		}
		var owner, agent read
		s.call(t, s.owner, "", "GET", w+"/projects/SVA/source", nil, 200, &owner)
		if owner.Source == nil || owner.Source.Canonical == "" {
			t.Fatalf("the source as its admin reads it: %+v", owner.Source)
		}
		s.call(t, nil, tok.Token, "GET", w+"/projects/SVA/source", nil, 200, &agent)
		if agent.Source == nil || agent.Source.Canonical != "" || agent.Source.BaseRef != "" {
			t.Fatalf("the source as an admin agent reads it: %+v", agent.Source)
		}
	})
}

// forwarding is a client that sends what a proxy adds.
type forwarding struct {
	base   http.RoundTripper
	header string
}

func (f forwarding) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set(f.header, "203.0.113.7")
	return f.base.RoundTrip(r)
}

// TestTheAppsRoutesRefuseAProxy (A10): the app's own routes are the app's
// from this machine alone: a request a proxy forwarded, or one from a
// loopback peer that is a trusted proxy, is refused, key or not.
func TestTheAppsRoutesRefuseAProxy(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := startSite(t, st, nil, func(cfg *server.Config) { cfg.Agents = &hostHere{host: id.New()}; cfg.AppKey = appKey })
		s.call(t, theApp(appKey, ""), "", "GET", "/api/v1/app/agents", nil, 200, nil)
		for _, h := range []string{"X-Forwarded-For", "Forwarded"} {
			proxied := &http.Client{Transport: forwarding{base: appTransport{key: appKey}, header: h}}
			s.call(t, proxied, "", "GET", "/api/v1/app/agents", nil, 404, nil)
		}
		behind := startSite(t, testdb.SQLite(t), nil, func(cfg *server.Config) {
			cfg.Agents, cfg.AppKey = &hostHere{host: id.New()}, appKey
			cfg.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}
		})
		behind.call(t, theApp(appKey, ""), "", "GET", "/api/v1/app/agents", nil, 404, nil)
	})
}
