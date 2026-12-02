// Work a request starts and does not wait for: the mail it sends, the sync
// a webhook asks for. The server owns it, so that stopping waits for it.

package server

import (
	"context"
	"sync"
	"time"
)

// detachedLimit is how long work left running after an answer may take.
const detachedLimit = 2 * time.Minute

// detached is the work requests left running after their answer. Run waits
// for it before it returns, having cancelled it; the caller of Run bounds
// how long that may be.
type detached struct {
	mu       sync.Mutex
	running  sync.WaitGroup
	cancels  map[*int]context.CancelFunc // of the work running, to cut it off when Run returns
	stopping bool                        // Run is waiting: work is done before the answer instead
}

// detach runs work after the request that starts it has answered, with
// parent's values and a context that does not end with the request, cut
// off after detachedLimit or when the server stops. While the server
// stops, the work is done before detach returns, so that none is started
// that nobody waits for. A panic in the work is logged, and ends only it.
func (s *Server) detach(parent context.Context, work func(ctx context.Context)) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), detachedLimit)
	run := func() {
		defer cancel()
		s.survive("work left running after an answer", func() { work(ctx) })
	}
	d := &s.detached
	d.mu.Lock()
	stopping := d.stopping
	key := new(int)
	if !stopping {
		d.running.Add(1)
		if d.cancels == nil {
			d.cancels = map[*int]context.CancelFunc{}
		}
		d.cancels[key] = cancel
	}
	d.mu.Unlock()
	if stopping {
		run()
		return
	}
	go func() {
		defer d.running.Done()
		defer func() {
			d.mu.Lock()
			delete(d.cancels, key)
			d.mu.Unlock()
		}()
		run()
	}()
}

// waitForDetached cuts off the work requests left running, and waits for
// it to return.
func (s *Server) waitForDetached() {
	d := &s.detached
	d.mu.Lock()
	d.stopping = true
	for _, cancel := range d.cancels {
		cancel()
	}
	d.mu.Unlock()
	d.running.Wait()
}
