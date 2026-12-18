package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// wireServer answers a run's quadit as the threads wire does (C17): it
// keeps each change's type and arguments and each read's path.
type wireServer struct {
	mu      sync.Mutex
	changes []map[string]any
	reads   []string
}

func (s *wireServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/w/"+acme.ID)
	path = strings.TrimPrefix(path, "/api/v1/w/-")
	w.Header().Set("Content-Type", "application/json")
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case path == "/me":
		_ = json.NewEncoder(w).Encode(map[string]any{"handle": "@claude", "kind": "agent", "workspace": acme})
	case r.Method == http.MethodPost && path == "/changes":
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		s.changes = append(s.changes, body)
		_, _ = io.WriteString(w, `{"results":[{"ref":"m1","key":"C-7"}]}`)
	default:
		s.reads = append(s.reads, r.Method+" "+path)
		if r.Header.Get("Accept") == "text/plain" {
			w.Header().Set("Content-Type", "text/plain")
		}
		_, _ = io.WriteString(w, "{}")
	}
}

// A chat is named as chat, never as a task (C17e): its key C-N goes in
// the chat argument of a message or a decision, and quadit show reads it
// from the chats; a task's key goes in task. A comment is a message
// (message.create, message.update).
func TestAChatsKeyIsSentAsAChat(t *testing.T) {
	newToolWorld(t)
	s := &wireServer{}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	t.Setenv("QUADIT_URL", srv.URL)
	t.Setenv("QUADIT_TOKEN", "qrun_x")
	t.Setenv("QUADIT_WORKSPACE", acme.ID)
	for _, args := range [][]string{
		{"comment", "C-7", "The plan, in three tasks."},
		{"comment", "SVA-12", "Done here."},
		{"result", "SVA-12", "Shipped."},
		{"ask", "C-7", "Which first?", "option=A", "option=B"},
		{"approval", "SVA-12", "Merge it?"},
		{"reply", "0199eeee-0000-7000-8000-000000000001", "Yes."},
		{"resolve", "0199eeee-0000-7000-8000-000000000001"},
		{"show", "C-7"},
		{"show", "SVA-12"},
	} {
		if code, out := quadit(args...); code != 0 {
			t.Fatalf("quadit %s: %d %s", strings.Join(args, " "), code, out)
		}
	}
	// A file is put on a chat's message, not on the chat: attach refuses
	// one, sending nothing, in any case of the key (keys are case-blind).
	for _, key := range []string{"C-7", "c-7"} {
		if code, out := quadit("attach", key, "notes.txt"); code == 0 || !strings.Contains(out, key+" is a chat: a chat's file goes on a message, quadit comment "+key) {
			t.Fatalf("attach %s: %d %s", key, code, out)
		}
	}
	type sent struct{ typ, task, chat string }
	want := []sent{{"message.create", "", "C-7"}, {"message.create", "SVA-12", ""}, {"message.create", "SVA-12", ""},
		{"decision.open", "", "C-7"}, {"decision.open", "SVA-12", ""}, {"message.create", "", ""}, {"message.update", "", ""}}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.changes) != len(want) {
		t.Fatalf("%d changes: %v", len(s.changes), s.changes)
	}
	for i, c := range s.changes {
		args, _ := c["args"].(map[string]any)
		task, _ := args["task"].(string)
		chat, _ := args["chat"].(string)
		if got := (sent{c["type"].(string), task, chat}); got != want[i] {
			t.Errorf("change %d: %+v, want %+v (%v)", i, got, want[i], args)
		}
	}
	if !strings.Contains(strings.Join(s.reads, " "), "GET /chats/C-7") || !strings.Contains(strings.Join(s.reads, " "), "GET /tasks/SVA-12") {
		t.Fatalf("the reads: %v", s.reads)
	}
}
