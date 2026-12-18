package backup_test

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/backup"
	"github.com/agrigoryan/quadit/internal/blob"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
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
	r := core.Runner{ID: id.New(), WorkspaceID: ws.ID, OwnerID: owner.ID, Name: "Laptop", Parallel: 2,
		Programs: []core.RunnerProgram{{Program: core.ProgramClaude, SignedIn: true}}, SeenAt: now, CreatedAt: now}
	err = st.Write(ctx, ws.ID, func(tx store.Tx) error {
		if err := tx.Insert(ctx, r); err != nil {
			return err
		}
		var p core.Project
		if err := tx.Get(ctx, &p, store.Eq("key", "SVA")); err != nil {
			return err
		}
		return tx.Insert(ctx, core.RunnerFolder{ID: id.New(), WorkspaceID: ws.ID, RunnerID: r.ID, ProjectID: p.ID, Label: "~/sva", Mode: core.FolderInPlace, CreatedAt: now})
	})
	if err != nil {
		t.Fatal(err)
	}
	claim := func() engine.Report {
		t.Helper()
		c, err := e.ClaimRun(ctx, ws.ID, r.ID, nil)
		if err != nil || c == nil {
			t.Fatalf("no claim: %v", err)
		}
		rep := engine.Report{ID: id.New(), RunID: c.Run.ID, ClaimID: c.Run.ClaimID, RunnerID: r.ID}
		if err := e.AcceptRun(ctx, ws.ID, rep, id.New(), false, nil); err != nil {
			t.Fatal(err)
		}
		rep.ID = id.New()
		// Each writes two items of its transcript, a subagent's at the
		// highest ordinals one may have (numbers a restore must not round),
		// and all a head holds.
		exit := 0
		if _, err := e.WriteTranscript(ctx, ws.ID, rep, engine.TranscriptWrite{Items: []core.RunItem{
			{Ordinal: 9_999_999, Kind: core.ItemSubagent, State: core.ItemOK, Tool: "Task", Title: "Look around", Body: "Found it.", StartedAt: now, EndedAt: now + 1},
			{Ordinal: 10_000_000, Parent: 9_999_999, Kind: core.ItemTool, State: core.ItemFailed, Tool: "Bash", Title: "ls", Body: "a\nb",
				Meta: &core.RunItemMeta{Path: "main.go", Added: 3, Removed: 1, Exit: &exit, Cut: true, MS: 1 << 40}},
		}, Usage: &core.RunUsage{Model: "opus", InputTokens: 1<<53 - 1, OutputTokens: 10, CacheReadTokens: 11, CacheWriteTokens: 12,
			ContextTokens: 13, ContextWindow: 14, CostUSD: 0.1 + 0.2, Turns: 3}, Stage: core.StageWorking}); err != nil {
			t.Fatal(err)
		}
		return rep
	}
	do("task.create", M{"project": "SVA", "title": "Explosion effect", "assignee": "@artist"})
	if err := e.EndRun(ctx, ws.ID, claim(), engine.RunEnd{State: core.RunDone, Final: "Exploded."}); err != nil {
		t.Fatal(err)
	}
	// The second was stopped, and said so.
	do("task.create", M{"project": "SVA", "title": "Rain", "assignee": "@artist"})
	stopped := claim()
	do("run.stop", M{"id": stopped.RunID})
	if err := e.EndRun(ctx, ws.ID, stopped, engine.RunEnd{State: core.RunStopped}); err != nil {
		t.Fatal(err)
	}
	do("task.create", M{"project": "SVA", "title": "Boss", "assignee": "@artist"})
	claim()
	return ws, owner, e
}

// TestARestoreBringsBackNoRunUnderWay: a full restore holds no run open and
// no run's token live, and brings back every run's transcript; one task
// brought back after its runs were purged keeps its reply as a comment,
// linked to no run, and the purge took the runs' transcripts with them.
// What waited on a run interrupted is settled with it.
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
		var archive bytes.Buffer
		if _, err := backup.Write(ctx, src, files, nil, "test", &archive); err != nil {
			t.Fatal(err)
		}

		testdb.Each(t, func(t *testing.T, dst store.Store) {
			if _, err := backup.Restore(ctx, dst, files, nil, bytes.NewReader(archive.Bytes())); err != nil {
				t.Fatal(err)
			}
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
