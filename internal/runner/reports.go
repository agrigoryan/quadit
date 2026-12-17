// A run's reports while it works: its claim renewed, the server watched
// for a stop, the accept and the steps sent, and the last of them before
// its end.

package runner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
)

// lastSends sends, within a short time in all, the accept the server
// does not have, then the steps not sent yet: best effort, before the end
// (the server takes no report of a run after its end). The end itself is
// the delivery loop's.
func (r *run) lastSends(ctx context.Context, pending *runEnd) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.s.times.lastSends)
	defer cancel()
	away := r.s.times.awayFirst
	for !closed(r.lost) {
		err := error(nil)
		if pending.Accept != nil {
			var taken bool
			if taken, err = r.sendAccept(ctx); taken {
				pending.Accept = nil
				_ = writeJSONFile(r.key.end(r.s.cfg.Dir), *pending) // not written: sent again, under its id
			}
		}
		if err == nil && pending.Accept == nil {
			err = r.sendSteps(ctx, true)
		}
		if err == nil || refused(err) || errors.Is(err, ErrNotYours) || !sleepCtx(ctx, jitter(away)) {
			return // what is not sent by then is not sent; the loop sends the accept with the end
		}
		away = min(away*2, r.s.times.awayMax)
	}
}

// renewClaim keeps the claim while the run works.
// renewOnce renews the claim once. A renewal counts from when it was
// asked: its answer may come after a sleep. While it is on its way, a
// lapse is not judged.
func (r *run) renewOnce(ctx context.Context) error {
	asked, flight := r.s.now(), make(chan struct{})
	r.mu.Lock()
	r.renewing = flight
	r.mu.Unlock()
	lease, err := r.s.srv.Renew(ctx, r.c.Run.ID, r.c.Run.ClaimID)
	r.mu.Lock()
	r.renewing = nil
	if err == nil {
		r.leaseFrom, r.lease = asked, leaseOr(lease.Milliseconds())
	}
	r.mu.Unlock()
	close(flight)
	return err
}

func (r *run) renewClaim(ctx context.Context) {
	tick := time.NewTicker(r.s.times.renew)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		err := r.renewOnce(ctx)
		if errors.Is(err, ErrNotYours) {
			r.lose(err)
			return
		}
		// Any other error: the server away; the claim is renewed on the next
		// tick, or lapses (leaseEnd).
		if ctx.Err() == nil {
			r.s.failing("renewing run "+r.c.Run.ID, err)
		}
	}
}

// watch waits for a member's stop, or the server ending the run. A server
// that answers at once with nothing, or cannot be reached, is asked again
// after a while that grows.
func (r *run) watch(ctx context.Context) {
	s := r.s
	away := s.times.awayFirst
	for ctx.Err() == nil {
		began := time.Now()
		w, err := s.srv.Watch(ctx, r.c.Run.ID, r.c.Run.ClaimID, s.times.watchWait)
		switch {
		case errors.Is(err, ErrNotYours) || (err == nil && w.Ended):
			r.lose(err)
			return
		case err == nil && w.Stop:
			r.askStop()
			return // the server answers at once from now on: the end comes from the program
		case err != nil || time.Since(began) < s.times.watchWait/2:
			if err != nil && ctx.Err() == nil {
				s.failing("watching run "+r.c.Run.ID, err)
			}
			if !sleepCtx(ctx, jitter(away)) {
				return
			}
			away = min(away*2, s.times.awayMax)
		default:
			away = s.times.awayFirst
		}
	}
}

// sendReports sends the accept as soon as it is made, and the steps in
// batches, while the run works; while the server cannot be reached, after
// a while that grows.
func (r *run) sendReports(ctx context.Context) {
	tick := time.NewTicker(r.s.times.steps)
	defer tick.Stop()
	var away time.Duration
	var next time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-r.wake:
		}
		if time.Now().Before(next) {
			continue
		}
		taken, err := r.sendAccept(ctx)
		if taken {
			err = r.sendSteps(ctx, false) // what is not sent goes on the next try
		}
		if err == nil || refused(err) || errors.Is(err, ErrNotYours) {
			away, next = 0, time.Time{}
			continue
		}
		if ctx.Err() == nil {
			r.s.failing("sending the reports of run "+r.c.Run.ID, err)
		}
		away = min(max(away*2, r.s.times.awayFirst), r.s.times.awayMax)
		next = time.Now().Add(jitter(away))
	}
}

// sendAccept sends the accept report if it was made, written down, and
// not yet taken. It reports whether the server has it, and why not when a
// call failed. One the server refused is not sent again while the run
// works: it goes with the end report.
func (r *run) sendAccept(ctx context.Context) (bool, error) {
	r.mu.Lock()
	again := r.accept != nil && !r.acceptKept
	r.mu.Unlock()
	if again {
		r.keepAccept()
	}
	r.mu.Lock()
	accept, sent, refusedOnce, kept := r.accept, r.acceptSent, r.acceptRefused, r.acceptKept
	r.mu.Unlock()
	switch {
	case accept == nil || sent:
		return sent, nil
	case !kept:
		return false, errors.New("the accept report could not be written down, so it is not sent yet")
	case refusedOnce:
		return false, nil
	}
	err := r.s.srv.Accept(ctx, r.c.Run.ID, r.c.Run.ClaimID, *accept)
	switch {
	case errors.Is(err, ErrNotYours):
		r.lose(err)
		return false, err
	case refusedAs(err, http.StatusConflict, "stop_requested"):
		r.askStop() // the server's word: the program stops now
		return false, err
	case refused(err):
		r.log.Line("report", "the accept report was refused: "+err.Error())
		r.mu.Lock()
		r.acceptRefused = true
		r.mu.Unlock()
		return false, err
	case err != nil:
		return false, err // sent again later, and with the end
	}
	// Known here first, then written down: the lease's watchdog counts a
	// run the server took the accept of as running from this moment, and
	// nothing reads the record as sent before this run knows it.
	r.mu.Lock()
	r.acceptSent = true
	r.mu.Unlock()
	_ = r.saveRecord(func(rec *runRecord) { rec.AcceptSent = true }) // not written: recovery sends it again, under its id
	return true, nil
}

// sendSteps sends the steps not yet sent, at most a batch of 50 at a
// time; all of them when last. Steps are best effort: a batch refused is
// dropped, and the next batch begins with a step that says how many were
// lost. It gives an error only when the server could not be reached (the
// same batch goes again) or no longer takes the run.
func (r *run) sendSteps(ctx context.Context, last bool) error {
	for {
		r.mu.Lock()
		if r.batch == nil && (len(r.steps) > 0 || (last && r.missing > 0)) {
			var steps []Step
			if r.missing > 0 {
				steps = append(steps, Step{Text: fmt.Sprintf("(%d steps of this run were not sent)", r.missing), At: r.s.clock.Now().UnixMilli()})
			}
			n := min(len(r.steps), maxBatch-len(steps))
			steps = append(steps, r.steps[:n]...)
			r.steps = r.steps[n:]
			r.batch, r.batchMiss, r.missing = &StepBatch{ID: id.New(), Steps: steps}, r.missing, 0
		}
		batch := r.batch
		r.mu.Unlock()
		if batch == nil {
			return nil
		}
		err := r.s.srv.Steps(ctx, r.c.Run.ID, r.c.Run.ClaimID, *batch)
		switch {
		case errors.Is(err, ErrNotYours):
			r.lose(err)
			return err
		case refusedAs(err, http.StatusConflict, "stop_requested"):
			// A stop was asked: the server takes no step after it. These
			// and all to come are dropped, and nothing is said of them.
			r.log.Line("report", "steps are no longer taken: a stop was asked")
			r.mu.Lock()
			r.batch, r.batchMiss, r.steps, r.missing, r.noSteps = nil, 0, nil, 0, true
			r.mu.Unlock()
			r.askStop() // the server's word: the program stops now, whatever the watch heard
			return nil
		case err != nil && !refused(err):
			return err // the server away: the same batch again
		}
		if err != nil {
			// Written before mu is taken: the watchdog needs mu, never a
			// slow disk.
			r.log.Line("report", "a batch of steps was refused: "+err.Error())
		}
		r.mu.Lock()
		onlyGap := r.batchMiss > 0 && len(batch.Steps) == 1
		if err != nil {
			r.missing += r.batchMiss + len(batch.Steps)
			if r.batchMiss > 0 {
				r.missing-- // the step that said so
			}
		}
		r.batch, r.batchMiss = nil, 0
		// The last time, the steps lost are said too: once, a refused
		// saying of them is not said again.
		more := len(r.steps) > 0 || (err != nil && !onlyGap && r.missing > 0)
		r.mu.Unlock()
		if !last || !more {
			return nil
		}
	}
}

// maxBatch is the most steps sent at once.
const maxBatch = 50

// sleepCtx waits d, or less when ctx ends: false then.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}
