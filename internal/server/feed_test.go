package server_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestACursorNeverMovesBackUnderConcurrentAcks: acknowledgments of
// different positions sent at the same time leave the cursor at the
// furthest of them, whichever arrives last.
func TestACursorNeverMovesBackUnderConcurrentAcks(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		token := s.agentToken(t, "acker")
		for i := range 30 {
			s.change(t, s.owner, "", "label.create", M{"name": fmt.Sprintf("l%d", i)})
		}
		var me struct {
			Seq int64 `json:"seq"`
		}
		s.call(t, s.owner, "", "GET", w+"/events?limit=2000", nil, 200, &me)
		top := me.Seq
		if top < 30 {
			t.Fatalf("the feed stands at %d, want 30 or more", top)
		}

		for round := range 10 {
			name := fmt.Sprintf("race%d", round)
			var wg sync.WaitGroup
			for seq := int64(1); seq <= top; seq++ {
				wg.Go(func() {
					req, _ := http.NewRequest(http.MethodPut, s.url+"/api/v1/w/-/cursors/"+name, strings.NewReader(fmt.Sprintf(`{"seq":%d}`, seq)))
					req.Header.Set("Authorization", "Bearer "+token)
					req.Header.Set("Content-Type", "application/json")
					resp, err := http.DefaultClient.Do(req)
					if err != nil {
						t.Error(err)
						return
					}
					resp.Body.Close()
					if resp.StatusCode != http.StatusOK {
						t.Errorf("ack %d: %s", seq, resp.Status)
					}
				})
			}
			wg.Wait()
			var cursor struct {
				Seq int64 `json:"seq"`
			}
			s.call(t, nil, token, "GET", "/api/v1/w/-/cursors/"+name, nil, 200, &cursor)
			if cursor.Seq != top {
				t.Fatalf("after acks of 1 to %d at once the cursor stands at %d", top, cursor.Seq)
			}
		}
	})
}

// TestMyFeedIsOfMyTasks: mine=1 keeps the feed to the caller's own tasks,
// those assigned to them, waiting on them, mentioning them or that they
// watch, and to an agent as to a person, though an agent follows only by
// choice.
func TestMyFeedIsOfMyTasks(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		token := s.agentToken(t, "coder")
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		for _, task := range []M{
			{"title": "Assigned", "assignee": "@coder"},
			{"title": "Waiting", "waiting_on": "@coder"},
			{"title": "Mentioning", "description": "Ask @coder."},
			{"title": "Watched"},
			{"title": "Someone else's"},
		} {
			task["project"] = "SVA"
			s.change(t, s.owner, "", "task.create", task)
		}
		s.change(t, nil, token, "watch.set", M{"subject": "SVA-4"})
		var page struct {
			Events []struct {
				Data struct {
					Row struct {
						Key string `json:"key"`
					} `json:"row"`
				} `json:"data"`
			} `json:"events"`
		}
		s.call(t, nil, token, "GET", "/api/v1/w/-/events?after=0&mine=1&types=task.created&limit=500", nil, 200, &page)
		var keys []string
		for _, ev := range page.Events {
			keys = append(keys, ev.Data.Row.Key)
		}
		if got := strings.Join(keys, " "); got != "SVA-1 SVA-2 SVA-3 SVA-4" {
			t.Fatalf("the agent's own feed has the tasks %q, want SVA-1 to SVA-4", got)
		}
	})
}

// TestATaskTimelineReadsBackFromItsNewest: before= reads a task's newest
// events, oldest first, and pages back from the oldest given until none
// remain; it goes with no after.
func TestATaskTimelineReadsBackFromItsNewest(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Boss"})
		for i := range 4 {
			s.change(t, s.owner, "", "task.update", M{"id": "SVA-1", "title": fmt.Sprintf("Boss %d", i)})
		}
		type page struct {
			Events []struct {
				Seq  int64  `json:"seq"`
				Type string `json:"type"`
			} `json:"events"`
			Seq  int64 `json:"seq"`
			More bool  `json:"more"`
		}
		var all page
		s.call(t, s.owner, "", "GET", w+"/events?task=SVA-1&after=0", nil, 200, &all)
		if len(all.Events) != 5 {
			t.Fatalf("the task has %d events, want 5", len(all.Events))
		}
		var seqs []int64
		for before := int64(0); ; {
			var got page
			s.call(t, s.owner, "", "GET", fmt.Sprintf("%s/events?task=SVA-1&before=%d&limit=2", w, before), nil, 200, &got)
			for _, ev := range slices.Backward(got.Events) {
				seqs = append(seqs, ev.Seq)
			}
			if len(got.Events) > 1 && got.Events[0].Seq > got.Events[1].Seq {
				t.Fatalf("a page read back is newest first: %+v", got.Events)
			}
			if !got.More {
				break
			}
			before = got.Seq
		}
		if len(seqs) != 5 || seqs[0] != all.Events[4].Seq || seqs[4] != all.Events[0].Seq {
			t.Fatalf("read back the task has %v, want %+v newest first", seqs, all.Events)
		}
		s.call(t, s.owner, "", "GET", w+"/events?task=SVA-1&before=0&after=0", nil, 400, nil)

		// A last page as long as the limit offers no more; limit=0 is the usual page.
		var exact, usual page
		s.call(t, s.owner, "", "GET", w+"/events?task=SVA-1&before=0&limit=5", nil, 200, &exact)
		s.call(t, s.owner, "", "GET", w+"/events?task=SVA-1&before=0&limit=0", nil, 200, &usual)
		if len(exact.Events) != 5 || exact.More || len(usual.Events) != 5 || usual.More {
			t.Fatalf("the whole timeline read back: %d events, more %v; with limit=0: %d, more %v", len(exact.Events), exact.More, len(usual.Events), usual.More)
		}
		// The text form says how to read on: back, from the oldest given.
		text := s.call(t, s.owner, "", "GET", w+"/events?task=SVA-1&before=0&limit=2&format=text", nil, 200, nil)
		if !strings.Contains(text, "ask again with before=") {
			t.Fatalf("the text of a page read back says:\n%s", text)
		}
		// Refused before a cursor is moved.
		s.call(t, s.owner, "", "GET", w+"/events?before=0&cursor=main&ack=3", nil, 400, nil)
		var cursor struct{ Seq int64 }
		s.call(t, s.owner, "", "GET", w+"/cursors/main", nil, 200, &cursor)
		if cursor.Seq != 0 {
			t.Fatalf("a refused read back moved the cursor to %d", cursor.Seq)
		}
	})
}

// TestAReadBackChecksAccessAfterItsRead: a member whose access changes
// while their read back is under way is answered 409, as a read forward.
func TestAReadBackChecksAccessAfterItsRead(t *testing.T) {
	// Not in parallel: it holds a read of the events, which the background work must not take first.
	testdb.Each(t, func(t *testing.T, plain store.Store) {
		st := newFaultyStore(plain)
		s := newSite(t, st)
		bea, beaID := s.invitedPerson(t)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Boss"})
		eventually(t, "the events so far to be dispatched", func() bool {
			var ws core.Workspace
			return plain.Get(t.Context(), &ws, store.Eq("slug", "games")) == nil && ws.DispatchedSeq == ws.Seq
		})
		release := make(chan struct{})
		held := st.faults.arm(fault{op: "list", table: "events", times: 1, hold: release})
		answered := make(chan int, 1)
		go func() {
			req, _ := http.NewRequest(http.MethodGet, s.url+"/api/v1/w/games/events?task=SVA-1&before=0", nil)
			resp, err := bea.Do(req)
			if err != nil {
				answered <- 0
				return
			}
			resp.Body.Close()
			answered <- resp.StatusCode
		}()
		eventually(t, "the read back to be under way", func() bool { return held() == 1 })
		s.change(t, s.owner, "", "member.update", M{"id": beaID, "scope": M{"projects": []string{"OPS"}}})
		close(release)
		if code := <-answered; code != http.StatusConflict {
			t.Fatalf("the read back was answered %d, want 409", code)
		}
	})
}

// TestATaskMovedOutOfReachIsGoneFromItsOldProjectsFeed: a reader of the old
// project only is told the task is gone, by its old key, and not where it
// went, after the move; a reader of the new project only is told the move
// (its changes: it sees the task after a reload) and not that it is gone.
func TestATaskMovedOutOfReachIsGoneFromItsOldProjectsFeed(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Secret boss"})
		reader := func(handle, project string) string {
			s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": handle, "handle": handle})
			s.change(t, s.owner, "", "agent.update", M{"id": "@" + handle, "scope": M{"projects": []string{project}}})
			var tok struct{ Token string }
			s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "@" + handle}, 201, &tok)
			return tok.Token
		}
		old, next := reader("old", "SVA"), reader("next", "OPS")
		var at struct{ Seq int64 }
		s.call(t, s.owner, "", "GET", w+"/events?limit=2000", nil, 200, &at)
		s.change(t, s.owner, "", "task.move", M{"id": "SVA-1", "project": "OPS"})
		feed := func(token string) string {
			return s.call(t, nil, token, "GET", fmt.Sprintf("/api/v1/w/-/events?after=%d", at.Seq), nil, 200, nil)
		}
		got := feed(old)
		if !strings.Contains(got, `"type":"task.moved_out"`) || !strings.Contains(got, `"gone":true`) || !strings.Contains(got, `"key":"SVA-1"`) {
			t.Fatalf("the old project's reader is not told the task is gone:\n%s", got)
		}
		for _, leak := range []string{"OPS", "Secret boss", "task.updated"} {
			if strings.Contains(got, leak) {
				t.Fatalf("the old project's reader is told %q of where the task went:\n%s", leak, got)
			}
		}
		got = feed(next)
		if strings.Contains(got, "task.moved_out") || !strings.Contains(got, `"from_project_id"`) || strings.Contains(got, `"title":"Secret boss"`) {
			t.Fatalf("the new project's reader is not told the move alone:\n%s", got)
		}
		var both struct{ Events []struct{ Type string } }
		s.call(t, s.owner, "", "GET", fmt.Sprintf("%s/events?after=%d&types=task.updated,task.moved_out", w, at.Seq), nil, 200, &both)
		if len(both.Events) != 2 || both.Events[0].Type != "task.updated" || both.Events[1].Type != "task.moved_out" {
			t.Fatalf("a reader of both is told %+v, want the move, then that it is gone from the old project", both.Events)
		}
	})
}

// TestATaskReadSinceAPositionSaysWhereAPageCutShortEnds: since= gives at
// most 500 events; a page cut short says there is more and answers its
// last position, from which the rest is read.
func TestATaskReadSinceAPositionSaysWhereAPageCutShortEnds(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Boss"})
		for batch := range 6 {
			var changes []M
			for i := range 100 {
				changes = append(changes, M{"id": id.New(), "type": "task.update", "args": M{"id": "SVA-1", "title": fmt.Sprintf("Boss %d", batch*100+i)}})
			}
			s.call(t, s.owner, "", "POST", w+"/changes", M{"changes": changes}, 200, nil)
		}
		type page struct {
			Events []struct{ Seq int64 } `json:"events"`
			Seq    int64                 `json:"seq"`
			More   bool                  `json:"more"`
		}
		var first, rest page
		s.call(t, s.owner, "", "GET", w+"/tasks/SVA-1?since=0", nil, 200, &first)
		if len(first.Events) != 500 || !first.More || first.Seq != first.Events[499].Seq {
			t.Fatalf("the first page: %d events, more %v, seq %d", len(first.Events), first.More, first.Seq)
		}
		if text := s.call(t, s.owner, "", "GET", w+"/tasks/SVA-1?since=0&format=text", nil, 200, nil); !strings.Contains(text, fmt.Sprintf("ask again with since=%d", first.Seq)) {
			t.Fatalf("the text of a page cut short does not say how to read on:\n%.300s", text[max(0, len(text)-300):])
		}
		s.call(t, s.owner, "", "GET", fmt.Sprintf("%s/tasks/SVA-1?since=%d", w, first.Seq), nil, 200, &rest)
		if len(rest.Events) != 101 || rest.More || rest.Events[0].Seq <= first.Seq {
			t.Fatalf("the rest: %d events, more %v", len(rest.Events), rest.More)
		}
	})
}

// TestATasksRunsReadByID: the runs a page of a task's history names are
// read by id, those of that task alone, a hundred at most at once.
func TestATasksRunsReadByID(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Boss", "assignee": "@artist"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Other"})
		var made struct {
			Events []struct {
				EntityID string `json:"entity_id"`
			} `json:"events"`
		}
		s.call(t, s.owner, "", "GET", w+"/events?task=SVA-1&after=0&types=run.created", nil, 200, &made)
		if len(made.Events) != 1 {
			t.Fatalf("the task has %d runs, want 1", len(made.Events))
		}
		run := made.Events[0].EntityID
		var got struct {
			Runs []struct {
				ID     string `json:"id"`
				TaskID string `json:"task_id"`
			} `json:"runs"`
		}
		s.call(t, s.owner, "", "GET", w+"/tasks/SVA-1/runs?ids="+run+",nope", nil, 200, &got)
		if len(got.Runs) != 1 || got.Runs[0].ID != run {
			t.Fatalf("the task's runs by id: %+v", got.Runs)
		}
		s.call(t, s.owner, "", "GET", w+"/tasks/SVA-2/runs?ids="+run, nil, 200, &got)
		if len(got.Runs) != 0 {
			t.Fatalf("another task's runs by id give this one's: %+v", got.Runs)
		}
		s.call(t, s.owner, "", "GET", w+"/tasks/SVA-1/runs?ids="+strings.Repeat("x,", 101), nil, 400, nil)
	})
}
