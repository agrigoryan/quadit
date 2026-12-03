package backup_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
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

type M = map[string]any

// fill makes a small workspace with a bit of everything and returns it.
func fill(t *testing.T, st store.Store, files blob.Store) (core.Workspace, core.User, *engine.Engine) {
	t.Helper()
	ctx := context.Background()
	e := engine.New(st, nil)
	ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram@example.com", WorkspaceSlug: "games", WorkspaceName: "Games"})
	if err != nil {
		t.Fatal(err)
	}
	do := func(typ string, args any) *engine.Result {
		t.Helper()
		raw, _ := json.Marshal(args)
		res, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: typ, Args: raw})
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		return res
	}
	do("project.create", M{"key": "SVA", "name": "Samurai vs Alien", "settings": M{"cycles": true}})
	do("agent.create", M{"name": "Artist", "handle": "artist"})
	do("label.create", M{"name": "art", "project": "SVA"})
	do("task.create", M{"project": "SVA", "title": "Explosion effect", "assignee": "@artist", "labels": []string{"art"}, "description": "Make it **big**."})
	do("task.create", M{"project": "SVA", "title": "Sub-task", "parent": "SVA-1"})
	// A file, attached to an option of a decision.
	f := core.File{ID: id.New(), WorkspaceID: ws.ID, Name: "ring.png", ContentType: "image/png", Size: 9, State: "ready", UploadedBy: owner.ID, CreatedAt: 1}
	f.StorageKey = ws.ID + "/" + f.ID
	if err := files.Put(ctx, f.StorageKey, strings.NewReader("PNG bytes"), "image/png"); err != nil {
		t.Fatal(err)
	}
	if err := st.In(ws.ID).Insert(ctx, f); err != nil {
		t.Fatal(err)
	}
	do("decision.open", M{"task": "SVA-1", "question": "Which explosion?", "ask": "@artist",
		"options": []M{{"label": "ring", "attachments": []M{{"file": f.ID}}}, {"label": "burst"}}})
	do("comment.create", M{"task": "SVA-1", "body": "No rings please, @artist."})
	do("doc.create", M{"title": "Design", "markdown": "# Design\n\nThree phases.\n\n- one\n- two\n"})
	return ws, owner, e
}

func TestBackupMovesBetweenDatabases(t *testing.T) {
	testdb.Each(t, func(t *testing.T, src store.Store) {
		ctx := context.Background()
		srcFiles, _ := blob.NewDisk(t.TempDir())
		ws, owner, _ := fill(t, src, srcFiles)
		var archive bytes.Buffer
		if _, err := backup.Write(ctx, src, srcFiles, nil, "test", &archive); err != nil {
			t.Fatal(err)
		}
		m, err := backup.Verify(bytes.NewReader(archive.Bytes()))
		if err != nil || len(m.Entries) < 40 {
			t.Fatalf("verify: %v (%d entries)", err, len(m.Entries))
		}
		// One flipped byte in the middle and it no longer verifies.
		bad := append([]byte(nil), archive.Bytes()...)
		bad[len(bad)/2] ^= 0xff
		if _, err := backup.Verify(bytes.NewReader(bad)); err == nil {
			t.Fatal("a damaged archive verified")
		}

		// Restore onto every kind of database, whatever kind made the archive.
		testdb.Each(t, func(t *testing.T, dst store.Store) {
			dstFiles, _ := blob.NewDisk(t.TempDir())
			if _, err := backup.Restore(ctx, dst, dstFiles, nil, bytes.NewReader(archive.Bytes())); err != nil {
				t.Fatalf("restore %s -> %s: %v", src.Dialect(), dst.Dialect(), err)
			}
			for _, tb := range store.Tables() {
				a, _ := src.Count(ctx, tb.Name)
				b, _ := dst.Count(ctx, tb.Name)
				if a != b {
					t.Errorf("%s: %d rows before, %d after", tb.Name, a, b)
				}
			}
			var task core.Task
			if err := dst.In(ws.ID).Get(ctx, &task, store.Eq("key", "SVA-1")); err != nil || task.Description != "Make it **big**." || len(task.LabelIDs) != 1 {
				t.Fatalf("task after restore = %+v, %v", task, err)
			}
			r, _, err := dstFiles.Open(ctx, func() string {
				var f core.File
				dst.In(ws.ID).Get(ctx, &f, store.Eq("name", "ring.png"))
				return f.StorageKey
			}())
			if err != nil {
				t.Fatal(err)
			}
			got, _ := io.ReadAll(r)
			r.Close()
			if string(got) != "PNG bytes" {
				t.Fatalf("file after restore = %q", got)
			}
			// The restored install works: the next change continues the sequence.
			e := engine.New(dst, nil)
			if err := e.Reindex(ctx, ws.ID); err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(M{"project": "SVA", "title": "After the restore"})
			res, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: "task.create", Args: raw})
			if err != nil || res.Key != "SVA-3" {
				t.Fatalf("first change after restore: %+v, %v", res, err)
			}
			if hits, _ := dst.In(ws.ID).Search(ctx, store.SearchQuery{Text: "explosion", Viewer: owner.ID}); len(hits) == 0 {
				t.Fatal("search is empty after reindex")
			}
			// A second restore into the same database is refused.
			if _, err := backup.Restore(ctx, dst, dstFiles, nil, bytes.NewReader(archive.Bytes())); err == nil {
				t.Fatal("restore over existing data was accepted")
			}
		})
	})
}

func TestRestoreOneTask(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		files, _ := blob.NewDisk(t.TempDir())
		ws, owner, e := fill(t, st, files)
		var archive bytes.Buffer
		if _, err := backup.Write(ctx, st, files, nil, "test", &archive); err != nil {
			t.Fatal(err)
		}
		// The task is deleted and, a month later, purged for good.
		raw, _ := json.Marshal(M{"id": "SVA-1"})
		if _, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: "task.delete", Args: raw}); err != nil {
			t.Fatal(err)
		}
		if n, _, err := e.PurgeTrash(ctx, -time.Hour); err != nil || n < 1 {
			t.Fatalf("purge = %d, %v", n, err)
		}
		db := st.In(ws.ID)
		if n, _ := db.Count(ctx, "tasks", store.Eq("key", "SVA-1")); n != 0 {
			t.Fatal("the task survived the purge")
		}
		if n, _ := db.Count(ctx, "comments"); n != 0 {
			t.Fatal("the task's comments survived the purge")
		}
		var sub core.Task
		if err := db.Get(ctx, &sub, store.Eq("key", "SVA-2")); err != nil || sub.ParentID != "" {
			t.Fatalf("sub-task after its parent was purged: %+v, %v", sub, err)
		}
		// One command brings it back, with its decision, comment and file.
		rid, err := backup.RestoreItem(ctx, e, files, bytes.NewReader(archive.Bytes()), backup.Item{Workspace: "games", Kind: "task", Ref: "sva-1"})
		if err != nil {
			t.Fatal(err)
		}
		var task core.Task
		if err := db.Get(ctx, &task, store.Eq("id", rid)); err != nil || task.Key != "SVA-1" || task.DeletedAt != 0 {
			t.Fatalf("restored task = %+v, %v", task, err)
		}
		for table, want := range map[string]int{"decisions": 1, "decision_options": 2, "comments": 1, "attachments": 1} {
			if n, _ := db.Count(ctx, table); n != want {
				t.Errorf("%s after restore = %d, want %d", table, n, want)
			}
		}
		// Bringing it back twice changes nothing.
		if _, err := backup.RestoreItem(ctx, e, files, bytes.NewReader(archive.Bytes()), backup.Item{Workspace: "games", Kind: "task", Ref: "SVA-1"}); err != nil {
			t.Fatal(err)
		}
		if n, _ := db.Count(ctx, "comments"); n != 1 {
			t.Fatalf("a second restore duplicated rows: %d comments", n)
		}
		// A task edited since the backup is set back to how it was, and keeps
		// what was added to it since.
		was := task.Title
		for typ, args := range map[string]M{
			"task.update":    {"id": "SVA-1", "title": "Edited after the backup", "priority": 1},
			"comment.create": {"task": "SVA-1", "body": "Said after the backup."},
		} {
			raw, _ := json.Marshal(args)
			if _, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: typ, Args: raw}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := backup.RestoreItem(ctx, e, files, bytes.NewReader(archive.Bytes()), backup.Item{Workspace: "games", Kind: "task", Ref: "SVA-1"}); err != nil {
			t.Fatal(err)
		}
		var back core.Task
		if err := db.Get(ctx, &back, store.Eq("key", "SVA-1")); err != nil || back.Title != was || back.Priority != task.Priority || back.UpdatedSeq <= task.UpdatedSeq-1000 {
			t.Fatalf("an edited task after restore = %+v (title was %q), %v", back, was, err)
		}
		if n, _ := db.Count(ctx, "comments"); n != 2 {
			t.Fatalf("comments after restoring an edited task = %d, want the old one and the new one", n)
		}
		// A page comes back reading as it did: its text set back, and what
		// was written since in the page's trash.
		raw, _ = json.Marshal(M{"title": "Plan", "markdown": "first line\n\nsecond line\n"})
		res, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: "doc.create", Args: raw})
		if err != nil {
			t.Fatal(err)
		}
		var archive2 bytes.Buffer
		if _, err := backup.Write(ctx, st, files, nil, "test", &archive2); err != nil {
			t.Fatal(err)
		}
		raw, _ = json.Marshal(M{"doc": res.Ref, "markdown": "first line, rewritten\n\nsecond line\n\na third line\n"})
		if _, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: "doc.write", Args: raw}); err != nil {
			t.Fatal(err)
		}
		if _, err := backup.RestoreItem(ctx, e, files, bytes.NewReader(archive2.Bytes()), backup.Item{Workspace: "games", Kind: "doc", Ref: res.Ref}); err != nil {
			t.Fatal(err)
		}
		var live []core.Block
		if err := db.List(ctx, &live, store.Q{Where: []store.Cond{store.Eq("doc_id", res.Ref), store.Live}, Order: "rank"}); err != nil {
			t.Fatal(err)
		}
		text := ""
		for _, b := range live {
			text += string(b.Content) + "|"
		}
		if len(live) != 2 || strings.Contains(text, "rewritten") || strings.Contains(text, "third") || !strings.Contains(text, "first line") {
			t.Fatalf("a page after restore reads: %s", text)
		}
		if _, err := backup.RestoreItem(ctx, e, files, bytes.NewReader(archive.Bytes()), backup.Item{Workspace: "games", Kind: "task", Ref: "SVA-99"}); err == nil {
			t.Fatal("a task that is not in the archive was 'restored'")
		}
	})
}

// TestRestoreKeepsWhatTheUpgradesRepaired: a restore leaves the rows as an
// upgrade would. An archive made at schema version 7 can hold a page that
// stayed everyone's under a page made private after it, which version 8
// repaired; restored now, that page is private the same way, and search
// keeps it to its readers. An archive made at the newest version is not
// repaired again: a page under a private page made everyone's on purpose
// stays everyone's.
func TestRestoreKeepsWhatTheUpgradesRepaired(t *testing.T) {
	ctx := context.Background()
	apply := func(t *testing.T, e *engine.Engine, ws core.Workspace, actor, typ string, args M) string {
		t.Helper()
		raw, _ := json.Marshal(args)
		res, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: actor}, engine.Change{ID: id.New(), Type: typ, Args: raw})
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		return res.Ref
	}
	start := func(t *testing.T, st store.Store) (*engine.Engine, core.Workspace, core.User) {
		t.Helper()
		e := engine.New(st, nil)
		ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram@example.com", OwnerHandle: "aram", WorkspaceSlug: "games", WorkspaceName: "Games"})
		if err != nil {
			t.Fatal(err)
		}
		return e, ws, owner
	}
	// restored restores an archive onto every kind of database and checks
	// each with check.
	restored := func(t *testing.T, archive []byte, ws core.Workspace, check func(t *testing.T, db store.DB)) {
		t.Helper()
		testdb.Each(t, func(t *testing.T, dst store.Store) {
			files, _ := blob.NewDisk(t.TempDir())
			if _, err := backup.Restore(ctx, dst, files, nil, bytes.NewReader(archive)); err != nil {
				t.Fatal(err)
			}
			if err := engine.New(dst, nil).Reindex(ctx, ws.ID); err != nil {
				t.Fatal(err)
			}
			check(t, dst.In(ws.ID))
		})
	}
	page := func(t *testing.T, db store.DB, id string) core.Doc {
		t.Helper()
		var doc core.Doc
		if err := db.Get(ctx, &doc, store.Eq("id", id)); err != nil {
			t.Fatal(err)
		}
		return doc
	}

	// The archive from version 7 is one made now, of rows as version 7 left
	// them, that says it is from version 7: today's engine cannot write
	// into version 7's schema, whose columns are not today's.
	t.Run("an archive from version 7", func(t *testing.T) {
		testdb.Each(t, func(t *testing.T, src store.Store) {
			e, ws, owner := start(t, src)
			other := apply(t, e, ws, owner.ID, "agent.create", M{"name": "Other", "handle": "other"})
			root := apply(t, e, ws, owner.ID, "doc.create", M{"title": "Plans"})
			child := apply(t, e, ws, owner.ID, "doc.create", M{"parent": root, "title": "Quarter one", "markdown": "quokka\n"})
			// What making a page private did before version 8: the page alone.
			if _, err := src.Update(ctx, "docs", map[string]any{"owner_id": owner.ID}, store.Eq("id", root)); err != nil {
				t.Fatal(err)
			}
			files, _ := blob.NewDisk(t.TempDir())
			var archive bytes.Buffer
			if _, err := backup.Write(ctx, src, files, nil, "test", &archive); err != nil {
				t.Fatal(err)
			}
			restored(t, withSchema(t, archive.Bytes(), 7, "test"), ws, func(t *testing.T, db store.DB) {
				if doc := page(t, db, child); doc.OwnerID != owner.ID {
					t.Errorf("the page under the private page is restored as owned by %q, want the private page's owner", doc.OwnerID)
				}
				if hits, err := db.Search(ctx, store.SearchQuery{Text: "quokka", Viewer: other}); err != nil || len(hits) != 0 {
					t.Errorf("another member finds the page under the private page: %v, %v", hits, err)
				}
			})
		})
	})

	t.Run("an archive from the newest version", func(t *testing.T) {
		testdb.Each(t, func(t *testing.T, src store.Store) {
			e, ws, owner := start(t, src)
			root := apply(t, e, ws, owner.ID, "doc.create", M{"title": "Plans", "private": true})
			child := apply(t, e, ws, owner.ID, "doc.create", M{"parent": root, "title": "Quarter one"})
			apply(t, e, ws, owner.ID, "doc.update", M{"id": child, "private": false})
			files, _ := blob.NewDisk(t.TempDir())
			var archive bytes.Buffer
			if _, err := backup.Write(ctx, src, files, nil, "test", &archive); err != nil {
				t.Fatal(err)
			}
			restored(t, archive.Bytes(), ws, func(t *testing.T, db store.DB) {
				if doc := page(t, db, child); doc.OwnerID != "" {
					t.Errorf("a page made everyone's on purpose is restored as owned by %q", doc.OwnerID)
				}
			})
		})
	})
}

// TestAPageBroughtBackUnderAPrivatePageIsPrivateTheSameWay: one page
// brought back from an archive made while its parent was everyone's, into
// a workspace where the parent has since been made private, is private the
// same way once the restore is settled (as the install and the admin
// restore do it), and is not found by others.
func TestAPageBroughtBackUnderAPrivatePageIsPrivateTheSameWay(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		files, _ := blob.NewDisk(t.TempDir())
		e := engine.New(st, nil)
		ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram@example.com", OwnerHandle: "aram", WorkspaceSlug: "games", WorkspaceName: "Games"})
		if err != nil {
			t.Fatal(err)
		}
		do := func(typ string, args M) string {
			t.Helper()
			raw, _ := json.Marshal(args)
			res, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: typ, Args: raw})
			if err != nil {
				t.Fatalf("%s: %v", typ, err)
			}
			return res.Ref
		}
		other := do("agent.create", M{"name": "Other", "handle": "other"})
		root := do("doc.create", M{"title": "Plans"})
		child := do("doc.create", M{"parent": root, "title": "Quarter one", "markdown": "quokka\n"})
		var archive bytes.Buffer
		if _, err := backup.Write(ctx, st, files, nil, "test", &archive); err != nil {
			t.Fatal(err)
		}
		do("doc.update", M{"id": root, "private": true})

		if _, err := backup.RestoreItem(ctx, e, files, bytes.NewReader(archive.Bytes()), backup.Item{Workspace: "games", Kind: "doc", Ref: child}); err != nil {
			t.Fatal(err)
		}
		if err := e.Reindex(ctx, ws.ID); err != nil {
			t.Fatal(err)
		}
		db := st.In(ws.ID)
		var page core.Doc
		if err := db.Get(ctx, &page, store.Eq("id", child)); err != nil {
			t.Fatal(err)
		}
		if page.OwnerID != owner.ID {
			t.Errorf("the page brought back under a private page is owned by %q, want the private page's owner", page.OwnerID)
		}
		if hits, err := db.Search(ctx, store.SearchQuery{Text: "quokka", Viewer: other}); err != nil || len(hits) != 0 {
			t.Errorf("another member finds the page brought back under a private page: %v, %v", hits, err)
		}
	})
}

// withSchema is an archive whose first member, which says the schema
// version, says schema and version instead, and whose manifest says the
// same schema: as another Quadit would have made it. A schema below 0
// takes the member out, and the schema out of the manifest, as in an
// archive made before either said it.
func withSchema(t *testing.T, archive []byte, schema int, version string) []byte {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var out bytes.Buffer
	gw := gzip.NewWriter(&out)
	tw := tar.NewWriter(gw)
	var head []byte // the first member, as written
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if h.Name == "schema.json" && schema < 0 {
			continue
		}
		if h.Name == "schema.json" {
			body, _ = json.Marshal(M{"schema": schema, "version": version})
			h.Size = int64(len(body))
			head = body
		}
		if h.Name == "manifest.json" {
			var m backup.Manifest
			if err := json.Unmarshal(body, &m); err != nil {
				t.Fatal(err)
			}
			m.Schema = max(schema, 0)
			// The first member's entry says it as it is now, or goes with it.
			m.Entries = slices.DeleteFunc(m.Entries, func(e backup.Entry) bool { return e.Name == "schema.json" })
			if schema >= 0 {
				sum := sha256.Sum256(head)
				m.Entries = append(m.Entries, backup.Entry{Name: "schema.json", Size: int64(len(head)), SHA256: hex.EncodeToString(sum[:])})
			}
			body, _ = json.Marshal(m)
			h.Size = int64(len(body))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// TestAnArchiveOfANewerQuaditIsRefusedBeforeAnythingIsWritten: an archive
// whose first member says a schema version newer than this database's is
// refused, whole or one item of it, before a row or a file is written,
// with words that say which Quadit can read it. One that says this version
// is restored. One made before the first member said it is older than
// every upgrade that changed stored rows, so one task is not brought back
// from it.
func TestAnArchiveOfANewerQuaditIsRefusedBeforeAnythingIsWritten(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		src := testdb.SQLite(t)
		srcFiles, _ := blob.NewDisk(t.TempDir())
		fill(t, src, srcFiles)
		var archive bytes.Buffer
		if _, err := backup.Write(ctx, src, srcFiles, nil, "test", &archive); err != nil {
			t.Fatal(err)
		}
		now, err := st.SchemaVersion(ctx)
		if err != nil {
			t.Fatal(err)
		}
		newer := withSchema(t, archive.Bytes(), now+1, "9.9.9")

		files, _ := blob.NewDisk(t.TempDir())
		_, err = backup.Restore(ctx, st, files, nil, bytes.NewReader(newer))
		if !errors.Is(err, backup.ErrNewerArchive) || !strings.Contains(err.Error(), "Quadit 9.9.9") {
			t.Fatalf("a full restore of a newer archive: %v", err)
		}
		if n, err := st.Count(ctx, "users"); err != nil || n != 0 {
			t.Fatalf("the refused restore wrote %d users (%v)", n, err)
		}
		stored := 0
		if err := files.List(ctx, "", func(string, int64) error { stored++; return nil }); err != nil || stored != 0 {
			t.Fatalf("the refused restore stored %d files (%v)", stored, err)
		}

		if _, err := backup.Restore(ctx, st, files, nil, bytes.NewReader(withSchema(t, archive.Bytes(), now, "test"))); err != nil {
			t.Fatalf("an archive of this version: %v", err)
		}
		before := withSchema(t, archive.Bytes(), -1, "")
		e := engine.New(st, nil)
		if _, err := backup.RestoreItem(ctx, e, files, bytes.NewReader(before), backup.Item{Workspace: "games", Kind: "task", Ref: "SVA-1"}); !errors.Is(err, backup.ErrOlderArchive) {
			t.Fatalf("an archive made before the first member said the schema: %v", err)
		}
		_, err = backup.RestoreItem(ctx, e, files, bytes.NewReader(newer), backup.Item{Workspace: "games", Kind: "task", Ref: "SVA-1"})
		if !errors.Is(err, backup.ErrNewerArchive) {
			t.Fatalf("bringing one task back from a newer archive: %v", err)
		}
	})
}

// TestAPageBroughtBackKeepsItsThreadsOnItsWords: a page set back as a
// backup has it keeps its threads on words where its text now says: a
// thread whose words are in the text set back is on them, even one
// detached since; one started since the backup, whose words the text set
// back does not mark, is detached, on the page with its quote, as when an
// edit takes the words out.
func TestAPageBroughtBackKeepsItsThreadsOnItsWords(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		files, _ := blob.NewDisk(t.TempDir())
		e := engine.New(st, nil)
		ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram@example.com", OwnerHandle: "aram", WorkspaceSlug: "games", WorkspaceName: "Games"})
		if err != nil {
			t.Fatal(err)
		}
		do := func(typ string, args M) string {
			t.Helper()
			raw, _ := json.Marshal(args)
			res, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: typ, Args: raw})
			if err != nil {
				t.Fatalf("%s: %v", typ, err)
			}
			return res.Ref
		}
		db := st.In(ws.ID)
		comment := func(id string) core.Comment {
			t.Helper()
			var cm core.Comment
			if err := db.Get(ctx, &cm, store.Eq("id", id)); err != nil {
				t.Fatal(err)
			}
			return cm
		}
		page := do("doc.create", M{"title": "Plan", "markdown": "first line\n\nsecond line\n"})
		var blocks []core.Block
		if err := db.List(ctx, &blocks, store.Q{Where: []store.Cond{store.Eq("doc_id", page), store.Live}, Order: "rank"}); err != nil {
			t.Fatal(err)
		}
		before := do("comment.create", M{"doc": page, "block": blocks[0].ID, "quote": "first", "body": "Why first?"})
		var archive bytes.Buffer
		if _, err := backup.Write(ctx, st, files, nil, "test", &archive); err != nil {
			t.Fatal(err)
		}
		since := do("comment.create", M{"doc": page, "block": blocks[1].ID, "quote": "second", "body": "Why second?"})
		do("doc.write", M{"doc": page, "markdown": "second line\n"})
		if cm := comment(before); cm.DetachedAt == 0 {
			t.Fatalf("the thread on words written out is %+v, want it detached", cm)
		}

		if _, err := backup.RestoreItem(ctx, e, files, bytes.NewReader(archive.Bytes()), backup.Item{Workspace: "games", Kind: "doc", Ref: page}); err != nil {
			t.Fatal(err)
		}
		if cm := comment(before); cm.DetachedAt != 0 || cm.SubjectType != "doc_block" || cm.SubjectID != blocks[0].ID {
			t.Errorf("the thread from before the backup is %+v, want it on its words", cm)
		}
		if cm := comment(since); cm.DetachedAt == 0 || cm.SubjectType != "doc" || cm.SubjectID != page || cm.Quote != "second" {
			t.Errorf("the thread started since the backup is %+v, want it detached, on the page", cm)
		}
	})
}

// TestRestoringOneTaskBringsNoSecretBack: an approval in an archive made
// before approvals kept secrets as digests holds the secret its change was
// to be sent with. Brought back with its task, it holds it no longer, as
// the upgrade blanked it in the database; a digest kept since stays.
func TestRestoringOneTaskBringsNoSecretBack(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		files, _ := blob.NewDisk(t.TempDir())
		ws, owner, e := fill(t, st, files)
		db := st.In(ws.ID)
		var task core.Task
		if err := db.Get(ctx, &task, store.Eq("key", "SVA-1")); err != nil {
			t.Fatal(err)
		}
		kept := map[string]string{
			`{"name":"K","Value":"plain-vault-1234"}`:                      `{"name":"K","Value":"•••"}`,
			`{"name":"K","value":"digest:v1:abc"}`:                         `{"name":"K","value":"digest:v1:abc"}`,
			`{"task":"SVA-1","action":"secret.set","args":{"value":"pl"}}`: `"•••"`,
		}
		actions := map[string]string{`{"name":"K","Value":"plain-vault-1234"}`: "secret.set", `{"name":"K","value":"digest:v1:abc"}`: "secret.set",
			`{"task":"SVA-1","action":"secret.set","args":{"value":"pl"}}`: "decision.open"}
		ids := map[string]string{}
		for args, want := range kept {
			d := core.Decision{ID: id.New(), WorkspaceID: ws.ID, TaskID: task.ID, Kind: core.DecisionApproval, Question: "May I?", Action: actions[args],
				ActionArgs: json.RawMessage(args), State: core.StateOpen, Rank: "a", CreatedBy: owner.ID, CreatedAt: 1, UpdatedAt: 1}
			if err := db.Insert(ctx, d); err != nil {
				t.Fatal(err)
			}
			ids[d.ID] = want
		}
		var archive bytes.Buffer
		if _, err := backup.Write(ctx, st, files, nil, "test", &archive); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Update(ctx, "decisions", map[string]any{"question": "changed since"}, store.Eq("task_id", task.ID)); err != nil {
			t.Fatal(err)
		}
		if _, err := backup.RestoreItem(ctx, e, files, bytes.NewReader(archive.Bytes()), backup.Item{Workspace: "games", Kind: "task", Ref: "SVA-1"}); err != nil {
			t.Fatal(err)
		}
		for did, want := range ids {
			var d core.Decision
			if err := db.Get(ctx, &d, store.Eq("id", did)); err != nil {
				t.Fatal(err)
			}
			var got, w any
			json.Unmarshal(d.ActionArgs, &got)
			json.Unmarshal([]byte(want), &w)
			if !reflect.DeepEqual(got, w) {
				t.Errorf("restored, an approval keeps %s; want %s", d.ActionArgs, want)
			}
		}
	})
}

// TestBringingOneItemBackChecksTheArchiveFirst: one task or page is
// brought back only from an archive read whole and found sound, before
// anything is written: not from one whose compressed stream ends damaged,
// nor from one made before an upgrade that changed stored rows of its
// kind, which a later one is not refused for. What is brought back is
// found by search at once.
func TestBringingOneItemBackChecksTheArchiveFirst(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		files, _ := blob.NewDisk(t.TempDir())
		ws, owner, e := fill(t, st, files)
		do := func(typ string, args M) *engine.Result {
			t.Helper()
			raw, _ := json.Marshal(args)
			res, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: typ, Args: raw})
			if err != nil {
				t.Fatalf("%s: %v", typ, err)
			}
			return res
		}
		page := do("doc.create", M{"title": "Zeppelin notes", "markdown": "a zeppelin\n"}).Ref
		var archive bytes.Buffer
		if _, err := backup.Write(ctx, st, files, nil, "test", &archive); err != nil {
			t.Fatal(err)
		}
		do("task.delete", M{"id": "SVA-1"})
		if _, _, err := e.PurgeTrash(ctx, -time.Hour); err != nil {
			t.Fatal(err)
		}
		stored := func() int {
			n := 0
			if err := files.List(ctx, "", func(string, int64) error { n++; return nil }); err != nil {
				t.Fatal(err)
			}
			return n
		}
		storedBefore := stored()
		task := backup.Item{Workspace: "games", Kind: "task", Ref: "SVA-1"}

		damaged := bytes.Clone(archive.Bytes())
		damaged[len(damaged)-8] ^= 0xff // the gzip trailer's checksum
		if _, err := backup.RestoreItem(ctx, e, files, bytes.NewReader(damaged), task); !errors.Is(err, backup.ErrDamaged) {
			t.Fatalf("an archive whose stream ends damaged: %v", err)
		}
		if _, err := backup.Verify(bytes.NewReader(damaged)); !errors.Is(err, backup.ErrDamaged) {
			t.Fatalf("Verify of an archive whose stream ends damaged: %v", err)
		}
		if n := stored(); n != storedBefore {
			t.Fatalf("the refused restore stored %d files", n-storedBefore)
		}

		taskChange, err := st.NewestRowChange([]string{"tasks", "decisions"})
		if err != nil {
			t.Fatal(err)
		}
		older := withSchema(t, archive.Bytes(), taskChange-1, "old")
		_, err = backup.RestoreItem(ctx, e, files, bytes.NewReader(older), task)
		if !errors.Is(err, backup.ErrOlderArchive) || !strings.Contains(err.Error(), fmt.Sprint(taskChange)) {
			t.Fatalf("a task from an archive older than an upgrade of tasks: %v", err)
		}
		if n, _ := st.In(ws.ID).Count(ctx, "tasks", store.Eq("key", "SVA-1")); n != 0 || stored() != storedBefore {
			t.Fatal("the refused restore wrote the task or its files")
		}
		if docChange, err := st.NewestRowChange([]string{"docs", "doc_blocks"}); err != nil || docChange >= taskChange {
			t.Fatalf("pages were last changed by an upgrade at %d (%v), not before tasks", docChange, err)
		}
		if _, err := backup.RestoreItem(ctx, e, files, bytes.NewReader(older), backup.Item{Workspace: "games", Kind: "doc", Ref: page}); err != nil {
			t.Fatalf("a page from an archive made after the last upgrade of pages: %v", err)
		}

		if _, err := backup.RestoreItem(ctx, e, files, bytes.NewReader(archive.Bytes()), task); err != nil {
			t.Fatal(err)
		}
		found := map[string]bool{}
		for _, text := range []string{"explosion", "zeppelin"} {
			hits, err := st.In(ws.ID).Search(ctx, store.SearchQuery{Text: text, Viewer: owner.ID})
			if err != nil {
				t.Fatal(err)
			}
			for _, h := range hits {
				found[h.Kind] = true
			}
		}
		if !found["task"] || !found["doc"] {
			t.Fatalf("search after bringing the task back finds %v", found)
		}
	})
}

// TestAFullRestoreGoesIntoAnEmptyDatabaseOnly: a database that holds
// anything, people or not, is refused before anything is written; one that
// holds only what a server writes on its own before setup is empty.
func TestAFullRestoreGoesIntoAnEmptyDatabaseOnly(t *testing.T) {
	testdb.Each(t, func(t *testing.T, src store.Store) {
		ctx := context.Background()
		srcFiles, _ := blob.NewDisk(t.TempDir())
		fill(t, src, srcFiles)
		now := time.Now().UnixMilli()
		// The day's emptying of the trash, queued on the install backed up
		// as on the one restored into.
		queued := func() core.Job {
			return core.Job{ID: id.New(), Kind: "trash.purge", Dedupe: "trash.purge:today", RunAt: now, CreatedAt: now}
		}
		if err := src.Insert(ctx, queued()); err != nil {
			t.Fatal(err)
		}
		var archive bytes.Buffer
		if _, err := backup.Write(ctx, src, srcFiles, nil, "test", &archive); err != nil {
			t.Fatal(err)
		}

		t.Run("a workspace and nobody", func(t *testing.T) {
			dst := testdb.SQLite(t)
			if err := dst.Insert(ctx, core.Workspace{ID: id.New(), Slug: "left", Name: "Left", CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
			dstFiles, _ := blob.NewDisk(t.TempDir())
			if _, err := backup.Restore(ctx, dst, dstFiles, nil, bytes.NewReader(archive.Bytes())); err == nil || !strings.Contains(err.Error(), "workspaces") {
				t.Fatalf("a database with a workspace in it was restored into: %v", err)
			}
		})
		t.Run("a server's own queue", func(t *testing.T) {
			dst := testdb.SQLite(t)
			if err := dst.Insert(ctx, queued()); err != nil {
				t.Fatal(err)
			}
			dstFiles, _ := blob.NewDisk(t.TempDir())
			if _, err := backup.Restore(ctx, dst, dstFiles, nil, bytes.NewReader(archive.Bytes())); err != nil {
				t.Fatalf("a database a server only started on was refused: %v", err)
			}
			if n, err := dst.Count(ctx, "jobs"); err != nil || n != 1 {
				t.Fatalf("%d jobs after the restore (%v): want the archive's one", n, err)
			}
		})
	})
}

// withMember is an archive like archive whose member name is what change
// makes of it, with the manifest saying so.
func withMember(t *testing.T, archive []byte, name string, change func([]byte) []byte) []byte {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var out bytes.Buffer
	gw := gzip.NewWriter(&out)
	tw := tar.NewWriter(gw)
	var changed []byte
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		switch h.Name {
		case name:
			body = change(body)
			changed = body
		case "manifest.json":
			var m backup.Manifest
			if err := json.Unmarshal(body, &m); err != nil {
				t.Fatal(err)
			}
			for i, e := range m.Entries {
				if e.Name == name {
					sum := sha256.Sum256(changed)
					m.Entries[i].Size, m.Entries[i].SHA256 = int64(len(changed)), hex.EncodeToString(sum[:])
					m.Entries[i].Rows = bytes.Count(changed, []byte("\n"))
				}
			}
			body, _ = json.Marshal(m)
		}
		h.Size = int64(len(body))
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// TestAnOlderArchiveWithOneListenerTwiceIsRestored: an archive from before
// an agent could have only one listener of a project, holding two, is
// restored with the one heard from last.
func TestAnOlderArchiveWithOneListenerTwiceIsRestored(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		src := testdb.SQLite(t)
		srcFiles, _ := blob.NewDisk(t.TempDir())
		ws, _, _ := fill(t, src, srcFiles)
		var artist core.Member
		if err := src.In(ws.ID).Get(ctx, &artist, store.Eq("handle", "artist")); err != nil {
			t.Fatal(err)
		}
		l := core.Listener{ID: id.New(), WorkspaceID: ws.ID, AgentID: artist.UserID, Lease: "a", LeaseUntil: 5, HeardAt: 5, HeldBy: "one"}
		if err := src.Insert(ctx, l); err != nil {
			t.Fatal(err)
		}
		var archive bytes.Buffer
		if _, err := backup.Write(ctx, src, srcFiles, nil, "test", &archive); err != nil {
			t.Fatal(err)
		}
		// As version 37 wrote it: no ids, and the same listener twice, the
		// later heard from first.
		older := withMember(t, archive.Bytes(), "db/listeners.jsonl", func(body []byte) []byte {
			var row map[string]any
			if err := json.Unmarshal(bytes.TrimSpace(body), &row); err != nil {
				t.Fatal(err)
			}
			delete(row, "id")
			earlier := maps.Clone(row)
			earlier["heard_at"], earlier["held_by"] = 1, "two"
			a, _ := json.Marshal(row)
			b, _ := json.Marshal(earlier)
			return append(append(append(a, '\n'), b...), '\n')
		})
		older = withSchema(t, older, 37, "test")
		files, _ := blob.NewDisk(t.TempDir())
		if _, err := backup.Restore(ctx, st, files, nil, bytes.NewReader(older)); err != nil {
			t.Fatal(err)
		}
		var kept []core.Listener
		if err := st.List(ctx, &kept, store.Q{}); err != nil || len(kept) != 1 || kept[0].HeldBy != "one" {
			t.Fatalf("listeners after the restore: %+v, %v; want the one heard from last", kept, err)
		}
	})
}

// TestAPagePurgedComesBackWithItsCommentsFiles: a page purged from the
// trash comes back from an archive with the files on its comments, their
// rows and their bytes.
func TestAPagePurgedComesBackWithItsCommentsFiles(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		files, _ := blob.NewDisk(t.TempDir())
		e := engine.New(st, nil)
		ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram@example.com", OwnerHandle: "aram", WorkspaceSlug: "games", WorkspaceName: "Games"})
		if err != nil {
			t.Fatal(err)
		}
		do := func(typ string, args M) string {
			t.Helper()
			raw, _ := json.Marshal(args)
			res, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: typ, Args: raw})
			if err != nil {
				t.Fatalf("%s: %v", typ, err)
			}
			return res.Ref
		}
		db := st.In(ws.ID)
		f := core.File{ID: id.New(), WorkspaceID: ws.ID, Name: "shot.png", ContentType: "image/png", Size: 9, State: "ready", UploadedBy: owner.ID, CreatedAt: 1}
		f.StorageKey = ws.ID + "/" + f.ID
		if err := files.Put(ctx, f.StorageKey, strings.NewReader("PNG bytes"), "image/png"); err != nil {
			t.Fatal(err)
		}
		if err := db.Insert(ctx, f); err != nil {
			t.Fatal(err)
		}
		page := do("doc.create", M{"title": "Plan", "markdown": "words\n"})
		comment := do("comment.create", M{"doc": page, "body": "see the shot"})
		do("attachment.add", M{"comment": comment, "file": f.ID})
		var archive bytes.Buffer
		if _, err := backup.Write(ctx, st, files, nil, "test", &archive); err != nil {
			t.Fatal(err)
		}
		do("doc.delete", M{"id": page})
		for range 2 { // the page, then the file it left in the trash
			_, keys, err := e.PurgeTrash(ctx, -time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			for _, key := range keys {
				if err := files.Delete(ctx, key); err != nil {
					t.Fatal(err)
				}
			}
		}
		if n, _ := db.Count(ctx, "files", store.Eq("id", f.ID)); n != 0 {
			t.Fatal("the file was not purged")
		}

		if _, err := backup.RestoreItem(ctx, e, files, bytes.NewReader(archive.Bytes()), backup.Item{Workspace: "games", Kind: "doc", Ref: page}); err != nil {
			t.Fatal(err)
		}
		if n, _ := db.Count(ctx, "attachments", store.Eq("subject_id", comment), store.Live); n != 1 {
			t.Fatalf("the comment has %d files after the page came back", n)
		}
		if n, _ := db.Count(ctx, "files", store.Eq("id", f.ID), store.Live); n != 1 {
			t.Fatal("the file's row did not come back")
		}
		r, _, err := files.Open(ctx, f.StorageKey)
		if err != nil {
			t.Fatalf("the file's bytes did not come back: %v", err)
		}
		r.Close()
	})
}

// TestAPageBroughtBackTakesNoAttachmentOfATaskWithTheSameId: ids are the
// client's, so a task may have the id of a page or of one of its comments;
// the page brought back sets back its own attachments and its comments',
// never the task's.
func TestAPageBroughtBackTakesNoAttachmentOfATaskWithTheSameId(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		files, _ := blob.NewDisk(t.TempDir())
		e := engine.New(st, nil)
		ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram@example.com", OwnerHandle: "aram", WorkspaceSlug: "games", WorkspaceName: "Games"})
		if err != nil {
			t.Fatal(err)
		}
		do := func(typ string, args M) string {
			t.Helper()
			raw, _ := json.Marshal(args)
			res, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: typ, Args: raw})
			if err != nil {
				t.Fatalf("%s: %v", typ, err)
			}
			return res.Ref
		}
		db := st.In(ws.ID)
		f := core.File{ID: id.New(), WorkspaceID: ws.ID, Name: "shot.png", ContentType: "image/png", Size: 9, State: "ready", UploadedBy: owner.ID, CreatedAt: 1}
		f.StorageKey = ws.ID + "/" + f.ID
		if err := files.Put(ctx, f.StorageKey, strings.NewReader("PNG bytes"), "image/png"); err != nil {
			t.Fatal(err)
		}
		if err := db.Insert(ctx, f); err != nil {
			t.Fatal(err)
		}
		page := do("doc.create", M{"title": "Plan", "markdown": "words\n"})
		comment := do("comment.create", M{"doc": page, "body": "see the shot"})
		do("project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		var taskAttachments []string
		for _, same := range []string{page, comment} {
			do("task.create", M{"id": same, "project": "SVA", "title": "Same id"})
			taskAttachments = append(taskAttachments, do("attachment.add", M{"task": same, "file": f.ID}))
		}
		var archive bytes.Buffer
		if _, err := backup.Write(ctx, st, files, nil, "test", &archive); err != nil {
			t.Fatal(err)
		}
		for _, at := range taskAttachments {
			do("attachment.remove", M{"id": at})
		}
		do("doc.delete", M{"id": page})

		if _, err := backup.RestoreItem(ctx, e, files, bytes.NewReader(archive.Bytes()), backup.Item{Workspace: "games", Kind: "doc", Ref: page}); err != nil {
			t.Fatal(err)
		}
		if n, _ := db.Count(ctx, "attachments", store.In("id", taskAttachments), store.Live); n != 0 {
			t.Fatalf("bringing the page back set back %d of the tasks' attachments", n)
		}
	})
}
