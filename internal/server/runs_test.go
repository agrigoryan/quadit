package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// claimAnswer is a grant the agents were given (seam.Grant), as the tests
// read it, and the claim it is under.
type claimAnswer struct {
	ref   seam.ClaimRef
	Claim *struct {
		Run struct {
			ID      string
			Attempt int
			ClaimID string
		}
		NextOrdinal int64
		Token       string
		Agent       seam.GrantAgent
		Task, Chat  claimOwner
		Folder      string
		Place       struct {
			Mode, Branch, Base string
			Siblings           []wire.Sibling
		}
		AskedBy      string
		Session      seam.GrantSession
		Interrupted  bool
		ContinuesRun string
		Items        []wire.Item
	}
}

// answerOf is grant g as the tests read it.
func answerOf(g *seam.Grant) *claimAnswer {
	c := &claimAnswer{ref: g.Ref}
	c.Claim = &struct {
		Run struct {
			ID      string
			Attempt int
			ClaimID string
		}
		NextOrdinal int64
		Token       string
		Agent       seam.GrantAgent
		Task, Chat  claimOwner
		Folder      string
		Place       struct {
			Mode, Branch, Base string
			Siblings           []wire.Sibling
		}
		AskedBy      string
		Session      seam.GrantSession
		Interrupted  bool
		ContinuesRun string
		Items        []wire.Item
	}{}
	k := c.Claim
	k.Run.ID, k.Run.Attempt, k.Run.ClaimID = g.Ref.Run, g.Attempt, g.Ref.ClaimID
	k.NextOrdinal, k.Token, k.Agent = int64(g.NextOrdinal), g.Token, g.Agent
	k.Task, k.Chat = ownerOf(g.Task), ownerOf(g.Chat)
	if len(g.Sources) > 0 {
		// A chat works in a worktree source's main checkout.
		k.Folder, k.Place.Mode = g.Sources[0].Path, g.Sources[0].Mode
		if g.Chat != (wire.ClaimOwner{}) && k.Place.Mode == core.FolderWorktree {
			k.Place.Mode = core.PlaceMain
		}
	}
	if g.Tree != nil {
		k.Place.Branch, k.Place.Base = g.Tree.Branch, g.Tree.Base
	}
	k.Place.Siblings = g.Siblings
	k.AskedBy, k.Session, k.Interrupted, k.ContinuesRun, k.Items = g.AskedBy, g.Session, g.Interrupted, g.ContinuesRun, g.Items
	return c
}

// claimOwner is the task or the chat a claim's run works on.
type claimOwner struct {
	ID, Key, Title, Project string
	ProjectID               string
}

func ownerOf(o wire.ClaimOwner) claimOwner {
	return claimOwner{ID: o.ID, Key: o.Key, Title: o.Title, Project: o.ProjectKey, ProjectID: o.ProjectID}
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

// TestARunShowsOnItsTaskAsItGoes: a person assigns a task to an agent; the
// install's agents claim the run, say the program took the prompt and end
// it with the program's last message, which is the agent's reply on the
// task. The task's page shows the run as it goes, why it waits while the
// agents cannot take it, and what addressing the agent would do now. The
// run's token works as the agent while the run is under way, and not
// after.
func TestARunShowsOnItsTaskAsItGoes(t *testing.T) {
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
		if o := outlook(); o["outlook"] != "no_source" {
			t.Fatalf("the outlook with no source: %v", o)
		}
		s.change(t, s.owner, "", "task.update", M{"id": key, "assignee": "@artist"})
		var detail struct {
			Runs []struct {
				ID, State, Reason, Summary string
				AskedBy                    string `json:"asked_by"`
			}
			WaitsFor map[string]struct{ Reason string } `json:"waits_for"`
		}
		s.call(t, s.owner, "", "GET", w+"/tasks/"+key+"?raw=1", nil, 200, &detail)
		if len(detail.Runs) != 1 || detail.Runs[0].State != "requested" || detail.WaitsFor[detail.Runs[0].ID].Reason != "no_source" {
			t.Fatalf("the queued run: %+v", detail)
		}
		if o := outlook(); o["outlook"] != "queued" {
			t.Fatalf("the outlook with a run open: %v", o)
		}

		laptop := s.readyAgents(t, "SVA")
		c := laptop.claim(t)
		if c == nil || c.Claim.Agent.Instructions != "Draw in ink." || c.Claim.Task.Key != key || c.Claim.Folder != "/src/SVA" || c.Claim.AskedBy != "@aram" ||
			len(c.Claim.Items) != 1 || c.Claim.Items[0].Type != "assigned" || c.Claim.Token == "" || c.Claim.Session.Resume {
			t.Fatalf("the claim: %s", c.seen())
		}
		if c.Claim.Task.Project != "SVA" || c.Claim.Task.ProjectID != s.projectID(t, st, "SVA") {
			t.Fatalf("the claim's project: %q, %q", c.Claim.Task.Project, c.Claim.Task.ProjectID)
		}
		run := c.Claim.Run.ID
		laptop.accept(t, c)
		// The run's token works as the agent while the run is under way.
		s.change(t, nil, c.Claim.Token, "message.create", M{"task": key, "body": "Inking now."})
		laptop.end(t, c, engine.RunEnd{State: core.RunDone, Final: "The boss is drawn."})
		s.call(t, nil, c.Claim.Token, "GET", w+"/me", nil, 401, nil)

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
		if o := outlook(); o["outlook"] != "starts" || o["mode"] != "in_place" {
			t.Fatalf("the outlook with the agents free: %v", o)
		}
	})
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
