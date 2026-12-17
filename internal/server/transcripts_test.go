package server_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/server"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// transcriptAnswer is what POST …/runner/runs/{id}/items answers.
type transcriptAnswer struct {
	Rev   int64
	Stop  bool
	Force bool
}

// transcriptPage is what GET …/runs/{id}/items answers.
type transcriptPage struct {
	Items []struct {
		Ordinal, Rev int64
		Kind, State  string
		Body         string
	}
	Rev   int64
	Usage map[string]any
	Stage string
	More  bool
	Ended bool
}

// runAtWork is a run claimed and under way on a computer.
type runAtWork struct {
	computer string
	claim    *claimAnswer
	next     int64 // the claim's next_ordinal
}

// startRun assigns a new task of project to agent and has computer claim
// and accept its run.
func (s *site) startRun(t *testing.T, computer, project, agent string) runAtWork {
	t.Helper()
	s.change(t, s.owner, "", "task.create", M{"project": project, "title": "Work for " + agent, "assignee": agent})
	var raw struct {
		Claim *struct {
			NextOrdinal *int64 `json:"next_ordinal"`
		}
	}
	body := s.call(t, nil, computer, "POST", w+"/runner/claim", nil, 200, &raw)
	var c claimAnswer
	if err := json.Unmarshal([]byte(body), &c); err != nil || c.Claim == nil || raw.Claim.NextOrdinal == nil {
		t.Fatalf("the claim: %s", body)
	}
	s.call(t, nil, computer, "POST", w+"/runner/runs/"+c.Claim.Run.ID+"/accept", M{"id": id.New(), "claim_id": c.Claim.Run.ClaimID, "program_session": id.New()}, 200, nil)
	return runAtWork{computer: computer, claim: &c, next: *raw.Claim.NextOrdinal}
}

func (r runAtWork) id() string { return r.claim.Claim.Run.ID }

// write writes items (and anything else in extra) to the run's transcript.
func (s *site) write(t *testing.T, r runAtWork, want int, items []M, extra M) transcriptAnswer {
	t.Helper()
	body := M{"claim_id": r.claim.Claim.Run.ClaimID, "items": items}
	maps.Copy(body, extra)
	var a transcriptAnswer
	var out any
	if want == 200 {
		out = &a
	}
	s.call(t, nil, r.computer, "POST", w+"/runner/runs/"+r.id()+"/items", body, want, out)
	return a
}

// texts are n text items from ordinal from on, each with a body of size
// bytes.
func texts(from int64, n, size int) []M {
	items := make([]M, n)
	for i := range items {
		items[i] = M{"ordinal": from + int64(i), "kind": "text", "state": "ok", "body": strings.Repeat(fmt.Sprintf("word %d ", i), size/6+1)[:size]}
	}
	return items
}

// transcriptStream is a live stream of a run's transcript, read in the
// background.
func (s *site) transcriptStream(t *testing.T, token, runID, lastEventID string) *stream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.url+w+"/runs/"+runID+"/items/stream", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("open the transcript's stream: %v %v", err, resp)
	}
	st := &stream{done: make(chan struct{}), close: cancel}
	go func() {
		defer close(st.done)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 64<<20)
		for sc.Scan() {
			st.mu.Lock()
			st.text.WriteString(sc.Text() + "\n")
			st.mu.Unlock()
		}
	}()
	t.Cleanup(cancel)
	return st
}

// personToken is a token of the owner's, for what a browser's session
// cannot hold open by hand.
func (s *site) personToken(t *testing.T) string {
	t.Helper()
	var out struct{ Token string }
	s.call(t, s.owner, "", "POST", w+"/tokens", M{"name": "reader"}, 201, &out)
	return out.Token
}

// TestATranscriptStandsBesideTheFeed: the computer holding a run writes its
// transcript and whoever may read the run's task reads it, after any rev.
// None of it is the workspace's: the feed does not move, no change is
// recorded, and a request waiting on the feed is not woken. A run's token
// reads none, nor does anyone of another workspace.
func TestATranscriptStandsBesideTheFeed(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		laptop := s.readyComputer(t, s.owner, "3f9c0a7d5e21b864", "SVA")
		run := s.startRun(t, laptop, "SVA", "@artist")
		if run.next != 1 {
			t.Fatalf("a new run goes on at %d", run.next)
		}
		var ws core.Workspace
		if err := st.Get(context.Background(), &ws, store.Eq("slug", "games")); err != nil {
			t.Fatal(err)
		}
		changes := func() int {
			n, err := st.In(ws.ID).Count(context.Background(), "changes")
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		var me struct{ Seq int64 }
		s.call(t, s.owner, "", "GET", w+"/me", nil, 200, &me)
		changesBefore := changes()
		// A request held on the feed from where it stands.
		held := make(chan time.Duration, 1)
		go func() {
			start := time.Now()
			req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("%s%s/events?wait=2&after=%d", s.url, w, me.Seq), nil)
			resp, err := s.owner.Do(req)
			if err == nil {
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
			held <- time.Since(start)
		}()
		time.Sleep(200 * time.Millisecond)

		a := s.write(t, run, 200, texts(1, 3, 100), M{"usage": M{"model": "opus", "input_tokens": 10}, "stage": "working"})
		if a.Rev != 3 || a.Stop || a.Force {
			t.Fatalf("the write's answer: %+v", a)
		}
		s.write(t, run, 200, []M{{"ordinal": 2, "kind": "text", "state": "ok", "body": "written again"}}, nil)
		s.write(t, run, 400, []M{{"ordinal": 4, "kind": "text", "state": "ok", "body": strings.Repeat("a", 64<<10+1)}}, nil)
		s.write(t, run, 400, []M{{"ordinal": 2, "kind": "tool", "state": "ok"}}, nil)

		if took := <-held; took < 1500*time.Millisecond {
			t.Fatalf("a transcript's write woke a request waiting on the feed (after %s)", took)
		}
		var after struct{ Seq int64 }
		s.call(t, s.owner, "", "GET", w+"/me", nil, 200, &after)
		if after.Seq != me.Seq || changes() != changesBefore {
			t.Fatalf("a transcript reached the feed: %d to %d, changes %d to %d", me.Seq, after.Seq, changesBefore, changes())
		}

		// Read whole, after a rev, and in pages.
		var page transcriptPage
		s.call(t, s.owner, "", "GET", w+"/runs/"+run.id()+"/items", nil, 200, &page)
		if len(page.Items) != 3 || page.Rev != 4 || page.Items[2].Ordinal != 2 || page.Items[2].Body != "written again" || page.Stage != "working" ||
			page.Usage["model"] != "opus" || page.More || page.Ended {
			t.Fatalf("the whole transcript: %+v", page)
		}
		s.call(t, s.owner, "", "GET", w+"/runs/"+run.id()+"/items?after=3", nil, 200, &page)
		if len(page.Items) != 1 || page.Items[0].Rev != 4 {
			t.Fatalf("after rev 3: %+v", page)
		}
		s.call(t, s.owner, "", "GET", w+"/runs/"+run.id()+"/items?limit=2", nil, 200, &page)
		if len(page.Items) != 2 || page.Rev != 3 || !page.More {
			t.Fatalf("a page of two: %+v", page)
		}

		// Not for a run's own token, nor across workspaces.
		s.call(t, nil, run.claim.Claim.Token, "GET", w+"/runs/"+run.id()+"/items", nil, 403, nil)
		var other struct{ Slug string }
		s.call(t, s.owner, "", "POST", "/api/v1/workspaces", M{"name": "Elsewhere"}, 201, &other)
		s.call(t, s.owner, "", "GET", "/api/v1/w/"+other.Slug+"/runs/"+run.id()+"/items", nil, 404, nil)
		s.call(t, s.owner, "", "GET", "/api/v1/w/"+other.Slug+"/runs/"+run.id()+"/items/stream", nil, 404, nil)

		// Once the run ended nothing more is taken, and the page says so.
		s.call(t, nil, laptop, "POST", w+"/runner/runs/"+run.id()+"/end", M{"id": id.New(), "claim_id": run.claim.Claim.Run.ClaimID, "state": "done",
			"final": "Drawn.", "model": "opus", "usage": M{"input_tokens": 20, "turns": 2}, "files": []M{{"path": "boss.png", "added": 1}}}, 200, nil)
		body := s.call(t, nil, laptop, "POST", w+"/runner/runs/"+run.id()+"/items", M{"claim_id": run.claim.Claim.Run.ClaimID, "items": texts(5, 1, 10)}, 409, nil)
		if !strings.Contains(body, "claim_lost") {
			t.Fatalf("a write after the end: %s", body)
		}
		s.call(t, s.owner, "", "GET", w+"/runs/"+run.id()+"/items", nil, 200, &page)
		if !page.Ended || page.Rev != 4 {
			t.Fatalf("the transcript of an ended run: %+v", page)
		}
	})
}

// TestATranscriptsStreamFollowsTheRun: a live stream sends what came after
// the reader's rev (Last-Event-ID), then each move, and ends once the run
// ended and all of it was sent. It ends too when the reader may no longer
// read the run: gone for one whose access ended, reset for one whose
// projects changed.
func TestATranscriptsStreamFollowsTheRun(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		laptop := s.readyComputer(t, s.owner, "3f9c0a7d5e21b864", "SVA")
		run := s.startRun(t, laptop, "SVA", "@artist")
		s.write(t, run, 200, texts(1, 2, 50), nil)
		token := s.personToken(t)
		watcher, suspended := s.agentToken(t, "watcher"), s.agentToken(t, "lookout")

		resumed := s.transcriptStream(t, token, run.id(), "1")
		narrowed := s.transcriptStream(t, watcher, run.id(), "")
		ended := s.transcriptStream(t, suspended, run.id(), "")
		eventually(t, "the resumed stream to send what came after rev 1", func() bool {
			return strings.Contains(resumed.all(), "id: 2\nevent: items")
		})
		if got := resumed.all(); strings.Contains(got, `"ordinal":1,`) {
			t.Fatalf("a stream resumed at rev 1 sent it again: %s", got)
		}
		s.write(t, run, 200, texts(3, 1, 50), nil)
		eventually(t, "the move to reach the stream", func() bool { return strings.Contains(resumed.all(), "id: 3\nevent: items") })

		s.change(t, s.owner, "", "agent.update", M{"id": "@watcher", "scope": M{"projects": []string{"OPS"}}})
		s.change(t, s.owner, "", "member.update", M{"id": "@lookout", "suspended": true})
		eventually(t, "the narrowed reader's stream to end", narrowed.ended)
		eventually(t, "the suspended reader's stream to end", ended.ended)
		if got := narrowed.all(); !strings.Contains(got, "event: reset") {
			t.Fatalf("a reader whose projects changed was not told to start over: %s", got)
		}
		if got := ended.all(); !strings.Contains(got, "event: gone") {
			t.Fatalf("a reader whose access ended was not told: %s", got)
		}

		s.call(t, nil, laptop, "POST", w+"/runner/runs/"+run.id()+"/end", M{"id": id.New(), "claim_id": run.claim.Claim.Run.ClaimID, "state": "done", "final": "Drawn."}, 200, nil)
		eventually(t, "the stream to end with the run", resumed.ended)
		if got := resumed.all(); !strings.HasSuffix(got, "event: end\ndata: {}\n\n") {
			t.Fatalf("the stream of an ended run: %s", got)
		}
	})
}

// TestASlowReaderIsDroppedWithoutSlowingTheComputer: a reader that takes
// nothing of what its stream sends is dropped once a write to it waits
// past StreamWait, while the computer's writes go on as fast as ever.
func TestASlowReaderIsDroppedWithoutSlowingTheComputer(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSiteWith(t, st, func(cfg *server.Config) { cfg.PrivateNetworks, cfg.StreamWait = loopback, 50*time.Millisecond })
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		laptop := s.readyComputer(t, s.owner, "3f9c0a7d5e21b864", "SVA")
		run := s.startRun(t, laptop, "SVA", "@artist")
		token := s.personToken(t)
		// What a write of this size takes with nobody reading, on this
		// machine as loaded as it is now: the measure the writes below are
		// held to (under the race detector on a busy machine one takes
		// seconds by itself).
		began := time.Now()
		s.write(t, run, 200, texts(1, 100, 60<<10), nil)
		alone := time.Since(began)

		u, _ := url.Parse(s.url)
		conn, err := net.Dial("tcp", u.Host)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		// A bounded window, so that the kernels hold a few MiB at most of
		// what the reader never reads (the server's send buffer grows to
		// 4 MiB on Linux): far less than is written below. Not smaller than
		// a loopback segment (64 KiB on Linux): a window under one makes
		// the sender wait on probes that back off for minutes, and what
		// the server sent before it dropped the reader would not come in
		// time.
		if err := conn.(*net.TCPConn).SetReadBuffer(256 << 10); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(conn, "GET %s/runs/%s/items/stream HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\n\r\n", w, run.id(), u.Host, token)
		time.Sleep(200 * time.Millisecond)

		// 36 MiB more, far more than the connection's buffers hold, a
		// write at a time.
		var slowest time.Duration
		for n := range int64(6) {
			start := time.Now()
			s.write(t, run, 200, texts(101+n*100, 100, 60<<10), nil)
			slowest = max(slowest, time.Since(start))
		}
		if slowest > 5*time.Second+4*alone {
			t.Fatalf("a reader that does not read slowed a write to %s (%s with nobody reading)", slowest, alone)
		}
		// Reading now finds what went out before the reader was dropped,
		// then the end of the connection: no end of the run, which is open.
		conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		got, err := io.ReadAll(conn)
		if err != nil {
			t.Fatalf("the dropped reader's connection did not close: %v (%d bytes read)", err, len(got))
		}
		if strings.Contains(string(got), "event: end") || strings.Contains(string(got), `"ordinal":700,`) {
			t.Fatalf("a dropped reader got all of it (%d bytes)", len(got))
		}
		// The run goes on, and a reader that reads gets all of it.
		s.write(t, run, 200, texts(701, 1, 10), nil)
		var page transcriptPage
		s.call(t, s.owner, "", "GET", w+"/runs/"+run.id()+"/items?after=700", nil, 200, &page)
		if len(page.Items) != 1 || page.Rev != 701 {
			t.Fatalf("after the dropped reader: %+v", page)
		}
	})
}

// TestATranscriptsWritesHaveTheirOwnLimit: a computer's writes of one run's
// transcript are limited for that run alone, scaled as every limit is;
// past it they are refused while the claim is renewed as ever, and the
// computer's other runs write on.
func TestATranscriptsWritesHaveTheirOwnLimit(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Coder", "handle": "coder"})
		laptop := s.readyComputer(t, s.owner, "3f9c0a7d5e21b864", "SVA", "OPS")
		first, second := s.startRun(t, laptop, "SVA", "@artist"), s.startRun(t, laptop, "OPS", "@coder")
		// 30 of the default 1,200 a minute: a run writes 15 times a minute.
		s.call(t, s.owner, "", "PUT", "/api/v1/admin/settings/limits.api_per_minute", json.RawMessage("30"), 200, nil)
		s.freshLimitMinute(t)
		for n := 1; n <= 16; n++ {
			status, out := s.post(t, laptop, w+"/runner/runs/"+first.id()+"/items", M{"claim_id": first.claim.Claim.Run.ClaimID, "items": texts(int64(n), 1, 10)})
			want := http.StatusOK
			if n == 16 {
				want = http.StatusTooManyRequests
			}
			if status != want {
				t.Fatalf("write %d of the minute: %d %s, want %d", n, status, out, want)
			}
		}
		s.call(t, nil, laptop, "POST", w+"/runner/runs/"+first.id()+"/renew", M{"id": id.New(), "claim_id": first.claim.Claim.Run.ClaimID}, 200, nil)
		s.write(t, second, 200, texts(1, 1, 10), nil)
	})
}

// post sends body to path with token and answers the status and body.
func (s *site) post(t *testing.T, token, path string, body any) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, s.url+path, strings.NewReader(string(raw)))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

// TestATranscriptsStreamHearsAnotherServer: a write taken by one server
// reaches a stream held by another at once (Postgres's notification of
// the run).
func TestATranscriptsStreamHearsAnotherServer(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		if st.Dialect() != "postgres" {
			t.Skip("several servers need Postgres")
		}
		a := newSite(t, st)
		b := secondServer(t, st)
		a.change(t, a.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		a.change(t, a.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		laptop := a.readyComputer(t, a.owner, "3f9c0a7d5e21b864", "SVA")
		run := a.startRun(t, laptop, "SVA", "@artist")
		sm := b.transcriptStream(t, a.personToken(t), run.id(), "")
		// B hears A once its listener is up, which nothing announces: A
		// writes until B's stream carries one.
		next := int64(1)
		eventually(t, "the other server to hear the first one", func() bool {
			a.write(t, run, 200, texts(next, 1, 10), nil)
			next++
			for wait := time.Now().Add(time.Second); time.Now().Before(wait); time.Sleep(20 * time.Millisecond) {
				if strings.Contains(sm.all(), fmt.Sprintf("id: %d\n", next-1)) {
					return true
				}
			}
			return false
		})
		start := time.Now()
		a.write(t, run, 200, texts(next, 1, 10), nil)
		eventually(t, "the other server's stream to carry the write", func() bool { return strings.Contains(sm.all(), fmt.Sprintf("id: %d\n", next)) })
		if took := time.Since(start); took > 3*time.Second {
			t.Fatalf("the other server heard of the write after %s", took)
		}
	})
}

// heldHeads is a store that can hold the next read of a transcript's head:
// a read of a page is held between its check of the run and its read of
// the rows, in which anything can happen.
type heldHeads struct {
	store.Store
	mu      sync.Mutex
	reached chan struct{}
	let     chan struct{}
}

// holdNext holds the next read of a head: reached is closed when it
// begins, and it goes on once release is called.
func (s *heldHeads) holdNext(t *testing.T) (reached <-chan struct{}, release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reached, s.let = make(chan struct{}), make(chan struct{})
	release = sync.OnceFunc(func() { close(s.let) })
	t.Cleanup(release)
	return s.reached, release
}

func (s *heldHeads) In(workspaceID string) store.DB {
	return heldHeadsDB{DB: s.Store.In(workspaceID), heads: s}
}

type heldHeadsDB struct {
	store.DB
	heads *heldHeads
}

func (d heldHeadsDB) Get(ctx context.Context, dst any, where ...store.Cond) error {
	if _, head := dst.(*core.RunTranscript); head {
		d.heads.mu.Lock()
		reached, let := d.heads.reached, d.heads.let
		d.heads.reached = nil
		d.heads.mu.Unlock()
		if reached != nil {
			close(reached)
			<-let
		}
	}
	return d.DB.Get(ctx, dst, where...)
}

// madeToken is a token made for a member: its secret and its id.
func (s *site) madeToken(t *testing.T, args M) (token, tokenID string) {
	t.Helper()
	var out struct {
		Token string
		Info  struct{ ID string }
	}
	s.call(t, s.owner, "", "POST", w+"/tokens", args, 201, &out)
	return out.Token, out.Info.ID
}

// answer is what a request answered: its status and body.
type answer struct {
	status int
	body   string
}

// get sends a GET with token in the background; its answer comes on the
// channel.
func (s *site) get(token, path string) <-chan answer {
	out := make(chan answer, 1)
	go func() {
		req, _ := http.NewRequest(http.MethodGet, s.url+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			out <- answer{0, err.Error()}
			return
		}
		defer resp.Body.Close()
		// A stream's first bytes are enough: its status and first event.
		buf := make([]byte, 64<<10)
		n, _ := io.ReadAtLeast(resp.Body, buf, 1)
		out <- answer{resp.StatusCode, string(buf[:n])}
	}()
	return out
}

// TestATranscriptsReadChecksAccessAfterReading: what a page read finds is
// sent only when the caller may still read it once it was read: a token
// revoked while the page was read gets nothing of it, the page nor the
// stream's first; a task moved where the caller may not read is not found.
func TestATranscriptsReadChecksAccessAfterReading(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		held := &heldHeads{Store: st}
		s := newSite(t, held)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Reader", "handle": "reader", "scope": M{"projects": []string{"SVA"}}})
		laptop := s.readyComputer(t, s.owner, "3f9c0a7d5e21b864", "SVA", "OPS")
		run := s.startRun(t, laptop, "SVA", "@artist")
		items := w + "/runs/" + run.id() + "/items"
		read := func(t *testing.T, token, path string, meanwhile func()) answer {
			t.Helper()
			reached, release := held.holdNext(t)
			got := s.get(token, path)
			<-reached
			meanwhile()
			release()
			return <-got
		}
		for _, path := range []string{items, items + "/stream"} {
			token, tokenID := s.madeToken(t, M{"user": "@reader"})
			got := read(t, token, path, func() {
				s.call(t, s.owner, "", "DELETE", w+"/tokens/"+tokenID, nil, 200, nil)
				s.write(t, run, 200, []M{{"ordinal": run.next, "kind": "text", "state": "ok", "body": "said after the revocation"}}, nil)
				run.next++
			})
			if got.status != 401 || strings.Contains(got.body, "said after") {
				t.Fatalf("%s, its token revoked while it was read: %d %s", path, got.status, got.body)
			}
		}
		token, _ := s.madeToken(t, M{"user": "@reader"})
		got := read(t, token, items, func() {
			s.change(t, s.owner, "", "task.move", M{"id": "SVA-1", "project": "OPS"})
		})
		if got.status != 404 {
			t.Fatalf("a page whose task moved where its reader may not read, while it was read: %d %s", got.status, got.body)
		}
	})
}

// TestATranscriptsCursorPastItsHeadIsReadFromTheHead: an after, or a
// Last-Event-ID, past the head is answered from the head, and the stream
// goes on from there; a Last-Event-ID that is no rev is refused.
func TestATranscriptsCursorPastItsHeadIsReadFromTheHead(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		laptop := s.readyComputer(t, s.owner, "3f9c0a7d5e21b864", "SVA")
		run := s.startRun(t, laptop, "SVA", "@artist")
		s.write(t, run, 200, texts(1, 2, 10), nil)
		var page transcriptPage
		s.call(t, s.owner, "", "GET", w+"/runs/"+run.id()+"/items?after=99", nil, 200, &page)
		if page.Rev != 2 || len(page.Items) != 0 {
			t.Fatalf("after past the head: %+v", page)
		}
		token := s.personToken(t)
		sm := s.transcriptStream(t, token, run.id(), "99")
		eventually(t, "the stream to answer from the head", func() bool { return strings.Contains(sm.all(), "id: 2\nevent: items") })
		s.write(t, run, 200, texts(3, 1, 10), nil)
		eventually(t, "what came after the head to reach the stream", func() bool { return strings.Contains(sm.all(), "id: 3\nevent: items") })
		for _, bad := range []string{"x", "-1", "99999999999999999999"} {
			req, _ := http.NewRequest(http.MethodGet, s.url+w+"/runs/"+run.id()+"/items/stream", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Last-Event-ID", bad)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("Last-Event-ID %q: %d", bad, resp.StatusCode)
			}
		}
	})
}

// TestATranscriptsPagesAndStreamsAreBounded: a page stops at about 1 MiB
// of bodies and says more; a caller follows at most 50 transcripts at
// once.
func TestATranscriptsPagesAndStreamsAreBounded(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		laptop := s.readyComputer(t, s.owner, "3f9c0a7d5e21b864", "SVA")
		run := s.startRun(t, laptop, "SVA", "@artist")
		s.write(t, run, 200, texts(1, 20, 60<<10), nil)
		var page transcriptPage
		s.call(t, s.owner, "", "GET", w+"/runs/"+run.id()+"/items", nil, 200, &page)
		if len(page.Items) != 17 || !page.More || page.Rev != 17 {
			t.Fatalf("a page of 20 items of 60 KiB: %d items, more %v, rev %d", len(page.Items), page.More, page.Rev)
		}
		s.call(t, s.owner, "", "GET", w+"/runs/"+run.id()+"/items?after=17", nil, 200, &page)
		if len(page.Items) != 3 || page.More {
			t.Fatalf("the page after: %d items, more %v", len(page.Items), page.More)
		}

		token := s.personToken(t)
		var streams []*stream
		for range 50 {
			streams = append(streams, s.transcriptStream(t, token, run.id(), "20"))
		}
		req, _ := http.NewRequest(http.MethodGet, s.url+w+"/runs/"+run.id()+"/items/stream", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("a 51st stream: %d", resp.StatusCode)
		}
		streams[0].close()
		eventually(t, "a stream closed to make room", func() bool {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.url+w+"/runs/"+run.id()+"/items/stream", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return false
			}
			resp.Body.Close()
			return resp.StatusCode == http.StatusOK
		})
	})
}

// TestATranscriptsStreamHearsAnEndBetweenItsFirstReadAndItsWait: the run
// ended while the stream's first page was read is heard at once, not at
// the next heartbeat.
func TestATranscriptsStreamHearsAnEndBetweenItsFirstReadAndItsWait(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		held := &heldHeads{Store: st}
		s := newSite(t, held)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		laptop := s.readyComputer(t, s.owner, "3f9c0a7d5e21b864", "SVA")
		run := s.startRun(t, laptop, "SVA", "@artist")
		token := s.personToken(t)
		reached, release := held.holdNext(t)
		opened := make(chan *stream, 1)
		go func() { opened <- s.transcriptStream(t, token, run.id(), "") }()
		<-reached
		s.call(t, nil, laptop, "POST", w+"/runner/runs/"+run.id()+"/end", M{"id": id.New(), "claim_id": run.claim.Claim.Run.ClaimID, "state": "done", "final": "Drawn."}, 200, nil)
		release()
		sm := <-opened
		eventually(t, "the stream to end with the run, before its heartbeat", sm.ended)
		if got := sm.all(); !strings.HasSuffix(got, "event: end\ndata: {}\n\n") {
			t.Fatalf("the stream of a run ended as it was opened: %s", got)
		}
	})
}

// TestAQuietTranscriptsStreamStaysOpenOnHTTP2: the write deadline is armed
// for each write alone, so that a stream with nothing to send is not reset
// once it passed (HTTP/2 resets a stream whose write deadline passed).
func TestAQuietTranscriptsStreamStaysOpenOnHTTP2(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSiteWith(t, st, func(cfg *server.Config) { cfg.PrivateNetworks, cfg.StreamWait = loopback, 200*time.Millisecond })
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		laptop := s.readyComputer(t, s.owner, "3f9c0a7d5e21b864", "SVA")
		run := s.startRun(t, laptop, "SVA", "@artist")
		token := s.personToken(t)
		h2 := httptest.NewUnstartedServer(s.srv.Handler())
		h2.EnableHTTP2 = true
		h2.StartTLS()
		t.Cleanup(h2.Close)
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, h2.URL+w+"/runs/"+run.id()+"/items/stream", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := h2.Client().Do(req)
		if err != nil || resp.StatusCode != http.StatusOK || resp.ProtoMajor != 2 {
			t.Fatalf("open the stream over HTTP/2: %v %v", err, resp)
		}
		defer resp.Body.Close()
		lines := make(chan string, 64)
		go func() {
			defer close(lines)
			sc := bufio.NewScanner(resp.Body)
			for sc.Scan() {
				lines <- sc.Text()
			}
		}()
		time.Sleep(time.Second) // five deadlines' worth of quiet
		s.write(t, run, 200, texts(1, 1, 10), nil)
		for {
			select {
			case line, open := <-lines:
				if !open {
					t.Fatal("a quiet stream was ended")
				}
				if line == "id: 1" {
					return
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the write did not reach a quiet stream")
			}
		}
	})
}

// TestATranscriptsStreamDoesNotWaitForABody: a stream sent with a body that
// stalls is refused once BodyWait passed.
func TestATranscriptsStreamDoesNotWaitForABody(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSiteWith(t, st, func(cfg *server.Config) { cfg.PrivateNetworks, cfg.BodyWait = loopback, 300*time.Millisecond })
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		laptop := s.readyComputer(t, s.owner, "3f9c0a7d5e21b864", "SVA")
		run := s.startRun(t, laptop, "SVA", "@artist")
		u, _ := url.Parse(s.url)
		conn, err := net.Dial("tcp", u.Host)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		fmt.Fprintf(conn, "GET %s/runs/%s/items/stream HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nContent-Length: 100\r\n\r\nabc", w, run.id(), u.Host, s.personToken(t))
		conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		status, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil || !strings.HasPrefix(status, "HTTP/1.1 400") {
			t.Fatalf("a stream whose body stalls: %q %v", status, err)
		}
	})
}

// TestNoTextAComputerSendsKeepsANUL: a NUL in any text a computer sends
// (a transcript's item, a step, a run's last message, a file's path) is
// kept as U+FFFD, on SQLite as on Postgres, which keeps no NUL in text.
func TestNoTextAComputerSendsKeepsANUL(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		laptop := s.readyComputer(t, s.owner, "3f9c0a7d5e21b864", "SVA")
		run := s.startRun(t, laptop, "SVA", "@artist")
		runs := w + "/runner/runs/" + run.id()
		s.write(t, run, 200, []M{{"ordinal": 1, "kind": "tool", "state": "ok", "tool": "Ba\x00sh", "title": "t\x00", "body": "a\x00b\\u0000", "meta": M{"path": "p\x00"}}}, nil)
		s.call(t, nil, laptop, "POST", runs+"/steps", M{"id": id.New(), "claim_id": run.claim.Claim.Run.ClaimID, "steps": []M{{"tool": "Bash", "text": "step\x00"}}}, 200, nil)
		s.call(t, nil, laptop, "POST", runs+"/end", M{"id": id.New(), "claim_id": run.claim.Claim.Run.ClaimID, "state": "done", "final": "done\x00",
			"files": []M{{"path": "f\x00.go", "added": 1}}}, 200, nil)
		var page struct {
			Items []struct {
				Tool, Title, Body string
				Meta              struct{ Path string }
			}
		}
		s.call(t, s.owner, "", "GET", w+"/runs/"+run.id()+"/items", nil, 200, &page)
		if it := page.Items[0]; it.Tool != "Ba�sh" || it.Title != "t�" || it.Body != "a�b\\u0000" || it.Meta.Path != "p�" {
			t.Fatalf("an item with NULs: %+v", it)
		}
		var detail struct {
			Runs []struct {
				Summary string
				Steps   []struct{ Text string }
				Files   []struct{ Path string }
			}
		}
		s.call(t, s.owner, "", "GET", w+"/tasks/SVA-1?raw=1", nil, 200, &detail)
		r := detail.Runs[0]
		if r.Summary != "done�" || r.Steps[0].Text != "step�" || r.Files[0].Path != "f�.go" {
			t.Fatalf("a run with NULs: %+v", r)
		}
	})
}

// TestAComputersTranscriptCallsAreCountedRefusedOrNot: a computer's calls
// to write transcripts count against its limit before anything else is
// checked, those refused before their handler too; a run's own count is kept only for a
// run's id, and a run not there is a claim lost as another's is.
func TestAComputersTranscriptCallsAreCountedRefusedOrNot(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		laptop := s.readyComputer(t, s.owner, "3f9c0a7d5e21b864", "SVA")
		run := s.startRun(t, laptop, "SVA", "@artist")
		body := M{"claim_id": run.claim.Claim.Run.ClaimID, "items": texts(1, 1, 10)}

		garbage := strings.Repeat("z", 300)
		for _, other := range []string{id.New(), garbage} {
			if status, out := s.post(t, laptop, w+"/runner/runs/"+other+"/items", body); status != 409 || !strings.Contains(out, "claim_lost") {
				t.Fatalf("a run not there (%.10s…): %d %s", other, status, out)
			}
		}
		for _, key := range s.srv.LimitKeys() {
			if strings.Contains(key, garbage) {
				t.Fatalf("a path that is no run's id was counted: %.80s", key)
			}
		}

		// 30 of the default 1,200 a minute: the computer writes 120 a
		// minute. Counted from a minute of its own, whatever the wall clock.
		s.call(t, s.owner, "", "PUT", "/api/v1/admin/settings/limits.api_per_minute", json.RawMessage("30"), 200, nil)
		s.freshLimitMinute(t)
		for range 119 {
			// Refused before its handler: the workspace is not the computer's.
			if status, out := s.post(t, laptop, "/api/v1/w/elsewhere/runner/runs/"+run.id()+"/items", body); status < 400 || status == http.StatusTooManyRequests {
				t.Fatalf("a call to another workspace: %d %s", status, out)
			}
		}
		if status, out := s.post(t, laptop, w+"/runner/runs/"+run.id()+"/items", body); status != http.StatusOK {
			t.Fatalf("the 120th call of the minute: %d %s", status, out)
		}
		if status, out := s.post(t, laptop, w+"/runner/runs/"+run.id()+"/items", body); status != http.StatusTooManyRequests {
			t.Fatalf("the 121st call, after 119 refused: %d %s", status, out)
		}
	})
}

// limitMinutes numbers the minutes freshLimitMinute gave, so that no two
// are one.
var limitMinutes atomic.Int64

// freshLimitMinute pins the clock the server's request limits count by to
// the middle of a minute none of its calls were counted in, and holds it
// there: what a test counts then starts from nothing, whatever the second
// of the wall clock's minute.
func (s *site) freshLimitMinute(t *testing.T) {
	t.Helper()
	at := time.Now().Truncate(time.Minute).Add(time.Duration(limitMinutes.Add(1))*time.Minute + 30*time.Second)
	s.srv.SetLimitClock(func() time.Time { return at })
}

// beforeTranscript is a store that runs before as a transcript's write
// begins, once.
type beforeTranscript struct {
	store.Store
	before func()
}

func (s *beforeTranscript) WriteTranscript(ctx context.Context, workspaceID, runID string, fn func(store.DB) (bool, error)) error {
	if before := s.before; before != nil {
		s.before = nil
		before()
	}
	return s.Store.WriteTranscript(ctx, workspaceID, runID, fn)
}

// TestATranscriptsWriteAsksAgainThatItsComputerStands: a computer whose
// token was replaced while its write was on its way writes nothing.
func TestATranscriptsWriteAsksAgainThatItsComputerStands(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		hooked := &beforeTranscript{Store: st}
		s := newSite(t, hooked)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		laptop := s.readyComputer(t, s.owner, "3f9c0a7d5e21b864", "SVA")
		run := s.startRun(t, laptop, "SVA", "@artist")
		hooked.before = func() {
			if _, err := st.Update(context.Background(), "api_tokens", map[string]any{"revoked_at": time.Now().UnixMilli()},
				store.Eq("kind", core.TokenRunner), store.Null("revoked_at")); err != nil {
				t.Error(err)
			}
		}
		status, out := s.post(t, laptop, w+"/runner/runs/"+run.id()+"/items", M{"claim_id": run.claim.Claim.Run.ClaimID, "items": texts(1, 1, 10)})
		if status != 401 || !strings.Contains(out, "computer_gone") {
			t.Fatalf("a write whose computer's token was replaced on its way: %d %s", status, out)
		}
		var page transcriptPage
		s.call(t, s.owner, "", "GET", w+"/runs/"+run.id()+"/items", nil, 200, &page)
		if len(page.Items) != 0 {
			t.Fatalf("it wrote: %+v", page)
		}
	})
}

// TestARefusedComputerTakesNoWorkspaceLock: on Postgres, a computer whose
// owner was suspended is refused at once while the workspace's write lock
// is held: telling why takes none of the workspace's locks.
func TestARefusedComputerTakesNoWorkspaceLock(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		if st.Dialect() != "postgres" {
			t.Skip("SQLite has one writer: every write waits its turn")
		}
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		bea, _ := s.invitedPerson(t)
		laptop := s.readyComputer(t, bea, "3f9c0a7d5e21b864", "SVA")
		s.change(t, s.owner, "", "member.update", M{"id": "@bea", "suspended": true})
		var ws core.Workspace
		if err := st.Get(context.Background(), &ws, store.Eq("slug", "games")); err != nil {
			t.Fatal(err)
		}
		held, let := make(chan struct{}), make(chan struct{})
		release := sync.OnceFunc(func() { close(let) })
		t.Cleanup(release)
		go st.Write(context.Background(), ws.ID, func(store.Tx) error { close(held); <-let; return nil })
		<-held
		got := make(chan answer, 1)
		go func() {
			status, out := s.post(t, laptop, w+"/runner/runs/"+id.New()+"/items", M{"claim_id": id.New()})
			got <- answer{status, out}
		}()
		select {
		case a := <-got:
			if a.status != 403 || !strings.Contains(a.body, "computer_gone") {
				t.Fatalf("a suspended owner's computer: %d %s", a.status, a.body)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a refused computer waited for the workspace's lock")
		}
	})
}
