package server_test

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/blob"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/server"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// stream is an open live stream, read in the background.
type stream struct {
	mu    sync.Mutex
	text  strings.Builder
	done  chan struct{}
	close context.CancelFunc
}

func (st *stream) all() string {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.text.String()
}

func (st *stream) ended() bool {
	select {
	case <-st.done:
		return true
	default:
		return false
	}
}

func (s *site) stream(t *testing.T, token string) *stream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.url+"/api/v1/w/-/events/stream", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("open stream: %v %v", err, resp)
	}
	st := &stream{done: make(chan struct{}), close: cancel}
	go func() {
		defer close(st.done)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			st.mu.Lock()
			st.text.WriteString(sc.Text() + "\n")
			st.mu.Unlock()
		}
	}()
	t.Cleanup(cancel)
	return st
}

// TestStreamsEndWithAccess checks that a connection held open does not
// outlive the access it was opened with.
func TestStreamsEndWithAccess(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Boss design"})
		for _, h := range []string{"artist", "coder", "writer"} {
			s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": h, "handle": h})
		}
		token := func(h string) (tok string, id string) {
			var out struct {
				Token string
				Info  struct{ ID string }
			}
			s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "@" + h}, 201, &out)
			return out.Token, out.Info.ID
		}
		artist, _ := token("artist")
		coder, _ := token("coder")
		writer, writerID := token("writer")

		// All three follow along and see a comment.
		streams := map[string]*stream{"artist": s.stream(t, artist), "coder": s.stream(t, coder), "writer": s.stream(t, writer)}
		s.change(t, s.owner, "", "message.create", M{"task": "SVA-1", "body": "first words"})
		for name, sm := range streams {
			eventually(t, name+" to see the first comment", func() bool { return strings.Contains(sm.all(), "first words") })
		}
		// A request held open on the feed, by the one about to be suspended.
		held := make(chan string, 1)
		var at struct{ Seq int64 }
		s.call(t, nil, coder, "GET", "/api/v1/w/-/me", nil, 200, &at)
		heldFrom := at.Seq
		go func() {
			// From where the feed stands now, so the request is really held.
			req, _ := http.NewRequest(http.MethodGet, s.url+"/api/v1/w/-/events?wait=20&types=message.created&after="+fmt.Sprint(heldFrom), nil)
			req.Header.Set("Authorization", "Bearer "+coder)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				held <- err.Error()
				return
			}
			defer resp.Body.Close()
			buf := new(strings.Builder)
			bufio.NewReader(resp.Body).WriteTo(buf)
			held <- resp.Status + " " + buf.String()
		}()
		time.Sleep(300 * time.Millisecond)

		// The artist is narrowed to another project, the coder is suspended,
		// the writer's token is revoked. Then more is said on the task.
		s.change(t, s.owner, "", "agent.update", M{"id": "@artist", "scope": M{"projects": []string{"OPS"}}})
		s.change(t, s.owner, "", "member.update", M{"id": "@coder", "suspended": true})
		s.call(t, s.owner, "", "DELETE", w+"/tokens/"+writerID, nil, 200, nil)
		s.change(t, s.owner, "", "message.create", M{"task": "SVA-1", "body": "second words, not for them"})

		for name, sm := range streams {
			eventually(t, name+"'s stream to end", sm.ended)
			if strings.Contains(sm.all(), "second words") {
				t.Fatalf("%s lost access and still got what was said after: %s", name, sm.all())
			}
		}
		if got := streams["artist"].all(); !strings.Contains(got, "event: reset") {
			t.Fatalf("someone whose projects changed was not told to start over: %s", got)
		}
		for _, name := range []string{"coder", "writer"} {
			if got := streams[name].all(); !strings.Contains(got, "event: gone") {
				t.Fatalf("%s was not told their access ended: %s", name, got)
			}
		}
		select {
		case got := <-held:
			if strings.Contains(got, "second words") || !strings.HasPrefix(got, "401") {
				t.Fatalf("a held request outlived a suspension: %s", got)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the held request did not end")
		}
		// Starting over, the artist no longer sees the task's project at all.
		again := s.stream(t, artist)
		s.change(t, s.owner, "", "message.create", M{"task": "SVA-1", "body": "third words"})
		time.Sleep(700 * time.Millisecond)
		if strings.Contains(again.all(), "third words") {
			t.Fatalf("a narrowed agent sees a project it was taken off: %s", again.all())
		}
	})
}

// TestHeldReadsCheckAccessAfterReading checks that what a connection reads
// of the feed is not sent when the caller lost access while it read: the
// read is held, the caller loses access and something is said, and only
// then does the read go on. That is the first read of a request as much as
// one made after waking. A check the database cannot answer sends nothing
// either, and is not taken for access ended. And what may be seen is
// compared with what the request came in with: a scope narrowed before the
// first check is a change too.
func TestHeldReadsCheckAccessAfterReading(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		faulty := newFaultyStore(st)
		reads := &heldReads{Store: faulty, count: map[string]int{}}
		s := newSite(t, reads)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Boss design"})
		type agent struct {
			token, tokenID, userID string
			seq                    int64 // where the feed stood when it came
		}
		newAgent := func(handle string) agent {
			s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": handle, "handle": handle})
			var tok struct {
				Token string
				Info  struct{ ID string }
			}
			s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "@" + handle}, 201, &tok)
			var me struct {
				UserID string `json:"user_id"`
				Seq    int64
			}
			s.call(t, nil, tok.Token, "GET", "/api/v1/w/-/me", nil, 200, &me)
			return agent{token: tok.Token, tokenID: tok.Info.ID, userID: me.UserID, seq: me.Seq}
		}
		// waitForComments asks the feed for the comments after the agent
		// came, waiting for them; the answer comes on the channel.
		waitForComments := func(a agent) <-chan string {
			answer := make(chan string, 1)
			go func() {
				req, _ := http.NewRequest(http.MethodGet, s.url+"/api/v1/w/-/events?wait=20&types=message.created&after="+fmt.Sprint(a.seq), nil)
				req.Header.Set("Authorization", "Bearer "+a.token)
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					answer <- err.Error()
					return
				}
				defer resp.Body.Close()
				buf := new(strings.Builder)
				bufio.NewReader(resp.Body).WriteTo(buf)
				answer <- resp.Status + " " + buf.String()
			}()
			return answer
		}
		answered := func(answer <-chan string) string {
			select {
			case got := <-answer:
				return got
			case <-time.After(10 * time.Second):
				t.Fatal("the request did not end")
				return ""
			}
		}
		// readLate holds the next read about key (see heldReads.holdNext),
		// which start sets off; while it is held the agent's access is taken
		// away and words are said, and then the read goes on.
		readLate := func(key, words string, start, takeAway func()) {
			reached, release := reads.holdNext(key)
			t.Cleanup(release)
			start()
			select {
			case <-reached:
			case <-time.After(10 * time.Second):
				t.Fatal("the read was not made")
			}
			takeAway()
			s.change(t, s.owner, "", "message.create", M{"task": "SVA-1", "body": words})
			release()
		}
		// waiting waits until the agent has read the feed once, and is then
		// waiting; what it gives moves the feed with something no one here
		// follows, which wakes the agent.
		waiting := func(a agent) (wake func()) {
			eventually(t, "the first read", func() bool { return reads.made(a.userID) > 0 })
			return func() {
				s.change(t, s.owner, "", "task.update", M{"id": "SVA-1", "title": "Boss design, woken for " + a.userID})
			}
		}

		t.Run("a request held on the feed", func(t *testing.T) {
			coder := newAgent("coder")
			answer := waitForComments(coder)
			readLate(coder.userID, "said after the suspension", waiting(coder), func() {
				s.change(t, s.owner, "", "member.update", M{"id": "@coder", "suspended": true})
			})
			if got := answered(answer); strings.Contains(got, "said after the suspension") || !strings.HasPrefix(got, "401") {
				t.Fatalf("a held request answered with what was said after its caller was suspended: %s", got)
			}
		})

		t.Run("a request's first read", func(t *testing.T) {
			reader := newAgent("reader")
			var answer <-chan string
			readLate(reader.userID, "said before the first read", func() { answer = waitForComments(reader) }, func() {
				s.change(t, s.owner, "", "member.update", M{"id": "@reader", "suspended": true})
			})
			if got := answered(answer); strings.Contains(got, "said before the first read") || !strings.HasPrefix(got, "401") {
				t.Fatalf("a request's first read answered with what was said after its caller was suspended: %s", got)
			}
		})

		// tokenUnreadable makes the token's row unreadable until the test
		// ends: the database fails, the token is as good as it was.
		tokenUnreadable := func(a agent) func() {
			return func() {
				faulty.faults.arm(fault{op: "get", table: tableOf(&core.APIToken{}), match: idIs(a.tokenID)})
				t.Cleanup(faulty.faults.clear)
			}
		}

		t.Run("a check the database cannot answer", func(t *testing.T) {
			keeper := newAgent("keeper")
			var answer <-chan string
			readLate(keeper.userID, "said while the database failed", func() { answer = waitForComments(keeper) }, tokenUnreadable(keeper))
			if got := answered(answer); strings.Contains(got, "said while the database failed") || !strings.HasPrefix(got, "503") {
				t.Fatalf("a request whose access could not be checked was not asked to try again: %s", got)
			}
		})

		t.Run("a stream whose check the database cannot answer", func(t *testing.T) {
			watcher := newAgent("watcher")
			sm := s.stream(t, watcher.token)
			readLate(watcher.userID, "said while the database failed again", waiting(watcher), tokenUnreadable(watcher))
			eventually(t, "the stream to end", sm.ended)
			if got := sm.all(); strings.Contains(got, `"body":"said while the database failed again"`) || strings.Contains(got, "event: gone") {
				t.Fatalf("a stream whose access could not be checked sent on, or was told its access ended: %s", got)
			}
		})

		t.Run("a scope narrowed before the first check", func(t *testing.T) {
			narrowed := newAgent("narrowed")
			var answer <-chan string
			// The first check reads the token's row first: it is held there.
			readLate(narrowed.tokenID, "said where they no longer see", func() { answer = waitForComments(narrowed) }, func() {
				s.change(t, s.owner, "", "agent.update", M{"id": "@narrowed", "scope": M{"projects": []string{"OPS"}}})
			})
			if got := answered(answer); strings.Contains(got, "said where they no longer see") || !strings.HasPrefix(got, "409") {
				t.Fatalf("a request whose scope narrowed before its first check was answered as it came in: %s", got)
			}
		})

		t.Run("the live stream", func(t *testing.T) {
			writer := newAgent("writer")
			sm := s.stream(t, writer.token)
			readLate(writer.userID, "said after the revocation", waiting(writer), func() {
				s.call(t, s.owner, "", "DELETE", w+"/tokens/"+writer.tokenID, nil, 200, nil)
			})
			eventually(t, "the stream to end", sm.ended)
			if got := sm.all(); strings.Contains(got, `"body":"said after the revocation"`) || !strings.Contains(got, "event: gone") {
				t.Fatalf("a stream sent what was said after its token was revoked: %s", got)
			}
		})
	})
}

// heldReads is a store that counts the reads of the feed made for each
// viewer, and can hold one read: it opens on purpose the moment before a
// read, in which a write can land.
type heldReads struct {
	store.Store
	mu      sync.Mutex
	count   map[string]int
	key     string // what the next held read is about; "" holds none
	reached chan struct{}
	release chan struct{}
}

// made is how many reads of the feed have been made for the viewer.
func (s *heldReads) made(viewer string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.count[viewer]
}

// holdNext holds the next read about key: a read of the feed made for the
// viewer key, or a read of the token whose id is key.
// reached is closed when it begins, and it goes on when release is called
// (once or more).
func (s *heldReads) holdNext(key string) (reached <-chan struct{}, release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.key, s.reached, s.release = key, make(chan struct{}), make(chan struct{})
	gate := s.release
	var once sync.Once
	return s.reached, func() { once.Do(func() { close(gate) }) }
}

// pass lets a read about key go on, once released when it is the one held.
func (s *heldReads) pass(key string) {
	s.mu.Lock()
	var reached, release chan struct{}
	if key != "" && key == s.key {
		reached, release, s.key = s.reached, s.release, ""
	}
	s.mu.Unlock()
	if reached != nil {
		close(reached)
		<-release
	}
}

func (s *heldReads) Get(ctx context.Context, dst any, where ...store.Cond) error {
	if _, token := dst.(*core.APIToken); token {
		for _, c := range where {
			if id, ok := c.Val.(string); ok && c.Col == "id" && c.Op == "=" {
				s.pass(id)
			}
		}
	}
	return s.Store.Get(ctx, dst, where...)
}

func (s *heldReads) In(workspaceID string) store.DB {
	return heldReadsDB{DB: s.Store.In(workspaceID), reads: s}
}

type heldReadsDB struct {
	store.DB
	reads *heldReads
}

func (d heldReadsDB) Events(ctx context.Context, f store.EventFilter) ([]core.Event, error) {
	d.reads.mu.Lock()
	d.reads.count[f.Viewer]++
	d.reads.mu.Unlock()
	d.reads.pass(f.Viewer)
	return d.DB.Events(ctx, f)
}

// TestCompression checks that text answers shrink for those who ask, and
// that files and the live stream are left alone.
func TestCompression(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		for i := range 40 {
			s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "A task about the boss fight, number " + strings.Repeat("x", i)})
		}
		var tok struct{ Token string }
		s.call(t, s.owner, "", "POST", w+"/tokens", M{}, 201, &tok)
		get := func(path string, gz bool, hdr ...string) (*http.Response, int) {
			req, _ := http.NewRequest(http.MethodGet, s.url+path, nil)
			req.Header.Set("Authorization", "Bearer "+tok.Token)
			if gz {
				req.Header.Set("Accept-Encoding", "gzip")
			}
			for i := 0; i+1 < len(hdr); i += 2 {
				req.Header.Set(hdr[i], hdr[i+1])
			}
			resp, err := (&http.Transport{DisableCompression: true}).RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			n := 0
			buf := make([]byte, 32<<10)
			for {
				k, err := resp.Body.Read(buf)
				n += k
				if err != nil {
					break
				}
			}
			return resp, n
		}
		plain, full := get("/api/v1/w/-/bootstrap", false)
		packed, small := get("/api/v1/w/-/bootstrap", true)
		if plain.Header.Get("Content-Encoding") != "" || packed.Header.Get("Content-Encoding") != "gzip" || small*3 > full {
			t.Fatalf("bootstrap: %d bytes plain, %d bytes compressed (%q)", full, small, packed.Header.Get("Content-Encoding"))
		}
		// A file is sent as it is, and in ranges.
		var f struct{ ID, URL string }
		s.call(t, nil, tok.Token, "POST", "/api/v1/w/-/files?name=notes.txt", []byte(strings.Repeat("plain words ", 2000)), 201, &f)
		file, _ := get(strings.TrimPrefix(f.URL, s.url), true)
		part, n := get(strings.TrimPrefix(f.URL, s.url), true, "Range", "bytes=100-199")
		if file.Header.Get("Content-Encoding") != "" || part.StatusCode != http.StatusPartialContent || n != 100 {
			t.Fatalf("file: encoding %q; range: %d, %d bytes", file.Header.Get("Content-Encoding"), part.StatusCode, n)
		}
		// A short answer is not worth it; a compressed one still decodes for a normal client.
		if out := s.call(t, nil, tok.Token, "GET", "/api/v1/w/-/tasks?format=text", nil, 200, nil); !strings.Contains(out, "SVA-40") {
			t.Fatalf("a normal client could not read a compressed answer: %.80s", out)
		}
	})
}

// TestTwoServersOneDatabase runs two servers on one Postgres database: a
// write taken by one wakes a stream held by the other at once, people on a
// page see each other across servers, an upload sent in parts to different
// servers comes together, and a caller's request count is shared.
func TestTwoServersOneDatabase(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		if st.Dialect() != "postgres" {
			t.Skip("several servers need Postgres")
		}
		a := newSite(t, st)
		// The second server: its own process state, the same database and files.
		files, _ := blob.NewDisk(a.dir + "/files")
		sealer, _ := auth.NewSealer([]byte("a test secret, long enough"))
		hs := httptest.NewUnstartedServer(nil)
		ctx, stop := context.WithCancel(context.Background())
		srvB := server.New(ctx, server.Config{DataDir: t.TempDir(), BaseURL: a.url, Version: "test"}, st, files, sealer)
		hs.Config.Handler = srvB.Handler()
		hs.Start()
		ran := make(chan struct{})
		go func() {
			defer close(ran)
			srvB.Run(ctx)
		}()
		t.Cleanup(func() { stop(); <-ran; hs.Close() })
		b := &site{url: hs.URL, owner: a.owner, srv: srvB, st: st}

		a.change(t, a.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		a.change(t, a.owner, "", "task.create", M{"project": "SVA", "title": "Boss design"})
		a.change(t, a.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		var tok struct{ Token string }
		a.call(t, a.owner, "", "POST", w+"/tokens", M{"user": "@artist"}, 201, &tok)

		// B hears of A's writes once its listener is up, which nothing
		// announces: A writes until a stream held by B carries one.
		sm := b.stream(t, tok.Token)
		probes := 0
		eventually(t, "the other server to start hearing the first one", func() bool {
			probes++
			said := fmt.Sprintf("probe %d", probes)
			a.change(t, a.owner, "", "message.create", M{"task": "SVA-1", "body": said})
			for wait := time.Now().Add(time.Second); time.Now().Before(wait); time.Sleep(20 * time.Millisecond) {
				if strings.Contains(sm.all(), said) {
					return true
				}
			}
			return false
		})
		// Then a write taken by A reaches the stream well inside the 25
		// seconds its own heartbeat would take.
		start := time.Now()
		a.change(t, a.owner, "", "message.create", M{"task": "SVA-1", "body": "said through the other server"})
		eventually(t, "the other server's stream to carry the comment", func() bool { return strings.Contains(sm.all(), "said through the other server") })
		if took := time.Since(start); took > 3*time.Second {
			t.Fatalf("the other server heard of the write after %s", took)
		}

		// Presence: one on A, one on B, on the same page.
		page := a.change(t, a.owner, "", "doc.create", M{"title": "Plan", "markdown": "one\n"})["ref"].(string)
		a.call(t, a.owner, "", "POST", w+"/docs/"+page+"/presence", M{"block": "b1"}, 200, nil)
		if out := b.call(t, nil, tok.Token, "POST", "/api/v1/w/-/docs/"+page+"/presence", M{"block": "b2"}, 200, nil); !strings.Contains(out, `"block":"b1"`) {
			t.Fatalf("someone on the other server is not seen on the page: %s", out)
		}

		// An upload whose parts go to different servers.
		data := []byte(strings.Repeat("0123456789", 800))
		var f struct {
			ID, State, SHA256 string
			Received          int
		}
		a.call(t, nil, tok.Token, "POST", fmt.Sprintf("/api/v1/w/-/files?name=clip.bin&size=%d", len(data)), data[:3000], 201, &f)
		b.call(t, nil, tok.Token, "PATCH", "/api/v1/w/-/files/"+f.ID+"?offset=3000", data[3000:6000], 200, &f)
		a.call(t, nil, tok.Token, "PATCH", "/api/v1/w/-/files/"+f.ID+"?offset=6000", data[6000:], 200, &f)
		sum := sha256.Sum256(data)
		if f.State != "ready" || f.SHA256 != hex.EncodeToString(sum[:]) {
			t.Fatalf("an upload sent to two servers: %+v", f)
		}
	})
}

// TestBootstrapInParts checks that the open work and the rest add up to
// everything, with nothing in both.
func TestBootstrapInParts(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		for i := range 6 {
			s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": fmt.Sprintf("Task %d", i+1)})
		}
		s.change(t, s.owner, "", "task.update", M{"id": "SVA-2", "status": "done"})
		s.change(t, s.owner, "", "task.update", M{"id": "SVA-3", "status": "canceled"})
		s.change(t, s.owner, "", "task.update", M{"id": "SVA-4", "archived": true})
		s.change(t, s.owner, "", "decision.open", M{"task": "SVA-2", "question": "Closed question?", "options": []M{{"label": "A"}, {"label": "B"}}})
		s.change(t, s.owner, "", "decision.open", M{"task": "SVA-1", "question": "Open question?", "options": []M{{"label": "A"}, {"label": "B"}}})
		type boot struct {
			Rest      int
			Tasks     []struct{ Key string }
			Decisions []struct{ Question string }
			Projects  []struct{ Key string }
		}
		var all, open, rest boot
		s.call(t, s.owner, "", "GET", w+"/bootstrap", nil, 200, &all)
		s.call(t, s.owner, "", "GET", w+"/bootstrap?part=open", nil, 200, &open)
		s.call(t, s.owner, "", "GET", w+"/bootstrap?part=rest", nil, 200, &rest)
		keys := func(b boot) string {
			var out []string
			for _, t := range b.Tasks {
				out = append(out, t.Key)
			}
			return strings.Join(out, " ")
		}
		if keys(open) != "SVA-1 SVA-5 SVA-6" || keys(rest) != "SVA-2 SVA-3 SVA-4" || open.Rest != 3 || len(all.Tasks) != 6 {
			t.Fatalf("open: %s (rest %d); rest: %s; all: %d", keys(open), open.Rest, keys(rest), len(all.Tasks))
		}
		if len(open.Decisions) != 1 || open.Decisions[0].Question != "Open question?" || len(rest.Decisions) != 1 || len(open.Projects) != 1 || len(rest.Projects) != 0 {
			t.Fatalf("decisions and the rest of the copy: open %+v, rest %+v", open, rest)
		}
		s.call(t, s.owner, "", "GET", w+"/bootstrap?part=nope", nil, 400, nil)
	})
}
