package server_test

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// claimAnswer is what POST /runner/claim answers.
type claimAnswer struct {
	Claim *struct {
		Run struct {
			ID           string
			Attempt      int
			ClaimID      string `json:"claim_id"`
			ClaimedUntil int64  `json:"claimed_until"`
		}
		Token string
		Agent struct {
			Handle, Name, Program, Model, Effort, Instructions string
		}
		Task, Chat claimOwner
		Folder     string
		Place      struct {
			Mode, Branch, Base string
			Siblings           []struct{ Key, Title, Agent, Branch string }
		}
		AskedBy string `json:"asked_by"`
		Session struct {
			NativeSession string `json:"native_session"`
			Generation    int
			Resume        bool
		}
		Interrupted  bool
		ContinuesRun string `json:"continues_run"`
		Items        []struct{ ID, Type, Author, Text, Decision string }
	}
}

// claimOwner is the task or the chat a claim's run works on.
type claimOwner struct {
	ID, Key, Title, Project string
	ProjectID               string `json:"project_id"`
}

// owner is the task or the chat the claim's run works on: the one set.
func (c *claimAnswer) owner() claimOwner {
	if c.Claim.Chat != (claimOwner{}) {
		return c.Claim.Chat
	}
	return c.Claim.Task
}

// seen is what a failing test prints of a claim: chosen fields, never its
// token.
func (c *claimAnswer) seen() string {
	if c == nil || c.Claim == nil {
		return "no claim"
	}
	k := c.Claim
	return fmt.Sprintf("run %s of %s (%s) for %s in %q, agent %s, %d items, resume %v", k.Run.ID, c.owner().Key, c.owner().Project, k.AskedBy, k.Folder,
		k.Agent.Handle, len(k.Items), k.Session.Resume)
}

// readyComputer makes a computer of the caller's (hc), registered with
// claude signed in, with a folder for each project key given, and returns
// its token.
func (s *site) readyComputer(t *testing.T, hc *http.Client, machine string, projects ...string) string {
	t.Helper()
	var made madeComputer
	s.call(t, hc, "", "POST", w+"/runners", M{"name": "Computer " + machine[:4]}, 201, &made)
	s.call(t, nil, made.Token, "PUT", w+"/runner", registration(machine), 200, nil)
	for _, key := range projects {
		s.call(t, nil, made.Token, "PUT", w+"/runner/folders/"+key, M{"label": "~/" + strings.ToLower(key), "mode": "in_place"}, 200, nil)
	}
	return made.Token
}

// claimRun claims a run with a computer's token, waiting up to wait
// seconds; nil when none came.
func (s *site) claimRun(t *testing.T, computer string, wait int) *claimAnswer {
	t.Helper()
	var out claimAnswer
	s.call(t, nil, computer, "POST", w+"/runner/claim?wait="+strconv.Itoa(wait), nil, 200, &out)
	if out.Claim == nil {
		return nil
	}
	return &out
}

// TestARunGoesThroughTheRoutes: a person assigns a task to an agent; their
// computer claims the run (waiting for it), renews its claim, says the
// program took the prompt and ends it with the program's last message,
// which is the agent's reply on the task. The task's page shows the run as
// it goes, why it waits while no computer takes it, and what
// addressing the agent would do now. A report under a lost claim is
// refused with a code of its own.
func TestARunGoesThroughTheRoutes(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		s.change(t, s.owner, "", "agent.update", M{"id": "@artist", "instructions": "Draw in ink."})

		outlook := func() map[string]any {
			var o map[string]any
			s.call(t, s.owner, "", "GET", w+"/tasks/SVA-1/run-outlook?agent=@artist", nil, 200, &o)
			return o
		}
		key := s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss"})["key"].(string)
		if o := outlook(); o["outlook"] != "no_computer" {
			t.Fatalf("the outlook with no computer: %v", o)
		}
		s.change(t, s.owner, "", "task.update", M{"id": key, "assignee": "@artist"})
		var detail struct {
			Runs []struct {
				ID, State, Reason, Summary string
				AskedBy                    string `json:"asked_by"`
			}
			WaitsFor map[string]struct{ Reason, Computer string } `json:"waits_for"`
		}
		s.call(t, s.owner, "", "GET", w+"/tasks/"+key+"?raw=1", nil, 200, &detail)
		if len(detail.Runs) != 1 || detail.Runs[0].State != "requested" || detail.WaitsFor[detail.Runs[0].ID].Reason != "no_computer" {
			t.Fatalf("the queued run: %+v", detail)
		}
		if o := outlook(); o["outlook"] != "queued" {
			t.Fatalf("the outlook with a run open: %v", o)
		}

		// A computer without the project's folder does not take it, and
		// the page says why; one with the folder takes it.
		bare := s.readyComputer(t, s.owner, "1111111111111111")
		if c := s.claimRun(t, bare, 0); c != nil {
			t.Fatalf("a computer with no folder claimed run %s", c.Claim.Run.ID)
		}
		s.call(t, s.owner, "", "GET", w+"/tasks/"+key+"?raw=1", nil, 200, &detail)
		// No computer that could take it is named.
		if why := detail.WaitsFor[detail.Runs[0].ID]; why.Reason != "no_folder" || why.Computer != "" {
			t.Fatalf("why the run waits: %+v", why)
		}
		laptop := s.readyComputer(t, s.owner, "0123456789abcdef", "SVA")
		c := s.claimRun(t, laptop, 0)
		if c == nil || c.Claim.Agent.Instructions != "Draw in ink." || c.Claim.Task.Key != key || c.Claim.Folder != "~/sva" || c.Claim.AskedBy != "@aram" ||
			len(c.Claim.Items) != 1 || c.Claim.Items[0].Type != "assigned" || c.Claim.Token == "" || c.Claim.Session.Resume {
			t.Fatalf("the claim: %s", c.seen())
		}
		var sva struct {
			Folder struct {
				ProjectID string `json:"project_id"`
			}
		}
		s.call(t, nil, laptop, "PUT", w+"/runner/folders/SVA", M{"label": "~/sva", "mode": "in_place"}, 200, &sva)
		if c.Claim.Task.Project != "SVA" || c.Claim.Task.ProjectID != sva.Folder.ProjectID || sva.Folder.ProjectID == "" {
			t.Fatalf("the claim's project: %q, %q", c.Claim.Task.Project, c.Claim.Task.ProjectID)
		}
		run, claim := c.Claim.Run.ID, c.Claim.Run.ClaimID
		runs := w + "/runner/runs/" + run
		// Watching a run that is not this computer's is a lost claim.
		var notOurs struct{ Error struct{ Reason string } }
		s.call(t, nil, laptop, "GET", w+"/runner/runs/"+id.New()+"/watch?claim_id="+claim, nil, 409, &notOurs)
		if notOurs.Error.Reason != "claim_lost" {
			t.Fatalf("watching a run not the computer's: %+v", notOurs)
		}
		var renewed struct {
			ClaimedUntil int64 `json:"claimed_until"`
		}
		s.call(t, nil, laptop, "POST", runs+"/renew", M{"claim_id": claim}, 200, &renewed)
		if renewed.ClaimedUntil < time.Now().UnixMilli() {
			t.Fatalf("renewed until %d", renewed.ClaimedUntil)
		}
		s.call(t, nil, laptop, "POST", runs+"/accept", M{"id": id.New(), "claim_id": claim, "program_session": id.New()}, 200, nil)
		// The run's token works as the agent while the run is under way.
		s.change(t, nil, c.Claim.Token, "message.create", M{"task": key, "body": "Inking now."})
		// Another computer's report on it is refused as lost.
		var lost struct{ Error struct{ Code, Reason string } }
		s.call(t, nil, bare, "POST", runs+"/renew", M{"claim_id": claim}, 409, &lost)
		if lost.Error.Reason != "claim_lost" {
			t.Fatalf("a report under another's claim: %+v", lost)
		}
		var watched struct {
			State string
			Stop  bool
		}
		s.call(t, nil, laptop, "GET", runs+"/watch?wait=0&claim_id="+claim, nil, 200, &watched)
		if watched.State != "running" || watched.Stop {
			t.Fatalf("watching a running run: %+v", watched)
		}
		s.call(t, nil, laptop, "POST", runs+"/end", M{"id": id.New(), "claim_id": claim, "state": "done", "final": "The boss is drawn."}, 200, nil)
		s.call(t, nil, c.Claim.Token, "GET", w+"/me", nil, 401, nil)
		s.call(t, nil, laptop, "POST", runs+"/renew", M{"claim_id": claim}, 409, nil)

		var after struct {
			Comments []struct {
				Body  string
				RunID string `json:"run_id"`
			} `json:"messages"`
			Runs []struct{ State, Summary string }
		}
		s.call(t, s.owner, "", "GET", w+"/tasks/"+key+"?raw=1", nil, 200, &after)
		last := after.Comments[len(after.Comments)-1]
		if last.Body != "The boss is drawn." || last.RunID != run || after.Runs[0].State != "done" || after.Runs[0].Summary != "The boss is drawn." {
			t.Fatalf("after the run: %+v", after)
		}
		if o := outlook(); o["outlook"] != "starts" || o["computer"] != "Computer 0123" || o["mode"] != "in_place" {
			t.Fatalf("the outlook with a computer free: %v", o)
		}
	})
}

// TestAClaimWaitsForARun: a computer's claim that waits answers as soon as
// a run it may take is asked for, and one that waits out answers none.
func TestAClaimWaitsForARun(t *testing.T) {
	t.Parallel()
	s := newSite(t, testdb.SQLite(t))
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
	laptop := s.readyComputer(t, s.owner, "0123456789abcdef", "SVA")
	start := time.Now()
	if c := s.claimRun(t, laptop, 1); c != nil || time.Since(start) < time.Second {
		t.Fatalf("a claim with nothing to take: %s after %s", c.seen(), time.Since(start))
	}
	got := make(chan *claimAnswer, 1)
	go func() { got <- s.claimRun(t, laptop, 20) }()
	time.Sleep(300 * time.Millisecond)
	start = time.Now()
	s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@artist"})
	select {
	case c := <-got:
		if c == nil {
			t.Fatal("the waiting claim answered none")
		}
		if time.Since(start) > 5*time.Second {
			t.Fatalf("the waiting claim took %s to answer", time.Since(start))
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the waiting claim did not answer")
	}
}

// TestRemovingAComputerEndsItsRuns: a computer removed takes its runs with
// it: one running is interrupted, and its token's reports are refused.
func TestRemovingAComputerEndsItsRuns(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		laptop := s.readyComputer(t, s.owner, "0123456789abcdef", "SVA")
		key := s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@artist"})["key"].(string)
		c := s.claimRun(t, laptop, 0)
		s.call(t, nil, laptop, "POST", w+"/runner/runs/"+c.Claim.Run.ID+"/accept", M{"id": id.New(), "claim_id": c.Claim.Run.ClaimID, "program_session": id.New()}, 200, nil)
		mine := s.computers(t, s.owner, "")
		s.call(t, s.owner, "", "DELETE", w+"/runners/"+mine["Computer 0123"].ID, nil, 200, nil)
		var detail struct {
			Runs []struct{ State, Reason string }
		}
		s.call(t, s.owner, "", "GET", w+"/tasks/"+key+"?raw=1", nil, 200, &detail)
		if detail.Runs[0].State != "failed" || detail.Runs[0].Reason != "interrupted" {
			t.Fatalf("the run of a removed computer: %+v", detail.Runs[0])
		}
		s.call(t, nil, c.Claim.Token, "GET", w+"/me", nil, 401, nil)
	})
}

// TestAContinuationWhoseFolderGoesStartsAfresh: a run that was to go on
// in a session made in a folder its computer then removes starts afresh,
// on another computer, with what it was asked.
func TestAContinuationWhoseFolderGoesStartsAfresh(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		laptop := s.readyComputer(t, s.owner, "0123456789abcdef", "SVA")
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@artist"})
		c := s.claimRun(t, laptop, 0)
		s.call(t, nil, laptop, "POST", w+"/runner/runs/"+c.Claim.Run.ID+"/accept", M{"id": id.New(), "claim_id": c.Claim.Run.ClaimID, "program_session": id.New()}, 200, nil)
		s.call(t, nil, laptop, "POST", w+"/runner/runs/"+c.Claim.Run.ID+"/end", M{"id": id.New(), "claim_id": c.Claim.Run.ClaimID, "state": "failed", "reason": "usage_limit"}, 200, nil)
		desk := s.readyComputer(t, s.owner, "fedcba9876543210", "SVA")
		if got := s.claimRun(t, desk, 0); got != nil {
			t.Fatalf("another computer took a continuation whose session it does not have: %+v", got.Claim.Run)
		}
		s.call(t, nil, laptop, "DELETE", w+"/runner/folders/SVA", nil, 200, nil)
		fresh := s.claimRun(t, desk, 0)
		if fresh == nil || fresh.Claim.ContinuesRun != "" || len(fresh.Claim.Items) != 1 {
			t.Fatalf("a continuation whose folder was removed: %s", fresh.seen())
		}
	})
}

// TestAComputerIsToldItsWindowsAndWhyADoneIsNotTaken: a claim gives its
// lease and its time to start as durations, and a renewal its lease, so a
// computer counts from its own request; a done sent after a stop is
// refused 409 stop_requested, and the computer ends it stopped.
func TestAComputerIsToldItsWindowsAndWhyADoneIsNotTaken(t *testing.T) {
	t.Parallel()
	s := newSite(t, testdb.SQLite(t))
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
	laptop := s.readyComputer(t, s.owner, "5555555555555555", "SVA")
	s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@artist"})
	var claimed struct {
		Claim struct {
			Run struct {
				ID       string
				ClaimID  string `json:"claim_id"`
				LeaseMS  int64  `json:"lease_ms"`
				AcceptMS int64  `json:"accept_ms"`
			}
		}
	}
	s.call(t, nil, laptop, "POST", w+"/runner/claim", nil, 200, &claimed)
	run := claimed.Claim.Run
	if run.LeaseMS != 45_000 || run.AcceptMS != 600_000 {
		t.Fatalf("the claim's lease and time to start: %d, %d", run.LeaseMS, run.AcceptMS)
	}
	var renewed struct {
		ClaimedUntil int64 `json:"claimed_until"`
		LeaseMS      int64 `json:"lease_ms"`
	}
	runs := w + "/runner/runs/" + run.ID
	s.call(t, nil, laptop, "POST", runs+"/renew", M{"claim_id": run.ClaimID}, 200, &renewed)
	if renewed.LeaseMS != 45_000 || renewed.ClaimedUntil == 0 {
		t.Fatalf("the renewal: %+v", renewed)
	}
	s.call(t, nil, laptop, "POST", runs+"/accept", M{"id": id.New(), "claim_id": run.ClaimID, "program_session": id.New()}, 200, nil)
	s.change(t, s.owner, "", "run.stop", M{"id": run.ID})
	var refused struct{ Error struct{ Code, Reason string } }
	s.call(t, nil, laptop, "POST", runs+"/end", M{"id": id.New(), "claim_id": run.ClaimID, "state": "done", "final": "Drawn."}, 409, &refused)
	if refused.Error.Reason != "stop_requested" {
		t.Fatalf("a done after a stop: %+v", refused)
	}
	s.call(t, nil, laptop, "POST", runs+"/end", M{"id": id.New(), "claim_id": run.ClaimID, "state": "stopped"}, 200, nil)
}

// TestAReaderWhoMayNotWriteIsToldTheirWordsStartNothing: what addressing an
// agent would do is said by what the caller may do: with a run of the
// agent open on the task, the owner hears queued; the owner's read-only
// token, and a member who may only read, hear that their words give the
// agent no work.
func TestAReaderWhoMayNotWriteIsToldTheirWordsStartNothing(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@artist"})
		bea, beaID := s.invitedPerson(t)
		s.change(t, s.owner, "", "member.update", M{"id": beaID, "scope": M{"read_only": true}})
		var readOnly struct{ Token string }
		s.call(t, s.owner, "", "POST", w+"/tokens", M{"name": "reader", "read_only": true}, 201, &readOnly)

		outlook := func(hc *http.Client, token string) string {
			var o struct{ Outlook string }
			s.call(t, hc, token, "GET", w+"/tasks/SVA-1/run-outlook?agent=@artist", nil, 200, &o)
			return o.Outlook
		}
		if got := outlook(s.owner, ""); got != "queued" {
			t.Fatalf("the owner's outlook with the agent's run open: %q", got)
		}
		if got := outlook(nil, readOnly.Token); got != "no_longer_asked" {
			t.Errorf("the owner's read-only token's outlook: %q", got)
		}
		if got := outlook(bea, ""); got != "no_longer_asked" {
			t.Errorf("a read-only member's outlook: %q", got)
		}
	})
}
