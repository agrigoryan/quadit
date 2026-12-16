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

// tooLate is a run whose program could not start in time: dropped here,
// the server hands it out again.
func (r *run) tooLate() ending {
	return ending{lost: true, line: fmt.Sprintf("not started within %s of its claim: dropped here, the server hands it out again", r.acceptCeiling())}
}

// leaseEnd is the end the claim's lease calls for, counted on this
// computer's clocks alone from when a request was sent (since): while the
// server does not have the accept, a claim past its lease with no renewal
// taken is no longer this computer's (the server hands the run out
// again); once it does, a run the server took no renewal of for a while
// is stopped (the server gives a running run up after twice as long). A
// renewal on its way is waited for, within its own deadline, before a
// lapse is judged.
func (r *run) leaseEnd(ctx context.Context) attemptEnd {
	for {
		r.mu.Lock()
		since := r.s.since(r.leaseFrom)
		end := endedItself
		switch {
		case !r.acceptSent && since > r.lease:
			end = endedLapsed
		case r.acceptSent && since >= r.s.times.unrenewed:
			end = endedUnrenewed
		}
		flight := r.renewing
		r.mu.Unlock()
		if end == endedItself || flight == nil {
			return end
		}
		select {
		case <-flight:
		case <-ctx.Done():
			return end
		}
	}
}
