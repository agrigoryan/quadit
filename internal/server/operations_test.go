package server_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAMergeIsHeldUntilItEnds: a chat's run asks a merge of the task it
// handed off, as quadit task merge does, and its call is held while the
// holder starts, steps and ends it; the answer says the outcome flat and
// as the operation, which its chat's person reads too. A member who is
// not a project admin may not remove the tree.
func TestAMergeIsHeldUntilItEnds(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		laptop := s.readyAgents(t, "SVA")
		laptop.worktrees(t, "SVA")
		project := s.projectID(t, st, "SVA")
		if _, err := st.Update(t.Context(), "project_sources", map[string]any{"merge_policy": core.MergeAuto}, store.Eq("project_id", project)); err != nil {
			t.Fatal(err)
		}
		s.change(t, s.owner, "", "chat.create", M{"project": "SVA", "agent": "@artist", "message": "Draw the boss, then merge it"})
		c := laptop.claim(t)
		if c == nil || c.Claim.Chat.Key == "" {
			t.Fatalf("the chat's claim: %+v", c)
		}
		laptop.accept(t, c)
		token := c.Claim.Token
		key := s.change(t, nil, token, "task.create", M{"project": "SVA", "title": "Draw the boss"})["key"].(string)
		s.change(t, s.owner, "", "task.update", M{"id": key, "status": "Done"})

		ws := siteWorkspaceID(t, st)
		var task core.Task
		var src core.ProjectSource
		if err := st.In(ws).Get(t.Context(), &task, store.Eq("key", key)); err != nil {
			t.Fatal(err)
		}
		if err := st.In(ws).Get(t.Context(), &src, store.Eq("project_id", project), store.Null("retired_at")); err != nil {
			t.Fatal(err)
		}
		base, head := strings.Repeat("0", 40), strings.Repeat("1", 40)
		now := time.Now().UnixMilli()
		tree := core.Worktree{ID: id.New(), WorkspaceID: ws, ProjectID: project, SourceID: src.ID, SourceRev: src.Rev, Binding: src.CheckedBinding,
			TaskID: task.ID, Generation: 1, Slot: 1, AgentID: task.CreatedBy, Branch: "quadit/" + key + "-boss", Base: "main", BaseOID: base, Setup: "none",
			Disk: core.DiskMade, RunHead: head, RunHeadAt: now, SeenAt: now, CreatedAt: now, OpenedAt: now, UpdatedSeq: 1}
		if err := st.In(ws).Insert(t.Context(), tree); err != nil {
			t.Fatal(err)
		}

		// The holder, meanwhile: the merge, once queued, runs to its end.
		r := laptop.runner(t)
		ran := make(chan error, 1)
		go func() {
			deadline := time.Now().Add(20 * time.Second)
			for time.Now().Before(deadline) {
				work, err := r.Pending(r.fence)
				if err != nil {
					ran <- err
					return
				}
				for _, q := range work.Operations {
					steps := []func() error{
						func() error {
							return r.Start(r.fence, seam.OpStart{ID: q.ID, Kind: q.Kind, Tree: q.Tree, Version: q.Version})
						},
						func() error {
							return r.Step(r.fence, q.ID, seam.StepNone, seam.StepChecked, seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: base, Head: head}})
						},
						func() error { return r.Step(r.fence, q.ID, seam.StepChecked, seam.StepMergingBefore, seam.StepFacts{}) },
						func() error {
							return r.Step(r.fence, q.ID, seam.StepMergingBefore, seam.StepMerged, seam.StepFacts{Merged: &seam.MergeResult{OID: strings.Repeat("2", 40),
								Parents: []string{base, head}}})
						},
						func() error {
							return r.Finish(r.fence, q.ID, seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed})
						},
					}
					for _, step := range steps {
						if err := step(); err != nil {
							ran <- err
							return
						}
					}
					ran <- nil
					return
				}
				time.Sleep(50 * time.Millisecond)
			}
			ran <- nil
		}()

		status, body := s.post(t, token, w+"/tasks/"+key+"/merge", M{"request_id": id.New(), "intent": "merge"})
		if err := <-ran; err != nil {
			t.Fatalf("the holder: %v", err)
		}
		var answer struct {
			Op, State, Outcome string
			Operation          struct {
				ID, State, Outcome string
				AskedBy            *string `json:"asked_by"`
				Result             json.RawMessage
			}
		}
		if err := json.Unmarshal([]byte(body), &answer); status != 200 || err != nil {
			t.Fatalf("the merge's answer: %d %s", status, body)
		}
		if answer.State != core.OpDone || answer.Outcome != seam.MergedNotPushed || answer.Operation.ID != answer.Op ||
			answer.Operation.State != core.OpDone || answer.Operation.AskedBy == nil || !strings.Contains(string(answer.Operation.Result), strings.Repeat("2", 40)) {
			t.Fatalf("the merge's answer: %s", body)
		}
		var read struct {
			Operation struct {
				ID, Outcome  string
				ChatThreadID *string `json:"chat_thread_id"`
			}
		}
		s.call(t, s.owner, "", "GET", w+"/operations/"+answer.Op, nil, 200, &read)
		if read.Operation.Outcome != seam.MergedNotPushed || read.Operation.ChatThreadID == nil {
			t.Fatalf("the operation as its chat's person reads it: %+v", read)
		}
		var merged core.Worktree
		if err := st.In(ws).Get(t.Context(), &merged, store.Eq("id", tree.ID)); err != nil || merged.EndState != core.TreeMerged {
			t.Fatalf("the tree after the merge: %+v %v", merged, err)
		}
		// A merge asked again is in already.
		if status, body := s.post(t, token, w+"/tasks/"+key+"/merge", M{"request_id": id.New(), "ask": false}); status != 200 ||
			!strings.Contains(body, seam.AlreadyIn) {
			t.Fatalf("a merge again: %d %s", status, body)
		}
	})
}
