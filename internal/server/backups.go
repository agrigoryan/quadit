package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/backup"
	"github.com/agrigoryan/quadit/internal/blob"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/plainjson"
	"github.com/agrigoryan/quadit/internal/store"
)

// Backups on a schedule and on request, their copies where the setting
// says, restoring one item from a backup, and the daily emptying of the
// trash.

// backupRoutes are the routes of the install's backups.
func (s *Server) backupRoutes() []route {
	return []route{
		{"GET /api/v1/admin/backups", s.signedIn(s.installAdmin(s.handleListBackups)), "The backups taken.", "", "install"},
		{"POST /api/v1/admin/backups", s.signedIn(s.installAdmin(s.handleCreateBackup)), "Take a backup now.", "", "install"},
		{"POST /api/v1/admin/backups/{id}/restore-item", s.signedIn(s.installAdmin(s.handleRestoreItemFromBackup)), "Bring one task or page back from a backup, as it was then. Body: {workspace, task} or {workspace, doc}.", "", "install"},
		{"GET /api/v1/admin/backups/{id}/download", s.signedIn(s.installAdmin(s.handleDownloadBackup)), "Download a backup archive.", "", "install"},
	}
}

// How long what is thrown away is kept.
const (
	trashKeep        = 30 * 24 * time.Hour // the trash, and deleted workspaces
	oneTimeTokenKeep = 24 * time.Hour      // one-time secrets, after they expire
	endedSessionKeep = 7 * 24 * time.Hour  // sessions, after they end
	// removedFileKeep is how long file storage keeps a file once no row
	// names it: longer than a backup takes, so one that read the rows
	// before they went still finds the file to copy (package backup).
	removedFileKeep    = 24 * time.Hour
	defaultBackupsKept = 14
)

// jobBackup writes the scheduled backup.
func (s *Server) jobBackup(ctx context.Context, _ core.Job) error {
	_, err := s.runBackup(ctx)
	return err
}

// jobPurgeTrash empties the trash of what is over 30 days old, removes the
// workspaces deleted that long ago, and drops old one-time secrets, ended
// sessions, and ended runs' tokens and report records. The rows go now and their stored files a day later
// (removedFileKeep, jobRemoveFiles); a removal that cannot be queued is
// logged, as nothing would find those files again.
func (s *Server) jobPurgeTrash(ctx context.Context, _ core.Job) error {
	n, keys, err := s.eng.PurgeTrash(ctx, trashKeep)
	if n > 0 {
		s.log.Info("emptied the trash", "items", n)
	}
	// Workspaces deleted a month ago go for good, with their files.
	prefixes, werr := s.eng.PurgeWorkspaces(ctx, trashKeep)
	if len(prefixes) > 0 {
		s.log.Info("removed deleted workspaces for good", "workspaces", len(prefixes))
	}
	if len(keys) > 0 || len(prefixes) > 0 {
		removal := filesRemoval{Keys: keys, Prefixes: prefixes}
		if qerr := s.enqueue(ctx, core.Job{Kind: "files.remove", Payload: plainjson.Marshal(removal), RunAt: time.Now().Add(removedFileKeep).UnixMilli()}); qerr != nil {
			s.log.Error("queueing the removal of purged files; they are left behind", "files", len(keys), "workspaces", len(prefixes), "err", qerr)
		}
	}
	err = errors.Join(err, werr)
	// Old one-time secrets and ended sessions go too.
	now := time.Now().UnixMilli()
	if _, derr := s.st.Delete(ctx, "one_time_tokens", store.Lt("expires_at", now-oneTimeTokenKeep.Milliseconds())); derr != nil {
		s.log.Warn("dropping old one-time secrets; tried again tomorrow", "err", derr)
	}
	if _, derr := s.st.Delete(ctx, "sessions", store.Lt("expires_at", now-endedSessionKeep.Milliseconds())); derr != nil {
		s.log.Warn("dropping ended sessions; tried again tomorrow", "err", derr)
	}
	if _, derr := s.st.Delete(ctx, "jobs", store.NotNull("done_at"), store.Lt("done_at", now-jobKeep.Milliseconds())); derr != nil {
		s.log.Warn("dropping old finished jobs; tried again tomorrow", "err", derr)
	}
	if derr := s.eng.PruneRunRecords(ctx); derr != nil {
		s.log.Warn("dropping ended runs' tokens and report records; tried again tomorrow", "err", derr)
	}
	return err
}

// filesRemoval is a files.remove job: stored files no row names any more,
// by key, and every file under a prefix (a workspace purged).
type filesRemoval struct {
	Keys     []string `json:"keys,omitempty"`
	Prefixes []string `json:"prefixes,omitempty"`
}

// jobRemoveFiles removes the stored files a purge left a day before. A
// file that cannot be removed fails the job, which is tried again; one
// already gone is removed. One a file row names again by then, as bringing
// a task or page back from a backup does, stays.
func (s *Server) jobRemoveFiles(ctx context.Context, j core.Job) error {
	var removal filesRemoval
	if err := json.Unmarshal(j.Payload, &removal); err != nil {
		return fmt.Errorf("the job's payload: %w", err)
	}
	keys := removal.Keys
	for _, prefix := range removal.Prefixes {
		if err := s.fileStore().List(ctx, prefix, func(key string, _ int64) error { keys = append(keys, key); return nil }); err != nil {
			return fmt.Errorf("listing the files of a purged workspace: %w", err)
		}
	}
	named, err := s.namedFiles(ctx, keys)
	if err != nil {
		return err
	}
	var failed []error
	for _, key := range keys {
		if named[key] {
			continue
		}
		if err := s.fileStore().Delete(ctx, key); err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", key, err))
		}
	}
	return errors.Join(failed...)
}

// namedFiles are those of keys that a file row names, as its bytes or its
// preview, read a few hundred keys at a time.
func (s *Server) namedFiles(ctx context.Context, keys []string) (map[string]bool, error) {
	named := map[string]bool{}
	for chunk := range slices.Chunk(keys, 500) {
		var rows []core.File
		if err := s.st.List(ctx, &rows, store.Where(store.Either(store.In("storage_key", chunk), store.In("preview_key", chunk)))); err != nil {
			return nil, fmt.Errorf("finding which files are named again: %w", err)
		}
		for _, f := range rows {
			named[f.StorageKey], named[f.PreviewKey] = true, true
		}
	}
	return named, nil
}

// backupSetting is the "backup" setting of the admin area.
type backupSetting struct {
	Enabled bool       `json:"enabled"`
	Hour    int        `json:"hour"` // hour of the day, UTC, to run at
	Keep    int        `json:"keep"` // how many to keep, here and where they are copied; default 14
	CopyTo  backupCopy `json:"copy_to"`
}

// kept is how many backups to keep.
func (bs backupSetting) kept() int {
	if bs.Keep <= 0 {
		return defaultBackupsKept
	}
	return bs.Keep
}

// backupCopy is where every backup is also copied, which is how backups
// get off the machine that holds the data.
type backupCopy struct {
	// Kind is "" (nowhere), "files" (the install's file storage, under
	// backups/), "folder" (Folder) or "bucket" (Bucket).
	Kind string `json:"kind"`
	// Folder is an absolute path on the server: a mounted or synced drive.
	Folder string `json:"folder"`
	// Bucket is a cloud store of the backups' own, set as file storage is.
	Bucket blob.Config `json:"bucket"`
}

// openBackupCopy opens where a backup is copied: the store, and the key
// prefix the copies go under in it. Nowhere is a nil store. An error is
// worded to follow "cannot be copied to" and backupCopyWhere.
func (s *Server) openBackupCopy(ctx context.Context, bc backupCopy) (blob.Store, string, error) {
	switch bc.Kind {
	case "":
		return nil, "", nil
	case "files":
		return s.fileStore(), "backups/", nil
	case "folder":
		if !filepath.IsAbs(bc.Folder) {
			return nil, "", errors.New("it must be an absolute path on the server")
		}
		return &blob.Disk{Root: bc.Folder}, "", nil
	case "bucket":
		if bc.Bucket.Kind == "" || bc.Bucket.Kind == "disk" {
			return nil, "", fmt.Errorf("its kind must be s3, gcs or azure, not %q", bc.Bucket.Kind)
		}
		store, err := blob.Open(ctx, bc.Bucket, s.cfg.DataDir)
		return store, "", err
	default:
		return nil, "", errors.New(`a backup is copied to "files", a "folder" or a "bucket"`)
	}
}

// backupCopyWhere names where a backup is copied, for a message.
func backupCopyWhere(bc backupCopy) string {
	switch bc.Kind {
	case "files":
		return "file storage"
	case "folder":
		return "the folder " + bc.Folder
	case "bucket":
		if bc.Bucket.Bucket == "" {
			return "a bucket"
		}
		return "the " + bc.Bucket.Kind + " bucket " + bc.Bucket.Bucket
	default:
		return strconv.Quote(bc.Kind)
	}
}

// backupFolderMark is the file put in a folder when it is chosen for the
// copies of backups. A copy goes only to a folder that has it: a drive that
// is not mounted leaves its mount point there, empty, on the disk the copy
// was meant to leave.
const backupFolderMark = ".quadit-backups"

// checkBackupSetting tries where a new "backup" setting copies backups to
// before it is kept: the place must be there and take a write. A folder is
// marked as chosen (backupFolderMark).
func (s *Server) checkBackupSetting(ctx context.Context, value json.RawMessage) error {
	var bs backupSetting
	if err := json.Unmarshal(value, &bs); err != nil {
		return errBad("%v", err)
	}
	store, _, err := s.openBackupCopy(ctx, bs.CopyTo)
	if err == nil && store != nil {
		err = blob.Writable(ctx, store)
	}
	if err == nil && bs.CopyTo.Kind == "folder" {
		err = store.Put(ctx, backupFolderMark, strings.NewReader("Quadit copies its backups here.\n"), "text/plain")
	}
	if err != nil {
		return errBad("backups cannot be copied to %s: %v", backupCopyWhere(bs.CopyTo), err)
	}
	return nil
}

// copyBackup copies a verified backup's file where the setting says, and
// then drops the copies there beyond the number to keep. Older copies are
// dropped only once the new one is there.
func (s *Server) copyBackup(ctx context.Context, bs backupSetting, path string) error {
	store, dir, err := s.openBackupCopy(ctx, bs.CopyTo)
	if err == nil && bs.CopyTo.Kind == "folder" {
		err = backupFolderMarked(ctx, store)
	}
	if err == nil {
		err = backup.Copy(ctx, path, store, dir)
	}
	if err != nil {
		return fmt.Errorf("copying the backup to %s: %w", backupCopyWhere(bs.CopyTo), err)
	}
	if err := backup.DropOldCopies(ctx, store, dir, bs.kept()); err != nil {
		s.log.Warn("dropping old copies of backups; tried again after the next backup", "to", backupCopyWhere(bs.CopyTo), "err", err)
	}
	return nil
}

// backupFolderMarked refuses a folder that was not chosen for backups: it
// has no backupFolderMark.
func backupFolderMarked(ctx context.Context, folder blob.Store) error {
	f, _, err := folder.Open(ctx, backupFolderMark)
	if errors.Is(err, blob.ErrNotFound) {
		return fmt.Errorf("it has no %s file, which saving the setting puts there: is the drive mounted?", backupFolderMark)
	}
	if err != nil {
		return err
	}
	return f.Close()
}

// runSchedule starts the daily jobs: a backup when they are turned on, and
// emptying the trash of what is over 30 days old.
func (s *Server) runSchedule(ctx context.Context) {
	tick := time.NewTicker(5 * time.Minute)
	defer tick.Stop()
	for {
		s.survive("the schedule", func() { s.queueScheduled(ctx) })
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// queueScheduled queues today's emptying of the trash, and today's backup
// once its hour has come, unless they are queued or done.
func (s *Server) queueScheduled(ctx context.Context) {
	now := time.Now().UTC()
	day := now.Format("2006-01-02")
	// Its id is the day's, so a pass after it ran finds it in the queue,
	// done, and queues it no more.
	if err := s.enqueue(ctx, core.Job{ID: id.From("trash.purge", day), Kind: "trash.purge", Dedupe: "trash.purge:" + day, RunAt: now.UnixMilli()}); err != nil {
		s.log.Error("the daily emptying of the trash; queued again on the next pass", "err", err)
	}
	var bs backupSetting
	if !s.settings.Get(ctx, "backup", &bs) || !bs.Enabled || now.Hour() < bs.Hour {
		return
	}
	var today []core.Backup
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).UnixMilli()
	if err := s.st.List(ctx, &today, store.Q{Where: []store.Cond{store.Gte("started_at", start)}, Limit: 1}); err == nil && len(today) == 0 {
		if err := s.enqueue(ctx, core.Job{Kind: "backup", Dedupe: "backup:" + day, RunAt: now.UnixMilli()}); err != nil {
			s.log.Error("the daily backup; queued again on the next pass", "err", err)
		}
	}
}

// backupDir is where archives are written.
func (s *Server) backupDir() string { return filepath.Join(s.cfg.DataDir, "backups") }

// runBackup writes an archive, reads it back to verify it, records it, and
// drops the oldest beyond the number to keep.
func (s *Server) runBackup(ctx context.Context) (core.Backup, error) {
	var setting backupSetting
	s.settings.Get(ctx, "backup", &setting)
	b := core.Backup{ID: id.New(), StartedAt: time.Now().UnixMilli()}
	if err := os.MkdirAll(s.backupDir(), 0o750); err != nil {
		return b, err
	}
	out, err := backup.NewFile(s.backupDir(), time.Now())
	if err != nil {
		return b, err
	}
	path := out.Name()
	b.Location = path
	if err := s.st.Insert(ctx, b); err != nil {
		_ = out.Close()     // nothing was written to it
		_ = os.Remove(path) // a backup with no record is not kept
		return b, err
	}

	// finish records how the backup ended. A failed one's archive is
	// removed. The record is written even when ctx has ended, so it does not
	// stay unfinished.
	finish := func(err error) (core.Backup, error) {
		b.FinishedAt = time.Now().UnixMilli()
		set := map[string]any{"finished_at": b.FinishedAt, "size": b.Size, "sha256": b.SHA256, "verified_at": b.VerifiedAt, "location": b.Location,
			"copied_at": b.CopiedAt, "copy_error": b.CopyError}
		if err != nil {
			b.Error = oneLine(err.Error(), lastErrorSize)
			set["error"] = b.Error
			os.Remove(path)
			s.log.Error("backup failed", "err", err)
		}
		if _, uerr := s.st.Update(context.WithoutCancel(ctx), "backups", set, store.Eq("id", b.ID)); uerr != nil {
			s.log.Error("recording how a backup ended", "backup", b.ID, "err", uerr)
		}
		return b, err
	}

	// Write the archive, noting its size and checksum.
	h := sha256.New()
	m, err := backup.Write(ctx, s.st, s.fileStore(), s.sealer, s.cfg.Version, io.MultiWriter(out, h))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return finish(err)
	}
	if len(m.Missing) > 0 {
		s.log.Warn("backup: stored files the database names are not in file storage, so they are not in the archive", "files", m.Missing)
	}
	info, err := os.Stat(path)
	if err != nil {
		return finish(err)
	}
	b.Size, b.SHA256 = info.Size(), hex.EncodeToString(h.Sum(nil))

	// Read it back: a backup that cannot be read back is not a backup.
	in, err := os.Open(path)
	if err != nil {
		return finish(err)
	}
	_, err = backup.Verify(in)
	in.Close()
	if err != nil {
		return finish(fmt.Errorf("the archive did not verify: %w", err))
	}
	b.VerifiedAt = time.Now().UnixMilli()

	// Copy it where the setting says, which is how a backup gets off the
	// machine. A copy that fails leaves the backup as it is, with why on
	// its record for the admin to see; the next backup tries again.
	if setting.CopyTo.Kind != "" {
		if err := s.copyBackup(ctx, setting, path); err != nil {
			b.CopyError = oneLine(err.Error(), lastErrorSize)
			s.log.Error("backup written and verified, but not copied", "err", err)
		} else {
			b.CopiedAt = time.Now().UnixMilli()
		}
	}

	s.dropOldBackups(ctx, setting)
	s.log.Info("backup written and verified", "file", path, "bytes", b.Size)
	return finish(nil)
}

// dropOldBackups keeps the newest few archives the setting asks for and
// removes the rest, with their records; their copies are dropped where
// they were copied (copyBackup). What cannot be removed is logged and
// tried again after the next backup.
func (s *Server) dropOldBackups(ctx context.Context, setting backupSetting) {
	keep := setting.kept()
	dir := s.backupDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		s.log.Warn("listing old backups to drop", "err", err)
		return
	}
	var names []string
	for _, e := range entries {
		if backup.IsFile(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for ; len(names) > keep; names = names[1:] {
		old := filepath.Join(dir, names[0])
		if err := os.Remove(old); err != nil {
			s.log.Warn("dropping an old backup", "file", old, "err", err)
			continue
		}
		if _, err := s.st.Delete(ctx, "backups", store.Eq("location", old)); err != nil {
			s.log.Warn("dropping the record of an old backup", "file", old, "err", err)
		}
	}
}

// handleListBackups lists the newest backups, and the folder they are in.
// The schedule is the "backup" setting, read with the settings.
func (s *Server) handleListBackups(x *c) error {
	var list []core.Backup
	if err := s.st.List(x.ctx(), &list, store.Q{Order: "-started_at", Limit: 100}); err != nil {
		return err
	}
	return x.ok(map[string]any{"backups": list, "directory": s.backupDir()})
}

// handleCreateBackup writes a backup right away and waits for it.
func (s *Server) handleCreateBackup(x *c) error {
	b, err := s.runBackup(x.ctx())
	if err != nil {
		return &engine.Error{Code: engine.CodeConflict, Message: "the backup failed: " + err.Error()}
	}
	s.audit(x.r, "", x.user, "backup.created", "backup", b.ID, nil)
	return x.json(201, b)
}

// handleDownloadBackup sends a finished backup's archive.
func (s *Server) handleDownloadBackup(x *c) error {
	b, err := s.finishedBackup(x.ctx(), x.r.PathValue("id"))
	if err != nil {
		return err
	}
	f, err := blob.OpenFile(b.Location)
	if err != nil {
		return errNotFound("backup file")
	}
	defer f.Close()
	s.audit(x.r, "", x.user, "backup.downloaded", "backup", b.ID, nil)
	x.w.Header().Set("Content-Type", "application/gzip")
	x.w.Header().Set("Content-Disposition", `attachment; filename="`+filepath.Base(b.Location)+`"`)
	http.ServeContent(x.w, x.r, "", time.UnixMilli(b.FinishedAt), f)
	return nil
}

// finishedBackup reads a backup that finished without an error; any
// other is not found.
func (s *Server) finishedBackup(ctx context.Context, backupID string) (core.Backup, error) {
	var b core.Backup
	if err := s.st.Get(ctx, &b, store.Eq("id", backupID)); err != nil {
		return b, err
	}
	if b.FinishedAt == 0 || b.Error != "" {
		return b, errNotFound("backup")
	}
	return b, nil
}

// oldArchiveWords say what becomes of an archive of Quadit 0.12 or earlier,
// of which nothing can be brought back one item at a time.
const oldArchiveWords = "This is from Quadit 0.12 or earlier: it comes over only whole, into a fresh install, with quadit import-old"

// handleRestoreItemFromBackup brings one task or one page back from a backup, as it
// was then, into the install as it is now. Body: {workspace: slug, task:
// key or id} or {workspace, doc: page id}.
func (s *Server) handleRestoreItemFromBackup(x *c) error {
	var b struct {
		Workspace string `json:"workspace"`
		Task      string `json:"task"`
		Doc       string `json:"doc"`
	}
	if err := x.body(&b); err != nil {
		return err
	}
	ctx := x.ctx()
	bk, err := s.finishedBackup(ctx, x.r.PathValue("id"))
	if err != nil {
		return err
	}
	it := backup.Item{Workspace: b.Workspace, Kind: "task", Ref: b.Task}
	if b.Doc != "" {
		it.Kind, it.Ref = "doc", b.Doc
	}
	if it.Workspace == "" || it.Ref == "" {
		return errBad("say which workspace, and which task (its key) or page (its id)")
	}
	var ws core.Workspace
	there, err := store.Find(ctx, s.st, &ws, store.Eq("slug", it.Workspace), store.Live)
	if err != nil {
		return err
	}
	if !there {
		return errNotFound("workspace " + it.Workspace)
	}
	f, err := blob.OpenFile(bk.Location)
	if errors.Is(err, fs.ErrNotExist) {
		return errNotFound("backup file")
	}
	if err != nil {
		return err
	}
	defer f.Close()
	// Open browsers and the search index are told in the same write.
	rid, err := backup.RestoreItem(ctx, s.eng, s.fileStore(), f, it)
	switch {
	case errors.Is(err, backup.ErrNotInArchive):
		return &engine.Error{Code: engine.CodeNotFound, Message: err.Error()}
	case errors.Is(err, backup.ErrOldArchive):
		return &engine.Error{Code: engine.CodeConflict, Message: err.Error() + ". " + oldArchiveWords}
	case errors.Is(err, backup.ErrNewerArchive), errors.Is(err, backup.ErrOlderArchive), errors.Is(err, backup.ErrDamaged), errors.Is(err, backup.ErrMadeAgain),
		errors.Is(err, backup.ErrLiveTree):
		return &engine.Error{Code: engine.CodeConflict, Message: err.Error()}
	case err != nil:
		return err
	}
	s.audit(x.r, ws.ID, x.user, it.Kind+".restored_from_backup", it.Kind, rid, map[string]string{"backup": bk.ID, "ref": it.Ref})
	return x.ok(map[string]any{"restored": it.Kind, "id": rid, "workspace": ws.Slug})
}
