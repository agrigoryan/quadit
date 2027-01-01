package runner

import (
	"errors"
	"sync"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// itemsWriter is a claim's one writer of its transcript and its accept
// (§3): one batch in flight at most, batches coalesced every items while
// the program runs, a write that did not commit sent again as it was,
// under its batch id (what came since goes in the next), and everything
// flushed before the End.
type itemsWriter struct {
	c       *claim
	pending *itemsWrite // the batch sent and not known committed
	plan    struct {    // the list's write, by its version, likewise
		version int
		batch   string
	}
	wake    chan struct{}
	stop    chan struct{}
	done    chan struct{}
	stopped sync.Once
}

func newItemsWriter(c *claim) *itemsWriter {
	return &itemsWriter{c: c, wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
}

// kick asks for a write now (an accept made).
func (w *itemsWriter) kick() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// loop writes every items until close.
func (w *itemsWriter) loop() {
	defer close(w.done)
	c := w.c
	beat := c.r.t.itemsBeat
	if beat == nil {
		tick := time.NewTicker(c.r.t.items)
		defer tick.Stop()
		beat = tick.C
	}
	wait := c.r.t.retryFirst
	for {
		select {
		case <-w.stop:
			return
		case <-c.r.lost:
			c.transcript.close()
			return
		case <-beat:
		case <-w.wake:
		}
		if w.round() {
			wait = c.r.t.retryFirst
			continue
		}
		// Not committed: taken again after a while, what came since with it.
		if !sleepUntil(wait, w.stop, c.r.lost) {
			continue
		}
		wait = min(2*wait, c.r.t.retryMost)
	}
}

// sleepUntil waits d unless stop or lost closes first; it says whether d
// passed.
func sleepUntil(d time.Duration, stop, lost <-chan struct{}) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-stop:
		return false
	case <-lost:
		return false
	}
}

// round writes the accept when one waits, then the messages taken,
// whether the agent is quiet, the list and the transcript's batches
// until nothing is left; it says whether everything committed.
func (w *itemsWriter) round() bool {
	c := w.c
	if !w.sendAccept() || !w.sendTaken() || !w.sendQuiet() || !w.sendPlan() {
		return false
	}
	for {
		if w.pending == nil {
			batch, ok := c.transcript.take()
			if !ok {
				return true
			}
			batch.SessionGen, batch.Batch = c.g.Session.Generation, id.New()
			w.pending = &batch
		}
		batch := *w.pending
		err := c.r.eng.Items(c.ref, batch.ItemsWrite)
		switch _, refused := seam.AsRefused(err); {
		case err == nil:
			w.pending = nil
			c.transcript.sent(batch)
		case c.r.fenced(err):
			c.transcript.close()
			return false
		case refused:
			w.pending = nil
			c.transcript.refused(batch)
		default:
			c.log.Line("items", "a batch did not commit: "+c.masked(err.Error()))
			return false
		}
	}
}

// sendPlan writes the session's list when it changed, in a write of its
// own (a list weighs up to a megabyte; a batch weighs up to its bound):
// for the session's row, which keeps it while the run's session_gen is
// the row's. A list refused is not written again. It says whether
// nothing waits.
func (w *itemsWriter) sendPlan() bool {
	c := w.c
	plan, version := c.planToWrite()
	if plan == nil {
		return true
	}
	if w.plan.batch == "" || w.plan.version != version {
		w.plan.version, w.plan.batch = version, id.New()
	}
	err := c.r.eng.Items(c.ref, wire.ItemsWrite{Batch: w.plan.batch, Items: []wire.RunItem{}, Plan: plan, SessionGen: c.g.Session.Generation})
	switch _, refused := seam.AsRefused(err); {
	case err == nil, refused:
		c.planWritten(version)
		return true
	case c.r.fenced(err):
		c.transcript.close()
		return false
	default:
		c.log.Line("items", "the list did not commit: "+c.masked(err.Error()))
		return false
	}
}

// sendAccept writes the accept made, once: superseded, the claim's
// program is stopped and its run is the engine's to end (§3); refused,
// the claim stops. It says whether nothing waits.
func (w *itemsWriter) sendAccept() bool {
	c := w.c
	c.mu.Lock()
	a, done := c.accept, c.acceptDone
	c.mu.Unlock()
	if a == nil || done {
		return true
	}
	_, err := c.r.eng.Accept(c.ref, *a)
	switch _, refused := seam.AsRefused(err); {
	case err == nil:
	case errors.Is(err, seam.ErrSuperseded):
		c.log.Line("accept", "superseded: the program is stopped")
		c.supersededOnce.Do(func() { close(c.superseded) })
	case c.r.fenced(err):
		return false
	case refused:
		c.log.Line("accept", "refused: "+c.masked(err.Error()))
		c.stop(false)
	default:
		c.log.Line("accept", "not committed: "+c.masked(err.Error()))
		return false
	}
	c.mu.Lock()
	c.acceptDone = true
	c.mu.Unlock()
	c.messages.kick() // what came since the grant
	return true
}

// sendTaken writes which messages the agent took while it worked: they
// are the run's then, no more waiting for the next. It says whether
// nothing waits.
func (w *itemsWriter) sendTaken() bool {
	c := w.c
	items := c.messages.toWrite()
	if len(items) == 0 {
		return true
	}
	err := c.r.eng.Taken(c.ref, items)
	switch _, refused := seam.AsRefused(err); {
	case err == nil, refused:
		c.messages.written(len(items))
		return true
	case c.r.fenced(err):
		return false
	default:
		c.log.Line("messages", "what the agent took did not commit: "+c.masked(err.Error()))
		return false
	}
}

// sendQuiet writes since when the agent is quiet, or that it is no more.
// It says whether nothing waits.
func (w *itemsWriter) sendQuiet() bool {
	c := w.c
	c.mu.Lock()
	since, sent := c.quietSince, c.quietSent
	c.mu.Unlock()
	if since == sent {
		return true
	}
	err := c.r.eng.Quiet(c.ref, since)
	switch _, refused := seam.AsRefused(err); {
	case err == nil, refused:
		c.mu.Lock()
		c.quietSent = since
		c.mu.Unlock()
		return true
	case c.r.fenced(err):
		return false
	default:
		c.mu.Lock()
		c.quietSent = quietUnknown // it may have committed all the same
		c.mu.Unlock()
		c.log.Line("quiet", "not committed: "+c.masked(err.Error()))
		return false
	}
}

// close stops the loop, then flushes what is left: the accept and every
// batch, each written again until it commits, the hold is lost or the
// writes' time is over. Nothing is dropped meanwhile; what is left then
// is not written.
func (w *itemsWriter) close() {
	c := w.c
	w.stopped.Do(func() { close(w.stop) })
	<-w.done
	wait := c.r.t.retryFirst
	for !w.round() {
		if c.r.holdLost() || !sleepCtx(c.writes, wait) {
			c.log.Line("items", "the transcript's last batches were not written")
			break
		}
		wait = min(2*wait, c.r.t.retryMost)
	}
	c.transcript.close()
}
