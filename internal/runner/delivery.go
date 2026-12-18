// Delivery: the end reports written down in the runs folder, sent by one
// loop. Nothing of a run that ended stays in memory but what its end file
// holds: the loop reads each end from disk when it sends it, and sends its
// accept first when the server does not have that yet. Beside it, the
// claims of the ends waiting are renewed, a few at once, so that no claim
// lapses while a delivery is slow.

package runner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// deliverEnds sends every end written down, until ctx ends; then each is
// tried once more, all within one short time, and what is left stays on
// disk for the next start. An end whose run still sends the last of its
// transcript (holdEnd) waits for it. While the server cannot be reached, or the runs
// folder cannot be read, an end is tried again after a while that grows,
// each on its own.
func (s *serving) deliverEnds(ctx context.Context) {
	defer close(s.delivered)
	var renewing sync.WaitGroup
	renewing.Go(func() { s.renewWaiting(ctx) })
	defer renewing.Wait()
	type state struct {
		next time.Time
		away time.Duration
	}
	all := map[runKey]*state{}
	var listAway time.Duration
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for ctx.Err() == nil {
		soonest := time.Now().Add(time.Hour)
		keys, err := s.endsToSend()
		if err != nil {
			s.failing("reading the runs folder", err)
			listAway = min(max(listAway*2, s.times.awayFirst), s.times.awayMax)
			soonest = time.Now().Add(jitter(listAway))
		} else {
			listAway = 0
		}
		seen := map[runKey]bool{}
		for _, k := range keys {
			seen[k] = true
			now := time.Now()
			st := all[k]
			if st == nil {
				st = &state{next: now}
				all[k] = st
			}
			if !now.Before(st.next) {
				if !s.sendEndOnce(ctx, k) {
					delete(all, k)
					continue
				}
				st.away = min(max(st.away*2, s.times.awayFirst), s.times.awayMax)
				st.next = time.Now().Add(jitter(st.away))
			}
			soonest = earliest(soonest, st.next)
		}
		for k := range all {
			if !seen[k] {
				delete(all, k)
			}
		}
		timer.Reset(max(time.Until(soonest), 0))
		select {
		case <-s.endsWake:
		case <-timer.C:
		case <-ctx.Done():
		}
	}
	// The runner stops: each end once more, all of them within one time.
	last, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.times.endOnStop)
	defer cancel()
	keys, _ := s.endsToSend() // not read: they stay for the next start
	for _, k := range keys {
		s.sendEndOnce(last, k)
	}
}

// renewalsAtOnce is the most renewals of waiting ends on their way at once.
const renewalsAtOnce = 4

// renewWaiting renews the claim of each end waiting, every renewal's
// time, until ctx ends: beside the deliveries, never held back by one, a
// few at once, one at a time for each. Only an end this computer wrote is
// renewed: its file is read, and its computer checked, before any call.
func (s *serving) renewWaiting(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	slots := make(chan struct{}, renewalsAtOnce)
	var mu sync.Mutex
	flying := map[runKey]bool{}
	tick := time.NewTicker(s.times.renew)
	defer tick.Stop()
	for {
		keys, _ := s.endsToSend() // not read: the delivery loop says it
		for _, k := range keys {
			if _, err := s.readEnd(k); err != nil {
				continue // not this computer's, or not readable now: not renewed
			}
			mu.Lock()
			if flying[k] {
				mu.Unlock()
				continue
			}
			select {
			case slots <- struct{}{}:
			default:
				mu.Unlock()
				continue // as many on their way as may be: at the next tick
			}
			flying[k] = true
			mu.Unlock()
			wg.Go(func() {
				defer func() {
					mu.Lock()
					delete(flying, k)
					mu.Unlock()
					<-slots
				}()
				s.renewFor(ctx, k)
			})
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// fileThere reports whether a file is there; one that cannot be looked
// at is not, for the loop: it is looked at again next time.
func fileThere(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func earliest(t time.Time, others ...time.Time) time.Time {
	for _, o := range others {
		if o.Before(t) {
			t = o
		}
	}
	return t
}

// endsToSend are the runs whose end is written down and not held by its
// run: the loop's work.
func (s *serving) endsToSend() ([]runKey, error) {
	keys, err := openRuns(s.cfg.Dir)
	if err != nil {
		return nil, err
	}
	s.localMu.Lock()
	defer s.localMu.Unlock()
	var out []runKey
	for _, k := range keys {
		// A run closed here counts, written down or not.
		if _, closedHere := s.closedRuns[k]; closedHere || s.endsHeld[k] || !fileThere(k.end(s.cfg.Dir)) || fileThere(k.closed(s.cfg.Dir)) {
			continue
		}
		out = append(out, k)
	}
	return out, nil
}

// holdEnd keeps the loop off a run's end while its run sends the last of
// its transcript; giveEnd hands it to the loop.
func (s *serving) holdEnd(k runKey) {
	s.localMu.Lock()
	defer s.localMu.Unlock()
	if s.endsHeld == nil {
		s.endsHeld = map[runKey]bool{}
	}
	s.endsHeld[k] = true
}

func (s *serving) giveEnd(k runKey) {
	s.localMu.Lock()
	delete(s.endsHeld, k)
	s.localMu.Unlock()
	s.wakeDelivery()
}

func (s *serving) wakeDelivery() {
	select {
	case s.endsWake <- struct{}{}:
	default:
	}
}

// renewFor renews the claim of a run whose end waits: the server takes an
// end only while its claim holds. What it answers is the end's to learn,
// but the computer gone, which stops serving as anywhere else; a call is
// bounded by the server's own deadline.
func (s *serving) renewFor(ctx context.Context, k runKey) {
	_, err := s.srv.Renew(ctx, k.run, k.claim)
	switch {
	case err == nil || ctx.Err() != nil:
	case errors.Is(err, wire.ErrComputerGone):
		s.computerGone(err)
	default:
		s.failing("renewing run "+k.run+" while its end waits", err)
	}
}

// readEnd reads a run's end as this runner wrote it: of this format, this
// run and claim, and this computer (errNotOurEnd otherwise).
func (s *serving) readEnd(k runKey) (runEnd, error) {
	var pending runEnd
	if err := system.ReadJSONFile(k.end(s.cfg.Dir), &pending); err != nil {
		return pending, err
	}
	if pending.Format != recordFormat || pending.Run != k.run || pending.Claim != k.claim || !id.Valid(pending.End.ID) {
		return pending, fmt.Errorf("%w: it is of another version of Quadit, or names another run", errNotOurEnd)
	}
	if pending.Machine != s.machine || pending.Host != hostName() {
		return pending, fmt.Errorf("%w: it was written on another computer", errNotOurEnd)
	}
	return pending, nil
}

// errNotOurEnd is an end this runner did not write: left alone.
var errNotOurEnd = errors.New("not an end of this runner's")

// plainlyGone is whether what the server said lets a run's files go: it
// took the report (nil), or said the claim is lost (claim_lost). A run
// not found or gone (404, 410), a refusal it could not be read why, or
// the computer gone, is not plain: the files are kept aside.
func plainlyGone(err error) bool {
	return err == nil || (errors.Is(err, wire.ErrNotYours) && !wire.Refused(err) && !errors.Is(err, wire.ErrComputerGone))
}

// keepAside moves a run's files that hold what the server does not have
// to refused/, and says so loudly; where they cannot be moved, they stay
// and are not sent again by this runner.
func (s *serving) keepAside(k runKey, task, why string) {
	if err := keepRefused(s.cfg.Dir, k); err != nil {
		s.say(task, "RUN %s: %s, and its files could not be kept aside (%v); they stay in %s", k.run, why, err, k.dir(s.cfg.Dir))
		s.holdEnd(k) // not sent again here: the next start tries it once more
		return
	}
	s.say(task, "RUN %s: %s; its files are kept in %s", k.run, why, filepath.Join(s.cfg.Dir, "refused", k.name()))
	pruneLogs(s.cfg.Dir)
}

// sendEndOnce tries a run's end once: its accept first, when the server
// does not have it, then the end. The run's files go once the server took
// the end, or said its claim is lost (claim_lost); every other refusal (a
// run not found or gone, the computer gone) keeps them in refused/, said
// loudly. A done
// that the server answers stop_requested was ended by a stop as the
// program finished: it is written down again stopped, under a new id, and
// sent again. It reports whether to try again later.
func (s *serving) sendEndOnce(ctx context.Context, k runKey) bool {
	pending, err := s.readEnd(k)
	switch {
	case errors.Is(err, errNotOurEnd):
		return false // recovery said it at the start, and left it alone
	case err != nil:
		// A file that cannot be read now: again soon, said.
		s.failing("reading the end of run "+k.run, err)
		return ctx.Err() == nil
	}
	err = s.sendEnd(ctx, k, &pending) // ctx: the loop's, or, as the runner stops, the one time of all the last tries
	switch {
	case plainlyGone(err):
		if err != nil {
			s.say("", "run %s is no longer this computer's (%v): its end is not sent", k.run, err)
		}
		s.dropRun(k)
		return false
	case errors.Is(err, wire.ErrComputerGone):
		s.computerGone(err)
		s.keepAside(k, "", fmt.Sprintf("ITS END WAS NOT SENT: the server no longer takes this computer (%v)", err))
		return false
	case wire.RefusedAs(err, http.StatusConflict, "stop_requested") && pending.End.State == wire.StateDone:
		pending.End.State, pending.End.ID = wire.StateStopped, id.New()
		if werr := system.WriteJSONFile(k.end(s.cfg.Dir), pending); werr != nil {
			s.say("", "run %s: its end could not be written down again (%v); it stays in %s and is sent at the next start", k.run, werr, k.dir(s.cfg.Dir))
			s.holdEnd(k) // not tried again here
			return false
		}
		s.say("", "run %s: a stop was asked as it ended: it ends stopped", k.run)
		return s.sendEndOnce(ctx, k)
	case wire.Refused(err):
		s.keepAside(k, "", fmt.Sprintf("THE SERVER REFUSED ITS END (%v)", err))
		return false
	}
	if ctx.Err() == nil {
		s.failing("sending the end of run "+k.run, err)
	}
	return ctx.Err() == nil // the server away: again later, or at the next start
}

// notDone makes a done whose accept the server refused for good (as the
// run worked, and again with its end) a failure: a run is done only once
// its accept was taken.
func notDone(e *wire.Ended, why string) {
	if e.State != wire.StateDone {
		return
	}
	final := "The server refused the report that the program took the task on (" + why + "), so the run is not done."
	if e.Final != "" {
		final += "\n\n" + e.Final
	}
	e.State, e.Reason, e.Final = wire.StateFailed, wire.ReasonProgramError, final
}

// sendEnd sends the accept the server does not have, then the end. An
// accept the server refuses as it is is said and left out: the end goes
// without it.
func (s *serving) sendEnd(ctx context.Context, k runKey, pending *runEnd) error {
	if pending.Accept != nil {
		err := s.srv.Accept(ctx, pending.Run, pending.Claim, *pending.Accept)
		switch {
		case err != nil && (!wire.Refused(err) || errors.Is(err, wire.ErrNotYours)):
			return err
		case err != nil:
			s.say("", "run %s: the server refused its accept report (%v): its end goes without it", k.run, err)
			if pending.End.State == wire.StateDone {
				notDone(&pending.End, err.Error())
				pending.End.ID = id.New()
			}
		}
		pending.Accept = nil
		_ = system.WriteJSONFile(k.end(s.cfg.Dir), *pending) // not written: the accept is sent again, under its id
	}
	return s.srv.End(ctx, pending.Run, pending.Claim, pending.End)
}
