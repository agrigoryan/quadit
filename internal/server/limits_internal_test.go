package server

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// heldIncr is a store whose next Incr waits: a share of the counts held
// on its way to the database.
type heldIncr struct {
	store.Store
	reached chan struct{}
	let     chan struct{}
	once    sync.Once
}

func (s *heldIncr) Incr(ctx context.Context, table, col string, n int64, where ...store.Cond) (int64, error) {
	s.once.Do(func() { close(s.reached); <-s.let })
	return s.Store.Incr(ctx, table, col, n, where...)
}

// TestRequestsCountedAreSeenWhileTheyAreShared: what was counted stays
// counted while it is on its way to the database and back, so a request
// made meanwhile is held to the limit as one made before or after.
func TestRequestsCountedAreSeenWhileTheyAreShared(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		held := &heldIncr{Store: st, reached: make(chan struct{}), let: make(chan struct{})}
		release := sync.OnceFunc(func() { close(held.let) })
		t.Cleanup(release)
		l := newLimiter()
		at := time.Now().Truncate(time.Minute).Add(30 * time.Second)
		l.clock = func() time.Time { return at }
		for n := range 3 {
			if err := l.check("k", 3); err != nil {
				t.Fatalf("request %d of 3: %v", n+1, err)
			}
		}
		shared := make(chan struct{})
		go func() { l.shareCounts(context.Background(), held); close(shared) }()
		<-held.reached
		if l.check("k", 3) == nil {
			t.Fatal("a fourth request was taken while the first three were shared")
		}
		release()
		<-shared
		if l.check("k", 3) == nil {
			t.Fatal("a request was taken once the counts were shared")
		}
		if got := l.hits["k"] + l.shared["k"]; got != 5 {
			t.Fatalf("counted %d requests, want 5", got)
		}
	})
}
