// Package importold brings the data of Quadit 0.12.1, the last release
// before agents became the workspace's (schema version 38), into a fresh
// install of this version, from the backup archive that version makes.
//
// An old archive goes in; the rows of this version come out, written as
// they are stored with their old ids, times and sequence numbers, in one
// transaction with the stored files; and a report says what came and what
// did not. Nothing goes through the engine's changes: the feed is told
// nothing, no inbox item is written (in this version an agent's pending
// item is work waiting to run), and nothing starts. Search is rebuilt at
// the end.
//
// It hides the form of 0.12.1's rows and how each table differs from this
// version's, which of its settings held secrets, and what can be carried
// when the secret that sealed them is not this install's.
//
// The files: importold.go reads an archive (Read) and writes it (Write);
// tables.go says what becomes of each table; rows.go holds the rule of
// each table whose rows are looked at one by one; report.go the report.
package importold

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/backup"
	"github.com/agrigoryan/quadit/internal/blob"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
)

// Schema is the schema version of the archives Read takes: Quadit 0.12.1's.
const Schema = 38

// ErrNotOld is the refusal of an archive Quadit 0.12.1 did not make. The
// error says what made it and what to do with it instead.
var ErrNotOld = errors.New("this is not a backup made by Quadit 0.12.1")

// ErrNoWorkspace is the refusal of a workspace asked for that the archive
// does not hold. The error names the ones it holds.
var ErrNoWorkspace = errors.New("the backup has no such workspace")

// Import is an archive of Quadit 0.12.1 read and checked, and what of it
// comes into this install: Report says what, Write brings it.
type Import struct {
	archive *backup.Archive
	// sealer is this install's secret, nil if it has none yet: a sealed
	// value of the archive comes only if it opens it.
	sealer *auth.Sealer
	// newMetricsToken takes the place of a metrics token that does not
	// open.
	newMetricsToken string
	// some: only the workspaces named come (--workspace).
	some bool
	// now is the moment of the import: agents are suspended, helpers
	// removed and approvals closed at it.
	now int64

	chosen            map[string]string // workspace id -> slug, of the workspaces that come
	people            map[string]bool   // ids of the people and agents that come
	withoutSecondStep map[string]bool   // people whose two-step secret does not come
	historyOnly       map[string]bool   // people who come for what they did, unable to sign in
	clearWait         map[string]bool   // tasks waiting on an answer to a question no longer open
	optionDecision    map[string]string // option id -> its decision's id

	// Of one pass: the thread each owner (task, epic, page) comes with, by
	// the owner's kind and id; the threads of decisions and comments, by
	// theirs (ids are unique within a kind only: a task and a page may
	// share one); and the threads made for the table being taken, to load
	// before it.
	threadOf   map[rowOf]core.ThreadID
	newThreads []map[string]any
	// anchors is each comment's parent and what it is on, by id, as it
	// comes: kept from the reading pass to the writing one, which puts
	// every reply on its root's (rootAnchor).
	anchors       map[string]anchor
	taskKeys      map[string]string  // task id -> key
	openTask      map[string]bool    // task id -> it is neither done nor canceled, nor in the trash
	helpers       map[string]bool    // agents made by an agent for one task, which come removed
	handles       map[string]string  // user id -> handle
	seq           map[string]float64 // workspace id -> its sequence
	who           map[string]string  // user id -> how the report names them
	ready         map[string]bool    // storage keys of the files all of which was stored, and of their previews
	seenEntityIDs map[string]bool    // wsID+":"+id already recorded in entity_ids

	// slugTaken names the workspaces in the trash that come with a slug
	// another took.
	slugTaken []string
	// keys are the stored files that come, by storage key.
	keys []string

	// What the pass through the rows found, for the report.
	persons, withPassword, withPasskey map[string]bool
	withTOTP, withIdentity, turnedOff  map[string]bool
	admin                              map[string]bool
	report                             Report
}

// Read reads an archive and checks it whole, and works out what of it
// comes: all of it, or the workspaces named by their slugs, with the
// people who are members of one of them or run the install. Each sealed
// value of the archive comes only if sealer, the secret of the install it
// goes into, opens it; nil is an install with no secret yet. It reads
// nothing of the install and writes nothing.
func Read(archive io.ReadSeeker, sealer *auth.Sealer, workspaces []string) (*Import, error) {
	a, err := backup.Open(archive)
	if err != nil {
		return nil, err
	}
	if err := fromOld(a); err != nil {
		return nil, err
	}
	if err := whole(a); err != nil {
		return nil, err
	}
	im := &Import{archive: a, sealer: sealer, now: time.Now().UnixMilli(), newMetricsToken: rand.Text()}
	if err := im.plan(workspaces); err != nil {
		return nil, err
	}
	if err := im.pass(func(string, []map[string]any) error { return nil }, func(key string, _ io.Reader) error {
		im.keys = append(im.keys, key)
		return nil
	}); err != nil {
		return nil, err
	}
	return im, nil
}

// fromOld refuses an archive Quadit 0.12.1 did not make, saying what to do
// with it instead.
func fromOld(a *backup.Archive) error {
	made := cmp.Or(a.Version, "of an unknown version")
	switch {
	case a.Schema == Schema:
		return nil
	case a.Schema <= 0:
		return fmt.Errorf("%w: it does not say which version made it, so it is older than 0.12.1. Restore it into Quadit 0.12.1, make a backup there and import that", ErrNotOld)
	case a.Schema < Schema:
		return fmt.Errorf("%w: Quadit %s made it (schema version %d), before 0.12.1. Restore it into Quadit 0.12.1, make a backup there and import that", ErrNotOld, made, a.Schema)
	}
	return fmt.Errorf("%w: Quadit %s made it (schema version %d), after 0.12.1: use quadit restore", ErrNotOld, made, a.Schema)
}

// whole refuses an archive of 0.12.1 that lacks the rows of one of its
// tables: every backup it made holds each, empty or not.
func whole(a *backup.Archive) error {
	held := map[string]bool{}
	for _, e := range a.Manifest.Entries {
		held[e.Name] = true
	}
	for _, list := range [][]string{asTheyAre, slices.Collect(maps.Keys(rules)), notCarried} {
		for _, table := range list {
			if !held["db/"+table+".jsonl"] {
				return fmt.Errorf("%w: it has no member for the table %s, which every backup of Quadit 0.12.1 holds", backup.ErrDamaged, table)
			}
		}
	}
	return nil
}

// plan reads the archive and works out what comes:
// the workspaces (slugs, or all), the people, the two-step secrets that
// cannot come, and the waits on questions no longer open.
func (im *Import) plan(slugs []string) error {
	im.chosen, im.people, im.withoutSecondStep, im.clearWait = map[string]string{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	im.taskKeys, im.who, im.historyOnly = map[string]string{}, map[string]string{}, map[string]bool{}
	im.helpers, im.openTask, im.handles, im.seq = map[string]bool{}, map[string]bool{}, map[string]string{}, map[string]float64{}
	im.ready, im.optionDecision = map[string]bool{}, map[string]string{}
	var all []oldWorkspace                                   // in the archive's order
	admins, unopened := map[string]bool{}, map[string]bool{} // unopened: a finished two-step sign-in whose secret does not open
	var everyone []string
	members := map[string][]string{} // workspace id -> user ids
	removed := map[[2]string]bool{}  // workspace id, user id -> the membership was ended
	persons := map[string]bool{}
	waits := map[string][2]string{} // task id -> whom it waits on, and why
	closedCategory := map[string]bool{}
	openAfter := map[[2]string]bool{} // task id, user id -> a question on the task asked of them stays open
	err := im.archive.Read(func(table string, rows []map[string]any) error {
		for _, row := range rows {
			id := str(row, "id")
			switch table {
			case "workspaces":
				all = append(all, oldWorkspace{id: id, slug: str(row, "slug"), trashed: row["deleted_at"] != nil})
				im.seq[id], _ = row["seq"].(float64)
			case "users":
				everyone = append(everyone, id)
				persons[id] = str(row, "kind") == core.KindPerson
				if row["is_admin"] == true && str(row, "kind") == core.KindPerson {
					admins[id] = true
				}
				unopened[id] = row["totp_at"] != nil && !im.opens(row["totp_secret"])
				im.who[id] = str(row, "name")
				if email := str(row, "email"); email != "" {
					im.who[id] += " (" + email + ")"
				}
			case "members":
				ws := str(row, "workspace_id")
				members[ws] = append(members[ws], str(row, "user_id"))
				removed[[2]string{ws, str(row, "user_id")}] = row["removed_at"] != nil
				im.handles[str(row, "user_id")] = str(row, "handle")
				if str(row, "delegated_by") != "" {
					im.helpers[str(row, "user_id")] = true
				}
			case "statuses":
				closedCategory[id] = str(row, "category") == core.CatDone || str(row, "category") == core.CatCanceled
			case "files":
				if str(row, "state") == core.FileReady {
					im.ready[str(row, "storage_key")] = true
					if pk := str(row, "preview_key"); pk != "" {
						im.ready[pk] = true
					}
				}
			case "tasks":
				im.taskKeys[id] = str(row, "key")
				im.openTask[id] = !closedCategory[str(row, "status_id")] && row["deleted_at"] == nil
				waits[id] = [2]string{str(row, "waiting_on_id"), str(row, "waiting_on_note")}
			case "decision_options":
				im.optionDecision[id] = str(row, "decision_id")
			case "decisions":
				// Open after the import: not an approval (closed), nor asked of
				// a helper (members come before decisions).
				if str(row, "state") == core.StateOpen && str(row, "kind") != core.DecisionApproval && !im.helpers[str(row, "asked_id")] {
					openAfter[[2]string{str(row, "task_id"), str(row, "asked_id")}] = true
				}
			}
		}
		return nil
	}, func(string, io.Reader) error { return nil })
	if err != nil {
		return err
	}

	im.some = len(slugs) > 0
	if err := im.choose(all, slugs); err != nil {
		return err
	}
	if len(slugs) == 0 {
		// Everyone comes, in a workspace or not.
		for _, id := range everyone {
			im.people[id] = true
		}
	}
	for id := range admins {
		im.people[id] = true
	}
	for wsID := range im.chosen {
		for _, id := range members[wsID] {
			if !removed[[2]string{wsID, id}] {
				im.people[id] = true
			}
		}
	}
	// A person whose every membership of the workspaces that come was
	// ended comes for what they did there, unable to sign in.
	for wsID := range im.chosen {
		for _, id := range members[wsID] {
			if !im.people[id] && persons[id] {
				im.historyOnly[id] = true
			}
		}
	}
	for wsID := range im.chosen {
		for _, id := range members[wsID] {
			im.people[id] = true
		}
	}
	for id := range im.people {
		if unopened[id] {
			im.withoutSecondStep[id] = true
		}
	}
	// A task that waits on someone's answer to a question, and has no
	// question open after the import asked of them (an approval or a
	// helper's closed, or one already gone), waits no more: the wait is
	// what the question left. Waits on a helper go with it (taskRow).
	for task, wait := range waits {
		on, note := wait[0], wait[1]
		if on != "" && !im.helpers[on] && !openAfter[[2]string{task, on}] && isQuestionWait(note) {
			im.clearWait[task] = true
		}
	}
	return nil
}

// isQuestionWait says whether a task's wait note is one a question leaves
// on the one it asks, as 0.12.1 and this version write it.
func isQuestionWait(note string) bool {
	return strings.HasPrefix(note, "answer: ") || strings.HasPrefix(note, "unclear: ")
}

// oldWorkspace is what choosing workspaces needs to know of one.
type oldWorkspace struct {
	id, slug string
	trashed  bool
}

// choose picks the workspaces that come, by id, and names each for the
// report: by its slug, and a workspace in the trash whose slug a live one
// (or another in the trash) took since by its slug and that it is in the
// trash. Without slugs, all come; a slug names the live workspace that has
// it.
func (im *Import) choose(all []oldWorkspace, slugs []string) error {
	label := func(w oldWorkspace) string {
		shared, trashedAlike := false, false
		for _, o := range all {
			if o.id != w.id && o.slug == w.slug {
				shared, trashedAlike = true, trashedAlike || o.trashed
			}
		}
		if !w.trashed || !shared {
			return w.slug
		}
		name := w.slug + " (in the trash)"
		if trashedAlike {
			name = fmt.Sprintf("%s (in the trash, %s)", w.slug, w.id)
		}
		im.slugTaken = append(im.slugTaken, name)
		return name
	}
	if len(slugs) == 0 {
		for _, w := range all {
			im.chosen[w.id] = label(w)
		}
		return nil
	}
	var live []string
	for _, w := range all {
		if !w.trashed {
			live = append(live, w.slug)
		}
	}
	for _, slug := range slugs {
		i := slices.IndexFunc(all, func(w oldWorkspace) bool { return w.slug == slug && !w.trashed })
		if i < 0 {
			return fmt.Errorf("%w: %q (its workspaces in use are %s; one in the trash comes only when all come)", ErrNoWorkspace, slug, strings.Join(live, ", "))
		}
		im.chosen[all[i].id] = slug
	}
	return nil
}

// opens says whether v is a value sealed that this install's secret opens.
func (im *Import) opens(v any) bool {
	s, _ := v.(string)
	if s == "" || im.sealer == nil {
		return false
	}
	_, err := im.sealer.Open(s)
	return err == nil
}

// tableIndex is a table's place in the order this version loads tables;
// -1 for a table it does not have.
func tableIndex(name string) int {
	return slices.IndexFunc(store.Tables(), func(t *store.Table) bool { return t.Name == name })
}

// pass goes through the whole archive once, from a fresh report: each
// table's rows that come, changed to this version's form, go to table, and
// the stored files of the workspaces that come go to file, those a ready
// file row names. What it found
// is the report.
func (im *Import) pass(table func(name string, rows []map[string]any) error, file func(key string, body io.Reader) error) error {
	im.persons, im.withPassword, im.withPasskey = map[string]bool{}, map[string]bool{}, map[string]bool{}
	im.withTOTP, im.withIdentity, im.turnedOff, im.admin = map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	im.report = Report{Version: im.archive.Version, MadeAt: im.archive.Manifest.CreatedAt,
		Rows: map[string]map[string]int{}, NotCarried: map[string]int{}, StoredFiles: map[string]int{}, SlugTaken: slices.Clone(im.slugTaken)}
	for _, slug := range im.chosen {
		im.report.Rows[slug] = map[string]int{}
	}
	im.report.Rows[""] = map[string]int{}
	im.threadOf = map[rowOf]core.ThreadID{}
	im.seenEntityIDs = map[string]bool{}
	err := im.archive.Read(func(name string, rows []map[string]any) error {
		im.newThreads = nil
		kept, err := im.take(name, rows)
		if err != nil || len(kept) == 0 {
			return err
		}
		// An owner's thread is in before it: the key is checked at once.
		var eids []map[string]any
		addEID := func(wsID, eid, kind string) {
			if wsID == "" || eid == "" {
				return
			}
			if im.seenEntityIDs == nil {
				im.seenEntityIDs = map[string]bool{}
			}
			k := wsID + ":" + eid
			if im.seenEntityIDs[k] {
				return
			}
			im.seenEntityIDs[k] = true
			eids = append(eids, map[string]any{"workspace_id": wsID, "id": eid, "kind": kind})
		}
		if len(im.newThreads) > 0 {
			if err := table("threads", im.newThreads); err != nil {
				return err
			}
			for _, th := range im.newThreads {
				wsID, _ := th["workspace_id"].(string)
				tid, _ := th["id"].(string)
				addEID(wsID, tid, "thread")
			}
		}
		target := cmp.Or(renamed[name], name)
		if err := table(target, kept); err != nil {
			return err
		}
		if name == "workspaces" {
			// Each workspace that comes ran the install's agents: allowed, and
			// on, as the upgrade to 53 left every workspace there was.
			agents := make([]map[string]any, len(kept))
			for i, ws := range kept {
				agents[i] = map[string]any{"workspace_id": ws["id"], "allowed": true, "enabled": true}
				wsID, _ := ws["id"].(string)
				addEID(wsID, wsID, "workspace")
			}
			if err := table("workspace_agents", agents); err != nil {
				return err
			}
		} else if target != "changes" && target != "watchers" && target != "refs" && target != "task_labels" && target != "task_keys" {
			for _, row := range kept {
				wsID, _ := row["workspace_id"].(string)
				if wsID == "" {
					continue
				}
				rid, _ := row["id"].(string)
				if target == "members" {
					rid, _ = row["user_id"].(string)
				}
				addEID(wsID, rid, target)
			}
		}
		if len(eids) > 0 {
			return table("entity_ids", eids)
		}
		return nil
	}, func(key string, body io.Reader) error {
		wsID, _, _ := strings.Cut(key, "/")
		slug := im.chosen[wsID]
		if slug == "" {
			return nil
		}
		if !im.ready[key] {
			// No file row says all of it was stored: nothing would show it.
			im.report.Strays = append(im.report.Strays, key)
			return nil
		}
		im.report.StoredFiles[slug]++
		return file(key, body)
	})
	if err != nil {
		return err
	}
	for _, key := range im.archive.Manifest.Missing {
		if wsID, _, _ := strings.Cut(key, "/"); im.chosen[wsID] != "" {
			im.report.Missing = append(im.report.Missing, key)
		}
	}
	adminCanSignIn := false
	for id := range im.persons {
		r := &im.report
		switch {
		case im.withPassword[id] && im.withPasskey[id]:
			r.Password++
			r.Passkey++
		case im.withPassword[id]:
			r.Password++
		case im.withPasskey[id]:
			r.Passkey++
		default:
			r.Neither++
		}
		if im.withTOTP[id] {
			r.TwoStep++
		}
		if im.withIdentity[id] {
			r.Connected++
		}
		if im.turnedOff[id] {
			r.TurnedOff++
		}
		if im.admin[id] && !im.turnedOff[id] && (im.withPassword[id] || im.withPasskey[id]) {
			adminCanSignIn = true
		}
	}
	im.report.NoAdminSignsIn = !adminCanSignIn
	im.report.finish()
	return nil
}

// take gives the rows of a table that come, each changed to this version's
// form, and counts them (and those that do not) in the report.
func (im *Import) take(table string, rows []map[string]any) ([]map[string]any, error) {
	rule, ruled := rules[table]
	switch {
	case slices.Contains(notCarried, table):
		// Counted when of what comes: a workspace that comes, or the
		// install and someone who comes.
		for _, row := range rows {
			ws, user := str(row, "workspace_id"), str(row, "user_id")
			if ws != "" && im.chosen[ws] != "" || ws == "" && (user == "" || im.people[user]) {
				im.report.NotCarried[table]++
			}
		}
		return nil, nil
	case !ruled && !slices.Contains(asTheyAre, table):
		return nil, fmt.Errorf("%w: it holds rows of %s, a table Quadit 0.12.1 did not have", ErrNotOld, table)
	}
	global := true
	if t, ok := store.TableNamed(cmp.Or(renamed[table], table)); ok {
		global = t.Global
	}
	var kept []map[string]any
	for _, row := range rows {
		ws := str(row, "workspace_id")
		if ruled && !rule(im, row) || !ruled && im.chosen[ws] == "" {
			continue
		}
		if table != "workspaces" && ws != "" {
			if err := im.withinSequence(table, ws, row); err != nil {
				return nil, err
			}
		}
		if table == "files" && str(row, "state") != core.FileReady {
			im.report.UploadsRestart++ // the archive sets it back to its start
		}
		kept = append(kept, row)
		where := ""
		if !global {
			where = im.chosen[ws]
		}
		im.report.Rows[where][cmp.Or(renamed[table], table)]++
	}
	return kept, nil
}

// withinSequence refuses a row whose sequence numbers are not whole
// numbers within its workspace's sequence: the next change would be
// numbered as older than it, and read past by whoever follows the feed.
// A backup made by Quadit is never so.
func (im *Import) withinSequence(table, ws string, row map[string]any) error {
	for col, v := range row {
		if col != "seq" && !strings.HasSuffix(col, "_seq") {
			continue
		}
		n, ok := v.(float64)
		if !ok || n < 0 || n != float64(int64(n)) || n > im.seq[ws] {
			return fmt.Errorf("%w: a row of %s has %s %v, and its workspace's sequence is %v", backup.ErrDamaged, table, col, v, im.seq[ws])
		}
	}
	return nil
}

// Report is what the import brings and what it does not.
func (im *Import) Report() Report { return im.report }

// ErrStorageNotEmpty is the refusal of file storage that already holds a
// file the import would write: the import would replace it, or take it
// out again should the import fail.
var ErrStorageNotEmpty = errors.New("this install's file storage already holds files the import would write")

// Written says how far Write got.
type Written int

const (
	// NotWritten means nothing of the import is in the install. The rows went
	// with the transaction, and the files it stored were taken out (an
	// error says which were left behind).
	NotWritten Written = iota
	// Unsure means the transaction was sent to be kept and its answer was an
	// error, and whether it was kept could not be read afterward. The
	// files it stored are left where they are.
	Unsure
	// Imported means the rows and the files are in. The error, if any, is of
	// rebuilding search afterward, and says how to rebuild it.
	Imported
)

// Write brings what Read worked out into st and files, as it is in the
// archive but for the changes of rows.go: every row in one transaction,
// which first checks that the install is empty, the stored files
// meanwhile. File storage that already holds one of the files is refused
// before anything is written. When the transaction is not kept, the files
// it stored are taken out, so it can be run again; when whether it was
// kept is not known (Unsure), they are left. Search is then rebuilt for
// each workspace in use. The report is made again, of what was written.
func (im *Import) Write(ctx context.Context, st store.Store, files blob.Store) (Written, error) {
	if im.sealer == nil {
		return NotWritten, errors.New("this install has no secret yet: read the backup again with the secret it makes")
	}
	for _, key := range im.keys {
		r, _, err := files.Open(ctx, key)
		if err == nil {
			r.Close()
			return NotWritten, fmt.Errorf("%w (%s, and maybe more): import into empty file storage", ErrStorageNotEmpty, key)
		}
		if !errors.Is(err, blob.ErrNotFound) {
			return NotWritten, fmt.Errorf("looking in this install's file storage: %w", err)
		}
	}
	var stored []string
	loaded := false
	err := st.Restore(ctx, func(l store.Loader) error {
		// Empty in the very transaction that loads: nothing written since
		// a check made before it is mixed in.
		if err := backup.Empty(ctx, l); err != nil {
			return err
		}
		if err := backup.ClearHousekeeping(ctx, l); err != nil {
			return err
		}
		err := im.pass(func(table string, rows []map[string]any) error {
			return l.Load(ctx, table, rows)
		}, func(key string, body io.Reader) error {
			if err := files.Put(ctx, key, body, ""); err != nil {
				return err
			}
			stored = append(stored, key) // only a file written is the import's to take out
			return nil
		})
		if err == nil {
			err = l.UpgradeLoaded(ctx, rowsAsOf)
		}
		loaded = err == nil
		return err
	})
	if err != nil && loaded {
		// Everything was loaded and keeping it failed: whether it was kept
		// is read from the install itself.
		switch kept := backup.Empty(context.WithoutCancel(ctx), st); {
		case errors.Is(kept, backup.ErrNotEmpty):
			err = nil
		case kept != nil:
			return Unsure, fmt.Errorf("%w; whether the import was kept could not be read (%w): look at the install before running it again. The %d files it stored are left in its file storage", err, kept, len(stored))
		}
	}
	if err != nil {
		// The rows are gone with the transaction; the files go too, even
		// when the import was cut off.
		for _, key := range stored {
			if derr := files.Delete(context.WithoutCancel(ctx), key); derr != nil {
				err = errors.Join(err, fmt.Errorf("the stored file %s is left behind: %w", key, derr))
			}
		}
		return NotWritten, err
	}
	var wss []core.Workspace
	if err := st.List(ctx, &wss, store.Where(store.Live)); err != nil {
		return Imported, fmt.Errorf("rebuilding search failed (%w); rebuild each workspace's with POST /api/v1/admin/workspaces/ID/restore", err)
	}
	eng := engine.New(st, nil) // it only reindexes: no secret to seal
	var failed []error
	for _, ws := range wss {
		if err := eng.Reindex(ctx, ws.ID); err != nil {
			failed = append(failed, fmt.Errorf("rebuilding the search of %s failed (%w); rebuild it with POST /api/v1/admin/workspaces/%s/restore", ws.Slug, err, ws.ID))
		}
	}
	return Imported, errors.Join(failed...)
}

// str is a row's text column, or "" when it is not text.
func str(row map[string]any, col string) string { s, _ := row[col].(string); return s }
