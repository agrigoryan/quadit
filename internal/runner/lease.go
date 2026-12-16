// A claim's lease, counted on this computer's own clocks: how long it
// holds, and what its lapse ends.

package runner

import (
	"context"
	"fmt"
	"time"
)

// leaseDefault is how long a claim holds after it was given or renewed,
// when the server does not say.
const leaseDefault = 45 * time.Second

// leaseOr is the lease the server said, in milliseconds, or the default.
func leaseOr(ms int64) time.Duration {
	if ms <= 0 {
		return leaseDefault
	}
	return time.Duration(ms) * time.Millisecond
}

// acceptCeiling is how long after the claim was asked for a program may
// still start: a minute less than the server's time for the accept.
func (r *run) acceptCeiling() time.Duration {
	within := 10 * time.Minute
	if r.c.Run.AcceptMS > 0 {
		within = time.Duration(r.c.Run.AcceptMS) * time.Millisecond
	}
	return within - time.Minute
}

// tooLate is a run whose accept the server did not have within its time
// (a program not started by then, or one that did not take the task on
// in time): dropped here, the server hands it out again.
func (r *run) tooLate() ending {
	return ending{lost: true, line: fmt.Sprintf("not started, or its accept not taken, within %s of its claim: dropped here, the server hands it out again", r.acceptCeiling())}
}

// leaseEnd is the end the claim's lease calls for, counted on this
// computer's clocks alone from when a request was sent (since): while the
// server does not have the accept, a claim past its lease with no renewal
// taken is no longer this computer's (the server hands the run out
// again), nor is one past the time for its accept; once the server has
// the accept, a run it took no renewal of for a while is stopped (the
// server gives a running run up after twice as long). A lapse is judged
// only after the one renewal on its way, if any, was waited for, within
// its own deadline: a stop, the claim lost or the runner stopping cut the
// wait short (endedItself: the caller sees what ended it), and what came
// is looked at once more.
func (r *run) leaseEnd(ctx context.Context) attemptEnd {
	end, flight := r.leaseNow()
	if end == endedItself || flight == nil {
		return end
	}
	select {
	case <-flight:
	case <-r.stopAsked:
		return endedItself
	case <-r.lost:
		return endedItself
	case <-ctx.Done():
		return endedItself
	}
	end, _ = r.leaseNow()
	return end
}

// leaseNow is the end the lease calls for now, and the renewal on its
// way, if any.
func (r *run) leaseNow() (attemptEnd, <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	since := r.s.since(r.leaseFrom)
	end := endedItself
	switch {
	case !r.acceptSent && since > r.lease:
		end = endedLapsed
	case !r.acceptSent && r.s.since(r.claimAsked) > r.acceptCeiling():
		end = endedTooLate
	case r.acceptSent && since >= r.s.times.unrenewed:
		end = endedUnrenewed
	}
	return end, r.renewing
}
