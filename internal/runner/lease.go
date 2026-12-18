// A claim's lease, counted on this computer's own clocks: how long it
// holds, and what its lapse ends.

package runner

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/wire"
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

// errTooLate is a claim whose renewal was not confirmed within the time
// for its accept.
var errTooLate = errors.New("no renewal of its claim was taken within the time to start")

// confirmClaim renews the claim until the server takes a renewal: no
// program is let go of without one. A failure that passes (no answer, a
// 5xx, a plain 401) is tried again, within the time to start; the claim
// lost, a stop, the time to start over or the runner stopping end it, as
// its error.
func (r *run) confirmClaim(ctx context.Context) error {
	away := r.s.times.awayFirst
	for {
		r.mu.Lock()
		late := r.s.since(r.claimAsked) > r.acceptCeiling()
		r.mu.Unlock()
		switch {
		case closed(r.lost):
			return wire.ErrNotYours
		case r.stopped():
			return errors.New("a stop was asked")
		case ctx.Err() != nil:
			return ctx.Err()
		case late:
			return errTooLate
		}
		err := r.renewOnce(ctx)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, wire.ErrNotYours):
			r.lose(err)
			return err
		case ctx.Err() == nil:
			r.s.failing("renewing run "+r.c.Run.ID+" before its program starts", err)
		}
		timer := time.NewTimer(jitter(away))
		select {
		case <-timer.C:
		case <-r.lost:
		case <-r.stopAsked:
		case <-ctx.Done():
		}
		timer.Stop()
		away = min(away*2, r.s.times.awayMax)
	}
}

// claimFresh is whether a renewal was taken lately enough that the claim
// counts as confirmed: within a third of its lease. One older says a long
// wait (for the folder, a quiet session, a claim it replaces) or renewals
// that failed meanwhile.
func (r *run) claimFresh() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.s.since(r.leaseFrom) < r.lease/3
}
