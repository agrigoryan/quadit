// Delivery: the end reports written down in the runs folder, sent by one
// loop. Nothing of a run that ended stays in memory but what its end file
// holds: the loop reads each end from disk when it sends it, sends its
// accept first when the server does not have that yet, and renews its
// claim meanwhile, so that the claim does not lapse while its end waits.

package runner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
)

// deliverEnds sends every end written down, until ctx ends; then each is
// tried once more, briefly, and what is left stays on disk for the next
// start. An end whose run still sends its last steps (holdEnd) waits for
// it. While the server cannot be reached an end is tried again after a
// while that grows, each on its own.
func (s *serving) deliverEnds(ctx context.Context) {
	defer close(s.delivered)
	type state struct {
		next, renewAt time.Time
		away          time.Duration
	}
	all := map[runKey]*state{}
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		stopping := ctx.Err() != nil
		soonest := time.Now().Add(time.Hour)
		seen := map[runKey]bool{}
		for _, k := range s.endsToSend() {
			seen[k] = true
			if stopping {
				s.sendEndOnce(ctx, k)
				continue
			}
			now := time.Now()
			st := all[k]
			if st == nil {
				st = &state{next: now, renewAt: now}
				all[k] = st
			}
			if !now.Before(st.renewAt) {
				s.renewFor(ctx, k)
				st.renewAt = time.Now().Add(s.times.renew)
			}
			if !now.Before(st.next) {
				if !s.sendEndOnce(ctx, k) {
					delete(all, k)
					continue
				}
				st.away = min(max(st.away*2, s.times.awayFirst), s.times.awayMax)
				st.next = time.Now().Add(jitter(st.away))
			}
			soonest = earliest(soonest, st.next, st.renewAt)
		}
		for k := range all {
			if !seen[k] {
				delete(all, k)
			}
		}
		if stopping {
			return
		}
		timer.Reset(max(time.Until(soonest), 0))
		select {
		case <-s.endsWake:
		case <-timer.C:
		case <-ctx.Done():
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
func (s *serving) endsToSend() []runKey {
	keys, err := openRuns(s.cfg.Dir)
	if err != nil {
		return nil // said at the start; the next look may read it
	}
	s.localMu.Lock()
	defer s.localMu.Unlock()
	var out []runKey
	for _, k := range keys {
		if s.endsHeld[k] || !fileThere(k.end(s.cfg.Dir)) || fileThere(k.closed(s.cfg.Dir)) {
			continue
		}
		out = append(out, k)
	}
	return out
}

// holdEnd keeps the loop off a run's end while its run sends its last
// steps; giveEnd hands it to the loop.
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
// end only while its claim holds. What it answers is the end's to learn.
func (s *serving) renewFor(ctx context.Context, k runKey) {
	if _, err := s.srv.Renew(ctx, k.run, k.claim); err != nil && ctx.Err() == nil {
		s.failing("renewing run "+k.run+" while its end waits", err)
	}
}

// readEnd reads a run's end as this runner wrote it: of this format, this
// run and claim, and this computer.
func (s *serving) readEnd(k runKey) (runEnd, error) {
	var pending runEnd
	if err := readJSONFile(k.end(s.cfg.Dir), &pending); err != nil {
		return pending, err
	}
	if pending.Format != recordFormat || pending.Run != k.run || pending.Claim != k.claim || !id.Valid(pending.End.ID) {
		return pending, errors.New("its end is of another version of Quadit, or names another run")
	}
	if pending.Machine != s.machine || pending.Host != hostName() {
		return pending, errors.New("its end was written on another computer")
	}
	return pending, nil
}

// plainlyGone is whether what the server said lets a run's files go: it
// took the report (nil), or said the claim is lost (claim_lost). A run
// not found or gone (404, 410), a refusal it could not be read why, or
// the computer gone, is not plain: the files are kept aside.
func plainlyGone(err error) bool {
	return err == nil || (errors.Is(err, ErrNotYours) && !refused(err) && !errors.Is(err, ErrComputerGone))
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
	if err != nil {
		return false // recovery said it, and closed it, at the start
	}
	sendCtx, cancel := s.reportContext(ctx)
	err = s.sendEnd(sendCtx, k, &pending)
	cancel()
	switch {
	case plainlyGone(err):
		if err != nil {
			s.say("", "run %s is no longer this computer's (%v): its end is not sent", k.run, err)
		}
		s.dropRun(k)
		return false
	case errors.Is(err, ErrComputerGone):
		s.computerGone(err)
		s.keepAside(k, "", fmt.Sprintf("ITS END WAS NOT SENT: the server no longer takes this computer (%v)", err))
		return false
	case refusedAs(err, http.StatusConflict, "stop_requested") && pending.End.State == StateDone:
		pending.End.State, pending.End.ID = StateStopped, id.New()
		if werr := writeJSONFile(k.end(s.cfg.Dir), pending); werr != nil {
			s.say("", "run %s: its end could not be written down again (%v); it stays in %s and is sent at the next start", k.run, werr, k.dir(s.cfg.Dir))
			s.holdEnd(k) // not tried again here
			return false
		}
		s.say("", "run %s: a stop was asked as it ended: it ends stopped", k.run)
		return s.sendEndOnce(ctx, k)
	case refused(err):
		s.keepAside(k, "", fmt.Sprintf("THE SERVER REFUSED ITS END (%v)", err))
		return false
	}
	if ctx.Err() == nil {
		s.failing("sending the end of run "+k.run, err)
	}
	return ctx.Err() == nil // the server away: again later, or at the next start
}

// sendEnd sends the accept the server does not have, then the end. An
// accept the server refuses as it is is said and left out: the end goes
// without it.
func (s *serving) sendEnd(ctx context.Context, k runKey, pending *runEnd) error {
	if pending.Accept != nil {
		err := s.srv.Accept(ctx, pending.Run, pending.Claim, *pending.Accept)
		switch {
		case err != nil && (!refused(err) || errors.Is(err, ErrNotYours)):
			return err
		case err != nil:
			s.say("", "run %s: the server refused its accept report (%v): its end goes without it", k.run, err)
		}
		pending.Accept = nil
		_ = writeJSONFile(k.end(s.cfg.Dir), *pending) // not written: the accept is sent again, under its id
	}
	return s.srv.End(ctx, pending.Run, pending.Claim, pending.End)
}
