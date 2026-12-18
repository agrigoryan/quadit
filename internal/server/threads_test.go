package server_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAThreadSaysWhoseItIs: GET /threads/{id} answers a thread's kind and
// its owner's row (a task, a chat, a page or an epic), and is 404 where
// the owner's own read is: to one who may not read the owner's project,
// to a run's token for a chat not its own, and for a thread that is not.
// A chat's key read as a task's is 404, pointing at the chat's read.
func TestAThreadSaysWhoseItIs(t *testing.T) {
	t.Parallel()
	s := newSite(t, testdb.SQLite(t))
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
	s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Alpha", "handle": "alpha", "role": "admin"})
	bea, _ := s.invitedPerson(t)
	s.change(t, s.owner, "", "member.update", M{"id": "@bea", "scope": M{"projects": []string{"OPS"}}})
	task := s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss"})["key"].(string)
	chat := s.change(t, s.owner, "", "chat.create", M{"project": "SVA", "agent": "@alpha", "message": "Plan the arena"})["key"].(string)
	other := s.change(t, s.owner, "", "chat.create", M{"project": "SVA", "agent": "@alpha", "message": "Plan the music"})["key"].(string)
	page := s.change(t, s.owner, "", "doc.create", M{"title": "Handbook", "markdown": "How we work."})["ref"].(string)
	epic := s.change(t, s.owner, "", "epic.create", M{"project": "SVA", "name": "Arena"})["ref"].(string)

	type row struct {
		ID, Key  string
		ThreadID string `json:"thread_id"`
	}
	threadOf := func(path string, into string) string {
		t.Helper()
		var out map[string]json.RawMessage
		s.call(t, s.owner, "", "GET", w+path+"?raw=1", nil, 200, &out)
		var r row
		if err := json.Unmarshal(out[into], &r); err != nil || r.ThreadID == "" {
			t.Fatalf("%s gives no thread: %s (%v)", path, out[into], err)
		}
		return r.ThreadID
	}
	threads := map[string]string{"task": threadOf("/tasks/"+task, "task"), "chat": threadOf("/chats/"+chat, "chat"),
		"doc": threadOf("/docs/"+page, "doc"), "epic": threadOf("/epics/"+epic, "epic")}
	want := map[string]string{"task": task, "chat": chat, "doc": page, "epic": epic}
	for kind, th := range threads {
		var out map[string]any
		s.call(t, s.owner, "", "GET", w+"/threads/"+th, nil, 200, &out)
		owner, _ := out[kind].(map[string]any)
		if out["kind"] != kind || owner == nil || owner["thread_id"] != th || (owner["id"] != want[kind] && owner["key"] != want[kind]) {
			t.Errorf("the %s's thread: %+v", kind, out)
		}
	}

	// A chat is not a task: its page is its own read.
	if out := s.call(t, s.owner, "", "GET", w+"/tasks/"+strings.ToLower(chat), nil, 404, nil); !strings.Contains(out, "GET /chats/"+chat) {
		t.Errorf("a chat read as a task: %s", out)
	}

	// Bea reads OPS alone: the SVA task's thread is not there for her.
	s.call(t, bea, "", "GET", w+"/threads/"+threads["task"], nil, 404, nil)
	s.call(t, s.owner, "", "GET", w+"/threads/"+id.New(), nil, 404, nil)
	s.call(t, s.owner, "", "GET", w+"/threads/not-a-thread", nil, 404, nil)

	// A chat's run reads its own chat's thread, not another chat's.
	computer := s.readyComputer(t, s.owner, "0123456789abcdef", "SVA")
	run := s.claimRun(t, computer, 0)
	if run == nil || run.Claim.Chat.Key == "" {
		t.Fatalf("a chat's run: %s", run.seen())
	}
	own, notOwn := threads["chat"], threadOf("/chats/"+other, "chat")
	if run.Claim.Chat.Key == other {
		own, notOwn = notOwn, own
	}
	s.call(t, nil, run.Claim.Token, "GET", w+"/threads/"+own, nil, 200, nil)
	s.call(t, nil, run.Claim.Token, "GET", w+"/threads/"+notOwn, nil, 404, nil)
}

// TestAChatsHistoryIsReadInTheFeed: events?chat= gives a chat's events
// alone, by its key in any case or its id; a chat that is not there is 404.
func TestAChatsHistoryIsReadInTheFeed(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Alpha", "handle": "alpha", "role": "admin"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss"})
		s.change(t, s.owner, "", "message.create", M{"task": "SVA-1", "body": "On the task"})
		made := s.change(t, s.owner, "", "chat.create", M{"project": "SVA", "agent": "@alpha", "message": "Plan the arena"})
		chat := made["key"].(string)
		s.change(t, s.owner, "", "message.create", M{"chat": chat, "body": "And the music"})
		type page struct {
			Events []struct {
				Type      string
				ScopeType string `json:"scope_type"`
				ScopeID   string `json:"scope_id"`
			}
		}
		for _, ref := range []string{chat, strings.ToLower(chat), made["ref"].(string)} {
			var got page
			s.call(t, s.owner, "", "GET", w+"/events?after=0&chat="+ref, nil, 200, &got)
			var types []string
			for _, ev := range got.Events {
				if ev.ScopeType != "chat" || ev.ScopeID != made["ref"] {
					t.Errorf("chat=%s gives an event of %s %s", ref, ev.ScopeType, ev.ScopeID)
				}
				types = append(types, ev.Type)
			}
			if !slices.Contains(types, "chat.created") || strings.Count(strings.Join(types, " "), "message.created") != 2 {
				t.Errorf("chat=%s: %v", ref, types)
			}
		}
		s.call(t, s.owner, "", "GET", w+"/events?after=0&chat=C-99", nil, 404, nil)
	})
}
