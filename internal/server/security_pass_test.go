package server_test

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestPhase5ASecurityPassHTTP covers the HTTP side of R1 (N7 change responses
// leaking hidden handoff chats, A2-1 lost private page notifications in /events,
// unattached file reads by a run token) and R2 (file upload reusing another
// entity's id).
func TestPhase5ASecurityPassHTTP(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		w := "/api/v1/w/games"
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Ops"})
		s.change(t, s.owner, "", "agent.create", M{"name": "Alpha", "handle": "alpha", "program": "claude"})

		// Invite Bea (member).
		var inv struct{ Link string }
		s.call(t, s.owner, "", "POST", w+"/invites", M{}, 201, &inv)
		tok := inv.Link[strings.LastIndex(inv.Link, "/")+1:]
		bea := browser()
		var joined struct {
			User struct{ ID string } `json:"user"`
		}
		s.call(t, bea, "", "POST", "/api/v1/auth/invite/"+tok, M{"name": "Bea", "email": "bea@example.com", "password": "another-long-password"}, 200, &joined)
		beaID := joined.User.ID

		// A2-1: Owner shares a private page with Bea and mentions @bea in a comment,
		// then revokes Bea's access. Bea's /events and /events?inbox=1 must hide the
		// notification.created event for that private page, without breaking paging.
		docID := s.change(t, s.owner, "", "doc.create", M{"title": "Secret Salary Plan", "private": true, "shared_with": []string{beaID}})["ref"].(string)
		s.change(t, s.owner, "", "message.create", M{"doc": docID, "body": "Hey @bea check this secret"})
		s.change(t, s.owner, "", "doc.update", M{"id": docID, "shared_with": []string{}})

		// P1 #2: Commenting on a public page mentioning @bea must NOT return Bea's
		// notification.created event in the owner's POST /changes?events=1 response.
		pubDocID := s.change(t, s.owner, "", "doc.create", M{"title": "Public Notes"})["ref"].(string)
		var pubRes struct {
			Results []struct {
				Events []core.Event `json:"events"`
			} `json:"results"`
		}
		s.call(t, s.owner, "", "POST", w+"/changes?events=1", M{
			"changes": []M{{"id": id.New(), "type": "message.create", "args": M{"doc": pubDocID, "body": "Ping @bea"}}},
		}, 200, &pubRes)
		for _, r := range pubRes.Results {
			for _, ev := range r.Events {
				if ev.EntityType == "notification" && ev.AudienceID == beaID {
					t.Fatalf("P1 #2: owner POST /changes?events=1 leaked Bea's notification %+v", ev)
				}
			}
		}

		// P1 #1: Paging /events?inbox=1&limit=1 after revoking docID must still return
		// Bea's readable notification on pubDocID instead of stalling on the filtered row.
		for _, path := range []string{w + "/events", w + "/events?inbox=1", w + "/events?inbox=1&limit=1"} {
			var feed struct {
				Events []core.Event `json:"events"`
			}
			s.call(t, bea, "", "GET", path, nil, 200, &feed)
			for _, ev := range feed.Events {
				if ev.ScopeType == core.ThreadDoc && ev.ScopeID == docID {
					t.Fatalf("A2-1: %s leaked revoked private doc event %s (%s)", path, ev.Type, ev.EntityType)
				}
			}
			if path == w+"/events?inbox=1&limit=1" && len(feed.Events) != 1 {
				t.Fatalf("P1 #1: paged inbox returned %d events, want 1 readable notification", len(feed.Events))
			}
		}

		// P2 #2: A failed 0-byte upload (wrong size mismatch) releases its entity_ids
		// claim so retrying with the same upload ID succeeds.
		retryID := id.New()
		reqFail, _ := http.NewRequest(http.MethodPost, s.url+w+"/files?name=retry.txt&id="+retryID+"&size=3", bytes.NewReader([]byte("toolong")))
		reqFail.Header.Set("Origin", s.url)
		respFail, err := s.owner.Do(reqFail)
		if err != nil {
			t.Fatal(err)
		}
		respFail.Body.Close()
		if respFail.StatusCode == http.StatusCreated || respFail.StatusCode == http.StatusOK {
			t.Fatalf("expected oversized upload to fail, got %d", respFail.StatusCode)
		}
		reqRetry, _ := http.NewRequest(http.MethodPost, s.url+w+"/files?name=retry.txt&id="+retryID+"&size=3", bytes.NewReader([]byte("abc")))
		reqRetry.Header.Set("Origin", s.url)
		respRetry, err := s.owner.Do(reqRetry)
		if err != nil {
			t.Fatal(err)
		}
		respRetry.Body.Close()
		if respRetry.StatusCode != http.StatusCreated {
			t.Fatalf("P2 #2: retrying failed 0-byte upload under same id got %d, want 201", respRetry.StatusCode)
		}

		// R2: Uploading a file with an existing task's UUID must be refused 409 in_use.
		taskRes := s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Public task"})
		taskID := taskRes["ref"].(string)
		req, _ := http.NewRequest(http.MethodPost, s.url+w+"/files?name=clash.txt&id="+taskID+"&size=5", bytes.NewReader([]byte("hello")))
		req.Header.Set("Origin", s.url)
		resp, err := s.owner.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("R2: POST /files?id=<taskID> returned %d, want 409", resp.StatusCode)
		}

		// N7 & N1-unattached: Make an OPS chat, hand off an SVA task to @alpha
		// (restricted to SVA), grant a run token on the SVA task, and verify:
		// (a) POST /changes?events=1 creating a sub-task does NOT leak the OPS chat's handoff event;
		// (b) GET /files/{unattached} uploaded by owner returns 404 to the run token.
		var ownerUpload struct{ ID string }
		s.call(t, s.owner, "", "POST", w+"/files?name=draft.txt", []byte("unattached secret"), 201, &ownerUpload)

		s.change(t, s.owner, "", "agent.update", M{"id": "@alpha", "scope": M{"projects": []string{"SVA"}}})
		var ws core.Workspace
		if err := st.Get(t.Context(), &ws, store.Eq("slug", "games")); err != nil {
			t.Fatal(err)
		}
		var alphaMember core.Member
		if err := st.In(ws.ID).Get(t.Context(), &alphaMember, store.Eq("handle", "alpha")); err != nil {
			t.Fatal(err)
		}
		var opsProj core.Project
		if err := st.In(ws.ID).Get(t.Context(), &opsProj, store.Eq("key", "OPS")); err != nil {
			t.Fatal(err)
		}
		var svaProj core.Project
		if err := st.In(ws.ID).Get(t.Context(), &svaProj, store.Eq("key", "SVA")); err != nil {
			t.Fatal(err)
		}
		s.change(t, s.owner, "", "agent.create", M{"name": "Beta", "handle": "beta", "program": "claude"})
		a := s.readyAgents(t, "SVA")
		opsChatRes := s.change(t, s.owner, "", "chat.create", M{"project": "OPS", "agent": "@beta", "message": "Ops secret plan"})
		opsChatID := opsChatRes["ref"].(string)
		var opsChat core.Chat
		if err := st.In(ws.ID).Get(t.Context(), &opsChat, store.Eq("id", opsChatID)); err != nil {
			t.Fatal(err)
		}
		svaTaskRes := s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Handed off", "assignee": "@alpha"})
		svaTaskID := svaTaskRes["ref"].(string)
		if err := st.In(ws.ID).Insert(t.Context(), core.Handoff{
			ID: id.New(), WorkspaceID: ws.ID, ThreadID: opsChat.ThreadID, TaskID: svaTaskID, How: core.HandoffCreated, CreatedAt: 1,
		}); err != nil {
			t.Fatal(err)
		}
		claimed := a.claim(t)
		if claimed == nil || claimed.Claim == nil || claimed.Claim.Token == "" {
			t.Fatalf("expected claimed task run, got %+v", claimed)
		}
		a.accept(t, claimed)
		runToken := claimed.Claim.Token

		// Unattached file owned by owner must return 404 to the run token.
		s.call(t, nil, runToken, "GET", w+"/files/"+ownerUpload.ID, nil, 404, nil)

		// Creating a new SVA task inside the run with events=1 inherits the handoff on
		// the hidden OPS chat, but the response must NOT include the OPS chat's handoff event.
		for _, suffix := range []string{"?events=1", "?events=1&dry_run=1"} {
			var res struct {
				Results []struct {
					Events []core.Event `json:"events"`
				} `json:"results"`
			}
			s.call(t, nil, runToken, "POST", w+"/changes"+suffix, M{
				"changes": []M{{"id": id.New(), "type": "task.create", "args": M{"project": "SVA", "title": "Child task"}}},
			}, 200, &res)
			for _, r := range res.Results {
				for _, ev := range r.Events {
					if ev.ScopeType == core.ThreadChat || ev.ProjectID == opsProj.ID || ev.EntityType == "handoff" {
						t.Fatalf("N7: POST /changes%s leaked hidden chat/handoff event %+v", suffix, ev)
					}
				}
			}
		}
	})
}
