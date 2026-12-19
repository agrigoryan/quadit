package server_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// The OIDs of a merge's scene: the base, the task's head, the merge.
var (
	mergeBase = strings.Repeat("0", 40)
	mergeHead = strings.Repeat("1", 40)
	mergeOID  = strings.Repeat("2", 40)
	previewT1 = strings.Repeat("3", 40)
)

// heldMerge is a merge's answer: the operation, as the pages read it.
type heldMerge struct {
	Operation struct {
		ID, State, Outcome string
		AskedBy            *string `json:"asked_by"`
		ChatThreadID       *string `json:"chat_thread_id"`
		Diagnostics        *string
		Result             json.RawMessage
	}
}

// madeTree is task key's worktree in project's source, made, a run's head
// on it.
func madeTree(t *testing.T, st store.Store, project, key string) core.Worktree {
	t.Helper()
	ws := siteWorkspaceID(t, st)
	var task core.Task
	var src core.ProjectSource
	if err := st.In(ws).Get(t.Context(), &task, store.Eq("key", key)); err != nil {
		t.Fatal(err)
	}
	if err := st.In(ws).Get(t.Context(), &src, store.Eq("project_id", project), store.Null("retired_at")); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	tree := core.Worktree{ID: id.New(), WorkspaceID: ws, ProjectID: project, SourceID: src.ID, SourceRev: src.Rev, Binding: src.CheckedBinding,
		TaskID: task.ID, Generation: 1, Slot: 1, AgentID: task.CreatedBy, Branch: "quadit/" + key + "-boss", Base: "main", BaseOID: mergeBase, Setup: "none", Isolation: core.IsolationHost,
		Disk: core.DiskMade, RunHead: mergeHead, RunHeadAt: now, SeenAt: now, CreatedAt: now, OpenedAt: now, UpdatedSeq: 1}
	if err := st.In(ws).Insert(t.Context(), tree); err != nil {
		t.Fatal(err)
	}
	return tree
}

// holdMerges plays the holder: the first merge queued runs to its end,
// merged and not pushed, its words the diagnostics.
func holdMerges(r *runner) <-chan error {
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
						return r.Step(r.fence, q.ID, seam.StepNone, seam.StepChecked, seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: mergeBase, Head: mergeHead, PreviewTree: previewT1}})
					},
					func() error { return r.Step(r.fence, q.ID, seam.StepChecked, seam.StepMergingBefore, seam.StepFacts{}) },
					func() error {
						return r.Step(r.fence, q.ID, seam.StepMergingBefore, seam.StepMerged, seam.StepFacts{Merged: &seam.MergeResult{OID: mergeOID, Tree: previewT1,
							Parents: []string{mergeBase, mergeHead}}})
					},
					func() error {
						return r.Finish(r.fence, q.ID, seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: core.NotPushedNever, Words: "merged at the base's tip"})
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
	return ran
}

// TestAMergeIsHeldUntilItEnds: a chat's run asks a merge of the task it
// handed off, as quadit task merge does, and its call is held while the
// holder starts, steps and ends it; the answer is the operation, which
// its chat's person reads too, its origin with it.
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
		tree := madeTree(t, st, project, key)

		ran := holdMerges(laptop.runner(t))
		status, body := s.post(t, token, w+"/tasks/"+key+"/merge", M{"request_id": id.New(), "intent": "merge"})
		if err := <-ran; err != nil {
			t.Fatalf("the holder: %v", err)
		}
		var answer heldMerge
		if err := json.Unmarshal([]byte(body), &answer); status != 200 || err != nil {
			t.Fatalf("the merge's answer: %d %s", status, body)
		}
		op := answer.Operation
		if op.State != core.OpDone || op.Outcome != seam.MergedNotPushed || op.AskedBy == nil || !strings.Contains(string(op.Result), mergeOID) ||
			op.Diagnostics == nil || *op.Diagnostics != "merged at the base's tip" {
			t.Fatalf("the merge's answer: %s", body)
		}
		var read heldMerge
		s.call(t, s.owner, "", "GET", w+"/operations/"+op.ID, nil, 200, &read)
		if read.Operation.Outcome != seam.MergedNotPushed || read.Operation.ChatThreadID == nil {
			t.Fatalf("the operation as its chat's person reads it: %+v", read)
		}
		var merged core.Worktree
		if err := st.In(siteWorkspaceID(t, st)).Get(t.Context(), &merged, store.Eq("id", tree.ID)); err != nil || merged.EndState != core.TreeMerged {
			t.Fatalf("the tree after the merge: %+v %v", merged, err)
		}
		// A merge asked again is in already.
		if status, body := s.post(t, token, w+"/tasks/"+key+"/merge", M{"request_id": id.New(), "intent": "merge"}); status != 200 ||
			!strings.Contains(body, `"operation":null`) || !strings.Contains(body, seam.AlreadyIn) {
			t.Fatalf("a merge again: %d %s", status, body)
		}
		// The one body: ask is no field of it.
		if status, body := s.post(t, token, w+"/tasks/"+key+"/merge", M{"request_id": id.New(), "ask": true}); status != 400 {
			t.Fatalf("a body with no intent: %d %s", status, body)
		}
	})
}

// TestAHeldMergeEndsWhenTheAgentsMove (S26): a held merge still queued
// when the agents are run elsewhere (a rebind) is answered canceled,
// agents_moved: it ended with its binding, so no wait outlasts it.
func TestAHeldMergeEndsWhenTheAgentsMove(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		laptop := s.readyAgents(t, "SVA")
		laptop.worktrees(t, "SVA")
		project := s.projectID(t, st, "SVA")
		s.change(t, s.owner, "", "chat.create", M{"project": "SVA", "agent": "@artist", "message": "Draw the boss, then merge it"})
		c := laptop.claim(t)
		laptop.accept(t, c)
		token := c.Claim.Token
		key := s.change(t, nil, token, "task.create", M{"project": "SVA", "title": "Draw the boss"})["key"].(string)
		s.change(t, s.owner, "", "task.update", M{"id": key, "status": "Done"})
		madeTree(t, st, project, key)

		moved := make(chan error, 1)
		go func() {
			deadline := time.Now().Add(20 * time.Second)
			for time.Now().Before(deadline) {
				n, err := st.In(siteWorkspaceID(t, st)).Count(t.Context(), "operations")
				if err != nil || n > 0 {
					if err == nil {
						err = st.Atomic(t.Context(), func(db store.DB) error {
							hold, err := db.Install().HoldRead(t.Context(), false)
							if err == nil {
								_, _, err = db.Install().HoldRebind(t.Context(), hold.HostID, hold.Fence, id.New(), func() int64 { return time.Now().UnixMilli() })
							}
							return err
						})
					}
					moved <- err
					return
				}
				time.Sleep(50 * time.Millisecond)
			}
			moved <- errors.New("no merge was queued")
		}()
		status, body := s.post(t, token, w+"/tasks/"+key+"/merge", M{"request_id": id.New(), "intent": "merge"})
		if err := <-moved; err != nil {
			t.Fatal(err)
		}
		var answer heldMerge
		if err := json.Unmarshal([]byte(body), &answer); status != 200 || err != nil || answer.Operation.State != core.OpCanceled ||
			!strings.Contains(string(answer.Operation.Result), engine.ReasonAgentsMoved) {
			t.Fatalf("the held merge's answer: %d %s", status, body)
		}
	})
}

// TestAPersonMergesATasksWork (C19ah): a task its person assigned
// straight to an agent, handed off by no chat and not done, is merged by
// that person on the same held route, approving it themself though the
// project asks before a merge; they read its diagnostics, as the asker.
// A person never asks, and no run of the task may be open.
func TestAPersonMergesATasksWork(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		laptop := s.readyAgents(t, "SVA")
		laptop.worktrees(t, "SVA") // merge_policy ask
		project := s.projectID(t, st, "SVA")
		key := s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss"})["key"].(string)
		tree := madeTree(t, st, project, key)

		s.call(t, s.owner, "", "POST", w+"/tasks/"+key+"/merge", M{"request_id": id.New(), "intent": "ask"}, 400, nil)
		// A run of the task open keeps it.
		s.change(t, s.owner, "", "task.update", M{"id": key, "assignee": "@artist"})
		s.call(t, s.owner, "", "POST", w+"/tasks/"+key+"/merge", M{"request_id": id.New(), "intent": "merge"}, 409, nil)
		var runs []core.Run
		if err := st.In(siteWorkspaceID(t, st)).List(t.Context(), &runs, store.Q{}); err != nil || len(runs) != 1 {
			t.Fatalf("the task's run: %v %v", runs, err)
		}
		s.change(t, s.owner, "", "run.stop", M{"id": runs[0].ID})

		ran := holdMerges(laptop.runner(t))
		var answer heldMerge
		s.call(t, s.owner, "", "POST", w+"/tasks/"+key+"/merge", M{"request_id": id.New(), "intent": "merge"}, 200, &answer)
		if err := <-ran; err != nil {
			t.Fatalf("the holder: %v", err)
		}
		op := answer.Operation
		if op.State != core.OpDone || op.Outcome != seam.MergedNotPushed || op.AskedBy == nil || op.ChatThreadID != nil ||
			op.Diagnostics == nil || *op.Diagnostics != "merged at the base's tip" {
			t.Fatalf("the person's merge: %+v", answer)
		}
		var merged core.Worktree
		if err := st.In(siteWorkspaceID(t, st)).Get(t.Context(), &merged, store.Eq("id", tree.ID)); err != nil || merged.EndState != core.TreeMerged {
			t.Fatalf("the tree after the person's merge: %+v %v", merged, err)
		}
	})
}

// TestARemovalsInventoryIsItsAdminsAlone: a removal that finds work at
// risk ends needs_confirmation; the project's admin who asked it reads
// its own inventory at the top, its facts in the runner's names and no
// host identity, and the steps' facts; another reader of the task reads
// neither.
func TestARemovalsInventoryIsItsAdminsAlone(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		laptop := s.readyAgents(t, "SVA")
		laptop.worktrees(t, "SVA")
		project := s.projectID(t, st, "SVA")
		key := s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss"})["key"].(string)
		tree := madeTree(t, st, project, key)
		bea, beaID := s.invitedPerson(t)

		r := laptop.runner(t)
		invID := id.New()
		ran := make(chan error, 1)
		go func() {
			for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
				work, err := r.Pending(r.fence)
				if err != nil || len(work.Operations) == 0 {
					if err != nil {
						ran <- err
						return
					}
					continue
				}
				q := work.Operations[0]
				err = r.Start(r.fence, seam.OpStart{ID: q.ID, Kind: q.Kind, Tree: q.Tree, Version: q.Version})
				if err == nil {
					err = r.Step(r.fence, q.ID, seam.StepNone, seam.StepInspected, seam.StepFacts{Inventory: &seam.InventoryRecord{ID: invID,
						Mode: "tree", Digest: strings.Repeat("d", 64), FolderID: "dev:ino-folder", AdminID: "dev:ino-admin", Branch: tree.Branch,
						OID: mergeHead, AtRisk: true, Facts: []byte(`{"at_risk":["` + mergeHead + `"],"untracked":[{"path":"notes.txt"}]}`)}})
				}
				if err == nil {
					err = r.Finish(r.fence, q.ID, seam.Outcome{State: seam.OpFailed, Reason: seam.ReasonNeedsConfirmation, Inventory: invID})
				}
				ran <- err
				return
			}
			ran <- nil
		}()
		var asked struct {
			Operation struct {
				ID        string
				Outcome   string
				Inventory *struct {
					ID, Mode, Digest string
					At               int64
					Facts            map[string]any
				}
				Steps []struct {
					Step string
					Data json.RawMessage
				}
			}
		}
		s.call(t, s.owner, "", "POST", w+"/worktrees/"+tree.ID+"/remove", M{"request_id": id.New()}, 200, &asked)
		if err := <-ran; err != nil {
			t.Fatalf("the holder: %v", err)
		}
		var read struct{ Operation map[string]any }
		s.call(t, s.owner, "", "GET", w+"/operations/"+asked.Operation.ID, nil, 200, &asked)
		op := asked.Operation
		if op.Outcome != seam.ReasonNeedsConfirmation || op.Inventory == nil || op.Inventory.Mode != "tree" || op.Inventory.At == 0 ||
			op.Inventory.Facts["at_risk"] == nil || op.Inventory.Facts["folder_id"] != nil || len(op.Steps) != 1 || len(op.Steps[0].Data) == 0 {
			t.Fatalf("the removal as its asker reads it: %+v", op)
		}
		s.call(t, bea, "", "GET", w+"/operations/"+op.ID, nil, 200, &read)
		if _, there := read.Operation["inventory"]; there || read.Operation["steps"] != nil || read.Operation["inventory_id"] != nil {
			t.Fatalf("the removal as another reader reads it: %v", read.Operation)
		}
		// Its asker no longer an admin reads it as any other reader (A5).
		if _, err := st.In(siteWorkspaceID(t, st)).Update(t.Context(), "operations", map[string]any{"asked_by": beaID}, store.Eq("id", op.ID)); err != nil {
			t.Fatal(err)
		}
		read.Operation = nil
		s.call(t, bea, "", "GET", w+"/operations/"+op.ID, nil, 200, &read)
		if _, there := read.Operation["inventory"]; there || read.Operation["steps"] != nil || read.Operation["diagnostics"] != nil {
			t.Fatalf("the removal as its asker, a member, reads it: %v", read.Operation)
		}
	})
}
