package server

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/blob"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/plainjson"
	"github.com/agrigoryan/quadit/internal/settings"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestARemovalQueuedBeforeARestoreLeavesWhatItBroughtBack: the bytes a
// purge queued to remove a day later stay when a file row names them again
// by then, as bringing a task or page back from a backup does; the others
// go.
func TestARemovalQueuedBeforeARestoreLeavesWhatItBroughtBack(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	disk, err := blob.NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{st: testdb.SQLite(t), log: slog.New(slog.DiscardHandler), files: disk}
	ws, me := id.New(), id.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.st.Insert(ctx, core.Workspace{ID: ws, Slug: "w" + ws[len(ws)-8:], Name: "W", CreatedAt: 1, UpdatedAt: 1}))
	must(s.st.Insert(ctx, core.User{ID: me, Kind: "person", Name: "Me", Email: me + "@example.com", CreatedAt: 1, UpdatedAt: 1}))
	back := core.File{ID: id.New(), WorkspaceID: ws, Name: "back.png", ContentType: "image/png", Size: 4, State: "ready", UploadedBy: me, CreatedAt: 1}
	back.StorageKey, back.PreviewKey = ws+"/"+back.ID, ws+"/"+back.ID+".preview"
	gone := ws + "/" + id.New()
	for _, key := range []string{back.StorageKey, back.PreviewKey, gone} {
		must(disk.Put(ctx, key, strings.NewReader("data"), ""))
	}
	must(s.st.Insert(ctx, back))

	job := core.Job{ID: id.New(), Kind: "files.remove", Payload: plainjson.Marshal(filesRemoval{Keys: []string{back.StorageKey, back.PreviewKey, gone}})}
	must(s.jobRemoveFiles(ctx, job))
	for key, want := range map[string]bool{back.StorageKey: true, back.PreviewKey: true, gone: false} {
		r, _, err := disk.Open(ctx, key)
		if err == nil {
			r.Close()
		}
		if there := err == nil; there != want {
			t.Errorf("%s is there: %v, want %v", key, there, want)
		}
	}
}

// TestTheDailyPurgeIsQueuedOnceADay: once today's emptying of the trash
// has run, the schedule's later passes that day do not queue it again.
func TestTheDailyPurgeIsQueuedOnceADay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := testdb.SQLite(t)
	s := &Server{st: st, log: slog.New(slog.DiscardHandler)}
	s.settings = settings.New(st, nil, s.log, s.settingKinds())
	s.queueScheduled(ctx)
	if _, err := st.Update(ctx, "jobs", map[string]any{"done_at": time.Now().UnixMilli()}, store.Eq("kind", "trash.purge")); err != nil {
		t.Fatal(err)
	}
	s.queueScheduled(ctx)
	if n, err := st.Count(ctx, "jobs", store.Eq("kind", "trash.purge")); err != nil || n != 1 {
		t.Fatalf("today's purge is queued %d times (%v)", n, err)
	}
}
