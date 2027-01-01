package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// quadit task merge is a held call: one request id for every send of it,
// the intent its --ask says, and the outcome said; a failed one exits 1.
// Outside a run --ask sends nothing: a person merges, never asks.
func TestTaskMergeIsOneHeldCallUnderOneRequestID(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]string
	answer := `{"operation":{"id":"o1","kind":"merge","state":"done","outcome":"merged_pushed","result":{"merged":"0123456789abcdef0123","pushed":true},"diagnostics":"pushed to origin"}}`
	cut := true
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || !strings.HasSuffix(req.URL.Path, "/tasks/SVA-12/merge") {
			t.Errorf("%s %s", req.Method, req.URL.Path)
		}
		raw, _ := io.ReadAll(req.Body)
		var b map[string]string
		_ = json.Unmarshal(raw, &b)
		mu.Lock()
		bodies = append(bodies, b)
		first := cut
		cut = false
		mu.Unlock()
		if first {
			// Cut off on the way: the call is sent again.
			hj, _ := w.(http.Hijacker)
			conn, _, _ := hj.Hijack()
			conn.Close()
			return
		}
		mu.Lock()
		a := answer
		mu.Unlock()
		_, _ = io.WriteString(w, a)
	}))
	sent := func() []map[string]string {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]string(nil), bodies...)
	}
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		r := &runner{ctx: t.Context(), c: c, out: &out}
		err := r.run("task", args)
		return out.String(), err
	}
	t.Setenv("QUADIT_RUN", "")
	if _, err := run("merge", "SVA-12", "--ask"); err == nil || !strings.Contains(err.Error(), "a person merges with quadit task merge KEY") || len(sent()) != 0 {
		t.Fatalf("a person's --ask: %v, %d sent", err, len(sent()))
	}
	t.Setenv("QUADIT_RUN", "r1")
	out, err := run("merge", "SVA-12", "--ask")
	if err != nil || out != "SVA-12: merged_pushed: pushed to origin (merged as 0123456789ab)\n" {
		t.Fatalf("%q, %v", out, err)
	}
	if b := sent(); len(b) != 2 || b[0]["request_id"] == "" || b[0]["request_id"] != b[1]["request_id"] || b[1]["intent"] != "ask" {
		t.Fatalf("sent %+v", b)
	}
	mu.Lock()
	answer = `{"operation":{"id":"o2","state":"failed","outcome":"conflict","result":{"why":"conflict","paths":["a.go"]},"diagnostics":"SVA-12 conflicts with main"}}`
	mu.Unlock()
	if _, err := run("merge", "SVA-12"); err == nil || err.Error() != "quadit task merge SVA-12 failed (conflict): SVA-12 conflicts with main (1 paths: [a.go]); the task is open again and its conflict goes to the agent that made the change: comment nothing there, you hear of it once it is done, and merge it then; nothing was merged" ||
		sent()[len(sent())-1]["intent"] != "merge" {
		t.Fatalf("a conflict: %v", err)
	}
	// A task merged already: no operation.
	mu.Lock()
	answer = `{"operation":null,"state":"done","outcome":"already_in","words":"the task's branch is merged already","worktree":"w1"}`
	mu.Unlock()
	if out, err := run("merge", "SVA-12"); err != nil || out != "SVA-12: already_in: the task's branch is merged already\n" {
		t.Fatalf("already in: %q %v", out, err)
	}
	// The flat answer of before is no answer.
	mu.Lock()
	answer = `{"op":"o3","state":"done","outcome":"merged_pushed","words":"pushed"}`
	mu.Unlock()
	if _, err := run("merge", "SVA-12"); err == nil {
		t.Fatal("a flat answer was read")
	}
	for _, bad := range [][]string{{"merge"}, {"merge", "A", "B"}, {"close", "SVA-12"}, {"merge", "--force", "SVA-12"}} {
		if _, err := run(bad...); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Fatalf("%q: %v", bad, err)
		}
	}
}

// A person's quadit task merge KEY (C19ah): their own login, no run's
// token, the same body with intent merge, the same held answer read and
// the same words said; a failed one exits 1.
func TestAPersonMergesATaskWithTheirOwnLogin(t *testing.T) {
	w := newToolWorld(t)
	var mu sync.Mutex
	var got []string
	answer := `{"operation":{"id":"o1","kind":"merge","state":"done","outcome":"merged_not_pushed","result":{"merged":"0123456789abcdef0123"}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		var b map[string]string
		_ = json.Unmarshal(raw, &b)
		mu.Lock()
		got = append(got, req.Method+" "+req.URL.Path+" "+req.Header.Get("Authorization")+" "+b["intent"]+" "+map[bool]string{true: "id", false: "no-id"}[b["request_id"] != ""])
		a := answer
		mu.Unlock()
		_, _ = io.WriteString(rw, " "+a+"\n") // held: a space, then the answer
	}))
	t.Cleanup(srv.Close)
	writeJSON(t, filepath.Join(w.dir, "claude.json"), map[string]string{"url": srv.URL, "token": "person"})
	sent := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), got...)
	}

	code, out, errs := runCLI(t, "task", "merge", "SVA-12")
	if code != 0 || out != "SVA-12: merged_not_pushed: merged as 0123456789ab\n" {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if s := sent(); len(s) != 1 || !strings.HasSuffix(strings.Fields(s[0])[1], "/tasks/SVA-12/merge") || !strings.HasSuffix(s[0], " Bearer person merge id") {
		t.Fatalf("sent %q", s)
	}

	mu.Lock()
	answer = `{"operation":{"id":"o2","state":"failed","outcome":"checkout_dirty","result":{"why":"checkout_dirty","paths":["a.go"]}}}`
	mu.Unlock()
	if code, _, errs := runCLI(t, "task", "merge", "SVA-12"); code != 1 || !strings.Contains(errs, "quadit task merge SVA-12 failed (checkout_dirty): 1 paths: [a.go]; nothing was merged") {
		t.Fatalf("%d %q", code, errs)
	}

	if code, _, errs := runCLI(t, "task", "merge", "SVA-12", "--ask"); code == 0 || !strings.Contains(errs, "an agent asks a person's approval with it") || len(sent()) != 2 {
		t.Fatalf("a person's --ask: %d %q, %d sent", code, errs, len(sent()))
	}
}
