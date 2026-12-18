package server_test

import (
	"context"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestTheEpicReadsAreKeptToTheEpicsProject: a task of another project put
// in an epic before that was refused is neither listed nor counted by the
// epic's read or its chart; archived tasks count, as on the dashboard; and
// a project the caller may not read is not suggested.
func TestTheEpicReadsAreKeptToTheEpicsProject(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		ctx := context.Background()
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		epic := s.change(t, s.owner, "", "epic.create", M{"project": "SVA", "name": "Combat"})["ref"].(string)
		alpha := s.change(t, s.owner, "", "milestone.create", M{"epic": epic, "name": "Alpha", "target_on": "2999-01-01"})["ref"].(string)
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Sword", "epic": epic, "milestone": alpha, "status": "Done"})
		s.change(t, s.owner, "", "task.update", M{"id": "SVA-1", "archived": true})
		s.change(t, s.owner, "", "task.create", M{"project": "OPS", "title": "Secret rotation"})
		var wss []core.Workspace
		if err := st.List(ctx, &wss, store.Q{}); err != nil {
			t.Fatal(err)
		}
		for _, ws := range wss {
			if _, err := st.In(ws.ID).Update(ctx, "tasks", map[string]any{"epic_id": epic}, store.Eq("key", "OPS-1")); err != nil {
				t.Fatal(err)
			}
		}

		var read struct {
			Total, Done int
			Open        int
			OpenTasks   []struct{ Key string } `json:"open_tasks"`
			Milestones  []struct {
				Total, Done int
				Next        bool
			}
		}
		s.call(t, s.owner, "", "GET", w+"/epics/"+epic, nil, 200, &read)
		if read.Total != 1 || read.Done != 1 || read.Open != 0 || len(read.OpenTasks) != 0 {
			t.Errorf("the read counts %d of %d done, %d open %+v; want the archived sword alone", read.Done, read.Total, read.Open, read.OpenTasks)
		}
		if len(read.Milestones) != 1 || read.Milestones[0].Total != 1 || read.Milestones[0].Done != 1 || read.Milestones[0].Next {
			t.Errorf("milestones %+v; want Alpha done, with its archived task, and not next", read.Milestones)
		}
		if text := s.call(t, s.owner, "", "GET", w+"/epics/"+epic+"?format=text", nil, 200, nil); strings.Contains(text, "Secret rotation") {
			t.Errorf("the text names the other project's task:\n%s", text)
		}
		var chart struct {
			Total, Done int
			Days        []struct{ Scope int }
		}
		s.call(t, s.owner, "", "GET", w+"/epics/"+epic+"/chart", nil, 200, &chart)
		if chart.Total != 1 || chart.Days[len(chart.Days)-1].Scope != 1 {
			t.Errorf("the chart counts %d tasks, %+v on its last day", chart.Total, chart.Days[len(chart.Days)-1])
		}

		var kept struct{ Token string }
		s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "me", "projects": []string{"OPS"}}, 201, &kept)
		if body := s.call(t, nil, kept.Token, "GET", w+"/epics/Combat?project=SVX", nil, 404, nil); strings.Contains(body, "SVA") {
			t.Errorf("a mistyped project suggests one the token may not read: %s", body)
		}
		s.call(t, nil, kept.Token, "GET", w+"/epics/Combat?project=SVA", nil, 404, nil)
		// The resolver suggests the projects the member may read.
		narrow := s.agentToken(t, "narrow")
		s.change(t, s.owner, "", "agent.update", M{"id": "@narrow", "scope": M{"projects": []string{"OPS"}}})
		if body := s.call(t, nil, narrow, "GET", w+"/tasks?project=SVX", nil, 404, nil); strings.Contains(body, "SVA") || !strings.Contains(body, "OPS") {
			t.Errorf("a mistyped project suggests: %s", body)
		}
	})
}

// TestTheEpicActivityIsNotTheReadersInbox: an epic's history does not hold
// the inbox items its reader was told by it.
func TestTheEpicActivityIsNotTheReadersInbox(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		epic := s.change(t, s.owner, "", "epic.create", M{"project": "SVA", "name": "Combat"})["ref"].(string)
		tok := s.agentToken(t, "coder")
		s.change(t, nil, tok, "watch.set", M{"type": "epic", "subject": epic})
		s.change(t, s.owner, "", "epic.update", M{"id": epic, "state": "active"})
		var page struct{ Events []core.Event }
		s.call(t, nil, tok, "GET", w+"/epics/"+epic+"/activity?limit=1", nil, 200, &page)
		if len(page.Events) != 1 || page.Events[0].Type != "epic.updated" {
			t.Errorf("the first event of the activity is %+v, want epic.updated", page.Events)
		}
	})
}

// TestAnItemIsSentOnlyToWhoMayStillSeeIt: the delayed push and mail of an
// inbox item ask again whether its person is a member, not suspended, and
// may still read its project.
func TestAnItemIsSentOnlyToWhoMayStillSeeIt(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		ctx := context.Background()
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		coder := s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Coder", "handle": "coder"})["ref"].(string)
		epic := s.change(t, s.owner, "", "epic.create", M{"project": "SVA", "name": "Combat"})["ref"].(string)
		s.change(t, s.owner, "", "message.create", M{"epic": epic, "body": "@coder have a look"})
		var item core.Notification
		var wsID string
		var wss []core.Workspace
		if err := st.List(ctx, &wss, store.Q{}); err != nil {
			t.Fatal(err)
		}
		for _, ws := range wss {
			var e core.Epic
			if found, err := store.Find(ctx, st.In(ws.ID), &e, store.Eq("id", epic)); err != nil || !found {
				continue
			}
			if found, err := store.Find(ctx, st.In(ws.ID), &item, store.Eq("user_id", coder), store.Eq("thread_id", e.ThreadID)); err != nil {
				t.Fatal(err)
			} else if found {
				wsID = ws.ID
			}
		}
		tell := func() bool {
			t.Helper()
			ok, err := s.srv.StillToTell(ctx, wsID, item.ID)
			if err != nil {
				t.Fatal(err)
			}
			return ok
		}
		if !tell() {
			t.Fatal("the item would not be sent to its member")
		}
		s.change(t, s.owner, "", "agent.update", M{"id": coder, "scope": M{"projects": []string{"OPS"}}})
		if tell() {
			t.Error("the item would be sent to a member kept from its project since")
		}
		s.change(t, s.owner, "", "agent.update", M{"id": coder, "scope": M{"projects": []string{"OPS", "SVA"}}})
		if !tell() {
			t.Fatal("the item would not be sent to its member let back into its project")
		}
		s.change(t, s.owner, "", "member.update", M{"id": coder, "suspended": true})
		if tell() {
			t.Error("the item would be sent to a member suspended since")
		}
	})
}
