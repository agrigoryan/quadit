package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/engine"
)

// TestTheEnginesWritesOutliveTheRunnersStop (S8): the engine's writes for
// a runner go on after the runner is told to stop, until its deadline or
// its return; a hold lost ends them at once.
func TestTheEnginesWritesOutliveTheRunnersStop(t *testing.T) {
	run, stop := context.WithCancel(context.Background())
	writes, done := writesFor(run, make(chan struct{}), 200*time.Millisecond)
	stop()
	time.Sleep(50 * time.Millisecond)
	if writes.Err() != nil {
		t.Fatal("the writes ended with the runner's stop")
	}
	select {
	case <-writes.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("the writes outlived their deadline")
	}
	done()

	run, stop = context.WithCancel(context.Background())
	defer stop()
	writes, done = writesFor(run, make(chan struct{}), time.Hour)
	done() // the runner returned
	if writes.Err() == nil {
		t.Fatal("the writes outlived the runner's return")
	}

	lost := make(chan struct{})
	writes, done = writesFor(run, lost, time.Hour)
	defer done()
	close(lost)
	select {
	case <-writes.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("the writes outlived the hold")
	}
}

// TestNoRebindOutlivesTheAgentsLoop (S27): once the loop ended, a rebind
// is refused before it takes anything.
func TestNoRebindOutlivesTheAgentsLoop(t *testing.T) {
	a := &agents{rebound: make(chan *engine.Hold, 1), done: make(chan struct{})}
	a.closeRebinds()
	var e *engine.Error
	if err := a.Here(context.Background(), "", 0); !errors.As(err, &e) || e.Code != engine.CodeConflict {
		t.Fatalf("a rebind after the loop: %v", err)
	}
}
