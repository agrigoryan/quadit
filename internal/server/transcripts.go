package server

// A run's transcript as people read it: a page of it after a rev, and a
// live stream of the same pages as it moves. Whoever may read the run's
// task may read it; a run's own token reads none (its routes' group is not
// one a run's token opens: runTokenTags). The computer that holds the run
// writes it (runner_runs.go, engine.WriteTranscript), beside the
// workspace's feed: a stream is woken by the run's moves (hub.Transcripts)
// and by the workspace's, which may change who may read it or end the run.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

func (s *Server) transcriptRoutes() []route {
	const w = "/api/v1/w/{ws}/runs/{id}"
	return []route{
		{"GET " + w + "/items", s.workspaceMember(s.handleShowTranscript), "A run's transcript after a rev: {items: [{ordinal, rev, kind, parent, state, tool, title, body, meta, started_at, ended_at}], rev, usage, stage, more, ended}. Items are in rev order, each as last written: one written again since comes again. rev is where to ask from next: the transcript's head, or with more the last item's rev. ended says the run ended: nothing more will come. Whoever may read the run's task may read it; a run's token may not.", "after: rev, 0 for all; limit: items, 200 by default, at most 1000", "transcripts"},
		{"GET " + w + "/items/stream", s.workspaceMember(s.handleStreamTranscript), "A run's transcript, live (server-sent events): event items with the same body as GET …/items, first from after= (or Last-Event-ID) and then each time the run's transcript moves, its id the rev; event end once the run ended and all of it was sent, and the stream closes. A reader who does not take what is sent in time is dropped and comes back from its rev. event gone when the caller may no longer read it, reset when what they may read changed.", "after: rev", "transcripts"},
	}
}

// transcriptPage is a page of a run's transcript as a reader gets it.
type transcriptPage struct {
	Items []core.RunItem `json:"items"`
	// Rev is where the reader asks from next: the head, or with More the
	// last item's rev.
	Rev   int64          `json:"rev"`
	Usage *core.RunUsage `json:"usage,omitempty"`
	Stage string         `json:"stage,omitempty"`
	More  bool           `json:"more"`
	Ended bool           `json:"ended"`
}

// The most items a page of a transcript holds, and how many when the
// reader does not say.
const (
	transcriptPageMost    = 1000
	transcriptPageDefault = 200
)

// readableRun is the run runID when the viewer may read its task (as of
// now, in the trash or not); one they may not is not found, as one that is
// not there.
func (who *viewer) readableRun(ctx context.Context, runID string) (core.Run, error) {
	var run core.Run
	gone := errNotFound("run " + runID)
	if !id.Valid(runID) {
		return run, gone
	}
	there, err := store.Find(ctx, who.db, &run, store.Eq("id", runID))
	if err != nil || !there {
		return run, cmp.Or(err, gone)
	}
	var t core.Task
	there, err = store.Find(ctx, who.db, &t, store.Eq("id", run.TaskID))
	if err != nil || !there || !who.canProject(t.ProjectID) {
		return run, cmp.Or(err, gone)
	}
	return run, nil
}

// transcript is the page of run runID's transcript after rev after, at
// most limit items, in rev order: what was written or written again after
// it. The run is read first and the head before the items, and only items
// up to the head are taken, so that a page is whole: a page that says the
// run ended has everything, and an item written while it is read comes in
// the next.
func (who *viewer) transcript(ctx context.Context, runID string, after int64, limit int) (transcriptPage, error) {
	page := transcriptPage{Items: []core.RunItem{}}
	run, err := who.readableRun(ctx, runID)
	if err != nil {
		return page, err
	}
	page.Ended = !run.Open()
	var head core.RunTranscript
	if _, err := store.Find(ctx, who.db, &head, store.Eq("run_id", run.ID)); err != nil {
		return page, err
	}
	page.Rev, page.Usage, page.Stage = head.Rev, head.Usage, head.Stage
	if head.Rev <= after {
		return page, nil
	}
	if err := who.db.List(ctx, &page.Items, store.Q{Where: []store.Cond{store.Eq("run_id", run.ID), store.Gt("rev", after), store.Lte("rev", head.Rev)},
		Order: "rev", Limit: limit + 1}); err != nil {
		return page, err
	}
	if page.More = len(page.Items) > limit; page.More {
		page.Items = page.Items[:limit]
		page.Rev = page.Items[limit-1].Rev
	}
	return page, nil
}

// transcriptLimit is the page size a request asks for, within bounds.
func (x *c) transcriptLimit() int {
	return min(max(x.intParam("limit", transcriptPageDefault), 1), transcriptPageMost)
}

// handleShowTranscript answers a page of a run's transcript.
func (s *Server) handleShowTranscript(x *c) error {
	page, err := x.transcript(x.ctx(), x.r.PathValue("id"), int64(max(x.intParam("after", 0), 0)), x.transcriptLimit())
	if err != nil {
		return err
	}
	x.narrowedAlready()
	return x.ok(page)
}

// streamWait is how long a live stream of a transcript waits for its
// reader to take what it sends (Config.StreamWait).
const streamWait = 20 * time.Second

// handleStreamTranscript is a run's transcript, live: the pages after the
// reader's rev, then a page each time the run moves, until the run ended
// and all of it was sent.
//
// It follows the run before its first read, so that no move is lost
// between a read and the wait after it, and the workspace too: a move
// there may end the run, or change who may read it, which is asked again
// before anything more goes out. Every write to the reader has
// Config.StreamWait to go through, or the reader is dropped: a reader that
// does not read holds only its own connection, never a writer.
func (s *Server) handleStreamTranscript(x *c) error {
	if _, ok := x.w.(http.Flusher); !ok {
		return errBad("this connection cannot stream")
	}
	if x.sess != nil && x.sess.Stage == core.SessionRender {
		// The browser taking a picture must see the page settle (handleStreamFeed).
		x.w.WriteHeader(http.StatusNoContent)
		return nil
	}
	runID := x.r.PathValue("id")
	moved, stop := s.transcripts.Follow(runID)
	defer stop()
	after := int64(max(x.intParam("after", 0), 0))
	if last := x.r.Header.Get("Last-Event-ID"); last != "" {
		if n, err := strconv.ParseInt(last, 10, 64); err == nil {
			after = n
		}
	}
	ctx, release := s.keptOpenContext(x.ctx())
	defer release()
	// The first page is read before the headers: a run the caller may not
	// read is answered as not found, as the page's read is.
	page, err := x.transcript(ctx, runID, after, transcriptPageDefault)
	if err != nil {
		return err
	}
	h := x.w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // tell proxies not to hold the stream back
	x.w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(x.w)
	// The connection may serve another request after this one: it takes
	// no deadline of this stream's with it.
	defer func() { _ = rc.SetWriteDeadline(time.Time{}) }() // nothing to tell a reader already gone
	send := func(format string, a ...any) bool {
		// Not every connection takes a deadline (one made in process does
		// not): such a reader is held to none.
		_ = rc.SetWriteDeadline(time.Now().Add(s.streamWait()))
		if _, err := fmt.Fprintf(x.w, format, a...); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send("retry: 2000\n\n") {
		return nil
	}
	beat := time.NewTicker(streamBeat)
	defer beat.Stop()
	opened := accessOf(x.member)
	for first := true; ; first = false {
		pokes, mark := s.hub.Pokes(x.ws.ID), s.hub.Seq(x.ws.ID)
		if !first {
			switch now, err := s.recheckAccess(x); {
			case errors.Is(err, errAccessEnded):
				send("event: gone\ndata: {}\n\n")
				return nil
			case err != nil:
				return nil // not known: the client comes back and is asked again
			case now != opened:
				send("event: reset\ndata: {}\n\n")
				return nil
			}
			if page, err = x.transcript(ctx, runID, after, transcriptPageDefault); err != nil {
				if ee, refused := errors.AsType[*engine.Error](err); refused && ee.Code == engine.CodeNotFound {
					send("event: gone\ndata: {}\n\n") // its task moved where the caller may not read, or went for good
				}
				return nil
			}
		}
		if first || page.Rev > after {
			raw, err := json.Marshal(page)
			if err != nil {
				return err
			}
			if !send("id: %d\nevent: items\ndata: %s\n\n", page.Rev, raw) {
				return nil
			}
			after = max(after, page.Rev)
		}
		if page.More {
			continue
		}
		if page.Ended {
			send("event: end\ndata: {}\n\n")
			return nil
		}
		woke := make(chan bool, 1)
		wctx, cancel := context.WithCancel(ctx)
		go func() { woke <- s.hub.WaitSince(wctx, x.ws.ID, mark, pokes) }()
		select {
		case <-moved:
		case <-woke:
		case <-beat.C:
			// A comment and a named event, as the workspace's stream sends.
			if !send(": beat\n\nevent: beat\ndata: {}\n\n") {
				cancel()
				return nil
			}
		case <-ctx.Done():
			cancel()
			return nil
		}
		cancel()
	}
}

// streamWait is how long a stream's reader has to take what it is sent.
func (s *Server) streamWait() time.Duration {
	if s.cfg.StreamWait > 0 {
		return s.cfg.StreamWait
	}
	return streamWait
}
