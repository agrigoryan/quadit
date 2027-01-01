// Package backup writes and reads the portable archive: every table as
// JSON lines plus every stored file, in one .tar.gz. The same archive is
// made on SQLite and on Postgres, on disk and on cloud storage, and can be
// restored onto any of them.
//
// An archive is the install at one moment: every table is read from one
// snapshot of the database, and the files are the ones its rows name. A
// file removed after that moment is still there to copy, as file storage
// keeps a removed file a day (the server's jobs remove it), and a backup
// that finds one gone all the same fails rather than leave it out.
//
// The archive's first member (schema.json) says the schema version it was
// made at, the Quadit that made it, and a value sealed with the install's
// secret, so a restore can refuse an archive it cannot read whole, or
// whose stored secrets the destination could not open, before it writes
// anything; its last (manifest.json) lists every member with its checksum.
// An archive made before the first member existed has only the last.
//
// A full restore reads the archive twice: once to check all of it, the
// rows against each other included, then to load it, every row in one
// transaction. A restore that fails leaves the database empty and takes
// out the files it had stored, so it can be run again.
package backup

import (
	"archive/tar"
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/blob"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
)

// Entry is one member of the archive as the manifest records it.
type Entry struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Rows   int    `json:"rows,omitempty"`
}

// schemaMember is the archive's first member: what a restore must know
// before it reads a row.
const schemaMember = "schema.json"

// madeBy is what the first member says: the schema version the archive
// was made at, the version of Quadit that made it, and keyCheck sealed
// with the install's secret ("" when the archive was made without it).
type madeBy struct {
	Schema   int    `json:"schema"`
	Version  string `json:"version"`
	KeyCheck string `json:"key_check,omitempty"`
}

// keyCheck is what an archive seals with the install's secret: a restore
// opens it to know that the secret it has opens the archive's secrets.
const keyCheck = "quadit install secret"

// sealedWith says whether the archive's stored secrets were sealed with
// sealer's secret: its key check opens with it. One without a key check
// does not say, and was not.
func (made madeBy) sealedWith(sealer *auth.Sealer) bool {
	opened, err := sealer.Open(made.KeyCheck)
	return made.KeyCheck != "" && err == nil && opened == keyCheck
}

// Manifest is the last member of an archive. It lists the others with
// their checksums, so an archive can be verified without restoring it.
type Manifest struct {
	Format    int    `json:"format"`
	CreatedAt int64  `json:"created_at"`
	Version   string `json:"version"`
	Database  string `json:"database"`
	// Schema is the schema version of the database the archive was made
	// from; 0 in an archive made before it was recorded.
	Schema  int     `json:"schema,omitempty"`
	Entries []Entry `json:"entries"`
	// Missing are the stored files the rows name that file storage did not
	// have when the archive was made: lost before it, not by it.
	Missing []string `json:"missing,omitempty"`
}

// ErrNewerArchive is the refusal of an archive made by a newer Quadit, whose
// schema this one does not know: restored, its rows would lose the tables
// and columns that are new. The error says which version made it.
var ErrNewerArchive = errors.New("the archive is newer than this Quadit")

// ErrOldArchive is the refusal of an archive made by a Quadit older than
// this one can restore (store.OldestSchema), or of one that does not say which
// schema it was made at. The error says which version made it.
var ErrOldArchive = errors.New("the archive was made by an older Quadit, and this version cannot restore it")

// ErrDamaged is the refusal of a file that is not a whole, readable
// archive. The error says what is wrong with it.
var ErrDamaged = errors.New("the archive is damaged")

// ErrDatabaseFile is the refusal of a SQLite database file given where an
// archive is read: a copy of quadit.sqlite, not what "quadit backup" writes.
var ErrDatabaseFile = errors.New(`this is a database file, not a backup archive: put a copy of it in a folder as quadit.sqlite, with its files folder beside it, and run "quadit backup --data FOLDER" with the version of Quadit that last used it`)

// sqliteMagic is how every SQLite database file begins.
const sqliteMagic = "SQLite format 3\x00"

// ErrOtherSecret is a full restore's refusal of an archive whose stored
// secrets (sign-in codes, the vault, tokens of integrations, passwords of
// mail and storage) were sealed with another install secret than the one
// given: restored, none of them could be opened.
var ErrOtherSecret = errors.New("the archive's stored secrets were sealed with another install secret")

// ErrNoKeyCheck is a full restore's refusal, given an install secret, of
// an archive that does not say which secret sealed its stored secrets, so
// none can be checked.
var ErrNoKeyCheck = errors.New("the archive does not say which install secret sealed its stored secrets")

// ErrOlderArchive is RestoreItem's refusal of an archive made before an
// upgrade that changed stored rows of the kind it would bring back: set
// back, they would undo what the upgrade did. The error says which
// versions.
var ErrOlderArchive = errors.New("the archive is older than an upgrade that changed what it would bring back")

// ErrNotInArchive is RestoreItem's answer when the archive has no such
// workspace, or no such task or page in it.
var ErrNotInArchive = errors.New("not in the archive")

// ErrMadeAgain is RestoreItem's answer when the task or page was purged
// and one was made since with its id: the archive's would take the new
// one's place and leave the new one's thread without its owner.
var ErrMadeAgain = errors.New("made again since the backup")

// ErrLiveTree is RestoreItem's answer for a task moved to another project
// since the backup whose worktree there is live: a restore would move it
// back as a move may not (S14).
var ErrLiveTree = errors.New("its worktree is live")

// Write makes an archive of everything: every table read from one
// snapshot of the database, then the stored files its rows name. sealer
// is the install's secret, which seals the archive's key check; nil
// leaves it out.
func Write(ctx context.Context, st store.Store, files blob.Store, sealer *auth.Sealer, version string, w io.Writer) (Manifest, error) {
	schema, err := st.SchemaVersion(ctx)
	if err != nil {
		return Manifest{}, err
	}
	made := madeBy{Schema: schema, Version: version}
	if sealer != nil {
		if made.KeyCheck, err = sealer.Seal(keyCheck); err != nil {
			return Manifest{}, err
		}
	}
	aw := &archiveWriter{m: Manifest{Format: 1, CreatedAt: time.Now().UnixMilli(), Version: version, Database: st.Dialect(), Schema: schema}, named: map[string]bool{}}
	gz := gzip.NewWriter(w)
	aw.tw = tar.NewWriter(gz)
	head, _ := json.Marshal(made)
	if err := aw.add(schemaMember, int64(len(head)), bytes.NewReader(head), 0); err != nil {
		return aw.m, err
	}
	// Tables next, in an order that can be loaded back, all as they stood
	// at one moment.
	err = st.Snapshot(ctx, func(snap store.Snapshot) error {
		for _, t := range store.Tables() {
			if err := aw.addTable(ctx, snap, t.Name); err != nil {
				return fmt.Errorf("table %s: %w", t.Name, err)
			}
		}
		return nil
	})
	if err != nil {
		return aw.m, err
	}
	if err := aw.addFiles(ctx, st, files); err != nil {
		return aw.m, err
	}
	if err := aw.addManifest(); err != nil {
		return aw.m, err
	}
	if err := aw.tw.Close(); err != nil {
		return aw.m, err
	}
	return aw.m, gz.Close()
}

// archiveWriter is one run of Write: the archive being written, the
// manifest of what is in it so far, and the stored files its rows name.
type archiveWriter struct {
	tw    *tar.Writer
	m     Manifest
	named map[string]bool // storage keys
}

// add writes one member of size bytes, read from r, and lists it in the
// manifest with its checksum.
func (aw *archiveWriter) add(name string, size int64, r io.Reader, rows int) error {
	if err := aw.tw.WriteHeader(&tar.Header{Name: name, Size: size, Mode: 0o600, ModTime: time.UnixMilli(aw.m.CreatedAt)}); err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(aw.tw, h), r)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if n != size {
		return fmt.Errorf("%s: changed size while it was read (%d, then %d)", name, size, n)
	}
	aw.m.Entries = append(aw.m.Entries, Entry{Name: name, Size: n, SHA256: hex.EncodeToString(h.Sum(nil)), Rows: rows})
	return nil
}

// addTable writes every row of a table as JSON lines, and notes the stored
// files its rows name. The rows go to a temporary file first, as a
// member's size is written before it.
func (aw *archiveWriter) addTable(ctx context.Context, snap store.Snapshot, table string) error {
	tmp, err := os.CreateTemp("", "quadit-backup-*.jsonl")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	bw := bufio.NewWriter(tmp)
	rows := 0
	err = snap.Dump(ctx, table, func(row map[string]any) error {
		raw, err := json.Marshal(row)
		if err != nil {
			return err
		}
		if table == "files" {
			for _, key := range storedFiles(row) {
				aw.named[key] = true
			}
		}
		rows++
		bw.Write(raw) // a failed write is kept by bw and returned by the next one
		return bw.WriteByte('\n')
	})
	if err != nil {
		return err
	}
	if err := bw.Flush(); err != nil {
		return err
	}
	size, err := tmp.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return aw.add("db/"+table+".jsonl", size, tmp, rows)
}

// storedFiles are the keys in file storage a row of the files table
// names: a ready file's bytes, and its reduced copy. An upload still
// arriving names nothing yet: its parts are not kept in an archive.
func storedFiles(row map[string]any) []string {
	if str(row, "state") != core.FileReady {
		return nil
	}
	keys := []string{str(row, "storage_key")}
	if pk := str(row, "preview_key"); pk != "" {
		keys = append(keys, pk)
	}
	return keys
}

// startOver sets a row of the files table that is an upload still
// arriving back to its start: its parts are not in the archive
// (storedFiles), so what it had received is not there to go on from.
func startOver(row map[string]any) {
	if str(row, "state") != core.FileReady {
		row["received"], row["parts"] = 0, nil
	}
}

// revokeRunToken revokes, at now, a run's token an archive holds live: the
// run it was for is not under way on the restored install (interrupt).
func revokeRunToken(row map[string]any, now int64) {
	if str(row, "kind") == core.TokenRun && row["revoked_at"] == nil {
		row["revoked_at"] = now
	}
}

// interrupt ends, at now, a run an archive holds open, as failed,
// interrupted, and says whether it did: no host holds it on the restored
// install. Its claim stays, as its sources' rows name it (run_sources),
// reaped at now, so that it holds no capacity and no host's scan waits on
// it; an unclaimed one was never claimed here, and is not reaped (a
// requested run is ended too: the archived install may have launched it).
// What it carried stays with it, as with any run interrupted, and
// what waited on its conversation is settled with it (settle).
func interrupt(row map[string]any, now int64) bool {
	switch str(row, "state") {
	case core.RunRequested, core.RunClaimed, core.RunRunning:
		row["state"], row["reason"], row["ended_at"], row["claim_end"] = core.RunFailed, core.RunInterrupted, now, ""
		// A busy backoff is of an open run alone (the runs CHECK).
		row["not_before"], row["busy_reason"] = nil, nil
		row["quiet_since"] = nil
		if str(row, "claim_id") != "" && row["reaped_at"] == nil {
			row["reaped_at"] = now
		}
		return true
	}
	return false
}

// settle attaches an inbox item that was pending on a conversation whose
// open run was interrupted (interrupt) to that run: the work it asked for
// was cut short with it, and is not delivered later by a run nobody asked
// for it, nor left waiting on none.
func settle(row map[string]any, interrupted map[string]string) {
	if str(row, "run_id") != "" || str(row, "asked_by") == "" {
		return
	}
	if run, ok := interrupted[str(row, "user_id")+"/"+str(row, "thread_id")]; ok {
		row["run_id"] = run
	}
}

// addFiles writes the stored files the rows name. One file storage does
// not have is a file lost before the backup, when the database still
// names it, and is listed as missing; one removed since the rows were read
// (kept a day by the server, so only in a backup that took longer) fails
// the backup, which would otherwise be no longer one moment.
func (aw *archiveWriter) addFiles(ctx context.Context, st store.Store, files blob.Store) error {
	keys := make([]string, 0, len(aw.named))
	for k := range aw.named {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, key := range keys {
		r, _, err := files.Open(ctx, key)
		if errors.Is(err, blob.ErrNotFound) {
			named, err := st.Count(ctx, "files", store.Either(store.Eq("storage_key", key), store.Eq("preview_key", key)))
			if err != nil {
				return err
			}
			if named == 0 {
				return fmt.Errorf("the stored file %s was removed while the backup ran; run it again", key)
			}
			aw.m.Missing = append(aw.m.Missing, key)
			continue
		}
		if err != nil {
			return err
		}
		err = aw.addStored(key, r)
		r.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// addStored writes one stored file as a member.
func (aw *archiveWriter) addStored(key string, r io.ReadSeeker) error {
	size, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return aw.add("files/"+key, size, r, 0)
}

// addManifest writes the manifest, the archive's last member.
func (aw *archiveWriter) addManifest() error {
	raw, _ := json.MarshalIndent(aw.m, "", " ")
	if err := aw.tw.WriteHeader(&tar.Header{Name: "manifest.json", Size: int64(len(raw)), Mode: 0o600, ModTime: time.UnixMilli(aw.m.CreatedAt)}); err != nil {
		return err
	}
	_, err := aw.tw.Write(raw)
	return err
}

// read walks an archive, handing each member to each. It returns the
// manifest, which comes last.
func read(r io.Reader, each func(name string, body io.Reader) error) (Manifest, error) {
	var m Manifest
	br := bufio.NewReader(r)
	if head, _ := br.Peek(len(sqliteMagic)); string(head) == sqliteMagic {
		return m, ErrDatabaseFile
	}
	gz, err := gzip.NewReader(br)
	if err != nil {
		return m, fmt.Errorf("%w: this is not a backup archive: %w", ErrDamaged, err)
	}
	tr := tar.NewReader(gz)
	found := false
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return m, fmt.Errorf("%w: %w", ErrDamaged, err)
		}
		if h.Name == "manifest.json" {
			if found {
				return m, fmt.Errorf("%w: it has two manifests", ErrDamaged)
			}
			if err := json.NewDecoder(tr).Decode(&m); err != nil {
				return m, fmt.Errorf("%w: its manifest does not read: %w", ErrDamaged, err)
			}
			found = true
			continue
		}
		if err := each(h.Name, tr); err != nil {
			return m, err
		}
	}
	if !found {
		return m, fmt.Errorf("%w: it has no manifest, so it is incomplete", ErrDamaged)
	}
	// The compressed stream's own checksum is read only at its very end,
	// past the last member.
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return m, fmt.Errorf("%w: %w", ErrDamaged, err)
	}
	return m, nil
}

// Verify reads a whole archive and checks it: every member against the
// manifest's checksums, and the rows against each other where a restore
// depends on it (a workspace's feed is not ahead of its sequence; every
// stored file a row names is in it, or was missing when it was made).
func Verify(r io.Reader) (Manifest, error) {
	return check(r, nil)
}

// check is Verify, handing what the first member says to first, when the
// archive has one and first is not nil, before it reads further.
func check(r io.Reader, first func(madeBy) error) (Manifest, error) {
	sums := map[string]Entry{}
	rows := &consistency{seq: map[string]int64{}, lastEvent: map[string]int64{}, named: map[string]bool{}}
	m, err := read(r, func(name string, body io.Reader) error {
		if _, twice := sums[name]; twice {
			return fmt.Errorf("%w: it holds %s twice", ErrDamaged, name)
		}
		if name == schemaMember && len(sums) > 0 {
			return fmt.Errorf("%w: its %s is not its first member", ErrDamaged, schemaMember)
		}
		h := sha256.New()
		counted := &countingWriter{w: h}
		body = io.TeeReader(body, counted)
		if name == schemaMember && first != nil {
			var made madeBy
			if err := json.NewDecoder(body).Decode(&made); err != nil {
				return fmt.Errorf("%w: its %s does not read: %w", ErrDamaged, schemaMember, err)
			}
			if err := first(made); err != nil {
				return err
			}
		}
		if table, ok := tableOf(name); ok {
			if err := rows.read(table, body); err != nil {
				return err
			}
		}
		if _, err := io.Copy(io.Discard, body); err != nil {
			return fmt.Errorf("%w: %w", ErrDamaged, err)
		}
		sums[name] = Entry{Name: name, Size: counted.n, SHA256: hex.EncodeToString(h.Sum(nil))}
		return nil
	})
	if err != nil {
		return m, err
	}
	for _, e := range m.Entries {
		got, ok := sums[e.Name]
		if !ok {
			return m, fmt.Errorf("%w: it is missing %s", ErrDamaged, e.Name)
		}
		if got.SHA256 != e.SHA256 || got.Size != e.Size {
			return m, fmt.Errorf("%w: %s does not match its checksum", ErrDamaged, e.Name)
		}
	}
	if len(sums) != len(m.Entries) {
		return m, fmt.Errorf("%w: it holds members its manifest does not list", ErrDamaged)
	}
	return m, rows.check(sums, m.Missing)
}

// countingWriter counts what is written through it.
type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// consistency is what check learns of the rows of an archive that must
// agree with each other: each workspace's sequence and the last event of
// its feed, and the stored files the rows name.
type consistency struct {
	seq       map[string]int64 // workspace id -> its sequence
	lastEvent map[string]int64 // workspace id -> the number of its last event
	named     map[string]bool  // storage keys
}

// read takes in the rows of one table, when they are of a table it checks.
func (c *consistency) read(table string, body io.Reader) error {
	number := func(row map[string]any, col string) int64 { n, _ := row[col].(float64); return int64(n) }
	var take func(row map[string]any)
	switch table {
	case "workspaces":
		take = func(row map[string]any) { c.seq[str(row, "id")] = number(row, "seq") }
	case "events":
		take = func(row map[string]any) {
			ws := str(row, "workspace_id")
			c.lastEvent[ws] = max(c.lastEvent[ws], number(row, "seq"))
		}
	case "files":
		take = func(row map[string]any) {
			for _, key := range storedFiles(row) {
				c.named[key] = true
			}
		}
	}
	if take == nil {
		return nil
	}
	return lines(body, 1000, func(rows []map[string]any) error {
		for _, row := range rows {
			take(row)
		}
		return nil
	})
}

// check says how the rows disagree, if they do: a workspace whose feed is
// ahead of its sequence (a restored install would number its next event
// as one it has), or a stored file named but neither in the archive
// (members) nor missing when it was made.
func (c *consistency) check(members map[string]Entry, missing []string) error {
	for ws, last := range c.lastEvent {
		if seq, ok := c.seq[ws]; ok && last > seq {
			return fmt.Errorf("%w: workspace %s has events up to %d and its sequence says %d", ErrDamaged, ws, last, seq)
		}
	}
	for key := range c.named {
		if _, ok := members["files/"+key]; !ok && !slices.Contains(missing, key) {
			return fmt.Errorf("%w: it does not hold the stored file %s, which its rows name", ErrDamaged, key)
		}
	}
	return nil
}

// selfRefs are the columns that point at another row of the same table.
// Rows are loaded parents first.
var selfRefs = map[string][]string{"users": {"created_by"}, "tasks": {"parent_id"}, "docs": {"parent_id"}, "messages": {"parent_id"}}

// parentsFirst orders rows so that each comes after the row its cols point
// at, when that row is among them.
func parentsFirst(rows []map[string]any, cols []string) []map[string]any {
	byID := map[string]map[string]any{}
	for _, r := range rows {
		if s, ok := r["id"].(string); ok {
			byID[s] = r
		}
	}
	var out []map[string]any
	done := map[string]bool{}
	var visit func(r map[string]any, depth int)
	visit = func(r map[string]any, depth int) {
		rid, _ := r["id"].(string)
		if done[rid] {
			return
		}
		done[rid] = true
		if depth < 200 {
			for _, c := range cols {
				if pid, _ := r[c].(string); pid != "" && pid != rid {
					if p, ok := byID[pid]; ok {
						visit(p, depth+1)
					}
				}
			}
		}
		out = append(out, r)
	}
	for _, r := range rows {
		visit(r, 0)
	}
	return out
}

// tableOf gives the table an archive member holds the rows of, if it holds
// a table's rows.
func tableOf(name string) (string, bool) {
	if !strings.HasPrefix(name, "db/") || !strings.HasSuffix(name, ".jsonl") {
		return "", false
	}
	return strings.TrimSuffix(strings.TrimPrefix(name, "db/"), ".jsonl"), true
}

// rowsOf reads the rows of a table from its member, handing them to each
// as they are loaded: in batches, or all at once for a table whose rows
// point at each other, parents first. An upload still arriving is set
// back to its start (startOver). It hands no empty batch.
func rowsOf(table string, body io.Reader, each func(rows []map[string]any) error) error {
	batch := 500
	cols, self := selfRefs[table]
	if self {
		batch = 0 // all at once, to order parents first
	}
	return lines(body, batch, func(rows []map[string]any) error {
		if len(rows) == 0 {
			return nil
		}
		if self {
			rows = parentsFirst(rows, cols)
		}
		if table == "files" {
			for _, row := range rows {
				startOver(row)
			}
		}
		return each(rows)
	})
}

// lines reads JSON lines into rows, calling flush with each batch.
func lines(body io.Reader, batch int, flush func([]map[string]any) error) error {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 1<<20), 256<<20)
	var rows []map[string]any
	for sc.Scan() {
		var row map[string]any
		dec := json.NewDecoder(strings.NewReader(sc.Text()))
		if err := dec.Decode(&row); err != nil {
			return fmt.Errorf("%w: a row does not read: %w", ErrDamaged, err)
		}
		if row == nil {
			return fmt.Errorf("%w: a row is not an object: %.40s", ErrDamaged, sc.Text())
		}
		rows = append(rows, row)
		if batch > 0 && len(rows) >= batch {
			if err := flush(rows); err != nil {
				return err
			}
			rows = nil
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return flush(rows)
}

// oldEnough refuses an archive made at a schema version before
// store.OldestSchema, the oldest this Quadit restores, whole or one item of
// it; 0 is one that does not say.
func oldEnough(schema int, version string) error {
	if schema >= store.OldestSchema {
		return nil
	}
	if schema <= 0 {
		return fmt.Errorf("%w: it does not say which schema version it was made at, so it is older than schema version %d, the oldest this Quadit restores", ErrOldArchive, store.OldestSchema)
	}
	return fmt.Errorf("%w: it was made by Quadit %s (schema version %d), and this Quadit restores archives of schema version %d or later",
		ErrOldArchive, cmp.Or(version, "of an unknown version"), schema, store.OldestSchema)
}

// readable refuses an archive made at a schema version newer than the
// database's: this Quadit would drop what it does not know; and one made
// before store.OldestSchema.
func readable(ctx context.Context, st store.Store, made madeBy) error {
	if err := oldEnough(made.Schema, made.Version); err != nil {
		return err
	}
	ours, err := st.SchemaVersion(ctx)
	if err != nil {
		return err
	}
	if made.Schema > ours {
		return fmt.Errorf("%w: it was made by Quadit %s (schema version %d), and this Quadit knows schema version %d; restore it with Quadit %s or a later version",
			ErrNewerArchive, made.Version, made.Schema, ours, made.Version)
	}
	return nil
}

// Restore loads an archive into an empty database and file store. It
// first reads the whole archive and checks it (Verify, a schema this
// Quadit knows and restores, and the install secret), so a damaged,
// unreadable or too old (ErrOldArchive) one is
// refused before anything is written; it then loads every row in one
// transaction and stores the files meanwhile. When anything fails, the
// database is left empty and the files stored are taken out again, so the
// restore can be run again. The rows of an archive made at an older schema
// version are changed, in the same transaction, as the upgrades since
// would have changed them (store.Loader's UpgradeLoaded): a repair an
// upgrade made is not undone by a restore. An upload still arriving starts
// again from nothing, as its parts are not in an archive.
//
// sealer is the install secret the restored install will run with: an
// archive whose key check it does not open is refused (ErrOtherSecret),
// and so is one without a key check (ErrNoKeyCheck). nil is for an
// install whose secret is lost: the archive is restored unchecked, and
// what it sealed opens only if the install's secret is the one that
// sealed it.
func Restore(ctx context.Context, st store.Store, files blob.Store, sealer *auth.Sealer, archive io.ReadSeeker) (Manifest, error) {
	if err := Empty(ctx, st); err != nil {
		return Manifest{}, fmt.Errorf("%w; a full restore goes into an empty one (to bring back one task or page, name it)", err)
	}
	keyChecked := false
	m, err := check(archive, func(made madeBy) error {
		if err := readable(ctx, st, made); err != nil {
			return err
		}
		if sealer == nil {
			return nil
		}
		if made.KeyCheck == "" {
			return ErrNoKeyCheck
		}
		if !made.sealedWith(sealer) {
			return ErrOtherSecret
		}
		keyChecked = true
		return nil
	})
	if err == nil {
		err = oldEnough(m.Schema, "") // an archive without a first member to say it
	}
	if err == nil && sealer != nil && !keyChecked {
		err = ErrNoKeyCheck // an archive without a first member to hold one
	}
	if err != nil {
		return m, err
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return m, err
	}
	var stored []string
	interrupted := map[string]string{}
	err = st.Restore(ctx, func(l store.Loader) error {
		// Still empty where no holder writes: the restore holds the data
		// lock, and a server let go of the agents before it.
		if err := Empty(ctx, l); err != nil {
			return err
		}
		// What the server wrote on its own gives way to the archive's.
		if err := ClearHousekeeping(ctx, l); err != nil {
			return err
		}

		if _, err := read(archive, func(name string, body io.Reader) error {
			if key, ok := strings.CutPrefix(name, "files/"); ok {
				stored = append(stored, key)
				return files.Put(ctx, key, body, "")
			}
			return load(ctx, l, m.Schema, name, body, interrupted)
		}); err != nil {
			return err
		}
		if err := l.UpgradeLoaded(ctx, m.Schema); err != nil {
			return fmt.Errorf("bringing the archive's rows up to this version: %w", err)
		}
		return l.BindPastLoaded(ctx, time.Now().UnixMilli())
	})
	if err != nil {
		// The rows are gone with the transaction; the files go too, even when
		// the restore was cut off.
		for _, key := range stored {
			if derr := files.Delete(context.WithoutCancel(ctx), key); derr != nil {
				err = errors.Join(err, fmt.Errorf("the stored file %s is left behind: %w", key, derr))
			}
		}
		return m, err
	}
	return m, nil
}

// ownHousekeeping are the tables a server writes on its own before anyone
// sets the install up: its queue of jobs (the daily emptying of the trash)
// and its rate counts. A server that ran before a restore leaves rows in
// them, and the install is still empty; the restore replaces them with
// the archive's.
var ownHousekeeping = []string{"jobs", "rate_counters"}

// firstStart are the agents' tables a server's first start fills
// (store.Install's EnsureInstallRows), children first: an install whose
// rows there are as made is still empty, and they give way to the
// archive's.
var firstStart = []string{"host_logins", "accounts", "programs", "agent_settings"}

// ClearHousekeeping removes what a server wrote on its own into an install
// still empty (ownHousekeeping, firstStart), in the transaction that loads
// an archive into it: its queue of jobs does not act on the rows that
// come.
func ClearHousekeeping(ctx context.Context, l store.Loader) error {
	for _, table := range append(slices.Clone(ownHousekeeping), firstStart...) {
		if _, err := l.Delete(ctx, table); err != nil {
			return err
		}
	}
	return nil
}

// madeOnly are, of each firstStart table, the rows that are not as a first
// start makes them: an account held or of another kind, settings someone
// changed. A program or a sign-in the host observed is as a first start
// makes it too: the first start's host probes at once, and a restore
// clears what it saw for the host to observe again (load).
var madeOnly = map[string][][]store.Cond{
	"programs":       {},
	"host_logins":    {},
	"accounts":       {{store.Ne("kind", core.AccountHostLogin)}, {store.NotNull("held_until")}, {store.Gt("limit_streak", 0)}},
	"agent_settings": {{store.NotNull("updated_by")}},
}

// Counter counts a table's rows: a store, or a transaction loading one
// (store.Loader).
type Counter interface {
	Count(ctx context.Context, table string, where ...store.Cond) (int, error)
}

// ErrNotEmpty is Empty's refusal of an install that holds data. The error
// says what it holds.
var ErrNotEmpty = errors.New("this database already has data")

// Empty refuses a database that holds anything but what a server writes
// on its own before anyone sets the install up (ownHousekeeping), with
// ErrNotEmpty: what an archive brings would be mixed in with it.
func Empty(ctx context.Context, st Counter) error {
	for _, t := range store.Tables() {
		if slices.Contains(ownHousekeeping, t.Name) {
			continue
		}
		wheres, made := madeOnly[t.Name]
		if !made {
			wheres = [][]store.Cond{nil}
		}
		for _, where := range wheres {
			n, err := st.Count(ctx, t.Name, where...)
			if err != nil {
				return err
			}
			if n > 0 {
				return fmt.Errorf("%w (%d rows of %s)", ErrNotEmpty, n, t.Name)
			}
		}
	}
	return nil
}

// load loads one member of an archive, made at version schema, that holds a table's rows.
// interrupted holds, by conversation (its agent and task), the run that
// was open there and is loaded interrupted: runs load before the inbox, so
// an item that waited on its conversation is settled with that run.
func load(ctx context.Context, l store.Loader, schema int, name string, body io.Reader, interrupted map[string]string) error {
	table, ok := tableOf(name)
	if !ok {
		return nil
	}
	if _, known := store.TableNamed(table); !known {
		return nil // a table from a newer version: skip what this one cannot hold
	}
	now := time.Now().UnixMilli()
	return rowsOf(table, body, func(rows []map[string]any) error {
		for _, row := range rows {
			switch table {
			case "chats":
				if schema < store.ChatOwnersSchema {
					if err := ownChat(row); err != nil {
						return err
					}
				}
			case "api_tokens":
				revokeRunToken(row, now)
			case "runs":
				if interrupt(row, now) {
					// By its session: its agent in its thread.
					interrupted[str(row, "agent_id")+"/"+str(row, "thread_id")] = str(row, "id")
				}
			case "notifications":
				settle(row, interrupted)
				if str(row, "type") == core.NoteQuiet && row["archived_at"] == nil {
					row["archived_at"], row["read_at"] = now, now // its run ended (interrupt)
				}
			case "programs":
				// Unobserved: the restored install's host probes its own.
				row["found"], row["version"], row["path"], row["checked_at"], row["seen_seq"], row["models"] = false, "", "", nil, 0, nil
			case "host_logins":
				row["signed_in"], row["sign_in"], row["checked_at"], row["signed_seq"], row["signed_phase"] = false, core.SignInUnknown, nil, 0, 0
			case "agent_settings":
				row["enabled"] = false // an admin turns them on where they now run
			}
		}
		err := l.Load(ctx, table, rows)
		if table == "chats" && errors.Is(err, store.ErrConflict) {
			return fmt.Errorf("%w: %w", store.ErrManyChats, err)
		}
		return err
	})
}

// ownChat gives a chat of an archive made before that its owner, as that upgrade does: its project, or the person
// who started it, whose main chat it is. One in the trash is refused, as
// the upgrade refuses it.
func ownChat(row map[string]any) error {
	if row["deleted_at"] != nil {
		return fmt.Errorf("%w: C-%v is in the trash", store.ErrManyChats, row["number"])
	}
	row["main"] = true
	if row["project_id"] == nil {
		row["person_id"] = row["created_by"]
	}
	return nil
}

// Item names one task or page to bring back from an archive.
type Item struct {
	Workspace string // slug
	Kind      string // task or doc
	Ref       string // a task key or id, or a page id
}

// RestoreItem brings one task or page back from an archive into a database
// that has moved on, as it was when the archive was made: rows that are
// gone are put back, a row in the trash is taken out of it, and rows that
// changed since are set back. What was added since stays, except in a page:
// blocks the archive does not know are moved to the page's trash, so the
// page reads as it did. The rows are set back, the feed told and the
// search index brought up to date in one write to eng's database
// (engine.RestoreFromBackup): a restore that fails leaves the database as
// it was. Only the item's stored files, which are put back first, may
// stay. It returns the id of the task or page.
//
// The whole archive is read and checked first (Verify, and a schema this
// Quadit knows and restores), so nothing is written from one that is
// damaged or too old (ErrOldArchive). One made
// before an upgrade that changed stored rows of the item's kind is refused
// (ErrOlderArchive): those rows would not read as the upgrade left them.
func RestoreItem(ctx context.Context, eng *engine.Engine, files blob.Store, r io.ReadSeeker, it Item) (string, error) {
	st := eng.Store()
	m, err := check(r, func(made madeBy) error { return readable(ctx, st, made) })
	if err == nil {
		err = oldEnough(m.Schema, "") // an archive without a first member to say it
	}
	if err != nil {
		return "", err
	}
	changed, err := st.NewestRowChange(restoredTables(it.Kind))
	if err != nil {
		return "", err
	}
	if m.Schema < changed {
		return "", fmt.Errorf("%w: it was made at schema version %d, and the upgrade to version %d changed the stored rows of every %s; "+
			"bring it back from a backup made since, or restore the whole archive into an empty install", ErrOlderArchive, m.Schema, changed, kindWords[it.Kind])
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	ir := &itemRestore{ctx: ctx, st: st, files: files, it: it,
		decisions: map[string]bool{}, threads: map[string]map[string]any{}, keys: map[string]bool{}, pending: map[string]map[string]any{}}
	if _, err := read(r, ir.member); err != nil {
		return "", err
	}
	if ir.wsID == "" {
		return "", fmt.Errorf("workspace %q is %w", it.Workspace, ErrNotInArchive)
	}
	if ir.rootID == "" {
		return "", fmt.Errorf("%s %q of %s is %w", it.Kind, it.Ref, it.Workspace, ErrNotInArchive)
	}
	if err := eng.RestoreFromBackup(ctx, ir.wsID, it.Kind, ir.rootID, ir.setBack); err != nil {
		return "", err
	}
	if err := ir.putAgain(r); err != nil {
		return "", fmt.Errorf("brought back, but putting its files back again failed: %w", err)
	}
	return ir.rootID, nil
}

// putAgain puts again, from the archive, each stored file the restore put
// that is gone now its rows are in: the removal job, run between the put
// and the commit, saw no row that holds it and took it.
func (ir *itemRestore) putAgain(r io.ReadSeeker) error {
	gone := map[string]bool{}
	for _, key := range ir.put {
		f, _, err := ir.files.Open(ir.ctx, key)
		switch {
		case err == nil:
			f.Close()
		case errors.Is(err, blob.ErrNotFound):
			gone[key] = true
		default:
			return err
		}
	}
	if len(gone) == 0 {
		return nil
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err := read(r, func(name string, body io.Reader) error {
		if key, ok := strings.CutPrefix(name, "files/"); ok && gone[key] {
			return ir.files.Put(ir.ctx, key, body, "")
		}
		return nil
	})
	return err
}

// kindWords are what a person calls each kind of item.
var kindWords = map[string]string{"task": "task", "doc": "page"}

// itemTable is the table of each kind of item.
var itemTable = map[string]string{"task": "tasks", "doc": "docs"}

// partOf names, for each kind of item and each table whose rows are parts
// of one, the columns that say which item a row is part of.
var partOf = map[string]map[string][]string{
	"task": {
		"task_labels": {"task_id"},
		"decisions":   {"thread_id"},
		"messages":    {"thread_id"},
		"task_links":  {"task_id"},
		"attachments": {"thread_id"},
	},
	"doc": {
		"messages":      {"thread_id"},
		"task_links":    {"doc_id"},
		"doc_blocks":    {"doc_id"},
		"doc_versions":  {"doc_id"},
		"db_properties": {"database_id"},
		"db_views":      {"database_id"},
		"attachments":   {"thread_id"},
	},
}

// restoredTables are the tables whose rows bringing back an item of a
// kind may write: the item's own and its thread's, its parts', the
// options of a task's decisions, and the files its attachments show.
func restoredTables(kind string) []string {
	out := []string{itemTable[kind], "threads", "files"}
	if kind == "task" {
		out = append(out, "decision_options")
	}
	for table := range partOf[kind] {
		out = append(out, table)
	}
	return out
}

// itemRestore is one run of RestoreItem: what it brings back, and what it
// has learnt from the archive so far. Being one run, it holds the run's
// context.
type itemRestore struct {
	ctx   context.Context
	st    store.Store
	files blob.Store
	it    Item

	wsID   string // the workspace's id, once its row is read
	rootID string // the task's or page's id, once its row is read

	item      archived                  // the task's or page's own row
	thread    *archived                 // the item's thread's row, set back before it
	threadID  string                    // the item's thread, once its row is read
	threads   map[string]map[string]any // the workspace's thread rows, until the item is read
	parts     []archived                // the rows that are parts of it, in archive order
	decisions map[string]bool           // the task's decisions, by id
	keys      map[string]bool           // the stored files to bring back
	put       []string                  // those of them the archive held, put back
	blocks    []string                  // the page's blocks in the archive
	pending   map[string]map[string]any // the workspace's file rows, until we know which are wanted
	movedBack bool                      // the task is moved back to the project the archive has: it takes a number there
}

// archived is a row of the archive to set back, and the conditions that
// find it in the database if it is still there.
type archived struct {
	table string
	row   map[string]any
	where []store.Cond
}

// kept are the columns a row set back keeps as they are now: its place in
// the feed, and a task's number, belong to the database as it is.
var kept = []string{"created_seq", "updated_seq", "activity_seq", "number", "key", "seq"}

// str is a row's text column, or "" when it is not text.
func str(row map[string]any, k string) string { s, _ := row[k].(string); return s }

// member reads one member of the archive: a stored file, brought back if
// it is one of the item's, or the rows of a table the item may have rows
// in. The rows of the others (the feed, the audit log) are not even read.
func (ir *itemRestore) member(name string, body io.Reader) error {
	if key, ok := strings.CutPrefix(name, "files/"); ok {
		if !ir.keys[key] {
			return nil
		}
		ir.put = append(ir.put, key)
		return ir.files.Put(ir.ctx, key, body, "")
	}
	table, ok := tableOf(name)
	if !ok || (table != "workspaces" && !slices.Contains(restoredTables(ir.it.Kind), table)) {
		return nil
	}
	first := len(ir.parts)
	err := lines(body, 500, func(rows []map[string]any) error {
		for _, row := range rows {
			ir.row(table, row)
		}
		return nil
	})
	if err != nil {
		return err
	}
	// A reply is set back after the comment it answers.
	if cols, self := selfRefs[table]; self {
		ir.parentsFirst(ir.parts[first:], cols)
	}
	return nil
}

// parentsFirst orders parts of one table so that each comes after the
// part its cols point at.
func (ir *itemRestore) parentsFirst(parts []archived, cols []string) {
	byID := map[string]archived{}
	rows := make([]map[string]any, len(parts))
	for i, a := range parts {
		byID[str(a.row, "id")], rows[i] = a, a.row
	}
	for i, row := range parentsFirst(rows, cols) {
		parts[i] = byID[str(row, "id")]
	}
}

// row decides what one row of the archive is to the item: its workspace,
// the item itself, a part of it, or nothing.
func (ir *itemRestore) row(table string, row map[string]any) {
	switch {
	case table == "workspaces" && str(row, "slug") == ir.it.Workspace:
		ir.wsID = str(row, "id")
	case ir.wsID == "" || str(row, "workspace_id") != ir.wsID:
		// another workspace's
	case ir.isItem(table, row):
		ir.rootID = str(row, "id")
		row["deleted_at"] = nil // out of the trash
		if table == "tasks" {
			row["deleted_by"] = nil
		}
		ir.item = archived{table, row, []store.Cond{store.Eq("id", ir.rootID)}}
		ir.threadID = str(row, "thread_id")
		if th, ok := ir.threads[ir.threadID]; ok {
			ir.thread = &archived{"threads", th, []store.Cond{store.Eq("id", ir.threadID)}}
		}
	case table == "threads": // threads come before their owners in the archive
		ir.threads[str(row, "id")] = row
	case ir.rootID != "": // nothing can be a part before the item is found
		ir.part(table, row)
	}
}

// isItem says whether a row is the task or page being brought back.
func (ir *itemRestore) isItem(table string, row map[string]any) bool {
	id := str(row, "id")
	switch {
	case table == "tasks" && ir.it.Kind == "task":
		return strings.EqualFold(str(row, "key"), ir.it.Ref) || id == ir.it.Ref
	case table == "docs" && ir.it.Kind == "doc":
		return id == ir.it.Ref
	}
	return false
}

// part takes in a row that is part of the item: a label, decision,
// option, comment, link, block, version, property, view or attachment. A
// file row is kept in mind until an attachment asks for it, as files come
// before attachments in the archive; the file is then taken out of the
// trash, and its stored objects are marked to be brought back.
func (ir *itemRestore) part(table string, row map[string]any) {
	id := str(row, "id")
	byID := []store.Cond{store.Eq("id", id)}
	switch {
	case table == "files":
		ir.pending[id] = row
		return
	case table == "decision_options":
		if ir.decisions[str(row, "decision_id")] {
			ir.parts = append(ir.parts, archived{table, row, byID})
		}
		return
	case !ir.isPart(table, row):
		return
	}
	switch table {
	case "task_labels":
		byID = []store.Cond{store.Eq("task_id", ir.rootID), store.Eq("label_id", str(row, "label_id"))}
	case "decisions":
		ir.decisions[id] = true
		KeepNoSecret(row)
	case "doc_blocks":
		ir.blocks = append(ir.blocks, id)
	case "attachments":
		if f, ok := ir.pending[str(row, "file_id")]; ok {
			f["deleted_at"] = nil
			ir.parts = append(ir.parts, archived{"files", f, []store.Cond{store.Eq("id", str(f, "id"))}})
			ir.keys[str(f, "storage_key")] = true
			if pk := str(f, "preview_key"); pk != "" {
				ir.keys[pk] = true
			}
		}
	}
	ir.parts = append(ir.parts, archived{table, row, byID})
}

// KeepNoSecret blanks a decision row's secrets of the change it approves
// (core.KeptArgs): an archive made before approvals kept digests holds them
// as sent, which the upgrade blanked in the database. Restoring one item
// and importing an archive of Quadit 0.12.1 (importold) both go through it.
func KeepNoSecret(row map[string]any) {
	text, isText := row["action_args"].(string)
	raw := json.RawMessage(text)
	if !isText {
		raw, _ = json.Marshal(row["action_args"])
	}
	kept := core.KeptArgs(str(row, "action"), raw)
	if isText {
		row["action_args"] = string(kept)
		return
	}
	var v any
	if json.Unmarshal(kept, &v) == nil {
		row["action_args"] = v
	}
}

// isPart says whether a row of one of the partOf tables belongs to the
// item: by the item's id, or what is in its thread by the thread's.
func (ir *itemRestore) isPart(table string, row map[string]any) bool {
	for _, col := range partOf[ir.it.Kind][table] {
		want := ir.rootID
		if col == "thread_id" {
			want = ir.threadID
		}
		if want != "" && str(row, col) == want {
			return true
		}
	}
	return false
}

// noMoveOverLiveTree refuses a task's restore that moves it back to the
// project the archive has, as a move would be refused (taskMove): while a
// worktree of it is live, or an operation on one is open. One it moves
// back keeps the key it had since (keepMovedKey).
func (ir *itemRestore) noMoveOverLiveTree(tx store.Tx) error {
	if ir.item.table != "tasks" {
		return nil
	}
	var now core.Task
	there, err := store.Find(ir.ctx, tx, &now, store.Eq("id", str(ir.item.row, "id")))
	if err != nil || !there || now.ProjectID == str(ir.item.row, "project_id") {
		return err
	}
	var trees []core.Worktree
	if err := tx.List(ir.ctx, &trees, store.Where(store.Eq("task_id", now.ID))); err != nil {
		return err
	}
	ids := make([]string, 0, len(trees))
	live := false
	for _, t := range trees {
		ids = append(ids, t.ID)
		live = live || t.Live()
	}
	if !live && len(ids) > 0 {
		n, err := tx.Count(ir.ctx, "operations", store.In("worktree_id", ids), store.In("state", core.OpenOpStates))
		if err != nil {
			return err
		}
		live = n > 0
	}
	if live {
		return fmt.Errorf("%s was moved to another project since the backup, and %w there: remove or abandon it first, then restore the task", now.Key, ErrLiveTree)
	}
	ir.movedBack = true
	return moveBack(ir.ctx, tx, now, ir.item.row)
}

// moveBack numbers a task a restore moves back to the project the archive
// has (row), as a move does (taskMove, takeNumberIn): the key it had since
// is kept as one of its old keys, so links to it still find it; it takes
// back its number there unless another task holds it now, and that key is
// its own again, no longer an old one; else it takes the project's next.
func moveBack(ctx context.Context, tx store.Tx, now core.Task, row map[string]any) error {
	if err := tx.Upsert(ctx, core.TaskKey{WorkspaceID: now.WorkspaceID, Key: now.Key, TaskID: now.ID, At: time.Now().UnixMilli()}, "workspace_id", "key"); err != nil {
		return err
	}
	var p core.Project
	if err := tx.Get(ctx, &p, store.Eq("id", str(row, "project_id"))); err != nil {
		return err
	}
	back := str(row, "key")
	taken, err := tx.Count(ctx, "tasks", store.Eq("project_id", p.ID), store.Eq("number", row["number"]))
	if err != nil {
		return err
	}
	held, err := tx.Count(ctx, "tasks", store.Eq("key", back))
	if err != nil {
		return err
	}
	if taken+held == 0 && strings.HasPrefix(back, p.Key+"-") {
		_, err := tx.Delete(ctx, "task_keys", store.Eq("key", back), store.Eq("task_id", now.ID))
		return err
	}
	n, err := tx.Incr(ctx, "projects", "task_counter", 1, store.Eq("id", p.ID))
	if err != nil {
		return err
	}
	row["number"], row["key"] = n, fmt.Sprintf("%s-%d", p.Key, n)
	return nil
}

// setBack writes what was read, in tx: the item under its parent if that
// is still there, then its parts, each over its row if it is still here or
// in again if it is gone. In a page, the blocks written after the archive
// was made are then moved to the page's trash.
func (ir *itemRestore) setBack(tx store.Tx) error {
	// One of its id with another thread is one made since it was purged.
	if n, err := tx.Count(ir.ctx, ir.item.table, append(slices.Clone(ir.item.where), store.Ne("thread_id", core.ThreadID(ir.threadID)))...); err != nil {
		return err
	} else if n > 0 {
		return fmt.Errorf("this %s was deleted for good and another was %w, with the same id: restoring it would take the new one's place; "+
			"delete the new one for good first, or restore the whole archive into an empty install", kindWords[ir.it.Kind], ErrMadeAgain)
	}
	if err := ir.noMoveOverLiveTree(tx); err != nil {
		return err
	}
	if parent := str(ir.item.row, "parent_id"); parent != "" {
		n, err := tx.Count(ir.ctx, ir.item.table, store.Eq("id", parent))
		if err != nil {
			return err
		}
		if n == 0 {
			ir.item.row["parent_id"] = nil // its parent is gone for good
		}
	}
	all := append([]archived{ir.item}, ir.parts...)
	if ir.thread != nil {
		all = append([]archived{*ir.thread}, all...) // the thread before its owner
	}
	for _, a := range all {
		// Reconcile restored IDs with entity_ids (R2): keep existing rows of
		// the same kind, reject conflicts with a different kind, and reserve
		// missing rows so future creations cannot reuse their IDs.
		if kind, ok := restoreEntityKind[a.table]; ok {
			if eid := str(a.row, "id"); eid != "" {
				var reg core.EntityID
				found, err := store.Find(ir.ctx, tx, &reg, store.Eq("id", eid))
				if err != nil {
					return fmt.Errorf("%s: %w", a.table, err)
				}
				if found && reg.Kind != kind {
					return fmt.Errorf("%s %s was deleted for good and its id was %w as a %s", a.table, eid, ErrMadeAgain, reg.Kind)
				}
				if !found {
					if err := tx.Insert(ir.ctx, core.EntityID{WorkspaceID: ir.wsID, ID: eid, Kind: kind}); err != nil {
						return fmt.Errorf("%s: %w", a.table, err)
					}
				}
			}
		}
		// A run's reply whose run is gone (its task was purged) is a
		// comment like another.
		if run := str(a.row, "run_id"); a.table == "messages" && run != "" {
			n, err := tx.Count(ir.ctx, "runs", store.Eq("id", run))
			if err != nil {
				return err
			}
			if n == 0 {
				a.row["run_id"] = nil
			}
		}
		n, err := tx.Count(ir.ctx, a.table, a.where...)
		if err != nil {
			return fmt.Errorf("%s: %w", a.table, err)
		}
		if n > 0 {
			// Guard child rows (N8): never overwrite a row now owned by another
			// thread, page, database, decision, task, or epic.
			if err := checkRestoredOwner(ir.ctx, tx, a); err != nil {
				return err
			}
			keep := kept
			if ir.movedBack && a.table == ir.item.table && str(a.row, "id") == ir.rootID {
				// Its number and key are the project's it moves back to.
				keep = slices.DeleteFunc(slices.Clone(kept), func(c string) bool { return c == "number" || c == "key" })
			}
			err = tx.Overwrite(ir.ctx, a.table, a.row, keep, a.where...)
		} else {
			err = tx.Load(ir.ctx, a.table, []map[string]any{a.row})
		}
		if err != nil {
			return fmt.Errorf("%s: %w", a.table, err)
		}
	}
	if ir.it.Kind != "doc" {
		return nil
	}
	conds := []store.Cond{store.Eq("doc_id", ir.rootID), store.Null("deleted_at")}
	if len(ir.blocks) > 0 {
		conds = append(conds, store.NotIn("id", ir.blocks))
	}
	_, err := tx.Update(ir.ctx, "doc_blocks", map[string]any{"deleted_at": time.Now().UnixMilli()}, conds...)
	return err
}

// restoreEntityKind maps each table RestoreItem can touch to its entity_ids kind.
var restoreEntityKind = map[string]string{
	"tasks":            "task",
	"docs":             "doc",
	"threads":          "thread",
	"files":            "file",
	"messages":         "message",
	"decisions":        "decision",
	"decision_options": "option",
	"attachments":      "attachment",
	"task_links":       "link",
	"doc_blocks":       "block",
	"db_properties":    "property",
	"db_views":         "dbview",
}

// checkRestoredOwner refuses overwriting an existing child row whose parent
// column no longer matches the archived row (N8). Counting matching rows with
// Eq rather than Ne also catches a live row whose parent column is NULL.
func checkRestoredOwner(ctx context.Context, tx store.Tx, a archived) error {
	check := func(col string, val any, label string) error {
		same, err := tx.Count(ctx, a.table, append(slices.Clone(a.where), store.Eq(col, val))...)
		if err != nil {
			return fmt.Errorf("%s: %w", a.table, err)
		}
		if same == 0 {
			return fmt.Errorf("%s %s was deleted for good and another was %w on a different %s", a.table, str(a.row, "id"), ErrMadeAgain, label)
		}
		return nil
	}
	switch a.table {
	case "messages", "decisions", "attachments":
		if tid := str(a.row, "thread_id"); tid != "" {
			return check("thread_id", core.ThreadID(tid), "thread")
		}
	case "doc_blocks", "doc_versions":
		if did := str(a.row, "doc_id"); did != "" {
			return check("doc_id", did, "page")
		}
	case "db_properties", "db_views":
		if did := str(a.row, "database_id"); did != "" {
			return check("database_id", did, "database")
		}
	case "decision_options":
		if did := str(a.row, "decision_id"); did != "" {
			return check("decision_id", did, "decision")
		}
	case "task_links":
		if tid := str(a.row, "task_id"); tid != "" {
			if err := check("task_id", tid, "task"); err != nil {
				return err
			}
		}
		if eid := str(a.row, "epic_id"); eid != "" {
			if err := check("epic_id", eid, "epic"); err != nil {
				return err
			}
		}
		if did := str(a.row, "doc_id"); did != "" {
			if err := check("doc_id", did, "page"); err != nil {
				return err
			}
		}
	}
	return nil
}
