package server_test

import (
	"context"
	"net/http"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/picture"
	"github.com/agrigoryan/quadit/internal/server"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAPictureShowsOnlyWhatTheCallerMayRead: the browser that takes a
// picture signs in as the caller with the caller's whole reach: the
// workspace, the projects its credential is limited to, and reading only.
// What it is sent to is a page of the workspace the caller may read.
func TestAPictureShowsOnlyWhatTheCallerMayRead(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		var targets []string
		s := newSiteWith(t, st, func(cfg *server.Config) {
			cfg.TakePicture = func(_ context.Context, p picture.Request) ([]byte, int, error) {
				targets = append(targets, p.Target)
				return []byte("png"), 0, nil
			}
		})
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Boss design"})
		s.change(t, s.owner, "", "task.create", M{"project": "OPS", "title": "Rotate the keys"})
		s.call(t, s.owner, "", "POST", "/api/v1/workspaces", M{"name": "Elsewhere", "slug": "elsewhere"}, 201, nil)
		var limited struct{ Token string }
		s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "me", "projects": []string{"SVA"}}, 201, &limited)

		t.Run("the browser reads as the caller does", func(t *testing.T) {
			s.call(t, nil, limited.Token, "GET", "/api/v1/w/-/render?task=SVA-1", nil, 200, nil)
			b := browser()
			resp, err := b.Get(targets[len(targets)-1]) // signs the browser in, and sends it to the page
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			s.call(t, b, "", "GET", w+"/tasks/SVA-1", nil, 200, nil)
			s.call(t, b, "", "GET", w+"/tasks/OPS-1", nil, 404, nil)
			s.call(t, b, "", "GET", "/api/v1/w/elsewhere/bootstrap", nil, 403, nil)
			s.call(t, b, "", "POST", w+"/changes", M{"id": id.New(), "type": "task.update", "args": M{"id": "SVA-1", "title": "x"}}, 403, nil)
		})
		t.Run("only of a page the caller may read", func(t *testing.T) {
			before := len(targets)
			s.call(t, nil, limited.Token, "GET", "/api/v1/w/-/render?task=OPS-1", nil, 404, nil)
			s.call(t, nil, limited.Token, "GET", "/api/v1/w/-/render?path=task/OPS-1", nil, 404, nil)
			for _, path := range []string{"../elsewhere", "..%2F..%2Fapi%2Fv1%2Fauth%2Fme", "//evil.example/x", "task/../../elsewhere", "%25"} {
				s.call(t, nil, limited.Token, "GET", "/api/v1/w/-/render?path="+path, nil, 400, nil)
			}
			if len(targets) != before {
				t.Fatalf("pictures were taken of what the caller may not read: %v", targets[before:])
			}
			s.call(t, nil, limited.Token, "GET", "/api/v1/w/-/render?path=tasks", nil, 200, nil)
		})
	})
}

// TestPicturesAreTakenAFewAtATime: a browser is heavy, so two pictures are
// taken at once and a third caller waits its turn, then gets its picture.
func TestPicturesAreTakenAFewAtATime(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		var inside, most atomic.Int32
		release := make(chan struct{})
		s := newSiteWith(t, st, func(cfg *server.Config) {
			cfg.TakePicture = func(ctx context.Context, _ picture.Request) ([]byte, int, error) {
				now := inside.Add(1)
				defer inside.Add(-1)
				for m := most.Load(); now > m && !most.CompareAndSwap(m, now); m = most.Load() {
				}
				select {
				case <-release:
				case <-ctx.Done():
					return nil, 0, ctx.Err()
				}
				return []byte("png"), 0, nil
			}
		})
		var done sync.WaitGroup
		statuses := make(chan int, 3)
		for range 3 {
			done.Go(func() {
				resp, err := s.owner.Get(s.url + w + "/render?path=tasks")
				if err != nil {
					statuses <- 0
					return
				}
				resp.Body.Close()
				statuses <- resp.StatusCode
			})
		}
		for inside.Load() < 2 {
			runtime.Gosched()
		}
		time.Sleep(50 * time.Millisecond) // a third, were it let in, would be in by now
		if most.Load() != 2 {
			t.Fatalf("%d pictures were taken at once", most.Load())
		}
		close(release)
		done.Wait()
		close(statuses)
		for status := range statuses {
			if status != 200 {
				t.Errorf("a picture was answered %d", status)
			}
		}
	})
}

// TestAPictureWaitsItsTurnOnlyAWhile: a caller that waited a while for a
// browser, every one busy, is told to try again in a moment.
func TestAPictureWaitsItsTurnOnlyAWhile(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		var inside atomic.Int32
		release := make(chan struct{})
		defer close(release)
		s := newSiteWith(t, st, func(cfg *server.Config) {
			cfg.BusyWait = 50 * time.Millisecond
			cfg.TakePicture = func(ctx context.Context, _ picture.Request) ([]byte, int, error) {
				inside.Add(1)
				select {
				case <-release:
				case <-ctx.Done():
				}
				return []byte("png"), 0, nil
			}
		})
		for range 2 {
			go func() {
				if resp, err := s.owner.Get(s.url + w + "/render?path=tasks"); err == nil {
					resp.Body.Close()
				}
			}()
		}
		for inside.Load() < 2 {
			runtime.Gosched()
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.url+w+"/render?path=tasks", nil)
		resp, err := s.owner.Do(req)
		if err != nil {
			t.Fatalf("a picture with every browser busy waited on: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
			t.Fatalf("a picture with every browser busy: %d, Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
		}
	})
}
