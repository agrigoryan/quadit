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
	"sync"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

func (s *Server) transcriptRoutes() []route {
	const w = "/api/v1/w/{ws}/runs/{id}"
	return []route{
		{"GET " + w + "/items", s.workspaceMember(s.handleShowTranscript), "A run's transcript after a rev: {items: [{ordinal, rev, kind, parent, state, tool, title, body, meta, started_at, ended_at}], rev, usage, stage, more, ended}. Items are in rev order, each as last written: one written again since comes again. rev is where to ask from next: the transcript's head, or with more the last item's rev; an after past the head is read from the head. A page holds at most limit items and about 1 MiB of bodies (always one item at least). ended says the run ended: nothing more will come. Whoever may read the run's task may read it; a run's token may not.", "after: rev, 0 for all; limit: items, 200 by default, at most 1000", "transcripts"},
		{"GET " + w + "/items/stream", s.workspaceMember(s.handleStreamTranscript), "A run's transcript, live (server-sent events): event items with the same body as GET …/items, first from after= (or Last-Event-ID) and then each time the run's transcript moves, its id the rev; event end once the run ended and all of it was sent, and the stream closes. A reader who does not take what is sent in time is dropped and comes back from its rev. event gone when the caller may no longer read it, reset when what they may read changed. At most 50 open at once per caller: 429 past that.", "after: rev", "transcripts"},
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
// reader does not say; a page stops too once its bodies pass
// transcriptPageBytes (with one item at least), and is read
// transcriptPageChunk items at a time, so that what a page holds in memory
// is bounded by its bytes, not by its items.
const (
	transcriptPageMost    = 1000
	transcriptPageDefault = 200
	transcriptPageBytes   = 1 << 20
	transcriptPageChunk   = 16
)

// readableRun is the run runID when the viewer may read its thread (as of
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
	var th core.Thread
	there, err = store.Find(ctx, who.db, &th, store.Eq("id", run.ThreadID))
	if err != nil || !there || !who.canProject(th.ProjectID) {
		return run, cmp.Or(err, gone)
	}
	return run, nil
}

// transcript is the page of run runID's transcript after rev after (the
// head, when after is past it), at most limit items and about
// transcriptPageBytes of bodies, in rev order: what was written or written
// again after it. The run is read first and the head before the items, and
// only items up to the head are taken, so that a page is whole: a page that
// says the run ended has everything, and an item written while it is read
// comes in the next.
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
	size := 0
	for cursor := min(after, head.Rev); cursor < head.Rev; {
		var chunk []core.RunItem
		if err := who.db.List(ctx, &chunk, store.Q{Where: []store.Cond{store.Eq("run_id", run.ID), store.Gt("rev", cursor), store.Lte("rev", head.Rev)},
			Order: "rev", Limit: transcriptPageChunk}); err != nil {
			return page, err
		}
		for _, item := range chunk {
			if len(page.Items) == limit || len(page.Items) > 0 && size+len(item.Body) > transcriptPageBytes {
				page.More, page.Rev = true, page.Items[len(page.Items)-1].Rev
				return page, nil
			}
			page.Items, size = append(page.Items, item), size+len(item.Body)
		}
		if len(chunk) < transcriptPageChunk {
			break
		}
		cursor = chunk[len(chunk)-1].Rev
	}
	return page, nil
}

// checkedTranscript is transcript, and then the caller's access asked
// again, as the feed's reads do: what they may read must be what the
// request came in with (opened), and the run's task one they may still
// read, or nothing read is sent. Access taken away while the page was read
// was taken before what was read after it was written, so the check sees
// it.
func (s *Server) checkedTranscript(ctx context.Context, x *c, runID string, after int64, limit int, opened string) (transcriptPage, error) {
	page, err := x.transcript(ctx, runID, after, limit)
	if err != nil {
		return page, err
	}
	switch now, err := s.recheckAccess(ctx, x); {
	case err != nil:
		return page, err
	case now != opened:
		return page, errAccessChanged
	}
	_, err = x.readableRun(ctx, runID)
	return page, err
}

// errAccessChanged refuses a read whose caller's access changed while it
// was made.
var errAccessChanged = &httpError{Status: http.StatusConflict, Code: "access_changed", Message: "what you may see changed while this was read; ask again"}

// transcriptLimit is the page size a request asks for, within bounds.
func (x *c) transcriptLimit() int {
	return min(max(x.intParam("limit", transcriptPageDefault), 1), transcriptPageMost)
}

// handleShowTranscript answers a page of a run's transcript.
func (s *Server) handleShowTranscript(x *c) error {
	page, err := s.checkedTranscript(x.ctx(), x, x.r.PathValue("id"), int64(max(x.intParam("after", 0), 0)), x.transcriptLimit(), accessOf(x.member))
	if err != nil {
		return err
	}
	x.narrowedAlready()
	return x.ok(page)
}

// streamWait is how long a live stream of a transcript waits for its
// reader to take what it sends (Config.StreamWait).
const streamWait = 20 * time.Second

// transcriptStreamsMost is how many live streams of transcripts one caller
// may hold open at once.
const transcriptStreamsMost = 50

// handleStreamTranscript is a run's transcript, live: the pages after the
// reader's rev, then a page each time the run moves, until the run ended
// and all of it was sent.
//
// It follows the run, and notes where the workspace's feed stands, before
// each read, so that no move is lost between a read and the wait after it:
// a move of the workspace may end the run, or change who may read it, which
// is asked again after every read before anything read goes out
// (checkedTranscript). Every write to the reader has Config.StreamWait to
// go through, or the reader is dropped: a reader that does not read holds
// only its own connection, never a writer.
func (s *Server) handleStreamTranscript(x *c) error {
	if _, ok := x.w.(http.Flusher); !ok {
		return errBad("this connection cannot stream")
	}
	if err := x.waitingBody(); err != nil {
		return err
	}
	if x.sess != nil && x.sess.Stage == core.SessionRender {
		// The browser taking a picture must see the page settle (handleStreamFeed).
		x.w.WriteHeader(http.StatusNoContent)
		return nil
	}
	after, err := transcriptCursor(x)
	if err != nil {
		return err
	}
	leave, err := s.streams.enter(x.user.ID)
	if err != nil {
		return err
	}
	defer leave()
	runID := x.r.PathValue("id")
	moved, stop := s.transcripts.Follow(runID)
	defer stop()
	ctx, release := s.keptOpenContext(x.ctx())
	defer release()
	opened := accessOf(x.member)
	pokes, mark := s.hub.Pokes(x.ws.ID), s.hub.Seq(x.ws.ID)
	// The first page is read before the headers: a run the caller may not
	// read is answered as not found, as the page's read is.
	page, err := s.checkedTranscript(ctx, x, runID, after, transcriptPageDefault, opened)
	if err != nil {
		return err
	}
	h := x.w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // tell proxies not to hold the stream back
	x.w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(x.w)
	send := func(format string, a ...any) bool {
		// The deadline is armed for the write alone: one left armed while
		// the stream waits would end a quiet stream (HTTP/2 resets it).
		// Not every connection takes one (one made in process does not):
		// such a reader is held to none.
		_ = rc.SetWriteDeadline(time.Now().Add(s.streamWait()))
		_, err := fmt.Fprintf(x.w, format, a...)
		if err == nil {
			err = rc.Flush()
		}
		_ = rc.SetWriteDeadline(time.Time{}) // nothing to tell a reader already gone
		return err == nil
	}
	if !send("retry: 2000\n\n") {
		return nil
	}
	beat := time.NewTicker(streamBeat)
	defer beat.Stop()
	for first := true; ; first = false {
		if first || page.Rev > after {
			raw, err := json.Marshal(page)
			if err != nil {
				return err
			}
			if !send("id: %d\nevent: items\ndata: %s\n\n", page.Rev, raw) {
				return nil
			}
		}
		// From where the page ends, which is the head when the reader's rev
		// was past it.
		after = page.Rev
		if !page.More && page.Ended {
			send("event: end\ndata: {}\n\n")
			return nil
		}
		if !page.More && !s.waitForTranscript(ctx, x.ws.ID, mark, pokes, moved, beat.C, send) {
			return nil
		}
		pokes, mark = s.hub.Pokes(x.ws.ID), s.hub.Seq(x.ws.ID)
		page, err = s.checkedTranscript(ctx, x, runID, after, transcriptPageDefault, opened)
		switch ee, refused := errors.AsType[*engine.Error](err); {
		case err == nil:
		case errors.Is(err, errAccessEnded), refused && ee.Code == engine.CodeNotFound:
			// Its task moved where the caller may not read, or went for good.
			send("event: gone\ndata: {}\n\n")
			return nil
		case errors.Is(err, errAccessChanged):
			send("event: reset\ndata: {}\n\n")
			return nil
		default:
			return nil // not known: the client comes back and is asked again
		}
	}
}

// waitForTranscript waits for the run to move (moved), the workspace's
// feed to move past mark or be poked past pokes, or the heartbeat (sent
// then), and says whether to read again: not when the caller left or the
// heartbeat could not be sent.
func (s *Server) waitForTranscript(ctx context.Context, ws string, mark int64, pokes int, moved <-chan struct{}, beat <-chan time.Time, send func(string, ...any) bool) bool {
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	woke := make(chan bool, 1)
	go func() { woke <- s.hub.WaitSince(wctx, ws, mark, pokes) }()
	select {
	case <-moved:
	case <-woke:
	case <-beat:
		// A comment and a named event, as the workspace's stream sends.
		return send(": beat\n\nevent: beat\ndata: {}\n\n")
	case <-ctx.Done():
		return false
	}
	return true
}

// transcriptCursor is the rev a stream's reader asks from: Last-Event-ID
// when its client comes back, else after=; either a whole number of 0 or
// more.
func transcriptCursor(x *c) (int64, error) {
	last := x.r.Header.Get("Last-Event-ID")
	if last == "" {
		return int64(max(x.intParam("after", 0), 0)), nil
	}
	n, err := strconv.ParseInt(last, 10, 64)
	if err != nil || n < 0 {
		return 0, &engine.Error{Code: engine.CodeInvalid, Field: "Last-Event-ID", Message: "Last-Event-ID is a rev this stream sent: a whole number of 0 or more"}
	}
	return n, nil
}

// openStreams counts each caller's open streams of transcripts, to hold
// them to transcriptStreamsMost.
type openStreams struct {
	mu   sync.Mutex
	open map[string]int
}

// enter counts one more stream of caller's, or refuses it past the most;
// leave counts it out.
func (o *openStreams) enter(caller string) (leave func(), err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.open[caller] >= transcriptStreamsMost {
		return nil, &httpError{Status: http.StatusTooManyRequests, Code: "rate_limited", RetryAfter: 5,
			Message: fmt.Sprintf("at most %d transcripts are followed at once: close one", transcriptStreamsMost)}
	}
	if o.open == nil {
		o.open = map[string]int{}
	}
	o.open[caller]++
	return sync.OnceFunc(func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		if o.open[caller]--; o.open[caller] == 0 {
			delete(o.open, caller)
		}
	}), nil
}

// streamWait is how long a stream's reader has to take what it is sent.
func (s *Server) streamWait() time.Duration {
	if s.cfg.StreamWait > 0 {
		return s.cfg.StreamWait
	}
	return streamWait
}
