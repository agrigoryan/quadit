package server_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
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
	for k, v := range extra {
		body[k] = v
	}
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

		u, _ := url.Parse(s.url)
		conn, err := net.Dial("tcp", u.Host)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		// A small window, so that the kernel does not take for the reader
		// what it never reads.
		if err := conn.(*net.TCPConn).SetReadBuffer(4 << 10); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(conn, "GET %s/runs/%s/items/stream HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\n\r\n", w, run.id(), u.Host, token)
		time.Sleep(200 * time.Millisecond)

		// Far more than the connection's buffers hold, a write at a time.
		var slowest time.Duration
		for n := range int64(6) {
			start := time.Now()
			s.write(t, run, 200, texts(1+n*100, 100, 60<<10), nil)
			slowest = max(slowest, time.Since(start))
		}
		if slowest > 5*time.Second {
			t.Fatalf("a reader that does not read slowed a write to %s", slowest)
		}
		// Reading now finds what went out before the reader was dropped,
		// then the end of the connection: no end of the run, which is open.
		conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		got, err := io.ReadAll(conn)
		if err != nil {
			t.Fatalf("the dropped reader's connection did not close: %v (%d bytes read)", err, len(got))
		}
		if strings.Contains(string(got), "event: end") || strings.Contains(string(got), `"ordinal":600,`) {
			t.Fatalf("a dropped reader got all of it (%d bytes)", len(got))
		}
		// The run goes on, and a reader that reads gets all of it.
		s.write(t, run, 200, texts(601, 1, 10), nil)
		var page transcriptPage
		s.call(t, s.owner, "", "GET", w+"/runs/"+run.id()+"/items?after=600", nil, 200, &page)
		if len(page.Items) != 1 || page.Rev != 601 {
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
		refusedAt := 0
		for n := 1; n <= 31 && refusedAt == 0; n++ {
			status, _ := s.post(t, laptop, w+"/runner/runs/"+first.id()+"/items", M{"claim_id": first.claim.Claim.Run.ClaimID, "items": texts(int64(n), 1, 10)})
			if status == http.StatusTooManyRequests {
				refusedAt = n
			}
		}
		if refusedAt == 0 {
			t.Fatal("a run's writes were never limited")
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
