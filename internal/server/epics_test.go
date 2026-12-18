package server_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestTheEpicRead: GET /epics/REF, `quadit epic` and the MCP tool epic
// give an epic by id or name with what an agent needs of it: its fields by
// name, progress, milestones with the next one marked, open tasks,
// resources and last comments. A name two projects share needs project=,
// and an epic of a project the caller may not read is not there. (Not
// parallel: the command-line tool is run with its own environment.)
func TestTheEpicRead(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		today := time.Now().UTC()
		day := func(days int) string { return today.AddDate(0, 0, days).Format(time.DateOnly) }
		epic := s.change(t, s.owner, "", "epic.create", M{"project": "SVA", "name": "Combat", "description": "Swords and lasers.", "priority": "high",
			"lead": "@aram", "state": "active", "start_on": day(-10), "target_on": day(20)})["ref"].(string)
		alpha := s.change(t, s.owner, "", "milestone.create", M{"epic": epic, "name": "Alpha", "target_on": day(-1)})["ref"].(string)
		s.change(t, s.owner, "", "milestone.create", M{"epic": "Combat", "name": "Gamma", "target_on": day(9)})
		s.change(t, s.owner, "", "milestone.create", M{"epic": epic, "name": "Beta", "target_on": day(5)})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Sword", "epic": epic, "milestone": alpha, "status": "Done"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Laser", "epic": epic, "status": "In Progress", "assignee": "@aram"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Shield", "epic": epic})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Not in it"})
		page := s.change(t, s.owner, "", "doc.create", M{"title": "Combat design"})["ref"].(string)
		s.change(t, s.owner, "", "link.set", M{"epic": epic, "kind": "url", "url": "https://example.com/spec", "title": "Spec"})
		s.change(t, s.owner, "", "link.set", M{"epic": epic, "kind": "doc", "ref": page})
		for i := range 6 {
			s.change(t, s.owner, "", "message.create", M{"epic": epic, "body": fmt.Sprintf("Note %d", i+1)})
		}

		t.Run("as JSON, by name", func(t *testing.T) {
			var got struct {
				ID, Name, Project, State, Priority, Lead, StartOn, TargetOn, Description string
				Total, Done, Started                                                     int
				Milestones                                                               []struct {
					Name        string
					Total, Done int
					Next        bool
				}
				OpenTasks []struct{ Key, Title, Status, Assignee string } `json:"open_tasks"`
				Open      int
				Resources []struct{ Kind, Title, URL, Doc string }
				Comments  []struct{ By, Body string } `json:"messages"`
			}
			s.call(t, s.owner, "", "GET", w+"/epics/combat", nil, 200, &got)
			if got.ID != epic || got.Name != "Combat" || got.Project != "SVA" || got.State != "active" || got.Priority != "high" || got.Lead != "@aram" || got.Description != "Swords and lasers." {
				t.Errorf("the epic reads %+v", got)
			}
			if got.Total != 3 || got.Done != 1 || got.Started != 1 {
				t.Errorf("progress %d of %d done, %d started; want 1 of 3, 1", got.Done, got.Total, got.Started)
			}
			if len(got.Milestones) != 3 || got.Milestones[0].Done != 1 || got.Milestones[0].Next || got.Milestones[1].Next || !got.Milestones[2].Next {
				t.Errorf("milestones %+v; want Alpha done and past, Beta (sooner than Gamma, though after it) next", got.Milestones)
			}
			if got.Open != 2 || len(got.OpenTasks) != 2 || got.OpenTasks[0].Title != "Laser" || got.OpenTasks[0].Status != "In Progress" || got.OpenTasks[0].Assignee != "@aram" {
				t.Errorf("open tasks %d: %+v", got.Open, got.OpenTasks)
			}
			if len(got.Resources) != 2 || got.Resources[0].URL != "https://example.com/spec" || got.Resources[1].Doc != page || got.Resources[1].Title != "Combat design" {
				t.Errorf("resources %+v", got.Resources)
			}
			if len(got.Comments) != 5 || got.Comments[0].Body != "Note 2" || got.Comments[4].Body != "Note 6" || got.Comments[4].By != "@aram" {
				t.Errorf("comments %+v; want the last five, oldest first", got.Comments)
			}
		})

		t.Run("as text, through quadit epic", func(t *testing.T) {
			out, code := s.quadit(t, s.agentToken(t, "coder"), "epic", "Combat")
			if code != 0 {
				t.Fatalf("exit %d: %s", code, out)
			}
			for _, want := range []string{
				"Combat  (epic " + epic + ", project SVA)",
				"active, priority high, lead @aram, start " + day(-10) + ", target " + day(20),
				"progress: 1 of 3 done, 1 started",
				"Beta (" + day(5) + "): 0 of 0 done  <- next",
				"--- open tasks: 2",
				"Laser  @aram",
				"Spec  https://example.com/spec",
				"Combat design  (doc " + page + ")",
				"@aram ", "Note 6",
			} {
				if !strings.Contains(out, want) {
					t.Errorf("quadit epic does not say %q:\n%s", want, out)
				}
			}
		})

		t.Run("a comment through quadit comment epic=", func(t *testing.T) {
			if out, code := s.quadit(t, s.agentToken(t, "writer"), "comment", "epic=Combat", "From", "the", "agent"); code != 0 {
				t.Fatalf("exit %d: %s", code, out)
			}
			var got struct {
				Comments []struct{ By, Body string } `json:"messages"`
			}
			s.call(t, s.owner, "", "GET", w+"/epics/"+epic, nil, 200, &got)
			if last := got.Comments[len(got.Comments)-1]; last.By != "@writer" || last.Body != "From the agent" {
				t.Errorf("the last comment is %+v", last)
			}
		})

		t.Run("a name two projects share needs the project", func(t *testing.T) {
			s.change(t, s.owner, "", "epic.create", M{"project": "OPS", "name": "Combat"})
			body := s.call(t, s.owner, "", "GET", w+"/epics/Combat", nil, 400, nil)
			if !strings.Contains(body, "project=KEY") {
				t.Errorf("the refusal says %s", body)
			}
			var got struct{ ID string }
			s.call(t, s.owner, "", "GET", w+"/epics/Combat?project=SVA", nil, 200, &got)
			if got.ID != epic {
				t.Errorf("project=SVA gave %s", got.ID)
			}
		})

		t.Run("not there for a caller kept to another project", func(t *testing.T) {
			var kept struct{ Token string }
			s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "me", "projects": []string{"OPS"}}, 201, &kept)
			s.call(t, nil, kept.Token, "GET", w+"/epics/"+epic, nil, 404, nil)
			s.call(t, nil, kept.Token, "GET", w+"/epics/"+epic+"/activity", nil, 404, nil)
			s.call(t, nil, kept.Token, "GET", w+"/epics/"+epic+"/chart", nil, 404, nil)
		})
	})
}

// TestTheEpicPageRows: raw=1 gives the rows of the epic's page that the
// starting copy does not bring: its comments, its links and its comments'
// files, which a caller may also fetch.
func TestTheEpicPageRows(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		epic := s.change(t, s.owner, "", "epic.create", M{"project": "SVA", "name": "Combat"})["ref"].(string)
		var f struct{ ID string }
		s.call(t, s.owner, "", "POST", w+"/files?name=plan.txt", []byte("the plan"), 201, &f)
		first := s.change(t, s.owner, "", "message.create", M{"epic": epic, "body": "The plan", "attachments": []M{{"file": f.ID}}})["ref"].(string)
		s.change(t, s.owner, "", "message.create", M{"parent": first, "body": "Agreed"})
		s.change(t, s.owner, "", "link.set", M{"epic": epic, "kind": "url", "url": "https://example.com/spec"})
		var rows struct {
			Epic        core.Epic
			Comments    []core.Message `json:"messages"`
			Links       []core.TaskLink
			Attachments []core.Attachment
		}
		s.call(t, s.owner, "", "GET", w+"/epics/"+epic+"?raw=1", nil, 200, &rows)
		if rows.Epic.ID != epic || len(rows.Comments) != 2 || rows.Comments[1].ParentID != first || rows.Comments[0].ThreadID != rows.Epic.ThreadID {
			t.Errorf("epic %s, comments %+v", rows.Epic.ID, rows.Comments)
		}
		if len(rows.Links) != 1 || rows.Links[0].EpicID != epic || rows.Links[0].TaskID != "" {
			t.Errorf("links %+v", rows.Links)
		}
		if len(rows.Attachments) != 1 || rows.Attachments[0].FileID != f.ID || rows.Attachments[0].File == nil {
			t.Fatalf("attachments %+v", rows.Attachments)
		}
		var listed struct{ Links []core.TaskLink }
		s.call(t, s.owner, "", "GET", w+"/list/links?epic="+epic, nil, 200, &listed)
		if len(listed.Links) != 1 {
			t.Errorf("/list/links?epic= gives %+v", listed.Links)
		}
		_, path, _ := strings.Cut(rows.Attachments[0].File.URL, "/f/")
		if body := s.call(t, s.owner, "", "GET", "/f/"+path, nil, 200, nil); body != "the plan" {
			t.Errorf("the file reads %q", body)
		}
	})
}

// TestTheEpicActivity: an epic's activity is its own events, its
// milestones', and those of the comments and links on it, newest first,
// read on with before=; not the events of its tasks.
func TestTheEpicActivity(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		epic := s.change(t, s.owner, "", "epic.create", M{"project": "SVA", "name": "Combat"})["ref"].(string)
		s.change(t, s.owner, "", "milestone.create", M{"epic": epic, "name": "Beta"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Sword", "epic": epic})
		s.change(t, s.owner, "", "epic.update", M{"id": epic, "state": "active"})
		s.change(t, s.owner, "", "link.set", M{"epic": epic, "kind": "url", "url": "https://example.com/spec"})
		s.change(t, s.owner, "", "message.create", M{"epic": epic, "body": "Go"})
		type page struct {
			Events []core.Event
			More   bool
		}
		types := func(evs []core.Event) string {
			var out []string
			for _, ev := range evs {
				out = append(out, ev.Type)
			}
			return strings.Join(out, ",")
		}
		var all page
		s.call(t, s.owner, "", "GET", w+"/epics/Combat/activity", nil, 200, &all)
		if got := types(all.Events); got != "message.created,link.created,epic.updated,milestone.created,epic.created" || all.More {
			t.Fatalf("the activity is %s (more %v)", got, all.More)
		}
		var first, rest page
		s.call(t, s.owner, "", "GET", w+"/epics/"+epic+"/activity?limit=2", nil, 200, &first)
		s.call(t, s.owner, "", "GET", fmt.Sprintf("%s/epics/%s/activity?before=%d", w, epic, first.Events[1].Seq), nil, 200, &rest)
		if types(first.Events) != "message.created,link.created" || !first.More || types(rest.Events) != "epic.updated,milestone.created,epic.created" {
			t.Errorf("paged: %s (more %v), then %s", types(first.Events), first.More, types(rest.Events))
		}
	})
}

// TestTheEpicChart: an epic's chart runs from its start date to its
// target, each day counting the tasks there by its end, those started and
// those done; a task canceled leaves it from that day, and a day to come
// has nothing yet.
func TestTheEpicChart(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		ctx := context.Background()
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		today := time.Now().UTC().Truncate(24 * time.Hour)
		day := func(days int) time.Time { return today.AddDate(0, 0, days) }
		at := func(days int) int64 { return day(days).Add(time.Hour).UnixMilli() }
		epic := s.change(t, s.owner, "", "epic.create", M{"project": "SVA", "name": "Combat", "start_on": day(-3).Format(time.DateOnly), "target_on": day(1).Format(time.DateOnly)})["ref"].(string)
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Sword", "epic": epic, "status": "Done"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Laser", "epic": epic})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Shield", "epic": epic, "status": "Canceled"})
		// When each happened, put days back: the sword made three days ago,
		// started two days ago and done yesterday; the laser made two days
		// ago; the shield made three days ago and canceled yesterday.
		for key, set := range map[string]map[string]any{
			"SVA-1": {"created_at": at(-3), "started_at": at(-2), "completed_at": at(-1)},
			"SVA-2": {"created_at": at(-2)},
			"SVA-3": {"created_at": at(-3), "canceled_at": at(-1)},
		} {
			var ws []core.Workspace
			if err := st.List(ctx, &ws, store.Q{}); err != nil {
				t.Fatal(err)
			}
			for _, one := range ws {
				if _, err := st.In(one.ID).Update(ctx, "tasks", set, store.Eq("key", key)); err != nil {
					t.Fatal(err)
				}
			}
		}
		var chart struct {
			Epic        core.Epic
			Total, Done int
			Days        []struct {
				Date                         string
				Scope, Started, Done, Points int
				PointsStarted                int `json:"points_started"`
				PointsDone                   int `json:"points_done"`
			}
		}
		s.call(t, s.owner, "", "GET", w+"/epics/"+epic+"/chart", nil, 200, &chart)
		var got []string
		for _, d := range chart.Days {
			got = append(got, fmt.Sprintf("%s %d/%d/%d", d.Date, d.Scope, d.Started, d.Done))
			if d.Scope >= 0 && (d.Points != d.Scope || d.PointsStarted != d.Started || d.PointsDone != d.Done) {
				t.Errorf("%s: points %d/%d/%d where the project does not estimate", d.Date, d.Points, d.PointsStarted, d.PointsDone)
			}
		}
		f := func(days int) string { return day(days).Format(time.DateOnly) }
		want := []string{f(-3) + " 2/0/0", f(-2) + " 3/1/0", f(-1) + " 2/1/1", f(0) + " 2/1/1", f(1) + " -1/0/0"}
		if strings.Join(got, ", ") != strings.Join(want, ", ") {
			t.Errorf("the chart is\n  %s\nwant\n  %s", strings.Join(got, ", "), strings.Join(want, ", "))
		}
		if chart.Epic.ID != epic || chart.Total != 2 || chart.Done != 1 {
			t.Errorf("epic %s, %d of %d done", chart.Epic.ID, chart.Done, chart.Total)
		}
	})
}

// TestTheContextPackCarriesTheEpicsResources: a task's context pack gives
// its epic's links, so an agent sees the spec and the designs of the whole
// epic.
func TestTheContextPackCarriesTheEpicsResources(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		epic := s.change(t, s.owner, "", "epic.create", M{"project": "SVA", "name": "Combat"})["ref"].(string)
		page := s.change(t, s.owner, "", "doc.create", M{"title": "Combat design"})["ref"].(string)
		s.change(t, s.owner, "", "link.set", M{"epic": epic, "kind": "url", "url": "https://example.com/spec", "title": "Spec"})
		s.change(t, s.owner, "", "link.set", M{"epic": epic, "kind": "doc", "ref": page})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Sword", "epic": epic})
		text := s.call(t, s.owner, "", "GET", w+"/tasks/SVA-1/context?format=text", nil, 200, nil)
		if !strings.Contains(text, "--- epic resources\nSpec  https://example.com/spec\nCombat design  (doc "+page+")\n") {
			t.Errorf("the context pack does not list the epic's resources:\n%s", text)
		}
		var pack struct {
			Epic struct {
				Resources []struct{ Kind, URL, Doc string }
			}
		}
		s.call(t, s.owner, "", "GET", w+"/tasks/SVA-1/context", nil, 200, &pack)
		if r := pack.Epic.Resources; len(r) != 2 || r[0].URL != "https://example.com/spec" || r[1].Doc != page {
			t.Errorf("the pack's epic resources are %+v", r)
		}
	})
}

// TestAnEpicsInboxItemsAreKeptToItsProject: an inbox item about an epic is
// shown only while its member may read the epic's project.
func TestAnEpicsInboxItemsAreKeptToItsProject(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		tok := s.agentToken(t, "coder")
		epic := s.change(t, s.owner, "", "epic.create", M{"project": "SVA", "name": "Combat"})["ref"].(string)
		s.change(t, s.owner, "", "message.create", M{"epic": epic, "body": "@coder have a look"})
		count := func(token string) int {
			t.Helper()
			var inbox struct {
				Inbox []struct{ Epic string }
			}
			s.call(t, nil, token, "GET", w+"/inbox", nil, 200, &inbox)
			n := 0
			for _, item := range inbox.Inbox {
				if item.Epic == epic {
					n++
				}
			}
			return n
		}
		if n := count(tok); n != 1 {
			t.Fatalf("the agent has %d items about the epic, want 1", n)
		}
		var kept struct{ Token string }
		s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "@coder", "projects": []string{"OPS"}}, 201, &kept)
		if n := count(kept.Token); n != 0 {
			t.Errorf("a token kept to OPS shows %d items about an epic of SVA", n)
		}
	})
}

// TestAnEpicCommentInTheFeedNamesTheEpic: the feed's line of a comment on
// an epic says which epic it is on.
func TestAnEpicCommentInTheFeedNamesTheEpic(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		epic := s.change(t, s.owner, "", "epic.create", M{"project": "SVA", "name": "Combat"})["ref"].(string)
		s.change(t, s.owner, "", "message.create", M{"epic": epic, "body": "Beta moves a week"})
		text := s.call(t, s.owner, "", "GET", w+"/events?after=0&types=message.created&format=text", nil, 200, nil)
		if !strings.Contains(text, "comment on epic Combat: Beta moves a week") {
			t.Errorf("the feed says:\n%s", text)
		}
	})
}
