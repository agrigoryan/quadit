package server

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/blob"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAnItemPushedIsNotPushedAgainWhenItsMailIsTriedAgain: telling a
// person of an inbox item by push and by mail, where the mail fails, tries
// the mail again later and pushes no browser a second time; a browser the
// push did not reach is pushed to on the next try.
func TestAnItemPushedIsNotPushedAgainWhenItsMailIsTriedAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := testdb.SQLite(t)
	disk, err := blob.NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sealer, err := auth.NewSealer([]byte("a secret of the test, long enough"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(ctx, Config{DataDir: t.TempDir(), BaseURL: "http://localhost", Log: slog.New(slog.DiscardHandler)}, st, disk, sealer)
	// The laptop takes every push; the phone refuses the first.
	var mu sync.Mutex
	took := map[string]int{}
	phoneTries := 0
	browser := httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/phone" {
			if phoneTries++; phoneTries == 1 {
				rw.WriteHeader(http.StatusInternalServerError)
				return
			}
		}
		took[r.URL.Path]++
		rw.WriteHeader(http.StatusCreated)
	}))
	pushes := func() map[string]int {
		mu.Lock()
		defer mu.Unlock()
		return maps.Clone(took)
	}
	defer browser.Close()
	s.outbound = browser.Client()

	ws, owner, err := s.eng.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram@example.com", WorkspaceSlug: "games", WorkspaceName: "Games"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	for _, device := range []string{"/laptop", "/phone"} {
		browserKey, err := ecdh.P256().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		secret := make([]byte, 16)
		_, _ = rand.Read(secret)
		if err := st.Insert(ctx, core.PushSubscription{ID: id.New(), UserID: owner.ID, Endpoint: browser.URL + device,
			P256dh: base64.RawURLEncoding.EncodeToString(browserKey.PublicKey().Bytes()), Auth: base64.RawURLEncoding.EncodeToString(secret), CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	once := map[string]int{"/laptop": 1, "/phone": 1}
	// Mail to a port nothing listens on.
	if err := s.settings.Set(ctx, "mail", []byte(`{"host":"127.0.0.1","port":1,"from":"q@example.com"}`), ""); err != nil {
		t.Fatal(err)
	}
	n := core.Notification{ID: id.New(), WorkspaceID: ws.ID, UserID: owner.ID, Type: core.NoteMentioned, ActorID: owner.ID, Title: "Plans", CreatedAt: now}
	if err := st.Insert(ctx, n); err != nil {
		t.Fatal(err)
	}
	job := core.Job{ID: n.ID, Kind: "notify", WorkspaceID: ws.ID, Payload: []byte(`{"id":"` + n.ID + `"}`), RunAt: now, CreatedAt: now}
	if err := st.Insert(ctx, job); err != nil {
		t.Fatal(err)
	}
	for try := range 2 {
		if err := st.Get(ctx, &job, store.Eq("id", n.ID)); err != nil { // as the queue reads it for each try
			t.Fatal(err)
		}
		if err := s.jobNotify(ctx, job); err == nil {
			t.Fatalf("try %d: the mail to nowhere was sent", try+1)
		}
	}
	if got := pushes(); !maps.Equal(got, once) {
		t.Fatalf("the item was pushed %v, want once to each", got)
	}
	// A worker that read the job before the push was written down runs it
	// as it is now.
	stale := core.Job{ID: n.ID, Kind: "notify", WorkspaceID: ws.ID, Payload: []byte(`{"id":"` + n.ID + `"}`), RunAt: now, CreatedAt: now}
	s.runJob(ctx, "late reader", stale)
	if got := pushes(); !maps.Equal(got, once) {
		t.Fatalf("a stale read pushed the item again: %v", got)
	}
}
