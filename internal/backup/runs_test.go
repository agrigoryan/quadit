package backup_test

import (
	"bytes"
	"context"
	"encoding/json"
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
		if err := e.AcceptRun(ctx, ws.ID, rep, id.New(), false); err != nil {
			t.Fatal(err)
		}
		rep.ID = id.New()
		// Each writes two items of its transcript.
		if _, err := e.WriteTranscript(ctx, ws.ID, rep, engine.TranscriptWrite{Items: []core.RunItem{
			{Ordinal: 1, Kind: core.ItemText, State: core.ItemOK, Body: "Looking."},
			{Ordinal: 2, Kind: core.ItemTool, State: core.ItemOK, Tool: "Bash", Title: "ls"},
		}, Usage: &core.RunUsage{InputTokens: 10}}); err != nil {
			t.Fatal(err)
		}
		return rep
	}
	do("task.create", M{"project": "SVA", "title": "Explosion effect", "assignee": "@artist"})
	if err := e.EndRun(ctx, ws.ID, claim(), engine.RunEnd{State: core.RunDone, Final: "Exploded."}); err != nil {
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
		said, _ := json.Marshal(M{"task": "SVA-2", "body": "@artist and its colors"})
		if _, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: "comment.create", Args: said}); err != nil {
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
			transcripts(t, db, 4, 2)
		})

		raw, _ := json.Marshal(M{"id": "SVA-1"})
		if _, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: "task.delete", Args: raw}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := e.PurgeTrash(ctx, -time.Hour); err != nil {
			t.Fatal(err)
		}
		transcripts(t, src.In(ws.ID), 2, 1)
		rid, err := backup.RestoreItem(ctx, e, files, bytes.NewReader(archive.Bytes()), backup.Item{Workspace: "games", Kind: "task", Ref: "SVA-1"})
		if err != nil {
			t.Fatal(err)
		}
		var cms []core.Comment
		if err := src.In(ws.ID).List(ctx, &cms, store.Where(store.Eq("task_id", rid))); err != nil {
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
