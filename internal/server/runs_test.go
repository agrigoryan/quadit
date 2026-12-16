package server_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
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
		Task         struct{ Key, Title, Project string }
		Folder       string
		AskedBy      string `json:"asked_by"`
		Conversation struct {
			NativeSession string `json:"native_session"`
			Generation    int
			Resume        bool
		}
		Interrupted  bool
		ContinuesRun string `json:"continues_run"`
		Items        []struct{ ID, Type, Author, Text, Decision string }
	}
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
// program took the prompt, adds a step and ends it with the program's last
// message, which is the agent's reply on the task. The task's page shows
// the run as it goes, why it waits while no computer takes it, and what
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
			t.Fatalf("a computer with no folder claimed: %+v", c)
		}
		s.call(t, s.owner, "", "GET", w+"/tasks/"+key+"?raw=1", nil, 200, &detail)
		if why := detail.WaitsFor[detail.Runs[0].ID]; why.Reason != "no_folder" || why.Computer != "Computer 1111" {
			t.Fatalf("why the run waits: %+v", why)
		}
		laptop := s.readyComputer(t, s.owner, "0123456789abcdef", "SVA")
		c := s.claimRun(t, laptop, 0)
		if c == nil || c.Claim.Agent.Instructions != "Draw in ink." || c.Claim.Task.Key != key || c.Claim.Folder != "~/sva" || c.Claim.AskedBy != "@aram" ||
			len(c.Claim.Items) != 1 || c.Claim.Items[0].Type != "assigned" || c.Claim.Token == "" || c.Claim.Conversation.Resume {
			t.Fatalf("the claim: %+v", c)
		}
		run, claim := c.Claim.Run.ID, c.Claim.Run.ClaimID
		runs := w + "/runner/runs/" + run
		var renewed struct {
			ClaimedUntil int64 `json:"claimed_until"`
		}
		s.call(t, nil, laptop, "POST", runs+"/renew", M{"claim_id": claim}, 200, &renewed)
		if renewed.ClaimedUntil < time.Now().UnixMilli() {
			t.Fatalf("renewed until %d", renewed.ClaimedUntil)
		}
		s.call(t, nil, laptop, "POST", runs+"/accept", M{"id": id.New(), "claim_id": claim, "program_session": id.New()}, 200, nil)
		s.call(t, nil, laptop, "POST", runs+"/steps", M{"id": id.New(), "claim_id": claim, "steps": []M{{"tool": "Bash", "text": "go test"}}}, 200, nil)
		// The run's token works as the agent while the run is under way.
		s.change(t, nil, c.Claim.Token, "comment.create", M{"task": key, "body": "Inking now."})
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
			}
			Runs []struct{ State, Summary string }
		}
		s.call(t, s.owner, "", "GET", w+"/tasks/"+key+"?raw=1", nil, 200, &after)
		last := after.Comments[len(after.Comments)-1]
		if last.Body != "The boss is drawn." || last.RunID != run || after.Runs[0].State != "done" || after.Runs[0].Summary != "The boss is drawn." {
			t.Fatalf("after the run: %+v", after)
		}
		if o := outlook(); o["outlook"] != "starts" || o["computer"] != "Computer 0123" {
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
		t.Fatalf("a claim with nothing to take: %+v after %s", c, time.Since(start))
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

// runTokenTags are the groups of routes a run's token opens, as the
// server's description of its routes names them.
var runTokenTags = []string{"describe", "docs", "files", "find", "follow", "mcp", "orient", "oversight", "secrets", "sync", "write"}

// TestARunTokenOpensOnlyAnAgentsRoutes walks every route the server
// answers with a run's token. Outside the groups an agent works in each
// answers with the run token's own refusal, but the few open to anyone;
// inside them, none refuses it as a run's (what the agent itself may not
// do is refused as for the agent). A route added later is closed to it
// unless its group is an agent's.
func TestARunTokenOpensOnlyAnAgentsRoutes(t *testing.T) {
	t.Parallel()
	st := testdb.SQLite(t)
	s := newSite(t, st)
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
	laptop := s.readyComputer(t, s.owner, "0123456789abcdef", "SVA")
	s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@artist"})
	c := s.claimRun(t, laptop, 0)
	token := c.Claim.Token
	var spec struct {
		Paths map[string]map[string]struct{ Tags []string }
	}
	s.call(t, nil, "", "GET", "/api/v1/openapi.json", nil, 200, &spec)
	confined := func(status int, body string) bool {
		var refusal struct {
			Error struct{ Code, Message string }
		}
		_ = json.Unmarshal([]byte(body), &refusal)
		return status == 403 && refusal.Error.Code == "forbidden" && refusal.Error.Message == "a run's token works only on the routes an agent works on"
	}
	walked, opened := 0, 0
	for _, path := range slices.Sorted(maps.Keys(spec.Paths)) {
		for method, op := range spec.Paths[path] {
			method = strings.ToUpper(method)
			route := method + " " + path
			walked++
			address := pathPart.ReplaceAllString(strings.ReplaceAll(path, "{workspace}", "games"), "x")
			if route == "GET /api/v1/w/{workspace}/events/stream" {
				continue // an agent's, and open: the stream stays open, so it never answers whole
			}
			status, body := s.send(t, nil, token, method, address)
			if status == 0 {
				t.Errorf("%s did not answer: %s", route, body)
				continue
			}
			agents := slices.ContainsFunc(op.Tags, func(tag string) bool { return slices.Contains(runTokenTags, tag) })
			switch {
			case agents:
				opened++
				if confined(status, body) {
					t.Errorf("%s, an agent's route, refuses a run's token: %.200s", route, body)
				}
			case openToAnyone[route] != "":
			default:
				if !confined(status, body) {
					t.Errorf("%s does not refuse a run's token as one: %d %.200s", route, status, body)
				}
			}
		}
	}
	if walked < 120 || opened < 50 {
		t.Fatalf("walked %d routes, %d of them an agent's", walked, opened)
	}
	// The run's token still works: the walk changed nothing of the run.
	s.call(t, nil, token, "GET", w+"/me", nil, 200, nil)
}
