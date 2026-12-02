package server_test

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net"
	"sync/atomic"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAPersonHasPushOnInAFewBrowsers: past the cap, subscribing a browser
// forgets the one subscribed longest ago, so one account cannot make the
// server send each notification without end.
func TestAPersonHasPushOnInAFewBrowsers(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		const browsers = 25
		for i := range browsers {
			s.call(t, s.owner, "", "POST", "/api/v1/push/subscriptions", M{"endpoint": fmt.Sprintf("https://push.example/%d", i),
				"keys": M{"p256dh": "key", "auth": "auth"}}, 201, nil)
		}
		var subs []core.PushSubscription
		if err := st.List(t.Context(), &subs, store.Q{}); err != nil {
			t.Fatal(err)
		}
		if len(subs) >= browsers {
			t.Fatalf("%d browsers are kept", len(subs))
		}
		for _, sub := range subs {
			if sub.Endpoint == "https://push.example/0" {
				t.Error("the browser subscribed first is kept over the newest")
			}
		}
		kept := map[string]bool{}
		for _, sub := range subs {
			kept[sub.Endpoint] = true
		}
		if !kept[fmt.Sprintf("https://push.example/%d", browsers-1)] {
			t.Error("the newest browser was forgotten")
		}
	})
}

// TestAPushGoesToAPersonsNewestBrowsersOnly: a person with more browsers
// stored than push goes to (kept from before there was a cap) is sent a
// notification in the newest 20 only. The push services here count the
// connections made to them: the five oldest browsers' service gets none.
func TestAPushGoesToAPersonsNewestBrowsersOnly(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		service := func() (string, *atomic.Int32) {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { l.Close() })
			var reached atomic.Int32
			go func() {
				for {
					conn, err := l.Accept()
					if err != nil {
						return
					}
					reached.Add(1)
					conn.Close()
				}
			}()
			return "https://" + l.Addr().String(), &reached
		}
		oldest, oldReached := service()
		newest, newReached := service()
		var me signedInAs
		s.call(t, s.owner, "", "GET", "/api/v1/auth/me", nil, 200, &me)
		browserKey, err := ecdh.P256().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		for i := range 25 {
			at := oldest
			if i >= 5 {
				at = newest
			}
			sub := core.PushSubscription{ID: id.New(), UserID: me.User.ID, Endpoint: fmt.Sprintf("%s/%d", at, i),
				P256dh: base64.RawURLEncoding.EncodeToString(browserKey.PublicKey().Bytes()), Auth: base64.RawURLEncoding.EncodeToString([]byte("sixteen byte key")), CreatedAt: int64(1000 + i)}
			if err := st.Insert(t.Context(), sub); err != nil {
				t.Fatal(err)
			}
		}
		s.call(t, s.owner, "", "POST", "/api/v1/push/test", nil, 502, nil)
		if oldReached.Load() != 0 || newReached.Load() != 20 {
			t.Fatalf("pushed to %d of the 5 oldest browsers and %d of the 20 newest", oldReached.Load(), newReached.Load())
		}
	})
}
