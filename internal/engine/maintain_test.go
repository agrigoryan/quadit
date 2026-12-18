package engine_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/plainjson"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// failingWrites is a database on which every write to one workspace fails
// at its end, after all of it was done, and is rolled back.
type failingWrites struct {
	store.Store
	workspaceID string
}

func (f failingWrites) Write(ctx context.Context, workspaceID string, fn func(store.Tx) error) error {
	if workspaceID != f.workspaceID {
		return f.Store.Write(ctx, workspaceID, fn)
	}
	return f.Store.Write(ctx, workspaceID, func(tx store.Tx) error {
		if err := fn(tx); err != nil {
			return err
		}
		return errors.New("the disk is full")
	})
}

// countedWrites is a database that counts the writes made to it and, with
// failAfter set, fails every write after that many.
type countedWrites struct {
	store.Store
	n, failAfter int
}

func (c *countedWrites) Write(ctx context.Context, workspaceID string, fn func(store.Tx) error) error {
	c.n++
	if c.failAfter > 0 && c.n > c.failAfter {
		return errors.New("the disk is full")
	}
	return c.Store.Write(ctx, workspaceID, fn)
}

// trashedPage makes a page in w and puts it in the trash.
func (w *world) trashedPage(title string) string {
	w.t.Helper()
	page := w.do(w.owner.ID, "doc.create", M{"title": title, "markdown": "Words to find: " + title + "\n"}).Ref
	w.do(w.owner.ID, "doc.delete", M{"id": page})
	return page
}

func (w *world) rows(table string, where ...store.Cond) int {
	w.t.Helper()
	n, err := w.db().Count(context.Background(), table, where...)
	if err != nil {
		w.t.Fatal(err)
	}
	return n
}

// TestEmptyingTheTrash: what the trash held goes for good with everything
// on it, and one workspace that cannot be emptied does not keep the others
// full.
func TestEmptyingTheTrash(t *testing.T) {
	ctx := context.Background()

	t.Run("a page that was a repository's root goes with the source", func(t *testing.T) {
		testdb.Each(t, func(t *testing.T, st store.Store) {
			w := newWorld(t, st)
			page := w.do(w.owner.ID, "doc.create", M{"title": "Repo docs"}).Ref
			// The source was deleted first, as sending it away does: its
			// row stays, in the trash, pointing at the page.
			for _, deleted := range []int64{0, w.e.Now()} {
				src := core.DocSource{ID: id.New(), RootDocID: page, Repo: "https://example.com/repo.git", Authority: core.AuthorityRepo,
					WriteMode: core.WriteCommit, CreatedBy: w.owner.ID, CreatedAt: w.e.Now(), DeletedAt: deleted}
				if err := st.Write(ctx, w.ws.ID, func(tx store.Tx) error { return tx.Insert(ctx, src) }); err != nil {
					t.Fatal(err)
				}
			}
			w.do(w.owner.ID, "doc.delete", M{"id": page})
			if _, _, err := w.e.PurgeTrash(ctx, -time.Hour); err != nil {
				t.Fatal(err)
			}
			if n := w.rows("docs", store.Eq("id", page)); n != 0 {
				t.Fatal("the page is still there")
			}
			if n := w.rows("doc_sources"); n != 0 {
				t.Fatalf("%d sources of the page are left", n)
			}
		})
	})

	t.Run("a private page's repository goes as privately as the page", func(t *testing.T) {
		testdb.Each(t, func(t *testing.T, st store.Store) {
			w := newWorld(t, st)
			page := w.do(w.owner.ID, "doc.create", M{"title": "My repo docs", "private": true}).Ref
			src := core.DocSource{ID: id.New(), RootDocID: page, Repo: "https://example.com/repo.git", Authority: core.AuthorityRepo,
				WriteMode: core.WriteCommit, CreatedBy: w.owner.ID, CreatedAt: w.e.Now()}
			if err := st.Write(ctx, w.ws.ID, func(tx store.Tx) error { return tx.Insert(ctx, src) }); err != nil {
				t.Fatal(err)
			}
			w.do(w.owner.ID, "doc.delete", M{"id": page})
			if _, _, err := w.e.PurgeTrash(ctx, -time.Hour); err != nil {
				t.Fatal(err)
			}
			var gone core.Event
			if err := w.db().Get(ctx, &gone, store.Eq("type", "source.deleted")); err != nil {
				t.Fatal(err)
			}
			if gone.AudienceID != w.owner.ID {
				t.Fatalf("the source's removal is told to %q, not only to the page's owner", gone.AudienceID)
			}
		})
	})

	t.Run("a page goes with its comments' files and its inbox items", func(t *testing.T) {
		testdb.Each(t, func(t *testing.T, st store.Store) {
			w := newWorld(t, st)
			bob := w.person("bob")
			page := w.do(w.owner.ID, "doc.create", M{"title": "Notes", "markdown": "hello\n"}).Ref
			comment := w.do(w.owner.ID, "message.create", M{"doc": page, "body": "look @bob"}).Ref
			file := w.uploaded(w.owner.ID, "shot.png", "image/png", 10)
			w.do(w.owner.ID, "attachment.add", M{"message": comment, "file": file})
			var f core.File
			if err := w.db().Get(ctx, &f, store.Eq("id", file)); err != nil {
				t.Fatal(err)
			}
			storageKey := f.StorageKey
			thread := w.threadOf(page)
			if n := w.rows("notifications", store.Eq("thread_id", thread), store.Eq("user_id", bob)); n == 0 {
				t.Fatal("bob was not told of the mention")
			}
			w.do(w.owner.ID, "doc.delete", M{"id": page})
			_, keys, err := w.e.PurgeTrash(ctx, -time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			if n := w.rows("attachments", store.Eq("message_id", comment)); n != 0 {
				t.Fatalf("%d attachments of the page's comment are left", n)
			}
			if n := w.rows("notifications", store.Eq("thread_id", thread)); n != 0 {
				t.Fatalf("%d inbox items of the page are left", n)
			}
			// The file nothing shows any more went to the trash, which was
			// emptied up to an hour from now.
			if n := w.rows("files", store.Eq("id", file)); n != 0 || len(keys) != 1 || keys[0] != storageKey {
				t.Fatalf("the file is still there (%d), storage keys %v", n, keys)
			}
		})
	})

	t.Run("a task goes with the files it alone showed", func(t *testing.T) {
		testdb.Each(t, func(t *testing.T, st store.Store) {
			w := newWorld(t, st)
			w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
			gone := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Gone"}).Ref
			kept := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Kept"}).Ref
			shared, own := w.uploaded(w.owner.ID, "a.png", "image/png", 10), w.uploaded(w.owner.ID, "b.png", "image/png", 10)
			w.do(w.owner.ID, "attachment.add", M{"task": gone, "file": shared})
			w.do(w.owner.ID, "attachment.add", M{"task": gone, "file": own})
			w.do(w.owner.ID, "attachment.add", M{"task": kept, "file": shared})
			w.do(w.owner.ID, "task.delete", M{"id": gone})
			if _, _, err := w.e.PurgeTrash(ctx, -time.Hour); err != nil {
				t.Fatal(err)
			}
			if n := w.rows("files", store.Eq("id", shared), store.Live); n != 1 {
				t.Fatal("the file another task shows went to the trash")
			}
			if n := w.rows("files", store.Eq("id", own)); n != 0 {
				t.Fatal("the file only the purged task showed is still there")
			}
		})
	})

	t.Run("a file a template holds stays when the task that showed it goes", func(t *testing.T) {
		// The preset names the file by id or by name; or, written before
		// names were turned into ids, holds its name or its id in capitals.
		for _, named := range []string{"by id", "by name", "stored by name", "stored by id in capitals"} {
			t.Run(named, func(t *testing.T) {
				testdb.Each(t, func(t *testing.T, st store.Store) {
					w := newWorld(t, st)
					w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
					image := w.uploaded(w.owner.ID, "reference.png", "image/png", 10)
					ref := image
					if named == "by name" {
						ref = "reference.png"
					}
					preset := func(ref string) M {
						return M{"decision": M{"question": "Which look?", "options": []M{{"label": "This one", "attachments": []M{{"file": ref}}}, {"label": "Another"}}}}
					}
					tp := w.do(w.owner.ID, "template.create", M{"project": "SVA", "name": "Review", "preset": preset(ref)}).Ref
					stored := map[string]string{"stored by name": "reference.png", "stored by id in capitals": strings.ToUpper(image)}[named]
					if stored != "" {
						if _, err := w.db().Update(ctx, "templates", map[string]any{"preset": plainjson.Marshal(preset(stored))}, store.Eq("id", tp)); err != nil {
							t.Fatal(err)
						}
					}
					gone := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Gone"}).Ref
					w.do(w.owner.ID, "attachment.add", M{"task": gone, "file": image})
					w.do(w.owner.ID, "task.delete", M{"id": gone})
					for range 2 { // the second empties the trash of what the first put there
						if _, _, err := w.e.PurgeTrash(ctx, -time.Hour); err != nil {
							t.Fatal(err)
						}
					}
					if n := w.rows("files", store.Eq("id", image), store.Live); n != 1 {
						t.Fatal("the file the template holds went")
					}
				})
			})
		}
	})

	t.Run("more trashed files than a write removes all go", func(t *testing.T) {
		testdb.Each(t, func(t *testing.T, st store.Store) {
			w := newWorld(t, st)
			const n = 250
			for i := range n {
				file := w.uploaded(w.owner.ID, fmt.Sprintf("f%d.png", i), "image/png", 10)
				if _, err := w.db().Update(ctx, "files", map[string]any{"deleted_at": int64(1)}, store.Eq("id", file)); err != nil {
					t.Fatal(err)
				}
			}
			purged, keys, err := w.e.PurgeTrash(ctx, -time.Hour)
			if err != nil || purged != n || len(keys) != n {
				t.Fatalf("purged %d, %d keys, %v; want %d", purged, len(keys), err, n)
			}
		})
	})

	t.Run("what was said on a purged page or task is no longer found", func(t *testing.T) {
		testdb.Each(t, func(t *testing.T, st store.Store) {
			w := newWorld(t, st)
			w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
			page := w.do(w.owner.ID, "doc.create", M{"title": "Notes"}).Ref
			w.do(w.owner.ID, "message.create", M{"doc": page, "body": "pagecomment words"})
			task := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Gone"}).Ref
			w.do(w.owner.ID, "message.create", M{"task": task, "body": "taskcomment words"})
			w.do(w.owner.ID, "decision.open", M{"task": task, "question": "Which taskdecision?", "options": []M{{"label": "A"}, {"label": "B"}}})
			w.do(w.owner.ID, "doc.delete", M{"id": page})
			w.do(w.owner.ID, "task.delete", M{"id": task})
			if _, _, err := w.e.PurgeTrash(ctx, -time.Hour); err != nil {
				t.Fatal(err)
			}
			for _, word := range []string{"pagecomment", "taskcomment", "taskdecision"} {
				hits, err := w.db().Search(ctx, store.SearchQuery{Text: word, Viewer: w.owner.ID})
				if err != nil || len(hits) != 0 {
					t.Fatalf("%q is still found after the purge: %v %v", word, hits, err)
				}
			}
		})
	})

	t.Run("a workspace whose trash cannot be emptied keeps no other full", func(t *testing.T) {
		testdb.Each(t, func(t *testing.T, st store.Store) {
			bad, good, other := newWorld(t, st), newWorld(t, st), newWorld(t, st)
			bad.trashedPage("Bad")
			kept := []string{good.trashedPage("Good"), other.trashedPage("Other")}
			e := engine.New(failingWrites{Store: st, workspaceID: bad.ws.ID}, nil)
			purged, _, err := e.PurgeTrash(ctx, -time.Hour)
			if err == nil {
				t.Fatal("the failure was not reported")
			}
			if purged != 2 {
				t.Fatalf("purged %d, want the two pages of the other workspaces", purged)
			}
			for i, w := range []*world{good, other} {
				if n := w.rows("docs", store.Eq("id", kept[i])); n != 0 {
					t.Fatalf("the trash of %s was not emptied", w.ws.Slug)
				}
			}
		})
	})

	t.Run("a full trash is emptied in several writes", func(t *testing.T) {
		testdb.Each(t, func(t *testing.T, st store.Store) {
			w := newWorld(t, st)
			const n = 250
			for i := range n {
				w.trashedPage(fmt.Sprintf("Page %d", i))
			}
			writes := &countedWrites{Store: st}
			purged, _, err := engine.New(writes, nil).PurgeTrash(ctx, -time.Hour)
			if err != nil || purged != n {
				t.Fatalf("purged %d of %d: %v", purged, n, err)
			}
			if left := w.rows("docs"); left != 0 {
				t.Fatalf("%d pages are left", left)
			}
			if writes.n < 3 {
				t.Fatalf("%d pages went in %d writes: each write holds up the workspace's others", n, writes.n)
			}
		})
	})

	t.Run("what the writes before a failed one removed is reported", func(t *testing.T) {
		testdb.Each(t, func(t *testing.T, st store.Store) {
			w := newWorld(t, st)
			for i := range 150 {
				w.trashedPage(fmt.Sprintf("Page %d", i))
			}
			purged, _, err := engine.New(&countedWrites{Store: st, failAfter: 1}, nil).PurgeTrash(ctx, -time.Hour)
			if err == nil || purged != 100 {
				t.Fatalf("purged %d, err %v: want the first write's 100 and the failure", purged, err)
			}
		})
	})

	t.Run("what a failed workspace would have removed is not reported", func(t *testing.T) {
		testdb.Each(t, func(t *testing.T, st store.Store) {
			bad := newWorld(t, st)
			file := bad.uploaded(bad.owner.ID, "a.png", "image/png", 10)
			if _, err := bad.db().Update(ctx, "files", map[string]any{"deleted_at": int64(1)}, store.Eq("id", file)); err != nil {
				t.Fatal(err)
			}
			e := engine.New(failingWrites{Store: st, workspaceID: bad.ws.ID}, nil)
			purged, keys, err := e.PurgeTrash(ctx, -time.Hour)
			if err == nil || purged != 0 || len(keys) != 0 {
				t.Fatalf("purged %d, keys %v, err %v: a rolled-back purge must report nothing to remove", purged, keys, err)
			}
		})
	})
}

// TestRemovingWorkspacesForGood: a workspace deleted long enough ago goes
// with every row of its own, its invitations and its search entries, and
// one that cannot be removed does not keep the others.
func TestRemovingWorkspacesForGood(t *testing.T) {
	ctx := context.Background()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		bad, good := newWorld(t, st), newWorld(t, st)
		for _, w := range []*world{bad, good} {
			w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
			w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Searchable zebra"})
			invite := core.Invite{ID: id.New(), WorkspaceID: w.ws.ID, Role: core.RoleMember, TokenHash: id.New(), CreatedBy: w.owner.ID,
				CreatedAt: w.e.Now(), ExpiresAt: w.e.Now() + time.Hour.Milliseconds(), MaxUses: 1}
			if err := st.Insert(ctx, invite); err != nil {
				t.Fatal(err)
			}
			w.do(w.owner.ID, "workspace.delete", M{"confirm": w.ws.Slug})
		}
		// A person's account that names the bad workspace as its own (only
		// an agent's does) keeps that workspace from being removed.
		person := core.User{ID: id.New(), Kind: core.KindPerson, Name: "Odd", WorkspaceID: bad.ws.ID, CreatedAt: bad.e.Now(), UpdatedAt: bad.e.Now()}
		if err := st.Insert(ctx, person); err != nil {
			t.Fatal(err)
		}

		prefixes, err := good.e.PurgeWorkspaces(ctx, -time.Hour)
		if err == nil {
			t.Fatal("the workspace that could not be removed was not reported")
		}
		if len(prefixes) != 1 || prefixes[0] != good.ws.ID+"/" {
			t.Fatalf("removed %v, want only %s", prefixes, good.ws.Slug)
		}
		if n, err := st.Count(ctx, "workspaces", store.Eq("id", good.ws.ID)); err != nil || n != 0 {
			t.Fatalf("the workspace is still there (%d, %v)", n, err)
		}
		if n, err := st.Count(ctx, "invites", store.Eq("workspace_id", good.ws.ID)); err != nil || n != 0 {
			t.Fatalf("its invitation is still there (%d, %v)", n, err)
		}
		hits, err := st.In(good.ws.ID).Search(ctx, store.SearchQuery{Text: "zebra", Viewer: good.owner.ID})
		if err != nil || len(hits) != 0 {
			t.Fatalf("its search entries are still there: %v %v", hits, err)
		}
		if hits, err := st.In(bad.ws.ID).Search(ctx, store.SearchQuery{Text: "zebra", Viewer: bad.owner.ID}); err != nil || len(hits) != 1 {
			t.Fatalf("the workspace that stayed lost its search entries: %v %v", hits, err)
		}
	})
}

// TestReindexingAWorkspace: a reindex finds every row, past its first page
// too, and indexes in the workspace's writes, so one that fails leaves
// nothing it indexed behind.
func TestReindexingAWorkspace(t *testing.T) {
	ctx := context.Background()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		task := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Zebra crossing"}).Ref
		// More comments than a page, with words of their own.
		const n = 1100
		th := w.task(task).ThreadID
		err := st.Write(ctx, w.ws.ID, func(tx store.Tx) error {
			for i := range n {
				cm := core.Message{ID: id.New(), ThreadID: th, Kind: core.MessagePlain, AuthorID: w.owner.ID,
					Body: fmt.Sprintf("remark%d", i), CreatedAt: w.e.Now()}
				if err := tx.Insert(ctx, cm); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		found := func(word string) bool {
			t.Helper()
			hits, err := st.In(w.ws.ID).Search(ctx, store.SearchQuery{Text: word, Viewer: w.owner.ID})
			if err != nil {
				t.Fatal(err)
			}
			return len(hits) > 0
		}

		if err := st.In(w.ws.ID).UnindexWorkspace(ctx, w.ws.ID); err != nil {
			t.Fatal(err)
		}
		if err := engine.New(failingWrites{Store: st, workspaceID: w.ws.ID}, nil).Reindex(ctx, w.ws.ID); err == nil {
			t.Fatal("a reindex whose write failed said nothing")
		}
		if found("zebra") {
			t.Fatal("what the failed reindex indexed stayed")
		}

		if err := w.e.Reindex(ctx, w.ws.ID); err != nil {
			t.Fatal(err)
		}
		if !found("zebra") {
			t.Fatal("the task is not found")
		}
		for i := range n {
			if word := fmt.Sprintf("remark%d", i); !found(word) {
				t.Fatalf("the comment %q is not found", word)
			}
		}
	})
}

// restoredMeanwhile is a database on which a workspace is brought back
// between the purge picking it and the purge's write.
type restoredMeanwhile struct {
	store.Store
	workspaceID string
}

func (r restoredMeanwhile) Atomic(ctx context.Context, fn func(store.DB) error) error {
	if _, err := r.Store.Update(ctx, "workspaces", map[string]any{"deleted_at": nil}, store.Eq("id", r.workspaceID)); err != nil {
		return err
	}
	return r.Store.Atomic(ctx, fn)
}

// TestAWorkspaceIsRemovedForGoodOnlyAsItWasPicked: one brought back after
// the purge picked it stays whole and its files stay; one whose agent made
// an invitation goes all the same.
func TestAWorkspaceIsRemovedForGoodOnlyAsItWasPicked(t *testing.T) {
	ctx := context.Background()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		back, gone := newWorld(t, st), newWorld(t, st)
		for _, w := range []*world{back, gone} {
			w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
			w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Kept"})
		}
		w := gone
		invite := core.Invite{ID: id.New(), WorkspaceID: w.ws.ID, Role: core.RoleMember, TokenHash: id.New(), CreatedBy: w.agent("inviter"),
			CreatedAt: w.e.Now(), ExpiresAt: w.e.Now() + time.Hour.Milliseconds(), MaxUses: 1}
		if err := st.Insert(ctx, invite); err != nil {
			t.Fatal(err)
		}
		for _, w := range []*world{back, gone} {
			w.do(w.owner.ID, "workspace.delete", M{"confirm": w.ws.Slug})
		}

		e := engine.New(restoredMeanwhile{Store: st, workspaceID: back.ws.ID}, nil)
		prefixes, err := e.PurgeWorkspaces(ctx, -time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if len(prefixes) != 1 || prefixes[0] != gone.ws.ID+"/" {
			t.Fatalf("removed %v, want only %s", prefixes, gone.ws.Slug)
		}
		if n := back.rows("tasks"); n != 1 {
			t.Fatalf("the workspace brought back has %d tasks", n)
		}
		if n, err := st.Count(ctx, "workspaces", store.Eq("id", gone.ws.ID)); err != nil || n != 0 {
			t.Fatalf("the workspace whose agent invited is still there (%d, %v)", n, err)
		}
	})
}

// recheckFails is a database whose writes to workspaces fail inside a
// transaction: the purge's recheck of a workspace it picked.
type recheckFails struct{ store.Store }

func (r recheckFails) Atomic(ctx context.Context, fn func(store.DB) error) error {
	return r.Store.Atomic(ctx, func(db store.DB) error { return fn(failingWorkspaceUpdates{db}) })
}

type failingWorkspaceUpdates struct{ store.DB }

func (f failingWorkspaceUpdates) Update(ctx context.Context, table string, set map[string]any, where ...store.Cond) (int64, error) {
	if table == "workspaces" {
		return 0, errors.New("the database is not answering")
	}
	return f.DB.Update(ctx, table, set, where...)
}

// TestAPurgeWhoseRecheckFailsSaysSo: a workspace whose recheck fails is
// reported as not removed, not taken as brought back and passed over in
// silence.
func TestAPurgeWhoseRecheckFailsSaysSo(t *testing.T) {
	ctx := context.Background()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "workspace.delete", M{"confirm": w.ws.Slug})
		prefixes, err := engine.New(recheckFails{st}, nil).PurgeWorkspaces(ctx, -time.Hour)
		if err == nil || !strings.Contains(err.Error(), "not answering") || len(prefixes) != 0 {
			t.Fatalf("removed %v, error %v; want the recheck's error", prefixes, err)
		}
		if n, err := st.Count(ctx, "workspaces", store.Eq("id", w.ws.ID)); err != nil || n != 1 {
			t.Fatalf("the workspace is gone (%d, %v)", n, err)
		}
	})
}

// privateMeanwhile is a database on which a page is made private, as its
// owner would, between a reindex's writes: after the pages are indexed and
// before the comments are.
type privateMeanwhile struct {
	store.Store
	page, owner string
	writes      int
}

func (p *privateMeanwhile) Write(ctx context.Context, workspaceID string, fn func(store.Tx) error) error {
	p.writes++
	if p.writes == 3 {
		if _, err := p.Store.Update(ctx, "docs", map[string]any{"owner_id": p.owner}, store.Eq("id", p.page)); err != nil {
			return err
		}
	}
	return p.Store.Write(ctx, workspaceID, fn)
}

// TestAReindexPlacesWhatWasSaidAsItsPageIsNow: a page made private while a
// reindex runs keeps its comments from others, whatever page of rows the
// reindex had reached.
func TestAReindexPlacesWhatWasSaidAsItsPageIsNow(t *testing.T) {
	ctx := context.Background()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		bob := w.person("bob")
		page := w.do(w.owner.ID, "doc.create", M{"title": "Plans"}).Ref
		w.do(w.owner.ID, "message.create", M{"doc": page, "body": "secretive words"})
		if err := st.In(w.ws.ID).UnindexWorkspace(ctx, w.ws.ID); err != nil {
			t.Fatal(err)
		}
		if err := engine.New(&privateMeanwhile{Store: st, page: page, owner: w.owner.ID}, nil).Reindex(ctx, w.ws.ID); err != nil {
			t.Fatal(err)
		}
		if w.searchFinds(bob, "secretive", page) {
			t.Fatal("another member finds what was said on the page made private")
		}
		if !w.searchFinds(w.owner.ID, "secretive", page) {
			t.Fatal("the page's owner does not find it")
		}
	})
}

// TestAPurgedTasksTreesAndOperationsStayWithTheirSource: a task's purge
// keeps its ended trees and its operations without it, and a tree so kept
// is pruned once its time is up only when no operation names it (design
// note v3.2, 2.9).
func TestAPurgedTasksTreesAndOperationsStayWithTheirSource(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		comp := w.ready("SVA")
		for _, title := range []string{"Draw the boss", "Draw the hero"} {
			w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": title})
		}
		w.tree(comp, "SVA-1", 0, false, true)
		w.tree(comp, "SVA-2", 0, false, true)
		var named core.Worktree
		if err := w.db().Get(w.ctx(), &named, store.Eq("task_id", w.task("SVA-2").ID)); err != nil {
			t.Fatal(err)
		}
		now := w.e.Now()
		op := core.Operation{ID: id.New(), Kind: core.OpRemove, Origin: core.OpByPerson, SourceID: named.SourceID, WorktreeID: named.ID,
			TaskID: named.TaskID, Binding: 1, State: core.OpDone, Step: "branch_deleted", Steps: 1, Outcome: "removed", AskedBy: w.owner.ID,
			RequestID: id.New(), Intent: strings.Repeat("a", 64), CreatedAt: now, StartedAt: now, EndedAt: now, UpdatedSeq: 1}
		if err := w.db().Insert(w.ctx(), op); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"SVA-1", "SVA-2"} {
			w.do(w.owner.ID, "task.delete", M{"id": key})
		}
		k.pass(31 * 24 * time.Hour)
		if _, _, err := w.e.PurgeTrash(w.ctx(), 30*24*time.Hour); err != nil {
			t.Fatal(err)
		}
		var trees []core.Worktree
		if err := w.db().List(w.ctx(), &trees, store.Q{}); err != nil || len(trees) != 2 || trees[0].TaskID != "" || trees[1].TaskID != "" {
			t.Fatalf("trees after their tasks' purge: %+v, %v", trees, err)
		}
		if err := w.db().Get(w.ctx(), &op, store.Eq("id", op.ID)); err != nil || op.TaskID != "" {
			t.Fatalf("the operation after its task's purge: %+v, %v", op, err)
		}
		if err := w.e.PruneRunRecords(w.ctx()); err != nil {
			t.Fatal(err)
		}
		if err := w.db().List(w.ctx(), &trees, store.Q{}); err != nil || len(trees) != 1 || trees[0].ID != named.ID {
			t.Fatalf("trees after the prune: %+v, %v", trees, err)
		}
	})
}
