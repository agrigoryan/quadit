package backup_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/backup"
	"github.com/agrigoryan/quadit/internal/blob"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// withRuns is a workspace whose task SVA-1 has a run that ended with a
// reply, and whose task SVA-2 has a run under way, its token live.
func withRuns(t *testing.T, st store.Store, files blob.Store) (core.Workspace, core.User, *engine.Engine) {
	t.Helper()
	ctx := context.Background()
	e := engine.New(st, nil)
	ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram@example.com", WorkspaceSlug: "games", WorkspaceName: "Games"})
	if err != nil {
		t.Fatal(err)
	}
	do := func(typ string, args any) {
		t.Helper()
		raw, _ := json.Marshal(args)
		if _, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: typ, Args: raw}); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
	}
	do("project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	do("agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
	now := time.Now().UnixMilli()
	testdb.Agents(t, st, ws.ID, "SVA")
	h, err := e.TakeHold(ctx, engine.HoldOptions{Host: id.New(), Quiet: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	r := e.Runner(ctx, h)
	claim := func() seam.ClaimRef {
		t.Helper()
		g, wait, err := r.Grant(seam.Fence(h.Fence()), id.New())
		if err != nil || g == nil {
			t.Fatalf("no claim: %v, %v", wait, err)
		}
		if err := errors.Join(r.Preparing(g.Ref), r.Launched(g.Ref)); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Accept(g.Ref, seam.Accepted{ID: id.New(), ProgramSession: id.New(), SessionGen: g.Session.Generation}); err != nil {
			t.Fatal(err)
		}
		// Each writes two items of its transcript, a subagent's at the
		// highest ordinals one may have (numbers a restore must not round),
		// and all a head holds.
		exit, added, removed := 0, 3, 1
		if err := r.Items(g.Ref, seam.ItemsWrite{Batch: id.New(), Items: []wire.RunItem{
			{Ordinal: 9_999_999, Kind: core.ItemSubagent, State: core.ItemOK, Tool: "Task", Title: "Look around", Body: "Found it.", StartedAt: now, EndedAt: now + 1},
			{Ordinal: 10_000_000, Parent: 9_999_999, Kind: core.ItemTool, State: core.ItemFailed, Tool: "Bash", Title: "ls", Body: "a\nb",
				Meta: &wire.Meta{Path: "main.go", Added: &added, Removed: &removed, Exit: &exit, Cut: true, MS: 1 << 40}},
		}, Usage: &wire.Usage{Model: "opus", InputTokens: 1<<53 - 1, OutputTokens: 10, CacheReadTokens: 11, CacheWriteTokens: 12,
			ContextTokens: 13, ContextWindow: 14, CostUSD: 0.1 + 0.2, Turns: 3}, Stage: core.StageWorking}); err != nil {
			t.Fatal(err)
		}
		return g.Ref
	}
	end := func(ref seam.ClaimRef, state string, final string) {
		t.Helper()
		if err := r.End(ref, seam.Ended{ID: id.New(), State: state, Final: final, SessionGen: ref.SessionGen}); err != nil {
			t.Fatal(err)
		}
		if err := r.Reaped(ref.Fence, ref.ClaimID); err != nil {
			t.Fatal(err)
		}
	}
	do("task.create", M{"project": "SVA", "title": "Explosion effect", "assignee": "@artist"})
	end(claim(), core.RunDone, "Exploded.")
	// The second was stopped, and said so.
	do("task.create", M{"project": "SVA", "title": "Rain", "assignee": "@artist"})
	stopped := claim()
	do("run.stop", M{"id": stopped.Run})
	end(stopped, core.RunStopped, "")
	do("task.create", M{"project": "SVA", "title": "Boss", "assignee": "@artist"})
	claim()
	return ws, owner, e
}

// TestARestoreBringsBackNoRunUnderWay: a full restore holds no run open and
// no run's token live, and brings back every run's transcript; one task
// brought back after its runs were purged keeps its reply as a comment,
// linked to no run, and the purge took the runs' transcripts with them.
// What waited on a run interrupted is settled with it, and a run in its
// busy backoff is brought back ended, its backoff with it (S12).
func TestARestoreBringsBackNoRunUnderWay(t *testing.T) {
	testdb.Each(t, func(t *testing.T, src store.Store) {
		ctx := context.Background()
		files, _ := blob.NewDisk(t.TempDir())
		ws, owner, e := withRuns(t, src, files)
		// Work waits behind the run under way.
		said, _ := json.Marshal(M{"task": "SVA-3", "body": "@artist and its colors"})
		if _, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: "message.create", Args: said}); err != nil {
			t.Fatal(err)
		}
		// The stopped run goes on from the first, as a continuation after
		// a usage limit does: its line is the first's.
		var ran []core.Run
		if err := src.In(ws.ID).List(ctx, &ran, store.Q{Order: "id"}); err != nil || len(ran) != 3 {
			t.Fatalf("%d runs, %v", len(ran), err)
		}
		if _, err := src.Update(ctx, "runs", M{"continues_run": ran[0].ID, "line": ran[0].ID}, store.Eq("id", ran[1].ID)); err != nil {
			t.Fatal(err)
		}
		// A run asked again after a busy lock waits its backoff (S12).
		boss, _ := json.Marshal(M{"project": "SVA", "title": "Boss's gate", "assignee": "@artist"})
		if _, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: "task.create", Args: boss}); err != nil {
			t.Fatal(err)
		}
		if n, err := src.Update(ctx, "runs", M{"not_before": time.Now().UnixMilli() + 5000, "busy_reason": core.WaitsSourceBusy},
			store.In("state", []string{core.RunRequested, core.RunClaimed}), store.Null("launched_at")); err != nil || n == 0 {
			t.Fatalf("a run in its backoff: %d %v", n, err)
		}
		// An agent at work gone quiet, and its person told.
		if n, err := src.Update(ctx, "runs", M{"quiet_since": 5}, store.In("state", core.OpenRunStates)); err != nil || n == 0 {
			t.Fatalf("a quiet run: %d %v", n, err)
		}
		if n, err := src.Update(ctx, "notifications", M{"type": core.NoteQuiet, "archived_at": nil}, store.NotNull("asked_by")); err != nil || n == 0 {
			t.Fatalf("told of it: %d %v", n, err)
		}
		// The host's own: a request to it, which no archive holds.
		if _, err := e.AskHost(ctx, owner.ID, core.RequestLeftovers, struct{}{}); err != nil {
			t.Fatal(err)
		}
		var archive bytes.Buffer
		if _, err := backup.Write(ctx, src, files, nil, "test", &archive); err != nil {
			t.Fatal(err)
		}

		testdb.Each(t, func(t *testing.T, dst store.Store) {
			// A first start made its agents' rows: the install is still
			// empty, and they give way to the archive's.
			if err := dst.Install().EnsureInstallRows(ctx, true, 1); err != nil {
				t.Fatal(err)
			}
			// Its host observed at once what it found: no program, no
			// sign-in, as a real first start does.
			for table, seq := range map[string]string{"programs": "seen_seq", "host_logins": "signed_seq"} {
				if n, err := dst.Update(ctx, table, M{"checked_at": 2, "obs_seq": 1, seq: 1}); err != nil || n == 0 {
					t.Fatalf("the first start's %s observed: %d, %v", table, n, err)
				}
			}
			if _, err := backup.Restore(ctx, dst, files, nil, bytes.NewReader(archive.Bytes())); err != nil {
				t.Fatal(err)
			}
			restoredAgents(t, dst)
			db := dst.In(ws.ID)
			if n, err := db.Count(ctx, "runs", store.In("state", core.OpenRunStates)); err != nil || n != 0 {
				t.Errorf("open runs after a full restore: %d (%v)", n, err)
			}
			if n, err := db.Count(ctx, "api_tokens", store.Eq("kind", core.TokenRun), store.Null("revoked_at")); err != nil || n != 0 {
				t.Errorf("live run tokens after a full restore: %d (%v)", n, err)
			}
			// What waited on the runs interrupted is settled with them, not
			// left pending for a later run to deliver.
			if n, err := db.Count(ctx, "notifications", store.Null("run_id"), store.NotNull("asked_by")); err != nil || n != 0 {
				t.Errorf("pending items after a full restore: %d (%v)", n, err)
			}
			for table, still := range map[string]store.Cond{"runs": store.NotNull("quiet_since"), "notifications": store.Null("archived_at")} {
				conds := []store.Cond{still}
				if table == "notifications" {
					conds = append(conds, store.Eq("type", core.NoteQuiet))
				}
				if n, err := db.Count(ctx, table, conds...); err != nil || n != 0 {
					t.Errorf("%s that say an agent is quiet after a full restore: %d (%v)", table, n, err)
				}
			}
			transcripts(t, db, 6, 3)
			sameTranscripts(t, src.In(ws.ID), db)
		})

		raw, _ := json.Marshal(M{"id": "SVA-1"})
		if _, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: "task.delete", Args: raw}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := e.PurgeTrash(ctx, -time.Hour); err != nil {
			t.Fatal(err)
		}
		transcripts(t, src.In(ws.ID), 4, 2)
		rid, err := backup.RestoreItem(ctx, e, files, bytes.NewReader(archive.Bytes()), backup.Item{Workspace: "games", Kind: "task", Ref: "SVA-1"})
		if err != nil {
			t.Fatal(err)
		}
		var task core.Task
		if err := src.In(ws.ID).Get(ctx, &task, store.Eq("id", rid)); err != nil {
			t.Fatal(err)
		}
		var cms []core.Message
		if err := src.In(ws.ID).List(ctx, &cms, store.Where(store.Eq("thread_id", task.ThreadID))); err != nil {
			t.Fatal(err)
		}
		if len(cms) != 1 || cms[0].RunID != "" {
			t.Fatalf("the reply of a run purged, brought back: %d comments, run %q", len(cms), cms[0].RunID)
		}
	})
}

// transcripts checks how many transcript items and heads a workspace has.
func transcripts(t *testing.T, db store.DB, items, heads int) {
	t.Helper()
	ctx := context.Background()
	gotItems, err := db.Count(ctx, "run_items")
	if err != nil {
		t.Fatal(err)
	}
	gotHeads, err := db.Count(ctx, "run_transcripts")
	if err != nil {
		t.Fatal(err)
	}
	if gotItems != items || gotHeads != heads {
		t.Errorf("transcripts: %d items and %d heads, want %d and %d", gotItems, gotHeads, items, heads)
	}
}

// sameTranscripts checks that what a restore brought back of the runs'
// transcripts is what was written: every item and head as it was, every
// run's line and the run it goes on from, and whether each run ended
// stopped said so.
func sameTranscripts(t *testing.T, src, dst store.DB) {
	t.Helper()
	ctx := context.Background()
	var items [2][]core.RunItem
	var heads [2][]core.RunTranscript
	var runs [2][]core.Run
	for i, db := range []store.DB{src, dst} {
		if err := db.List(ctx, &items[i], store.Q{Order: "run_id, ordinal"}); err != nil {
			t.Fatal(err)
		}
		if err := db.List(ctx, &heads[i], store.Q{Order: "run_id"}); err != nil {
			t.Fatal(err)
		}
		if err := db.List(ctx, &runs[i], store.Q{Where: []store.Cond{store.NotIn("state", core.OpenRunStates)}, Order: "id"}); err != nil {
			t.Fatal(err)
		}
	}
	var all [2][]core.Run
	for i, db := range []store.DB{src, dst} {
		if err := db.List(ctx, &all[i], store.Q{Order: "id"}); err != nil {
			t.Fatal(err)
		}
	}
	continued := 0
	for i, r := range all[0] {
		if got := all[1][i]; got.ID != r.ID || got.Line != r.Line || got.ContinuesRun != r.ContinuesRun || got.Line == "" {
			t.Errorf("run %s restored with line %q, going on from %q; want %q, %q", r.ID, got.Line, got.ContinuesRun, r.Line, r.ContinuesRun)
		}
		if r.Line != r.ID {
			continued++
		}
	}
	if continued == 0 {
		t.Error("no run goes on from another: the line is not tested")
	}
	if !reflect.DeepEqual(items[0], items[1]) {
		t.Errorf("items restored:\n%+v\nwant\n%+v", items[1], items[0])
	}
	if !reflect.DeepEqual(heads[0], heads[1]) {
		t.Errorf("heads restored:\n%+v\nwant\n%+v", heads[1], heads[0])
	}
	stopped := 0
	for i, r := range runs[0] {
		if r.State != core.RunStopped {
			continue
		}
		stopped++
		if got := runs[1][i]; got.ID != r.ID || !reflect.DeepEqual(got.StopConfirmed, r.StopConfirmed) {
			t.Errorf("the run stopped, restored: %+v, want %+v", got.StopConfirmed, r.StopConfirmed)
		}
	}
	if stopped == 0 {
		t.Error("no run ended stopped to compare")
	}
}

// TestARetryAheadOfItsRunComes: an archive gives a table's rows in
// batches as they lie; a retry, or a continuation, may be in a batch before
// the run it follows. Those keys are checked at the commit, so it comes.
func TestARetryAheadOfItsRunComes(t *testing.T) {
	testdb.Each(t, func(t *testing.T, src store.Store) {
		ctx := context.Background()
		files, _ := blob.NewDisk(t.TempDir())
		ws, _, _ := withRuns(t, src, files)
		db := src.In(ws.ID)
		var done core.Run
		if err := db.Get(ctx, &done, store.Eq("state", core.RunDone)); err != nil {
			t.Fatal(err)
		}
		like := func() core.Run {
			r := done
			r.ID, r.ClaimID, r.RetryOf, r.ContinuesRun = id.New(), "", "", ""
			return r
		}
		first, retry, cont := like(), like(), like()
		retry.RetryOf, cont.ContinuesRun = first.ID, first.ID
		// Stored, and so dumped, in this order: more runs between than a
		// batch of a restore holds.
		err := src.Write(ctx, ws.ID, func(tx store.Tx) error {
			rows := []any{retry, cont}
			for range 600 {
				rows = append(rows, like())
			}
			for _, r := range append(rows, first) {
				if err := tx.Insert(ctx, r); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		var archive bytes.Buffer
		if _, err := backup.Write(ctx, src, files, nil, "test", &archive); err != nil {
			t.Fatal(err)
		}
		testdb.Each(t, func(t *testing.T, dst store.Store) {
			if _, err := backup.Restore(ctx, dst, files, nil, bytes.NewReader(archive.Bytes())); err != nil {
				t.Fatal(err)
			}
			var back core.Run
			if err := dst.In(ws.ID).Get(ctx, &back, store.Eq("id", retry.ID)); err != nil || back.RetryOf != first.ID {
				t.Errorf("the retry after a restore: %+v, %v", back, err)
			}
		})
	})
}

// restoredAgents checks a full restore's agents (design note v3.2, 3.10):
// the binding past every one the archive names, and no host holds them;
// the programs and sign-ins unobserved, the agents off; no request to a
// host.
func restoredAgents(t *testing.T, dst store.Store) {
	t.Helper()
	ctx := context.Background()
	hold, err := dst.Install().HoldRead(ctx, false)
	if err != nil || hold.Binding != 2 || hold.HostID != "" || hold.BoundAt != 0 {
		t.Errorf("the hold after a full restore: %+v (%v)", hold, err)
	}
	// The first take after a restore is bound then: its quiet applies.
	if err := dst.Atomic(ctx, func(db store.DB) error {
		took, there, err := db.Install().HoldTake(ctx, id.New(), func() int64 { return 77 })
		if err == nil && (!there || took.Binding != 3 || took.BoundAt != 77) {
			err = fmt.Errorf("the first take after a restore: %+v %v", took, there)
		}
		return err
	}); err != nil {
		t.Error(err)
	}
	if n, err := dst.Count(ctx, "programs", store.NotNull("checked_at")); err != nil || n != 0 {
		t.Errorf("programs observed after a full restore: %d (%v)", n, err)
	}
	if n, err := dst.Count(ctx, "host_logins", store.Eq("signed_in", true)); err != nil || n != 0 {
		t.Errorf("sign-ins after a full restore: %d (%v)", n, err)
	}
	var settings core.AgentSettings
	if err := dst.Get(ctx, &settings, store.Eq("id", 1)); err != nil || settings.Enabled {
		t.Errorf("the agents after a full restore: %+v (%v)", settings, err)
	}
	if open, err := dst.Install().Requests(ctx, 10); err != nil || len(open) != 0 {
		t.Errorf("requests to a host after a full restore: %d (%v)", len(open), err)
	}
}
