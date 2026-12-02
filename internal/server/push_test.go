package server_test

import (
	"fmt"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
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
