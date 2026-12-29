package server_test

import (
	"slices"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAQueuedCommentSaysWhoItWaitsFor: the task's rows say, of each
// comment, the agents it waits for until a run takes it: a comment sent
// while the agent works waits for it, one the run took does not, one that
// mentions no agent waits for none. They say too which runs the reader may
// ask again.
func TestAQueuedCommentSaysWhoItWaitsFor(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Inker", "handle": "inker"})
		key := s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@artist"})["key"].(string)
		laptop := s.readyAgents(t, "SVA")
		c := laptop.claim(t)
		laptop.accept(t, c)

		waiting := s.change(t, s.owner, "", "message.create", M{"task": key, "body": "And red."})["ref"].(string)
		both := s.change(t, s.owner, "", "message.create", M{"task": key, "body": "@artist @inker together"})["ref"].(string)
		queued := func() map[string][]string {
			t.Helper()
			var rows struct {
				Comments []struct {
					ID   string
					Asks []struct{ Agent, State string }
				} `json:"messages"`
			}
			s.call(t, s.owner, "", "GET", w+"/tasks/"+key+"?raw=1", nil, 200, &rows)
			out := map[string][]string{}
			for _, cm := range rows.Comments {
				for _, a := range cm.Asks {
					if a.State != engine.AskWaiting {
						t.Errorf("%s: %s", a.Agent, a.State)
					}
					out[cm.ID] = append(out[cm.ID], a.Agent)
				}
			}
			return out
		}
		got := queued()
		slices.Sort(got[both])
		if len(got) != 2 || !slices.Equal(got[waiting], []string{"@artist"}) || !slices.Equal(got[both], []string{"@artist", "@inker"}) {
			t.Fatalf("queued while the agent works: %v", got)
		}

		// The run ends. The inker's run, asked first, is claimed and takes
		// the comment that waited for it; then the artist's next.
		laptop.endWith(t, c, M{"state": "done", "final": "Drawn."})
		inker := laptop.claim(t)
		if inker == nil || inker.Claim.Agent.Handle != "@inker" {
			t.Fatalf("the inker's run: %s", inker.seen())
		}
		if got := queued(); len(got) != 2 || !slices.Equal(got[both], []string{"@artist"}) {
			t.Fatalf("queued once the inker's run took its own: %v", got)
		}
		laptop.end(t, inker, engine.RunEnd{State: core.RunFailed, Reason: core.RunStartFailed})
		if next := laptop.claim(t); next == nil || next.Claim.Agent.Handle != "@artist" || len(next.Claim.Items) != 2 {
			t.Fatalf("the artist's next run: %s", next.seen())
		}
		// The inker's run failed before its program took the prompt: what
		// it was handed waits for the inker again.
		if got := queued(); len(got) != 1 || !slices.Equal(got[both], []string{"@inker"}) {
			t.Fatalf("queued once the runs took them and the inker's failed unstarted: %v", got)
		}

		// The inker's run that did not start is the one the owner may ask
		// again; the artist's, open, is not.
		var rows struct {
			Retryable []string `json:"retryable"`
		}
		s.call(t, s.owner, "", "GET", w+"/tasks/"+key+"?raw=1", nil, 200, &rows)
		if !slices.Equal(rows.Retryable, []string{inker.Claim.Run.ID}) {
			t.Fatalf("the runs to retry: %v, want the inker's %s", rows.Retryable, inker.Claim.Run.ID)
		}
		// With a credential that may only read, nothing is offered.
		reader, _ := s.madeToken(t, M{"name": "reads", "read_only": true})
		s.call(t, nil, reader, "GET", w+"/tasks/"+key+"?raw=1", nil, 200, &rows)
		if rows.Retryable == nil || len(rows.Retryable) != 0 {
			t.Fatalf("the runs a read-only credential may retry: %v", rows.Retryable)
		}
		s.change(t, s.owner, "", "run.retry", M{"id": inker.Claim.Run.ID})
		// Carried by the retry, which no computer took yet: still queued.
		if got := queued(); len(got) != 1 || !slices.Equal(got[both], []string{"@inker"}) {
			t.Fatalf("queued while the retry waits: %v", got)
		}
		s.call(t, s.owner, "", "GET", w+"/tasks/"+key+"?raw=1", nil, 200, &rows)
		if rows.Retryable == nil || len(rows.Retryable) != 0 {
			t.Fatalf("the runs to retry once it is asked again: %v", rows.Retryable)
		}
	})
}
