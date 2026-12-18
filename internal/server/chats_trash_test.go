package server_test

import (
	"testing"

	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestTrashedChatsAreListedWithTrash: GET /chats?trash=1 lists only the
// chats in the trash, for the Trash page to restore, and raw=1 gives their
// rows; the list without it leaves them out.
func TestTrashedChatsAreListedWithTrash(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		gone, _ := s.change(t, s.owner, "", "chat.create", M{"project": "SVA", "agent": "@artist", "message": "Plan the arena"})["key"].(string)
		kept, _ := s.change(t, s.owner, "", "chat.create", M{"project": "SVA", "agent": "@artist", "message": "Plan the boss"})["key"].(string)
		s.change(t, s.owner, "", "chat.delete", M{"chat": gone})
		keys := func(path string) []string {
			var out struct {
				Chats []struct {
					Key string `json:"key"`
				} `json:"chats"`
			}
			s.call(t, s.owner, "", "GET", w+path, nil, 200, &out)
			var ks []string
			for _, c := range out.Chats {
				ks = append(ks, c.Key)
			}
			return ks
		}
		if got := keys("/chats?trash=1"); len(got) != 1 || got[0] != gone {
			t.Fatalf("trash: %v, want [%s]", got, gone)
		}
		if got := keys("/chats"); len(got) != 1 || got[0] != kept {
			t.Fatalf("live: %v, want [%s]", got, kept)
		}
		var raw struct {
			Chats []struct {
				Key       string `json:"key"`
				ThreadID  string `json:"thread_id"`
				DeletedAt int64  `json:"deleted_at"`
			} `json:"chats"`
		}
		s.call(t, s.owner, "", "GET", w+"/chats?trash=1&raw=1", nil, 200, &raw)
		if len(raw.Chats) != 1 || raw.Chats[0].Key != gone || raw.Chats[0].ThreadID == "" || raw.Chats[0].DeletedAt == 0 {
			t.Fatalf("raw: %+v", raw.Chats)
		}
	})
}
