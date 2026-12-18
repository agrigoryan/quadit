// The feed: reading it after a position (GET /events, which can wait for
// what comes next), the live stream, and the cursors that remember where a
// reader stands.

package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/plainjson"
	"github.com/agrigoryan/quadit/internal/store"
)

// feedParams are the feed's own URL parameters; any other parameter is a
// task filter, so the feed can be narrowed exactly like a task query.
var feedParams = []string{"after", "before", "cursor", "ack", "wait", "limit", "types", "task", "chat", "doc", "mine", "others", "compact", "inbox"}

// eventPage is one answer of the feed: the events, the position to read on
// from, and whether more are already there.
type eventPage struct {
	events []core.Event
	seq    int64
	more   bool
	next   string // the parameter to read on with, seq its value: after= unless said (before=, since=)
}

// events writes a page of events in the form asked for: rows, or one line
// each (compact=1), or text.
func (x *c) events(page eventPage) error {
	if !x.wantText() && !truthyParam(x.r.URL.Query(), "compact") {
		evs := page.events
		if evs == nil {
			evs = []core.Event{}
		}
		return x.ok(page.answer(evs))
	}
	names, err := x.names(x.ctx())
	if err != nil {
		return err
	}
	eventLines := make([]string, len(page.events))
	for i, ev := range page.events {
		eventLines[i] = x.eventLine(x.ctx(), ev, names)
	}
	// The pages the lines point at, named once for all of them.
	titles := pageTitles{}
	x.readTitles(x.ctx(), titles, eventLines...)
	for i, line := range eventLines {
		eventLines[i] = titles.named(line)
	}
	if !x.wantText() {
		return x.ok(page.answer(eventLines))
	}
	out := strings.Join(eventLines, "\n")
	if out != "" {
		out += "\n"
	}
	out += fmt.Sprintf("seq: %d", page.seq)
	if page.more {
		out += "  (more: ask again with " + cmp.Or(page.next, "after") + "=" + strconv.FormatInt(page.seq, 10) + ")"
	}
	return x.text(out + "\n")
}

// answer is the page as JSON, with its events in the form given.
func (page eventPage) answer(events any) map[string]any {
	return map[string]any{"events": events, "seq": page.seq, "more": page.more}
}

// handleReadFeed reads the feed after a position, or with before= backwards
// from one (readFeedBack). With wait=N the request is held
// for up to N seconds until something matching arrives, so an agent waits
// with one call instead of polling. With cursor=NAME the position is the one
// the server keeps for the caller; ack=SEQ moves it first.
//
// It sets the filter from the request (the position; others=, inbox=,
// task=, doc=; any task filter, or mine=), then reads (waitForEvents).
func (s *Server) handleReadFeed(x *c) error {
	ctx := x.ctx()
	v := x.r.URL.Query()
	f := x.feed()
	f.Limit, f.Types = min(x.intParam("limit", defaultFeedPage), maxFeedPage), splitList(v.Get("types"))
	if f.Limit <= 0 {
		f.Limit = defaultFeedPage
	}
	cursor := v.Get("cursor")
	// Refused before anything is done, a cursor moved least of all.
	if v.Has("before") && (v.Has("after") || cursor != "" || v.Has("ack") || v.Has("wait")) {
		return &engine.Error{Code: engine.CodeInvalid, Field: "before", Message: "before reads back from a position: it goes with none of after, cursor, ack and wait"}
	}
	if cursor != "" {
		if ack := x.intParam("ack", 0); ack > 0 {
			if err := s.setCursor(x, cursor, int64(ack)); err != nil {
				return err
			}
		}
		// A cursor not moved yet stands at the start.
		var saved core.Cursor
		if _, err := store.Find(ctx, x.db, &saved, store.Eq("user_id", x.member.UserID), store.Eq("name", cursor)); err != nil {
			return err
		}
		f.After = saved.Seq
	}
	if v.Has("after") {
		f.After = int64(x.intParam("after", 0))
	}
	if truthyParam(v, "others") {
		f.NotActorID = x.member.UserID
	}
	if truthyParam(v, "inbox") {
		f.OnlyAudience = x.member.UserID
	}
	if ref := v.Get("task"); ref != "" {
		t, err := x.taskByRef(x.ctx(), ref)
		if err != nil {
			return err
		}
		f.ScopeType, f.ScopeID = "task", t.ID
	}
	if ref := v.Get("chat"); ref != "" {
		ch, err := x.chatByRef(x.ctx(), ref)
		if err != nil {
			return err
		}
		f.ScopeType, f.ScopeID = core.ThreadChat, string(ch.ID)
	}
	if ref := v.Get("doc"); ref != "" {
		d, err := x.docByID(x.ctx(), ref)
		if err != nil {
			return err
		}
		f.ScopeType, f.ScopeID = "doc", d.ID
	}
	// Any task filter narrows the feed to the events of those tasks.
	query, err := x.queryFromRequest(feedParams...)
	if err != nil {
		return err
	}
	mine := truthyParam(v, "mine")
	if mine || len(v) > 0 && hasTaskFilter(query) {
		query.Archived = true
		tf, _, err := x.taskFilter(x.ctx(), query)
		if err != nil {
			return err
		}
		tf.Limit, tf.Sort = 0, ""
		if mine {
			// The caller's tasks: an agent follows only what it chose to, so
			// following alone would leave out the tasks given to it.
			tf.Involves = x.member.UserID
		}
		// The tasks are kept to the caller's projects by their own filter,
		// and the events are those of the tasks, whatever project each
		// was written in.
		f.Tasks, f.ProjectIDs = &tf, nil
	}
	if v.Has("before") {
		return s.readFeedBack(x, f, int64(x.intParam("before", 0)))
	}
	wait := min(x.intParam("wait", 0), maxFeedWait)
	page, err := s.waitForEvents(x, f, wait, v.Has("after"))
	if err != nil {
		return err
	}
	return x.events(page)
}

// readFeedBack answers the newest events before a position (0: the end of
// the feed), oldest first, as a timeline that opens at its newest reads
// them; more says earlier ones remain (one more is read to know), and seq
// is the oldest given, the position to read back from next. Like a read
// forward, it checks after the read that the caller may still see what
// the request came in to see.
func (s *Server) readFeedBack(x *c, f store.EventFilter, before int64) error {
	opened := accessOf(x.member)
	limit := f.Limit
	f.Desc, f.Before, f.Limit = true, before, limit+1
	evs, err := x.readFeed(x.ctx(), f)
	if err != nil {
		return err
	}
	if err := s.stillSees(x, opened); err != nil {
		return err
	}
	page := eventPage{more: len(evs) > limit, next: "before"}
	evs = evs[:min(len(evs), limit)]
	slices.Reverse(evs)
	page.events = evs
	if len(evs) > 0 {
		page.seq = evs[0].Seq
	}
	return x.events(page)
}

// stillSees refuses the answer to a read when what the caller may see is
// no longer what the request came in with (opened). It is asked after the
// read, not before it: whatever took the access away before an event the
// read found was committed before that event, so the check sees it, and
// nothing said after the access ended goes out.
func (s *Server) stillSees(x *c, opened string) error {
	now, err := s.recheckAccess(x.ctx(), x)
	if err != nil {
		return err
	}
	if now != opened {
		return &httpError{Status: http.StatusConflict, Code: "access_changed", Message: "what you may see changed while this request was waiting; ask again"}
	}
	return nil
}

// waitingBody reads the body of a request that waits (a watch, the
// feed's wait), small, first: net/http notices a caller that left only
// once the body was read, and a wait not told so would go on for no one.
func (x *c) waitingBody() error {
	if x.r.Body == nil || x.r.Body == http.NoBody {
		return nil
	}
	if err := x.s.smallBody(x.w, x.r, waitingBodyLimit); err != nil {
		return errBad("request body: %v", err)
	}
	return nil
}

// waitingBodyLimit is the most a waiting request's body may hold: none
// needs one.
const waitingBodyLimit = 64 << 10

// waitForEvents reads the feed with f in rounds, and answers the first round
// that finds something, or the empty page once wait seconds are over (at
// once when wait is 0). Each round, once it has read, checks that the
// caller may still see what the request was opened to see; between rounds
// it sleeps until the feed moves. With checkAfter, an f.After past the end
// of the feed is refused.
//
// Not covered, known and left for now: mandatory two-step verification is
// not asked again of a held request.
func (s *Server) waitForEvents(x *c, f store.EventFilter, wait int, checkAfter bool) (eventPage, error) {
	if err := x.waitingBody(); err != nil {
		return eventPage{}, err
	}
	ctx := x.ctx()
	deadline := time.Now().Add(time.Duration(wait) * time.Second)
	// What the request came in with, which f was made from.
	opened := accessOf(x.member)
	for round := 0; ; round++ {
		var ws core.Workspace
		if err := s.st.Get(ctx, &ws, store.Eq("id", x.ws.ID)); err != nil {
			return eventPage{}, err
		}
		if round == 0 && checkAfter && f.After > ws.Seq {
			return eventPage{}, &engine.Error{Code: engine.CodeInvalid, Field: "after", Message: fmt.Sprintf("after=%d is past the end of the feed, which stands at %d; read from there, or from 0 for everything", f.After, ws.Seq)}
		}
		evs, err := x.readFeed(ctx, f)
		if err != nil {
			return eventPage{}, err
		}
		// Check that the caller may still see what the request was opened
		// to see, on the first read as on any after waking (stillSees).
		if err := s.stillSees(x, opened); err != nil {
			return eventPage{}, err
		}
		if len(evs) > 0 || wait == 0 || !time.Now().Before(deadline) {
			seq, more := max(ws.Seq, f.After), len(evs) == f.Limit
			if more {
				seq = evs[len(evs)-1].Seq
			} else if n := len(evs); n > 0 && evs[n-1].Seq > seq {
				seq = evs[n-1].Seq
			}
			return eventPage{events: evs, seq: seq, more: more}, nil
		}
		// Nothing yet. Events up to ws.Seq did not match, so skip past them
		// and sleep until the feed moves.
		f.After = max(f.After, ws.Seq)
		wctx, cancel := context.WithDeadline(ctx, deadline)
		hctx, release := s.keptOpenContext(wctx)
		s.hub.Wait(hctx, x.ws.ID, ws.Seq)
		release()
		cancel()
		if ctx.Err() != nil {
			return eventPage{}, ctx.Err()
		}
		select {
		case <-s.quit:
			deadline = time.Now() // the server is stopping: answer with what there is
		default:
		}
	}
}

// The feed gives defaultFeedPage events unless limit= says otherwise, and
// never more than maxFeedPage; a request waits maxFeedWait seconds at most.
const (
	defaultFeedPage = 200
	maxFeedPage     = 2000
	maxFeedWait     = 55
)

// hasTaskFilter reports whether a query narrows tasks at all.
func hasTaskFilter(q core.TaskQuery) bool {
	raw := plainjson.Marshal(q)
	return string(raw) != "{}"
}

// setCursor moves a cursor forward: a cursor never moves back. It is one
// conditional statement, so acknowledgments racing each other leave the
// cursor at the furthest, whichever lands last.
func (s *Server) setCursor(x *c, name string, seq int64) error {
	if err := s.checkCursorPosition(x, name, seq); err != nil {
		return err
	}
	return x.inRun(x.ctx(), func(db store.DB) error {
		return db.Advance(x.ctx(), core.Cursor{WorkspaceID: x.ws.ID, UserID: x.member.UserID, Name: name, Seq: seq, UpdatedAt: time.Now().UnixMilli()},
			"seq", "workspace_id", "user_id", "name")
	})
}

// checkCursorPosition refuses a cursor name the server cannot keep, and a
// position that is not in the feed.
func (s *Server) checkCursorPosition(x *c, name string, seq int64) error {
	if len(name) == 0 || len(name) > 64 {
		return errBad("a cursor name is 1 to 64 characters")
	}
	// Nothing can be handled that has not happened: a position past the end
	// of the feed would hide everything until the feed caught up with it.
	var ws core.Workspace
	if err := s.st.Get(x.ctx(), &ws, store.Eq("id", x.ws.ID)); err != nil {
		return err
	}
	if seq < 0 {
		return &engine.Error{Code: engine.CodeInvalid, Field: "seq", Message: "a feed position is zero or more"}
	}
	if seq > ws.Seq {
		return &engine.Error{Code: engine.CodeInvalid, Field: "seq", Message: fmt.Sprintf("the feed is at %d; %d has not happened yet", ws.Seq, seq)}
	}
	return nil
}

// handleShowFeedCursor says where one of the caller's cursors stands.
func (s *Server) handleShowFeedCursor(x *c) error {
	return showCursor(x, x.r.PathValue("name"))
}

// showCursor answers where the caller's cursor of that name stands; one
// never moved stands at 0.
func showCursor(x *c, name string) error {
	var cursor core.Cursor
	if _, err := store.Find(x.ctx(), x.db, &cursor, store.Eq("user_id", x.member.UserID), store.Eq("name", name)); err != nil {
		return err
	}
	return x.ok(map[string]any{"name": name, "seq": cursor.Seq})
}

// handleMoveFeedCursor marks everything up to seq as handled. dry_run=1
// checks the position and says where the cursor would stand, without
// moving it.
func (s *Server) handleMoveFeedCursor(x *c) error {
	var body struct {
		Seq int64 `json:"seq"`
	}
	if err := x.body(&body); err != nil {
		return err
	}
	name := x.r.PathValue("name")
	if !truthyParam(x.r.URL.Query(), "dry_run") {
		if err := s.setCursor(x, name, body.Seq); err != nil {
			return err
		}
		return showCursor(x, name)
	}
	if err := s.checkCursorPosition(x, name, body.Seq); err != nil {
		return err
	}
	var cursor core.Cursor
	if _, err := store.Find(x.ctx(), x.db, &cursor, store.Eq("user_id", x.member.UserID), store.Eq("name", name)); err != nil {
		return err
	}
	return x.ok(map[string]any{"name": name, "seq": max(cursor.Seq, body.Seq), "dry_run": true})
}

// handleStreamFeed is the live stream: server-sent events, one per feed event, from
// a position. The web app keeps one open; an agent can too.
//
// After the headers it loops: check the caller may still be here (and end
// the stream with "gone" or "reset" if not), read what is new, send it, and
// wait for the feed to move or for the heartbeat.
func (s *Server) handleStreamFeed(x *c) error {
	flusher, ok := x.w.(http.Flusher)
	if !ok {
		return errBad("this connection cannot stream")
	}
	if x.sess != nil && x.sess.Stage == core.SessionRender {
		// The browser taking a picture must see the page settle; an open
		// stream would keep it waiting. "No content" tells it not to retry.
		x.w.WriteHeader(http.StatusNoContent)
		return nil
	}
	ctx, release := s.keptOpenContext(x.ctx())
	defer release()
	after := int64(x.intParam("after", 0))
	if last := x.r.Header.Get("Last-Event-ID"); last != "" {
		if n, err := strconv.ParseInt(last, 10, 64); err == nil {
			after = n
		}
	}
	h := x.w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // tell proxies not to hold the stream back
	x.w.WriteHeader(http.StatusOK)
	fmt.Fprintf(x.w, "retry: 2000\n\n")
	flusher.Flush()
	f := x.feed()
	f.Limit = streamBatch
	beat := time.NewTicker(streamBeat)
	defer beat.Stop()
	// What the stream came in with, which f was made from.
	opened := accessOf(x.member)
	for {
		// Counted before the check: a change of access that lands right
		// after it is then seen by the read and the wait below, not missed.
		pokes := s.hub.Pokes(x.ws.ID)
		// Before anything more goes out: may they still have it? Someone
		// removed, suspended or signed out is told to go; someone whose role
		// or projects changed is told to start over with what they may see now.
		switch now, err := s.recheckAccess(x.ctx(), x); {
		case errors.Is(err, errAccessEnded):
			fmt.Fprintf(x.w, "event: gone\ndata: {}\n\n")
			flusher.Flush()
			return nil
		case err != nil:
			// Whether they may is not known: the stream ends without saying
			// they may not, and the client reconnects and is asked again.
			return nil
		case now != opened:
			fmt.Fprintf(x.w, "event: reset\ndata: {}\n\n")
			flusher.Flush()
			return nil
		}
		// Note where the feed stands before reading it: whatever commits
		// after this moment has a higher number, and wakes the wait below.
		mark := s.hub.Seq(x.ws.ID)
		f.After = after
		evs, err := x.readFeed(ctx, f)
		if err != nil {
			// The headers are sent: the error cannot be the answer. The
			// client reconnects and reads on from its last event.
			if ctx.Err() == nil {
				s.log.Warn("live stream ended on a failed read", "err", err)
			}
			return nil
		}
		if len(evs) > 0 {
			// What was read may have been written after the check above,
			// and after the caller lost the right to it: check once more
			// before any of it is sent.
			if now, err := s.recheckAccess(x.ctx(), x); err != nil || now != opened {
				continue // the top of the loop says how it ends
			}
		}
		if len(evs) == f.Limit && evs[len(evs)-1].Seq-after > streamReplay {
			// Too far behind to replay: tell the client to start over.
			fmt.Fprintf(x.w, "event: reset\ndata: {}\n\n")
			flusher.Flush()
			return nil
		}
		for _, ev := range evs {
			raw := plainjson.Marshal(ev)
			fmt.Fprintf(x.w, "id: %d\ndata: %s\n\n", ev.Seq, raw)
			after = ev.Seq
		}
		if len(evs) > 0 {
			flusher.Flush()
			if len(evs) == f.Limit {
				continue
			}
		}
		woke := make(chan bool, 1)
		wctx, cancel := context.WithCancel(ctx)
		go func() { woke <- s.hub.WaitSince(wctx, x.ws.ID, max(after, mark), pokes) }()
		select {
		case <-woke:
		case <-beat.C:
			// Both a comment and a named event: the second is what a browser's
			// own EventSource lets a page see, to tell a live stream from a dead one.
			fmt.Fprintf(x.w, ": beat\n\nevent: beat\ndata: {}\n\n")
			flusher.Flush()
		case <-ctx.Done():
			cancel()
			return nil
		}
		cancel()
	}
}

// The live stream sends streamBatch events at a time, a heartbeat every
// streamBeat, and tells a client more than streamReplay events behind to
// start over.
const (
	streamBatch  = 500
	streamBeat   = 25 * time.Second
	streamReplay = 5000
)

// recheckAccess says whether the caller of a held connection may still be
// here, and a fingerprint of what they may see. A connection that stays open
// for minutes must not outlive the access it was opened with: it is asked
// again before anything more is sent on it. It fails with errAccessEnded
// when the caller may not, and with errAccessUnchecked when the database
// could not say (the read's error is logged): either way nothing goes out,
// but only the first tells a client its access is gone.
func (s *Server) recheckAccess(ctx context.Context, x *c) (fingerprint string, err error) {
	// Bounded, and ended with the request (ctx): a check is for a caller
	// still there, and one the database does not answer in time is not
	// known.
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, recheckWait)
	defer cancel()
	now := time.Now().UnixMilli()
	unchecked := func(err error) (string, error) {
		if parent.Err() == nil {
			s.log.Warn("a held connection's access could not be checked", "err", err)
		}
		return "", errAccessUnchecked
	}
	if x.token != nil {
		var t core.APIToken
		found, err := store.Find(ctx, s.st, &t, store.Eq("id", x.token.ID), store.Null("revoked_at"))
		if err != nil {
			return unchecked(err)
		}
		if !found || (t.ExpiresAt != 0 && t.ExpiresAt < now) {
			return "", errAccessEnded
		}
	}
	if x.sess != nil {
		var session core.Session
		found, err := store.Find(ctx, s.st, &session, store.Eq("id", x.sess.ID), store.Null("revoked_at"))
		if err != nil {
			return unchecked(err)
		}
		if !found || session.ExpiresAt < now {
			return "", errAccessEnded
		}
	}
	var user core.User
	found, err := store.Find(ctx, s.st, &user, store.Eq("id", x.user.ID), store.Live)
	if err != nil {
		return unchecked(err)
	}
	if !found || user.DisabledAt != 0 {
		return "", errAccessEnded
	}
	n, err := s.st.Count(ctx, "workspaces", store.Eq("id", x.ws.ID), store.Live)
	if err != nil {
		return unchecked(err)
	}
	if n == 0 {
		return "", errAccessEnded // the workspace itself is gone
	}
	var member core.Member
	found, err = store.Find(ctx, x.db, &member, store.Eq("user_id", x.user.ID), store.Null("removed_at"))
	if err != nil {
		return unchecked(err)
	}
	if !found || member.SuspendedAt != 0 {
		return "", errAccessEnded
	}
	// A run's token reads as its run's member: the run must still hold the
	// token, and what the run's person may read now bounds it.
	if x.token != nil && x.token.Kind == core.TokenRun {
		_, asker, err := engine.RunReach(ctx, x.db, x.token.RunID, x.user.ID, x.token.ID, s.now().UnixMilli())
		if ee, refused := errors.AsType[*engine.Error](err); refused && ee.Code == engine.CodeForbidden {
			return "", errAccessEnded
		}
		if err != nil {
			return unchecked(err)
		}
		member = engine.RunMember(member, asker)
	}
	return accessOf(member), nil
}

// recheckWait is how long recheckAccess waits for the database.
const recheckWait = 10 * time.Second

// accessOf is a fingerprint of what a member may see: its role and scope.
// A held connection compares the member's now with the one it came in
// with, from which its filter was made.
func accessOf(member core.Member) string {
	return string(member.Role) + " " + string(plainjson.Marshal(member.Scope))
}

// What recheckAccess fails with: the caller's access ended, or the database
// could not say whether it did, and the caller is asked to try again.
var (
	errAccessEnded     = errUnauthorized("your access ended while this request was waiting")
	errAccessUnchecked = &httpError{Status: http.StatusServiceUnavailable, Code: "unavailable", Message: "your access could not be checked just now; try again", RetryAfter: 5}
)

// accessChanged wakes every held connection, on this server and the others,
// to ask again whether its caller may still be here: a session was ended, a
// token revoked, an account disabled.
func (s *Server) accessChanged() {
	s.hub.PokeAll()
	if poker, ok := s.st.(interface{ Poke(context.Context) error }); ok {
		// Detached: the change that ended the access is done, and no request
		// waits on this. Best effort: a held connection on another server
		// still asks again before it sends anything.
		if err := poker.Poke(context.Background()); err != nil {
			s.log.Warn("other servers not woken", "err", err)
		}
	}
}
