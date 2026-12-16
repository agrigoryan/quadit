package server_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/server"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// refusalOf is a refusal's code and reason.
const computerGone = "computer_gone"

type refusalOf struct {
	Error struct{ Code, Reason string }
}

// TestAComputerThatNoLongerStandsIsToldSo: every refusal of a computer's
// own route that comes of the computer's own standing carries the reason
// computer_gone, whatever its status: its token replaced or revoked, the
// computer removed, its owner removed, suspended or disabled. Refusals of
// what it asked (a folder its owner may not write in, a lost claim) carry
// none.
func TestAComputerThatNoLongerStandsIsToldSo(t *testing.T) {
	t.Parallel()
	s := newSite(t, testdb.SQLite(t))
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})

	gone := func(t *testing.T, token, method, path string, body any, status int) {
		t.Helper()
		var out refusalOf
		s.call(t, nil, token, method, path, body, status, &out)
		if out.Error.Reason != computerGone {
			t.Errorf("%s %s answered %d with reason %q, want %q", method, path, status, out.Error.Reason, computerGone)
		}
	}
	notGone := func(t *testing.T, token, method, path string, body any, status int) {
		t.Helper()
		var out refusalOf
		s.call(t, nil, token, method, path, body, status, &out)
		if out.Error.Reason == computerGone {
			t.Errorf("%s %s says the computer is gone: it is not", method, path)
		}
	}
	made := func(hc *http.Client, name string) madeComputer {
		var m madeComputer
		s.call(t, hc, "", "POST", w+"/runners", M{"name": name}, 201, &m)
		s.call(t, nil, m.Token, "PUT", w+"/runner", registration("00000000000000"+name[len(name)-2:]), 200, nil)
		return m
	}

	t.Run("token replaced", func(t *testing.T) {
		m := made(s.owner, "Laptop 01")
		s.call(t, s.owner, "", "POST", w+"/runners/"+m.Runner.ID+"/token", nil, 201, nil)
		gone(t, m.Token, "PUT", w+"/runner", registration("0000000000000001"), 401)
		gone(t, m.Token, "POST", w+"/runner/claim", nil, 401)
	})
	t.Run("computer removed", func(t *testing.T) {
		m := made(s.owner, "Laptop 02")
		s.call(t, s.owner, "", "DELETE", w+"/runners/"+m.Runner.ID, nil, 200, nil)
		gone(t, m.Token, "POST", w+"/runner/claim", nil, 401)
	})

	t.Run("computer removed by itself", func(t *testing.T) {
		m := made(s.owner, "Laptop 04")
		s.call(t, s.owner, "", "DELETE", w+"/runner", nil, 401, nil) // a person's credential is not the computer's
		s.call(t, nil, m.Token, "DELETE", w+"/runner", nil, 200, nil)
		gone(t, m.Token, "POST", w+"/runner/claim", nil, 401)
		gone(t, m.Token, "DELETE", w+"/runner", nil, 401)
		var list struct{ Runners []computerView }
		s.call(t, s.owner, "", "GET", w+"/runners", nil, 200, &list)
		if slices.ContainsFunc(list.Runners, func(r computerView) bool { return r.ID == m.Runner.ID }) {
			t.Fatalf("the computer that removed itself is listed: %+v", list.Runners)
		}
	})

	bea, beaID := s.invitedPerson(t)
	beas := made(bea, "Bea's 03")
	t.Run("not the computer's standing", func(t *testing.T) {
		notGone(t, beas.Token, "PUT", w+"/runner/folders/NOPE", M{"label": "~/x", "mode": "in_place"}, 404)
		s.change(t, s.owner, "", "member.update", M{"id": "@bea", "scope": M{"read_only": true}})
		notGone(t, beas.Token, "PUT", w+"/runner/folders/SVA", M{"label": "~/sva", "mode": "in_place"}, 403)
		s.change(t, s.owner, "", "member.update", M{"id": "@bea", "scope": nil})
		var lost refusalOf
		status, body := s.send(t, nil, beas.Token, "POST", w+"/runner/runs/nope/renew")
		_ = json.Unmarshal([]byte(body), &lost)
		if status == 200 || lost.Error.Reason == computerGone {
			t.Errorf("a renew of no run answered %d: %s", status, body)
		}
	})
	t.Run("owner suspended", func(t *testing.T) {
		s.change(t, s.owner, "", "member.update", M{"id": "@bea", "suspended": true})
		gone(t, beas.Token, "POST", w+"/runner/claim", nil, 403)
		s.change(t, s.owner, "", "member.update", M{"id": "@bea", "suspended": false})
		s.call(t, nil, beas.Token, "POST", w+"/runner/claim", nil, 200, nil)
	})
	t.Run("owner removed", func(t *testing.T) {
		// Removing a person revokes their computers' tokens.
		s.change(t, s.owner, "", "member.remove", M{"id": "@bea"})
		gone(t, beas.Token, "POST", w+"/runner/claim", nil, 401)
		gone(t, beas.Token, "PUT", w+"/runner", registration("0000000000000003"), 401)
	})
	t.Run("owner disabled", func(t *testing.T) {
		// Disabling an account revokes its tokens too.
		s.change(t, s.owner, "", "member.add", M{"user": beaID})
		again := made(bea, "Bea's 04")
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/users/"+beaID, M{"disabled": true}, 200, nil)
		gone(t, again.Token, "POST", w+"/runner/claim", nil, 401)
	})
}

// TestTheOutlookSaysWhatItMeans: a closed task starts nothing, said so; a
// program not on the computer reads as not installed, not as "no program".
func TestTheOutlookSaysWhatItMeans(t *testing.T) {
	t.Parallel()
	s := newSite(t, testdb.SQLite(t))
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
	var m madeComputer
	s.call(t, s.owner, "", "POST", w+"/runners", M{"name": "Studio"}, 201, &m)
	s.call(t, nil, m.Token, "PUT", w+"/runner", M{"machine_id": "2222222222222222", "version": "0.13.0",
		"programs": []M{{"program": "codex", "version": "0.177.1", "signed_in": true}}}, 200, nil)
	s.call(t, nil, m.Token, "PUT", w+"/runner/folders/SVA", M{"label": "~/sva", "mode": "in_place"}, 200, nil)
	s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss"})
	var o struct{ Outlook string }
	s.call(t, s.owner, "", "GET", w+"/tasks/SVA-1/run-outlook?agent=@artist", nil, 200, &o)
	if o.Outlook != "not_installed" {
		t.Errorf("a program not on the computer: %q", o.Outlook)
	}
	s.change(t, s.owner, "", "task.update", M{"id": "SVA-1", "status": "done"})
	s.call(t, s.owner, "", "GET", w+"/tasks/SVA-1/run-outlook?agent=@artist", nil, 200, &o)
	if o.Outlook != "task_closed" {
		t.Errorf("a closed task: %q", o.Outlook)
	}
}

// TestATaskShowsItsRunsAsPeopleNeedThem: a task's read and the feed show a
// run's computer by name, never its folder or the program's session; and
// an open run is in the read however many runs ended after it.
func TestATaskShowsItsRunsAsPeopleNeedThem(t *testing.T) {
	t.Parallel()
	st := testdb.SQLite(t)
	s := newSite(t, st)
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
	laptop := s.readyComputer(t, s.owner, "3333333333333333", "SVA")
	s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@artist"})
	c := s.claimRun(t, laptop, 0)
	runs := w + "/runner/runs/" + c.Claim.Run.ID
	s.call(t, nil, laptop, "POST", runs+"/accept", M{"id": id.New(), "claim_id": c.Claim.Run.ClaimID, "program_session": id.New()}, 200, nil)

	_, detail := s.send(t, s.owner, "", "GET", w+"/tasks/SVA-1?raw=1")
	_, feed := s.send(t, s.owner, "", "GET", w+"/events?limit=500")
	for name, body := range map[string]string{"the task's read": detail, "the feed": feed} {
		if strings.Contains(body, "folder_label") || strings.Contains(body, "~/sva") || strings.Contains(body, "program_session") {
			t.Errorf("%s shows the run's folder or session", name)
		}
		if !strings.Contains(body, "machine_name") {
			t.Errorf("%s does not name the run's computer", name)
		}
	}

	wsID := siteWorkspaceID(t, st)
	var open core.Run
	if err := st.In(wsID).Get(t.Context(), &open, store.Eq("id", c.Claim.Run.ID)); err != nil {
		t.Fatal(err)
	}
	for i := range 301 {
		ended := open
		ended.ID, ended.State, ended.Reason = id.New(), core.RunNotStarted, core.RunNoLongerAsked
		ended.RequestedAt, ended.EndedAt, ended.ClaimID = open.RequestedAt+int64(i+1), open.RequestedAt+int64(i+1), ""
		if err := st.In(wsID).Insert(t.Context(), ended); err != nil {
			t.Fatal(err)
		}
	}
	var read struct{ Runs []struct{ ID string } }
	s.call(t, s.owner, "", "GET", w+"/tasks/SVA-1?raw=1", nil, 200, &read)
	if !slices.ContainsFunc(read.Runs, func(r struct{ ID string }) bool { return r.ID == open.ID }) {
		t.Errorf("an open run behind %d ended ones is not in the task's read", len(read.Runs))
	}
	var copied struct{ Runs []struct{ ID string } }
	s.call(t, s.owner, "", "GET", w+"/bootstrap", nil, 200, &copied)
	if !slices.ContainsFunc(copied.Runs, func(r struct{ ID string }) bool { return r.ID == open.ID }) {
		t.Errorf("an open run behind %d newer ended ones is not in the starting copy", len(copied.Runs))
	}
}

// TestATasksReadHoldsEachRunOnce: a run that ends between the task read's
// look at the open runs and its look at those that ended is in it once,
// as it ended.
func TestATasksReadHoldsEachRunOnce(t *testing.T) {
	t.Parallel()
	st := newFaultyStore(testdb.SQLite(t))
	s := newSite(t, st)
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
	laptop := s.readyComputer(t, s.owner, "4444444444444444", "SVA")
	s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@artist"})
	c := s.claimRun(t, laptop, 0)
	runs := w + "/runner/runs/" + c.Claim.Run.ID
	s.call(t, nil, laptop, "POST", runs+"/accept", M{"id": id.New(), "claim_id": c.Claim.Run.ClaimID, "program_session": id.New()}, 200, nil)

	release := make(chan struct{})
	held := st.faults.arm(fault{op: "list", table: "runs", times: 1, hold: release, match: func(_ map[string]any, where []store.Cond) bool {
		return slices.ContainsFunc(where, func(c store.Cond) bool { return c.Col == "state" && c.Op == "notin" })
	}})
	type answer struct {
		Runs []struct{ ID, State string }
	}
	read := make(chan answer, 1)
	go func() {
		var got answer
		_, body := s.send(t, s.owner, "", "GET", w+"/tasks/SVA-1?raw=1")
		_ = json.Unmarshal([]byte(body), &got)
		read <- got
	}()
	for held() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	s.call(t, nil, laptop, "POST", runs+"/end", M{"id": id.New(), "claim_id": c.Claim.Run.ClaimID, "state": "done", "final": "Drawn."}, 200, nil)
	close(release)
	got := <-read
	seen := 0
	for _, r := range got.Runs {
		if r.ID == c.Claim.Run.ID {
			seen++
			if r.State != core.RunDone {
				t.Errorf("the run is read as %s", r.State)
			}
		}
	}
	if seen != 1 {
		t.Fatalf("the run is in the task's read %d times", seen)
	}
}

// TestAWatchSaysWhenTheClaimOrTheComputerIsGone: a watch of a run whose
// claim's time is past is told the claim is lost; one that waits while
// the computer's owner is suspended is told the computer is gone, then
// and there, not at the end of its wait.
func TestAWatchSaysWhenTheClaimOrTheComputerIsGone(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	at := time.Now()
	now := func() time.Time { mu.Lock(); defer mu.Unlock(); return at }
	pass := func(d time.Duration) { mu.Lock(); at = at.Add(d); mu.Unlock() }
	s := newSiteWith(t, testdb.SQLite(t), func(cfg *server.Config) { cfg.Clock = now })
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Alpha", "handle": "alpha"})
	bea, _ := s.invitedPerson(t)
	beas := s.readyComputer(t, bea, "3333333333333333", "SVA")
	s.change(t, bea, "", "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
	c := s.claimRun(t, beas, 0)
	s.call(t, nil, beas, "POST", w+"/runner/runs/"+c.Claim.Run.ID+"/accept", M{"id": id.New(), "claim_id": c.Claim.Run.ClaimID, "program_session": id.New()}, 200, nil)
	watch := w + "/runner/runs/" + c.Claim.Run.ID + "/watch?claim_id=" + c.Claim.Run.ClaimID

	pass(46 * time.Second)
	var lost refusalOf
	s.call(t, nil, beas, "GET", watch, nil, 409, &lost)
	if lost.Error.Reason != "claim_lost" {
		t.Fatalf("a watch past the claim's time: %+v", lost)
	}
	pass(-46 * time.Second)
	s.call(t, nil, beas, "POST", w+"/runner/runs/"+c.Claim.Run.ID+"/renew", M{"claim_id": c.Claim.Run.ClaimID}, 200, nil)

	type answer struct {
		status int
		body   string
		took   time.Duration
	}
	answered := make(chan answer, 1)
	go func() {
		began := time.Now()
		status, body := s.send(t, nil, beas, "GET", watch+"&wait=20")
		answered <- answer{status, body, time.Since(began)}
	}()
	time.Sleep(300 * time.Millisecond)
	s.change(t, s.owner, "", "member.update", M{"id": "@bea", "suspended": true})
	got := <-answered
	if got.status != 403 || !strings.Contains(got.body, computerGone) || got.took > 10*time.Second {
		t.Fatalf("a watch while its owner was suspended: %d after %s: %.200s", got.status, got.took, got.body)
	}
}

// TestAComputerIsNotGoneWhenTheDatabaseFails: a lookup of the computer's
// account that fails is the server's failure, answered as one, never as
// the computer gone, which would make it stop asking for good.
func TestAComputerIsNotGoneWhenTheDatabaseFails(t *testing.T) {
	t.Parallel()
	st := newFaultyStore(testdb.SQLite(t))
	s := newSite(t, st)
	var m madeComputer
	s.call(t, s.owner, "", "POST", w+"/runners", M{"name": "Laptop 09"}, 201, &m)
	st.faults.set("get users", "list users")
	status, body := s.send(t, nil, m.Token, "POST", w+"/runner/claim")
	st.faults.clear()
	if status < 500 || strings.Contains(body, computerGone) {
		t.Fatalf("a computer whose account could not be read: %d %.200s", status, body)
	}
	s.call(t, nil, m.Token, "POST", w+"/runner/claim", nil, 200, nil)
}
