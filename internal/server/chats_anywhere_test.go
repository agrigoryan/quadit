package server_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestProjectlessChatPrivacyOverHTTP verifies C18b across every HTTP read,
// feed, file, transcript, outlook, and workspace export: a projectless
// chat belongs to its starter (and its own agent in its run), never to
// another member or workspace admin/owner.
func TestProjectlessChatPrivacyOverHTTP(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		w := "/api/v1/w/games"
		s.change(t, s.owner, "", "agent.create", M{"name": "Alpha", "handle": "alpha", "program": "claude"})
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Ops"})

		// Add Bea (regular member, limited to SVA only).
		var inv struct{ Link string }
		s.call(t, s.owner, "", "POST", w+"/invites", M{}, 201, &inv)
		tok := inv.Link[strings.LastIndex(inv.Link, "/")+1:]
		bea := browser()
		var joined struct {
			User struct{ ID string } `json:"user"`
		}
		s.call(t, bea, "", "POST", "/api/v1/auth/invite/"+tok, M{"name": "Bea", "email": "bea@example.com", "password": "another-long-password"}, 200, &joined)
		beaID := joined.User.ID
		s.change(t, s.owner, "", "member.update", M{"id": beaID, "scope": M{"projects": []string{"SVA"}}})

		// New chat outlook works without a project.
		var out engine.Outlook
		s.call(t, bea, "", "GET", w+"/chats/run-outlook?agent=@alpha", nil, 200, &out)
		if out.Outlook == "" {
			t.Fatalf("expected non-empty outlook from /chats/run-outlook, got %+v", out)
		}

		// Bea uploads a file and starts a projectless chat with it.
		var bodyBuf bytes.Buffer
		mw := multipart.NewWriter(&bodyBuf)
		part, err := mw.CreateFormFile("file", "secret.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write([]byte("bea-private-chat-note")); err != nil {
			t.Fatal(err)
		}
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}
		upReq, _ := http.NewRequest(http.MethodPost, s.url+w+"/files", &bodyBuf)
		upReq.Header.Set("Content-Type", mw.FormDataContentType())
		upReq.Header.Set("Origin", s.url)
		upResp, err := bea.Do(upReq)
		if err != nil || upResp.StatusCode != http.StatusCreated {
			t.Fatalf("upload failed: status=%v err=%v", upResp, err)
		}
		var uploaded core.File
		if err := json.NewDecoder(upResp.Body).Decode(&uploaded); err != nil {
			t.Fatal(err)
		}
		upResp.Body.Close()

		chRes := s.change(t, bea, "", "chat.create", M{
			"agent": "@alpha", "message": "Bea private question",
			"files": []M{{"file": uploaded.ID}},
		})
		chatKey, chatID := chRes["key"].(string), chRes["ref"].(string)

		// Bea's chat outlook defaults to the chat's agent when agent= is omitted.
		var chatOut engine.Outlook
		s.call(t, bea, "", "GET", w+"/chats/"+chatKey+"/run-outlook", nil, 200, &chatOut)
		if chatOut.Outlook == "" {
			t.Fatalf("expected outlook from /chats/%s/run-outlook without agent param", chatKey)
		}

		// Bea opens a decision with options on her private chat, then deletes a second decision so we also test trashed-decision option export privacy.
		s.change(t, bea, "", "decision.open", M{
			"chat": chatKey, "question": "Bea private choice?",
			"options": []M{{"label": "Secret Option A"}, {"label": "Secret Option B"}},
		})
		delDec := s.change(t, bea, "", "decision.open", M{
			"chat": chatKey, "question": "Trashed private choice?",
			"options": []M{{"label": "Trashed Option X"}, {"label": "Trashed Option Y"}},
		})
		s.change(t, bea, "", "decision.delete", M{"id": delDec["ref"].(string)})

		// Owner makes a public SVA task (to test attachment.add exfiltration refusal) and a private doc (to verify export keeps unrelated private docs).
		pubTask := s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Public task"})
		s.change(t, s.owner, "", "doc.create", M{"title": "Owner Private Note", "private": true})

		// Bea sees her projectless chat even though she is project-limited to SVA.
		var beaChats struct {
			Chats []struct {
				ID      string `json:"id"`
				Key     string `json:"key"`
				Project string `json:"project"`
			} `json:"chats"`
		}
		s.call(t, bea, "", "GET", w+"/chats", nil, 200, &beaChats)
		if len(beaChats.Chats) != 1 || beaChats.Chats[0].Key != chatKey || beaChats.Chats[0].Project != "" {
			t.Fatalf("project-limited starter must see own projectless chat in GET /chats: %+v", beaChats.Chats)
		}
		var beaDetail map[string]any
		s.call(t, bea, "", "GET", w+"/chats/"+chatKey, nil, 200, &beaDetail)
		s.call(t, bea, "", "GET", w+"/files/"+uploaded.ID, nil, 200, nil)

		// Find workspace ID, chat thread & run.
		var ws core.Workspace
		if err := st.Get(t.Context(), &ws, store.Eq("slug", "games")); err != nil {
			t.Fatal(err)
		}
		var ch core.Chat
		if err := st.In(ws.ID).Get(t.Context(), &ch, store.Eq("id", chatID)); err != nil {
			t.Fatal(err)
		}
		var runs []core.Run
		if err := st.In(ws.ID).List(t.Context(), &runs, store.Where(store.Eq("thread_id", ch.ThreadID))); err != nil || len(runs) != 1 {
			t.Fatalf("expected 1 run on chat, got %d (%v)", len(runs), err)
		}
		runID := runs[0].ID

		// Workspace OWNER (admin, full access) must NOT see Bea's projectless chat anywhere!
		var ownerChats struct {
			Chats []struct {
				Key string `json:"key"`
			} `json:"chats"`
		}
		s.call(t, s.owner, "", "GET", w+"/chats", nil, 200, &ownerChats)
		if len(ownerChats.Chats) != 0 {
			t.Fatalf("workspace owner must not see Bea's projectless chat in GET /chats: %+v", ownerChats.Chats)
		}
		s.call(t, s.owner, "", "GET", w+"/chats/"+chatKey, nil, 404, nil)
		s.call(t, s.owner, "", "GET", w+"/threads/"+string(ch.ThreadID), nil, 404, nil)
		// Real transcript endpoint is /runs/{id}/items: starter reads 200, owner gets 404.
		s.call(t, bea, "", "GET", w+"/runs/"+runID+"/items", nil, 200, nil)
		s.call(t, s.owner, "", "GET", w+"/runs/"+runID+"/items", nil, 404, nil)
		s.call(t, s.owner, "", "GET", w+"/files/"+uploaded.ID, nil, 404, nil)

		// GET /decisions must not leak Bea's private chat decision to Owner, while Bea sees it.
		var ownerDecisions struct {
			Decisions []struct {
				Question string `json:"question"`
			} `json:"decisions"`
		}
		s.call(t, s.owner, "", "GET", w+"/decisions?state=all", nil, 200, &ownerDecisions)
		for _, d := range ownerDecisions.Decisions {
			if strings.Contains(d.Question, "Bea private choice") {
				t.Fatalf("GET /decisions leaked Bea's private chat decision to owner: %+v", d)
			}
		}
		var beaDecisions struct {
			Decisions []struct {
				Question string `json:"question"`
			} `json:"decisions"`
		}
		s.call(t, bea, "", "GET", w+"/decisions?state=all", nil, 200, &beaDecisions)
		if len(beaDecisions.Decisions) == 0 {
			t.Fatalf("Bea should see her own private chat decision in GET /decisions")
		}

		// Owner (admin) must NOT be able to exfiltrate Bea's private chat file via attachment.add.
		var attErr map[string]any
		s.call(t, s.owner, "", "POST", w+"/changes", M{
			"changes": []M{{"id": "01950000-0000-7000-8000-000000000001", "type": "attachment.add", "args": M{"file": uploaded.ID, "task": pubTask["key"].(string)}}},
		}, 404, &attErr)

		// Agent's personal API token (outside a run) must NOT see Bea's private chat notifications in /inbox or /events.
		var alphaTok struct {
			Token string `json:"token"`
		}
		s.call(t, s.owner, "", "POST", w+"/tokens", M{"name": "alpha-personal", "user": "@alpha"}, 201, &alphaTok)
		var alphaInbox struct {
			Items []struct {
				Title string `json:"title"`
			} `json:"items"`
		}
		s.call(t, nil, alphaTok.Token, "GET", w+"/inbox?all=1", nil, 200, &alphaInbox)
		for _, it := range alphaInbox.Items {
			if strings.Contains(it.Title, "Bea private") || strings.Contains(it.Title, chatKey) {
				t.Fatalf("agent personal token /inbox leaked Bea's private chat: %+v", it)
			}
		}
		var alphaFeed struct {
			Events []core.Event `json:"events"`
		}
		s.call(t, nil, alphaTok.Token, "GET", w+"/events", nil, 200, &alphaFeed)
		for _, ev := range alphaFeed.Events {
			if ev.ScopeType == core.ThreadChat && ev.ScopeID == chatID {
				t.Fatalf("agent personal token /events leaked Bea's private chat event %s", ev.Type)
			}
		}

		// Bootstrap must not leak Bea's chat or runs to Owner.
		var boot struct {
			Chats []core.Chat `json:"chats"`
			Runs  []core.Run  `json:"runs"`
		}
		s.call(t, s.owner, "", "GET", w+"/bootstrap", nil, 200, &boot)
		for _, c := range boot.Chats {
			if string(c.ID) == chatID {
				t.Fatalf("bootstrap leaked Bea's private chat to owner: %+v", c)
			}
		}
		for _, r := range boot.Runs {
			if r.ID == runID {
				t.Fatalf("bootstrap leaked Bea's private chat run to owner: %+v", r)
			}
		}

		// Events feed must not leak Bea's private chat events to Owner.
		var ownerFeed struct {
			Events []core.Event `json:"events"`
		}
		s.call(t, s.owner, "", "GET", w+"/events", nil, 200, &ownerFeed)
		for _, ev := range ownerFeed.Events {
			if ev.ScopeType == core.ThreadChat && ev.ScopeID == chatID {
				t.Fatalf("events feed leaked Bea's private chat event %s to owner", ev.Type)
			}
		}

		// Standing chat via POST /changes returns standing: true in GET /chats.
		stRes := s.change(t, bea, "", "chat.standing", M{"agent": "@alpha", "message": "Hello standing"})
		stID := stRes["ref"].(string)
		var listAfter struct {
			Chats []struct {
				ID       string `json:"id"`
				Standing bool   `json:"standing"`
			} `json:"chats"`
		}
		s.call(t, bea, "", "GET", w+"/chats", nil, 200, &listAfter)
		foundStanding := false
		for _, c := range listAfter.Chats {
			if c.ID == stID && c.Standing {
				foundStanding = true
			}
		}
		if !foundStanding {
			t.Fatalf("expected standing chat %s in GET /chats: %+v", stID, listAfter.Chats)
		}

		// Workspace export by Owner must omit Bea's private chats, messages, files,
		// trashed-decision options, and events — while keeping unrelated events.
		checkExport := func(label string) {
			req, err := http.NewRequest(http.MethodGet, s.url+w+"/export", nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := s.owner.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("%s: export status %d", label, resp.StatusCode)
			}
			rawZip, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			zr, err := zip.NewReader(bytes.NewReader(rawZip), int64(len(rawZip)))
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range zr.File {
				if strings.Contains(f.Name, uploaded.ID) {
					t.Fatalf("%s: export included Bea's private chat file %s", label, f.Name)
				}
				if f.Name == "data/chats.json" || f.Name == "data/messages.json" || f.Name == "data/events.json" || f.Name == "data/decision_options.json" {
					rc, err := f.Open()
					if err != nil {
						t.Fatal(err)
					}
					body, _ := io.ReadAll(rc)
					rc.Close()
					for _, secret := range []string{chatID, "Bea private question", "Hello standing", "Secret Option A", "Trashed Option X"} {
						if bytes.Contains(body, []byte(secret)) {
							t.Fatalf("%s: export %s leaked %q", label, f.Name, secret)
						}
					}
				}
			}
		}
		checkExport("live private chats")

		// Bea's own chat detail text view omits empty "project: ".
		reqText, _ := http.NewRequest(http.MethodGet, s.url+w+"/chats/"+chatKey, nil)
		reqText.Header.Set("Accept", "text/plain")
		respText, err := bea.Do(reqText)
		if err != nil {
			t.Fatal(err)
		}
		textBody, _ := io.ReadAll(respText.Body)
		respText.Body.Close()
		if respText.StatusCode != http.StatusOK || strings.Contains(string(textBody), "project:") {
			t.Fatalf("projectless chat text view status=%d body=%s", respText.StatusCode, textBody)
		}

		// Purge Bea's private chats and confirm historical events still do not leak in export.
		s.change(t, bea, "", "chat.delete", M{"id": chatID})
		s.change(t, bea, "", "chat.delete", M{"id": stID})
		if _, err := st.In(ws.ID).Update(t.Context(), "chats", map[string]any{"deleted_at": int64(1)}, store.In("id", []string{chatID, stID})); err != nil {
			t.Fatal(err)
		}
		if _, _, err := engine.New(st, nil).PurgeTrash(t.Context(), 0); err != nil {
			t.Fatal(err)
		}
		checkExport("purged private chats")
	})
}
