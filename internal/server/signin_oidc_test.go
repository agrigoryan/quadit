package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// issuer is an OpenID Connect provider that publishes its configuration,
// counting the reads, after hold is closed (when set), or answers 500
// while broken.
type issuer struct {
	srv    *httptest.Server
	reads  atomic.Int32
	broken atomic.Bool
	hold   chan struct{}
}

func newIssuer(t *testing.T, hold chan struct{}) *issuer {
	is := &issuer{hold: hold}
	is.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		is.reads.Add(1)
		if is.hold != nil {
			<-is.hold
		}
		if is.broken.Load() {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": is.srv.URL, "authorization_endpoint": is.srv.URL + "/auth",
			"token_endpoint": is.srv.URL + "/token", "jwks_uri": is.srv.URL + "/keys"})
	}))
	t.Cleanup(is.srv.Close)
	return is
}

// TestReadingAProvidersConfiguration: a provider's configuration is read
// once however many ask at the same time; a read that fails is tried again
// by the next; a provider slow to answer holds up no other.
func TestReadingAProvidersConfiguration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("read once by many", func(t *testing.T) {
		t.Parallel()
		hold := make(chan struct{})
		is := newIssuer(t, hold)
		var asking sync.WaitGroup
		for range 8 {
			asking.Go(func() {
				if _, err := oidcProvider(ctx, is.srv.URL); err != nil {
					t.Error(err)
				}
			})
		}
		time.Sleep(100 * time.Millisecond) // all of them asking
		close(hold)
		asking.Wait()
		if _, err := oidcProvider(ctx, is.srv.URL); err != nil {
			t.Fatal(err)
		}
		if n := is.reads.Load(); n != 1 {
			t.Fatalf("read %d times", n)
		}
	})
	t.Run("a failed read is tried again", func(t *testing.T) {
		t.Parallel()
		is := newIssuer(t, nil)
		is.broken.Store(true)
		if _, err := oidcProvider(ctx, is.srv.URL); err == nil {
			t.Fatal("a broken provider was read")
		}
		is.broken.Store(false)
		if _, err := oidcProvider(ctx, is.srv.URL); err != nil {
			t.Fatalf("the failure was kept: %v", err)
		}
	})
	t.Run("a slow provider holds up no other", func(t *testing.T) {
		t.Parallel()
		hold := make(chan struct{})
		slow, quick := newIssuer(t, hold), newIssuer(t, nil)
		time.AfterFunc(2*time.Second, func() { close(hold) }) // the slow one answers in the end
		waiting, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancel()
		go func() { _, _ = oidcProvider(ctx, slow.srv.URL) }()
		time.Sleep(50 * time.Millisecond) // its read under way
		start := time.Now()
		if _, err := oidcProvider(ctx, quick.srv.URL); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took > time.Second {
			t.Fatalf("held up %s behind the slow one", took)
		}
		if _, err := oidcProvider(waiting, slow.srv.URL); err == nil || time.Since(start) > time.Second {
			t.Fatalf("asking a provider slow to answer did not end with the asker's time: %v", err)
		}
	})
}
