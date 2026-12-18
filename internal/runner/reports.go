// A run's reports while it works: its claim renewed, the server watched
// for a stop, the accept and its transcript sent, and the last of them
// before its end.

package runner

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// lastSends sends, within a short time in all, the accept the server
// does not have, then what the server does not have of the transcript:
// best effort, before the end (the server takes no report of a run after
// its end). The end itself is the delivery loop's.
func (r *run) lastSends(ctx context.Context, pending *runEnd) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.s.times.lastSends)
	defer cancel()
	away := r.s.times.awayFirst
	settled := func(err error) bool { return err == nil || wire.Refused(err) || errors.Is(err, wire.ErrNotYours) }
	for !closed(r.lost) {
		var acceptErr, itemsErr error
		if pending.Accept != nil {
			var taken bool
			if taken, acceptErr = r.sendAccept(ctx); taken {
				pending.Accept = nil
				_ = system.WriteJSONFile(r.key.end(r.s.cfg.Dir), *pending) // not written: sent again, under its id
			}
		}
		if !errors.Is(acceptErr, wire.ErrNotYours) {
			itemsErr = r.sendItems(ctx, true)
		}
		if settled(acceptErr) && settled(itemsErr) || !sleepCtx(ctx, jitter(away)) {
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
		if errors.Is(err, wire.ErrNotYours) {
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

// maxWatchAway is the longest the watch waits before it asks again a
// server it could not reach: well within the 30 s a force stop is given.
const maxWatchAway = 10 * time.Second

// watch waits for a member's stop, then for a force stop, or the server
// ending the run (a run forced before its accept is ended and forced at
// once: the force is heard first). A server that answers at once with
// nothing, or cannot be reached, is asked again after a while that grows,
// to maxWatchAway; once a stop was asked, it answers at once, and is
// asked again after forceWatch.
func (r *run) watch(ctx context.Context) {
	s := r.s
	away := s.times.awayFirst
	for ctx.Err() == nil {
		began := time.Now()
		w, err := s.srv.Watch(ctx, r.c.Run.ID, r.c.Run.ClaimID, s.times.watchWait)
		switch {
		case errors.Is(err, wire.ErrNotYours) || (err == nil && w.Ended):
			if err == nil && w.Force {
				r.askForce()
			}
			r.lose(err)
			return
		case err == nil && w.Force:
			r.askForce()
			return // nothing more to hear: the end comes from the program
		case err == nil && w.Stop:
			r.askStop()
			if !sleepCtx(ctx, s.times.forceWatch) {
				return
			}
		case err != nil || time.Since(began) < s.times.watchWait/2:
			if err != nil && ctx.Err() == nil {
				s.failing("watching run "+r.c.Run.ID, err)
			}
			if !sleepCtx(ctx, jitter(away)) {
				return
			}
			away = min(away*2, s.times.awayMax, maxWatchAway)
		default:
			away = s.times.awayFirst
		}
	}
}

// sendReports sends the accept as soon as it is made, and what changed
// of the transcript a write at a time, while the run works; while the
// server cannot be reached, after a while that grows.
func (r *run) sendReports(ctx context.Context) {
	beat := r.s.times.itemsBeat
	if beat == nil {
		tick := time.NewTicker(r.s.times.items)
		defer tick.Stop()
		beat = tick.C
	}
	// The accept and the transcript each wait their own while after a
	// failure: one failing does not hold the other back.
	accept, items := &retry{}, &retry{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-beat:
		case <-r.wake:
		}
		if accept.due() {
			_, err := r.sendAccept(ctx)
			if errors.Is(err, wire.ErrNotYours) || !accept.after(ctx, r, err) {
				return // the run is no longer this computer's: nothing more is sent
			}
		}
		if items.due() {
			err := r.sendItems(ctx, false) // what is not sent goes on the next try
			if errors.Is(err, wire.ErrNotYours) || !items.after(ctx, r, err) {
				return
			}
		}
	}
}

// retry is when a report is sent again after it failed.
type retry struct {
	away time.Duration
	next time.Time
}

func (t *retry) due() bool { return !time.Now().Before(t.next) }

// after takes how a send went: a failure to reach the server waits a
// while that grows. False when the run is no longer this computer's.
func (t *retry) after(ctx context.Context, r *run, err error) bool {
	switch {
	case closed(r.lost):
		return false
	case err == nil || wire.Refused(err):
		t.away, t.next = 0, time.Time{}
		return true
	}
	if ctx.Err() == nil {
		r.s.failing("sending the reports of run "+r.c.Run.ID, err)
	}
	t.away = min(max(t.away*2, r.s.times.awayFirst), r.s.times.awayMax)
	t.next = time.Now().Add(jitter(t.away))
	return true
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
	case errors.Is(err, wire.ErrNotYours):
		r.lose(err)
		return false, err
	case wire.RefusedAs(err, http.StatusConflict, "stop_requested"):
		r.askStop() // the server's word: the program stops now
		return false, err
	case wire.Refused(err):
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

// sendItems sends what the server does not have of the transcript: one
// write, or, when last, all of them. A write refused as it is is cut in
// halves until the item refused alone is found, which is let go of, and
// a notice says so. Its answer's stop or
// force stop is heard as the watch hears it. It gives an error only when
// the server could not be reached (what was not taken is sent again) or
// no longer takes the run.
func (r *run) sendItems(ctx context.Context, last bool) error {
	for {
		if err := ctx.Err(); err != nil {
			return err // the last writes' time is over
		}
		w, ok := r.transcript.take()
		if !ok {
			return nil
		}
		taken, err := r.s.srv.Items(ctx, r.c.Run.ID, r.c.Run.ClaimID, w.ItemsWrite)
		switch {
		case errors.Is(err, wire.ErrNotYours):
			r.lose(err)
			return err
		case err != nil && !wire.Refused(err):
			return err
		case err != nil:
			r.log.Line("report", "a write of the transcript was refused: "+err.Error())
			r.transcript.refused(w)
		default:
			r.transcript.sent(w)
			if taken.Force {
				r.askForce()
			} else if taken.Stop {
				r.askStop()
			}
		}
		if !last {
			return nil
		}
	}
}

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
