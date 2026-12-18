package server_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAChatRunReadsWhatItsMergeChecks: what a chat's run checks before it
// merges a task's work, with its own token: that its chat handed the task
// off (the task's from_chats, by key), whether the task is done, canceled
// or open (its category), and, asking first, an approval it opens on its
// chat, then that decision's state and who answered. A chat the reader
// may not read is not among a task's from_chats.
func TestAChatRunReadsWhatItsMergeChecks(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Alpha", "handle": "alpha", "role": "admin", "scope": M{"needs_approval": []string{}}})
		bea, _ := s.invitedPerson(t)
		s.change(t, s.owner, "", "member.update", M{"id": "@bea", "scope": M{"projects": []string{"OPS"}}})
		computer := s.readyComputer(t, s.owner, "0123456789abcdef", "SVA", "OPS")
		chat := s.change(t, s.owner, "", "chat.create", M{"project": "SVA", "agent": "@alpha", "message": "Plan the arena"})["key"].(string)
		run := s.claimRun(t, computer, 0)
		if run == nil || run.Claim.Task.Key != chat {
			t.Fatalf("the chat's run: %+v", run)
		}
		token := run.Claim.Token
		made := s.change(t, nil, token, "task.create", M{"project": "SVA", "title": "Build the arena"})["key"].(string)
		elsewhere := s.change(t, nil, token, "task.create", M{"project": "OPS", "title": "Book the hall"})["key"].(string)
		other := s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Not the chat's"})["key"].(string)
		s.change(t, s.owner, "", "task.update", M{"id": made, "status": "Done"})
		s.change(t, s.owner, "", "task.update", M{"id": elsewhere, "status": "Canceled"})

		type shown struct {
			Task struct {
				Category  string
				FromChats []string `json:"from_chats"`
			}
			Decisions []struct {
				ID, Kind, State, Outcome string
				DecidedBy                string `json:"decided_by"`
			}
		}
		read := func(hc *http.Client, token, key string) shown {
			t.Helper()
			var out shown
			s.call(t, hc, token, "GET", w+"/tasks/"+key, nil, 200, &out)
			return out
		}
		readChat := func(key string) shown {
			t.Helper()
			var out shown
			s.call(t, nil, token, "GET", w+"/chats/"+key, nil, 200, &out)
			return out
		}
		type wanted struct {
			category string
			chats    []string
		}
		for key, want := range map[string]wanted{made: {"done", []string{chat}}, elsewhere: {"canceled", []string{chat}}, other: {"unstarted", nil}} {
			if got := read(nil, token, key).Task; got.Category != want.category || !slices.Equal(got.FromChats, want.chats) {
				t.Errorf("%s, read with the run's token: %+v, want %+v", key, got, want)
			}
		}
		// Bea reads the OPS task, not the SVA chat that handed it off.
		if got := read(bea, "", elsewhere).Task; got.Category != "canceled" || got.FromChats != nil {
			t.Errorf("%s, read by one who may not read the chat: %+v", elsewhere, got)
		}

		// With merge: ask, the run asks its person on its chat, and reads
		// the answer there.
		asked := s.change(t, nil, token, "decision.open", M{"chat": chat, "kind": "approval", "question": "Merge " + made + "'s branch into main, and push to origin?"})["ref"].(string)
		if d := readChat(chat).Decisions; len(d) != 1 || d[0].ID != asked || d[0].Kind != "approval" || d[0].State != "open" {
			t.Fatalf("the approval asked: %+v", d)
		}
		s.change(t, s.owner, "", "decision.pick", M{"id": asked, "outcome": "approved"})
		if d := readChat(strings.ToLower(chat)).Decisions; len(d) != 1 || d[0].State == "open" || d[0].Outcome != "approved" || d[0].DecidedBy != "@aram" {
			t.Fatalf("the approval answered: %+v", d)
		}
		// The run's token reads its own chat alone, however the other is named.
		another := s.change(t, s.owner, "", "chat.create", M{"project": "SVA", "agent": "@alpha", "message": "Plan the lights"})
		for _, ref := range []string{another["key"].(string), another["ref"].(string)} {
			s.call(t, nil, token, "GET", w+"/chats/"+ref, nil, 404, nil)
		}
		s.call(t, s.owner, "", "GET", w+"/chats/"+another["key"].(string), nil, 200, nil)
	})
}
