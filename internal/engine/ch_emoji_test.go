package engine_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// uploaded stores a file of this workspace that by uploaded, ready, as an
// upload leaves it: with the size of a picture when it is a raster image.
func (w *world) uploaded(by, name, contentType string, size int64) string {
	w.t.Helper()
	f := core.File{ID: id.New(), WorkspaceID: w.ws.ID, Name: name, ContentType: contentType, Size: size, StorageKey: "k/" + id.New(),
		State: core.FileReady, UploadedBy: by, CreatedAt: w.e.Now()}
	if contentType != "image/svg+xml" && strings.HasPrefix(contentType, "image/") {
		f.Width, f.Height = 32, 32
	}
	if err := w.st.Write(context.Background(), w.ws.ID, func(tx store.Tx) error { return tx.Insert(context.Background(), f) }); err != nil {
		w.t.Fatal(err)
	}
	return f.ID
}

func (w *world) emoji(ref string) core.CustomEmoji {
	w.t.Helper()
	var e core.CustomEmoji
	if err := w.db().Get(context.Background(), &e, store.Eq("id", ref)); err != nil {
		w.t.Fatal(err)
	}
	return e
}

// TestAWorkspaceKeepsEmojiOfItsOwn: any member adds an emoji under a name
// no other has, from an image of this workspace that is small enough; the
// one who added it or an admin takes it away and puts it back, and its
// name is free while it is in the trash.
func TestAWorkspaceKeepsEmojiOfItsOwn(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		bob, eve := w.person("bob"), w.person("eve")

		made := w.do(bob, "emoji.create", M{"name": ":Party-Parrot:", "file": w.uploaded(bob, "parrot.gif", "image/gif", 2048)}).Ref
		if e := w.emoji(made); e.Name != "party-parrot" || e.CreatedBy != bob {
			t.Errorf("made %+v", e)
		}

		t.Run("a name is one emoji's", func(t *testing.T) {
			w.refused(engine.CodeConflict, eve, "emoji.create", M{"name": "party-parrot", "file": w.uploaded(eve, "p.png", "image/png", 10)})
			if e := w.refused(engine.CodeInvalid, eve, "emoji.create", M{"name": "party parrot!", "file": w.uploaded(eve, "p.png", "image/png", 10)}); e.Field != "name" {
				t.Errorf("a name with a space: %+v", e)
			}
		})
		t.Run("its image is a small picture of this workspace", func(t *testing.T) {
			if e := w.refused(engine.CodeInvalid, eve, "emoji.create", M{"name": "notes", "file": w.uploaded(eve, "notes.pdf", "application/pdf", 10)}); e.Field != "file" {
				t.Errorf("a PDF: %+v", e)
			}
			w.refused(engine.CodeInvalid, eve, "emoji.create", M{"name": "script", "file": w.uploaded(eve, "x.svg", "image/svg+xml", 10)})
			w.refused(engine.CodeInvalid, eve, "emoji.create", M{"name": "huge", "file": w.uploaded(eve, "huge.png", "image/png", 4<<20)})
			other := newWorld(t, st)
			w.refused(engine.CodeNotFound, eve, "emoji.create", M{"name": "theirs", "file": other.uploaded(other.owner.ID, "theirs.png", "image/png", 10)})
		})
		t.Run("the one who added it or an admin takes it away and puts it back", func(t *testing.T) {
			w.refused(engine.CodeForbidden, eve, "emoji.delete", M{"id": made})
			w.do(bob, "emoji.delete", M{"id": made})
			if w.emoji(made).DeletedAt == 0 {
				t.Fatal("not in the trash")
			}
			again := w.do(eve, "emoji.create", M{"name": "party-parrot", "file": w.uploaded(eve, "p2.png", "image/png", 10)}).Ref
			w.refused(engine.CodeConflict, w.owner.ID, "emoji.restore", M{"id": made})
			w.do(eve, "emoji.delete", M{"id": again})
			w.do(w.owner.ID, "emoji.restore", M{"id": made})
			if w.emoji(made).DeletedAt != 0 {
				t.Error("not put back")
			}
		})
	})
}

// TestAnIconMayBeACustomEmoji: a project's, an epic's and a page's icon
// takes emoji:ID or :name: of an emoji of this workspace out of the trash,
// kept as emoji:ID; any other text is kept as it is sent.
func TestAnIconMayBeACustomEmoji(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		lion := w.do(w.owner.ID, "emoji.create", M{"name": "lion", "file": w.uploaded(w.owner.ID, "lion.png", "image/png", 10)}).Ref
		icon := core.CustomEmojiIcon + lion

		pid := w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Savanna", "icon": ":lion:"}).Ref
		var project core.Project
		if err := w.db().Get(context.Background(), &project, store.Eq("id", pid)); err != nil || project.Icon != icon {
			t.Errorf("a project made with :lion: has the icon %q (%v)", project.Icon, err)
		}
		epic := w.do(w.owner.ID, "epic.create", M{"project": "SVA", "name": "Herds", "icon": icon}).Ref
		w.do(w.owner.ID, "epic.update", M{"id": epic, "icon": ":LION:"})
		var e core.Epic
		if err := w.db().Get(context.Background(), &e, store.Eq("id", epic)); err != nil || e.Icon != icon {
			t.Errorf("an epic given :LION: has the icon %q (%v)", e.Icon, err)
		}
		page := w.do(w.owner.ID, "doc.create", M{"title": "Notes", "icon": "🦁"}).Ref
		w.do(w.owner.ID, "doc.update", M{"id": page, "icon": icon})

		if e := w.refused(engine.CodeInvalid, w.owner.ID, "project.update", M{"id": "SVA", "icon": ":tiger:"}); e.Field != "icon" {
			t.Errorf("an emoji there is none of: %+v", e)
		}
		w.refused(engine.CodeInvalid, w.owner.ID, "doc.update", M{"id": page, "icon": core.CustomEmojiIcon + id.New()})
		w.do(w.owner.ID, "emoji.delete", M{"id": lion})
		w.refused(engine.CodeInvalid, w.owner.ID, "epic.create", M{"project": "SVA", "name": "Lions", "icon": ":lion:"})
		// What has it as its icon keeps it: it falls back to letters where it is shown.
		if err := w.db().Get(context.Background(), &project, store.Eq("id", pid)); err != nil || project.Icon != icon {
			t.Errorf("a project whose emoji went to the trash has the icon %q (%v)", project.Icon, err)
		}
	})
}

// TestAnEmojiIsMadeOnlyOfAFreshUploadOfOnesOwn: an emoji's image is every
// member's, so it is made only of a file its maker uploaded that is shown
// nowhere else, named by its id: not of an image another member keeps on a
// private page, not of one's own image already on a page, nor by a name.
func TestAnEmojiIsMadeOnlyOfAFreshUploadOfOnesOwn(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		bob, eve := w.person("bob"), w.person("eve")
		diary := w.do(eve, "doc.create", M{"title": "Diary", "private": true}).Ref
		secret := w.uploaded(eve, "screenshot.png", "image/png", 10)
		w.do(eve, "attachment.add", M{"doc": diary, "file": secret})

		w.refused(engine.CodeNotFound, bob, "emoji.create", M{"name": "leak", "file": secret})
		w.refused(engine.CodeNotFound, bob, "emoji.create", M{"name": "leak", "file": "screenshot.png"})
		w.refused(engine.CodeInvalid, eve, "emoji.create", M{"name": "mine", "file": secret})
		w.do(eve, "emoji.create", M{"name": "mine", "file": w.uploaded(eve, "fresh.png", "image/png", 10)})
	})
}

// TestAnEmojisImageStaysWhileTheEmojiIsThere: a file that is an emoji's
// image and is also attached somewhere is not put in the trash when that
// attachment is removed, nor purged with the trash, while the emoji is
// there, in the trash or not.
func TestAnEmojisImageStaysWhileTheEmojiIsThere(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Savanna"})
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Logo"})
		file := w.uploaded(w.owner.ID, "logo.png", "image/png", 10)
		lion := w.do(w.owner.ID, "emoji.create", M{"name": "lion", "file": file}).Ref
		at := w.do(w.owner.ID, "attachment.add", M{"task": "SVA-1", "file": file}).Ref
		w.do(w.owner.ID, "attachment.remove", M{"id": at})
		w.do(w.owner.ID, "emoji.delete", M{"id": lion})

		var f core.File
		if err := w.db().Get(context.Background(), &f, store.Eq("id", file)); err != nil || f.DeletedAt != 0 {
			t.Fatalf("the emoji's image after its attachment was removed: %+v (%v)", f, err)
		}
		if _, _, err := w.e.PurgeTrash(context.Background(), -time.Hour); err != nil {
			t.Fatal(err)
		}
		if err := w.db().Get(context.Background(), &f, store.Eq("id", file)); err != nil {
			t.Errorf("the emoji's image was purged: %v", err)
		}
	})
}

// TestAnIconKeptAsItWasDoesNotStopAnEdit: an icon sent unchanged with an
// edit is not read again, so one whose emoji went to the trash since does
// not refuse a change to a project's, an epic's or a page's other fields.
func TestAnIconKeptAsItWasDoesNotStopAnEdit(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		lion := w.do(w.owner.ID, "emoji.create", M{"name": "lion", "file": w.uploaded(w.owner.ID, "lion.png", "image/png", 10)}).Ref
		icon := core.CustomEmojiIcon + lion
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Savanna", "icon": icon})
		epic := w.do(w.owner.ID, "epic.create", M{"project": "SVA", "name": "Herds", "icon": icon}).Ref
		page := w.do(w.owner.ID, "doc.create", M{"title": "Notes", "icon": icon}).Ref
		w.do(w.owner.ID, "emoji.delete", M{"id": lion})

		w.do(w.owner.ID, "project.update", M{"id": "SVA", "icon": icon, "description": "Lions"})
		w.do(w.owner.ID, "epic.update", M{"id": epic, "icon": icon, "name": "Prides"})
		w.do(w.owner.ID, "doc.update", M{"id": page, "icon": icon, "title": "Lion notes"})
		w.refused(engine.CodeInvalid, w.owner.ID, "epic.update", M{"id": epic, "icon": ":lion:"})
	})
}

// TestAnEmojisImageMustBeAPicture: a file sent as a PNG that did not
// decode as a picture when it was uploaded (an SVG named .png) is not an
// emoji's image.
func TestAnEmojisImageMustBeAPicture(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		f := core.File{ID: id.New(), WorkspaceID: w.ws.ID, Name: "logo.png", ContentType: "image/png", Size: 10, StorageKey: "k/" + id.New(),
			State: core.FileReady, UploadedBy: w.owner.ID, CreatedAt: w.e.Now()}
		if err := w.st.Write(context.Background(), w.ws.ID, func(tx store.Tx) error { return tx.Insert(context.Background(), f) }); err != nil {
			t.Fatal(err)
		}
		if e := w.refused(engine.CodeInvalid, w.owner.ID, "emoji.create", M{"name": "logo", "file": f.ID}); e.Field != "file" {
			t.Errorf("a file that is no picture: %+v", e)
		}
	})
}
