package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestEventPayloads pins the data of every kind of event the engine
// writes, as the feed serves it: one scenario touches every change type it
// can, and each event's type and data are compared with
// testdata/events.golden. The data is what the web app, agents and
// integrations read, so a change to its keys, nesting, empty values or key
// order shows here. Ids are numbered by first appearance, and the clock is
// the test's, so the file is the same on every run. Run with
// QUADIT_UPDATE_EVENTS=1 to write the file again.
//
// On Postgres the data is stored as jsonb, which keeps neither key order nor
// spacing, so there the comparison is of the decoded JSON with every id made
// alike.
func TestEventPayloads(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		evs, _ := eventScenario(t, st, false)
		got := numbered(evs)
		for i := range got {
			got[i] = unixPaths(got[i])
		}
		const file = "testdata/events.golden"
		if os.Getenv("QUADIT_UPDATE_EVENTS") != "" && t.Name() == "TestEventPayloads/sqlite" {
			if err := os.WriteFile(file, []byte(strings.Join(got, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			return
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		want := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		exact := strings.HasSuffix(t.Name(), "/sqlite")
		for i := 0; i < len(got) || i < len(want); i++ {
			g, w := lineAt(got, i), lineAt(want, i)
			if !exact {
				g, w = jsonbForm(t, g), jsonbForm(t, w)
			}
			if g != w {
				t.Fatalf("event %d differs from %s:\n got  %s\n want %s", i+1, file, g, w)
			}
		}
	})
}

// windowsPath is a source's path of the scenario on Windows, as JSON
// writes it (testdb.OSPath): "C:\\src\\events\\OPS".
var windowsPath = regexp.MustCompile(`"C:((?:\\\\[^"\\]+)+)"`)

// unixPaths is a golden line with the scenario's paths in the Unix form
// the file has, whatever system the test runs on.
func unixPaths(line string) string {
	return windowsPath.ReplaceAllStringFunc(line, func(q string) string {
		return `"` + strings.ReplaceAll(q[3:len(q)-1], `\\`, "/") + `"`
	})
}

func lineAt(lines []string, i int) string {
	if i < len(lines) {
		return lines[i]
	}
	return "(none)"
}

var anyID = regexp.MustCompile(`#\d+`)

// jsonbForm is a golden line as Postgres would give it back: keys in no
// particular order, so decoded and encoded again, and ids alike, since
// their numbering follows the order they are read in.
func jsonbForm(t *testing.T, line string) string {
	typ, data, ok := strings.Cut(line, " ")
	if !ok {
		return line
	}
	var v any
	if err := json.Unmarshal([]byte(anyID.ReplaceAllString(data, "#")), &v); err != nil {
		t.Fatalf("%s: %v", line, err)
	}
	out, _ := json.Marshal(v)
	return typ + " " + string(out)
}

// TestQuietEveryEvent checks that history brought in quietly says so in
// every event it writes, whatever the change: the scenario again, with every
// change quiet. A quiet event notifies nobody and sets off no rule; one that
// lost the mark would. The engine sets the mark on the one type every event's
// data is, so no event can be written without it.
func TestQuietEveryEvent(t *testing.T) {
	t.Parallel()
	evs, quiet := eventScenario(t, testdb.SQLite(t), true)
	n := 0
	for _, ev := range evs {
		if !quiet[ev.ChangeID] {
			continue // written by the engine itself: a rule, an upkeep job
		}
		n++
		if d, err := ev.Payload(); err != nil || !d.Quiet {
			t.Errorf("%s of a quiet change is not marked quiet: %s", ev.Type, ev.Data)
		}
	}
	if n < 100 {
		t.Fatalf("only %d events came from quiet changes", n)
	}
}

// eventScenario runs every change type the engine has (and the background
// jobs that write events) in one workspace, and returns the events written
// and the ids of the changes it applied, each quiet if asked.
func eventScenario(t *testing.T, st store.Store, quiet bool) (evs []core.Event, applied map[string]bool) {
	ctx := context.Background()
	// The scenario keeps secrets too; sealing is not what it is about.
	e := New(st, openSecrets{})
	clock := time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)
	e.now = func() time.Time {
		clock = clock.Add(time.Second)
		return clock
	}
	ws, owner, err := e.Bootstrap(ctx, BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram-events@example.com", OwnerHandle: "aram",
		WorkspaceSlug: "events", WorkspaceName: "Events"})
	if err != nil {
		t.Fatal(err)
	}
	ran, applied := map[string]bool{}, map[string]bool{}
	try := func(ch Change, actor string) (*Result, error) {
		ch.ID = id.New()
		ch.Quiet = ch.Quiet || quiet
		ran[ch.Type], applied[ch.ID] = true, true
		// Each with a credential of its own, not narrowed: a source on this
		// machine is the owner's to make (an install admin's).
		return e.Apply(ctx, ws.ID, Actor{UserID: actor, InstallAdmin: true}, ch)
	}
	as := func(actor, typ string, args any) *Result {
		t.Helper()
		raw, _ := json.Marshal(args)
		res, err := try(Change{Type: typ, Args: raw}, actor)
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		return res
	}
	do := func(typ string, args any) *Result {
		t.Helper()
		return as(owner.ID, typ, args)
	}
	type M = map[string]any
	file := func(name string) string {
		t.Helper()
		f := core.File{ID: id.New(), WorkspaceID: ws.ID, Name: name, ContentType: "image/png", Size: 3, StorageKey: "k/" + name,
			State: core.FileReady, UploadedBy: owner.ID, CreatedAt: e.Now()}
		if err := st.Write(ctx, ws.ID, func(tx store.Tx) error { return tx.Insert(ctx, f) }); err != nil {
			t.Fatal(err)
		}
		return f.ID
	}
	// picture is a file the upload read as a picture, with its size: an emoji's image.
	picture := func(name string) string {
		t.Helper()
		fileID := file(name)
		if err := st.Write(ctx, ws.ID, func(tx store.Tx) error {
			_, err := tx.Update(ctx, "files", map[string]any{"width": 2, "height": 2}, store.Eq("id", fileID))
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return fileID
	}

	// The workspace and who is in it.
	do("workspace.update", M{"name": "Events and more"})
	do("workspace.agents.set", M{"enabled": true, "parallel": 2})
	artist := do("agent.create", M{"program": "claude", "name": "Artist", "handle": "artist", "role": "admin", "scope": M{"needs_approval": []string{}}}).Ref
	do("agent.update", M{"id": "@artist", "description": "draws", "model": "opus"})
	do("member.update", M{"id": "@artist", "title": "Painter"})
	_, _, err = e.Bootstrap(ctx, BootstrapArgs{OwnerName: "Bea", OwnerEmail: "bea-events@example.com", OwnerHandle: "bea",
		WorkspaceSlug: "elsewhere", WorkspaceName: "Elsewhere"})
	if err != nil {
		t.Fatal(err)
	}
	do("member.add", M{"user": "bea-events@example.com", "handle": "bea", "role": "member"})
	do("member.remove", M{"id": "@bea"})

	// Projects and what sorts their tasks.
	do("project.create", M{"key": "SVA", "name": "Samurai vs Alien", "settings": M{"cycles": true, "cycle_days": 7}})
	do("project.create", M{"key": "OPS", "name": "Operations"})
	do("project.update", M{"id": "OPS", "description": "the boring part"})
	// A project's source, under a hold of a machine: a check and a change
	// of policy on OPS's (written as a holder's answers leave it), its
	// re-pin, a change of place on SVA, a clear of SRC's: the requests
	// write no event.
	hold, err := e.TakeHold(ctx, HoldOptions{Host: id.New(), Quiet: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hold.Close)
	do("project.create", M{"key": "SRC", "name": "Sources"})
	putSource := func(key, state string) core.ProjectSource {
		t.Helper()
		var p core.Project
		if err := st.In(ws.ID).Get(ctx, &p, store.Eq("key", key)); err != nil {
			t.Fatal(err)
		}
		s := core.ProjectSource{ID: id.New(), WorkspaceID: ws.ID, ProjectID: p.ID, Kind: core.SourceKindLocal, Path: testdb.OSPath("/src/events/" + key), Mode: core.FolderWorktree, Base: "main",
			MergePolicy: core.MergeAsk, PushPolicy: core.PushNever, Rev: 1, State: state, Canonical: testdb.OSPath("/src/events/" + key), Identity: "1:" + key, CommonDir: "/src/" + key + "/.git", CommonID: "2:" + key, BaseRef: "refs/heads/main",
			CheckedBinding: hold.Binding(), AskedSeq: 1, ObsSeq: 1, SeenSeq: 1, AnsweredSeq: 1, CheckedAt: 1, SetBy: p.CreatedBy, SetAt: 1}
		if err := st.Write(ctx, ws.ID, func(tx store.Tx) error { return tx.Insert(ctx, s) }); err != nil {
			t.Fatal(err)
		}
		return s
	}
	opsSource, srcSource := putSource("OPS", core.SourceChanged), putSource("SRC", core.SourceReady)
	do("project.source.check", M{"project": "OPS", "expect": M{"id": opsSource.ID, "rev": 1}})
	do("project.source.set", M{"project": "OPS", "expect": M{"id": opsSource.ID, "rev": 1}, "path": opsSource.Path, "mode": core.FolderWorktree,
		"merge": core.MergeAuto})
	do("project.source.repin", M{"project": "OPS", "expect": M{"id": opsSource.ID, "rev": 2}, "abandon": []string{}})
	do("project.source.set", M{"project": "SVA", "expect": nil, "path": testdb.OSPath("/src/events/SVA"), "mode": core.FolderInPlace})
	do("project.source.clear", M{"project": "SRC", "expect": M{"id": srcSource.ID, "rev": 1}, "abandon": []string{}})
	do("status.create", M{"project": "SVA", "name": "Polish", "category": "started"})
	do("status.update", M{"id": "Polish", "color": "#123456"})
	do("label.create", M{"project": "SVA", "name": "art"})
	do("label.update", M{"id": "art", "color": "#ff0000"})
	do("label.create", M{"project": "SVA", "name": "sound"})
	epic := do("epic.create", M{"project": "SVA", "name": "Combat"}).Ref
	do("epic.update", M{"id": epic, "state": "active"})
	milestone := do("milestone.create", M{"epic": epic, "name": "Alpha"}).Ref
	do("milestone.update", M{"id": milestone, "description": "first playable"})
	cycle := do("cycle.create", M{"project": "SVA", "name": "Later", "starts_on": "2026-06-01", "ends_on": "2026-06-07"}).Ref
	do("cycle.update", M{"id": cycle, "name": "Much later"})
	var first core.Cycle
	if err := st.In(ws.ID).Get(ctx, &first, store.Eq("starts_on", "2026-01-04")); err != nil {
		t.Fatal(err)
	}
	tpl := do("template.create", M{"project": "SVA", "name": "Bug", "title": "Bug: "}).Ref
	do("template.update", M{"id": tpl, "description": "what broke"})
	view := do("view.create", M{"name": "Mine", "project": "SVA", "query": M{"assignee": []string{"me"}}, "shared": true}).Ref
	do("view.update", M{"id": view, "description": "my tasks"})
	pref := do("preference.create", M{"body": "Prefer small commits", "project": "SVA"}).Ref
	do("preference.update", M{"id": pref, "body": "Prefer small, clear commits"})

	// Tasks and what happens in them.
	do("task.create", M{"project": "SVA", "title": "Explosion effect", "assignee": "@artist", "labels": []string{"art", "sound"},
		"epic": epic, "milestone": milestone, "cycle": first.ID})
	do("task.create", M{"project": "SVA", "title": "Sword sound", "waiting_on": "@artist", "waiting_on_note": "pick one"})
	do("task.create", M{"project": "SVA", "title": "Title screen", "template": tpl})
	do("task.update", M{"id": "SVA-1", "title": "Big explosion", "priority": 2, "due_on": "2026-02-01"})
	do("task.update", M{"id": "SVA-2", "waiting_on": nil})
	as(artist, "task.take", M{"id": "SVA-1"})
	as(artist, "task.release", M{"id": "SVA-1"})
	do("watch.set", M{"type": "task", "subject": "SVA-2", "watching": false})
	do("watch.set", M{"type": "task", "subject": "SVA-2", "watching": true})
	rel := id.New()
	do("relation.add", M{"id": rel, "task": "SVA-1", "type": "blocks", "other": "SVA-2"})
	do("relation.remove", M{"id": rel})
	link, plain := id.New(), id.New()
	do("link.set", M{"id": link, "task": "SVA-1", "kind": "pr", "url": "https://example.com/pr/1", "title": "Explosions", "repo": "a/b", "ref": "1"})
	do("link.set", M{"id": link, "task": "SVA-1", "kind": "pr", "url": "https://example.com/pr/1", "repo": "a/b", "ref": "1", "state": "merged"})
	do("link.set", M{"id": plain, "task": "SVA-1", "kind": "url", "url": "https://example.com/notes"})
	do("link.set", M{"id": plain, "task": "SVA-1", "kind": "url", "url": "https://example.com/notes", "title": "Notes"})
	do("link.remove", M{"id": link})
	cm := do("message.create", M{"task": "SVA-1", "body": "Looks good", "attachments": []M{{"file": file("a.png")}}}).Ref
	do("message.update", M{"id": cm, "body": "Looks very good"})
	do("message.update", M{"id": cm, "resolved": true})
	do("message.delete", M{"id": cm})
	att := do("attachment.add", M{"task": "SVA-1", "file": file("b.png"), "caption": "first try"}).Ref
	do("attachment.remove", M{"id": att})
	do("attachment.restore", M{"id": att})
	emoji := do("emoji.create", M{"name": "boss", "file": picture("boss.png")}).Ref
	do("emoji.delete", M{"id": emoji})
	do("emoji.restore", M{"id": emoji})
	dec := do("decision.open", M{"task": "SVA-1", "question": "Which one?", "recommended": 1, "ask": "@artist",
		"options": []M{{"label": "A", "attachments": []M{{"file": file("c.png")}}}, {"label": "B"}}}).Ref
	do("decision.update", M{"id": dec, "details": "both are fine"})
	as(artist, "decision.pick", M{"id": dec, "option": 1, "note": "A it is"})
	do("decision.unclear", M{"id": dec, "note": "which A?"})
	do("decision.delete", M{"id": dec})
	do("decision.restore", M{"id": dec})
	moot := do("decision.open", M{"task": "SVA-1", "question": "Which sky?", "ask": "@artist", "options": []M{{"label": "Day"}, {"label": "Night"}}}).Ref
	as(artist, "decision.close", M{"id": moot, "note": "settled in the comments"})
	do("notify", M{"user": "@artist", "task": "SVA-1", "message": "have a look"})
	as(artist, "notification.read", M{"all": true})
	// The artist's queue. Quiet changes ask no one to work: there is no
	// run then to stop.
	if quiet {
		if _, err := try(Change{Type: "run.stop", Args: json.RawMessage(`{"id":"` + id.New() + `"}`)}, owner.ID); err == nil {
			t.Fatal("a run that does not exist was stopped")
		}
		if _, err := try(Change{Type: "run.retry", Args: json.RawMessage(`{"id":"` + id.New() + `"}`)}, owner.ID); err == nil {
			t.Fatal("a run that does not exist was asked again")
		}
		do("session.fresh", M{"task": "SVA-1", "agent": "@artist"})
	} else {
		eventRuns(t, e, hold, st, ws.ID, owner.ID, artist, do)
	}
	do("task.move", M{"id": "SVA-3", "project": "OPS"})
	do("task.delete", M{"id": "SVA-2"})
	do("task.restore", M{"id": "SVA-2"})
	do("task.update", M{"id": "SVA-2", "status": "Done"})

	// The engine at work by itself: a rule, history brought in quietly, the
	// cycle rolling over.
	rule := do("rule.create", M{"name": "Ping", "match": M{"event_types": []string{"task.updated"}}, "action": M{"kind": "notify", "user_id": owner.ID, "message": "x"}}).Ref
	do("rule.update", M{"id": rule, "name": "Ping me", "match": M{"event_types": []string{"task.updated"}}, "action": M{"kind": "notify", "user_id": owner.ID, "message": "y"}})
	if err := e.System(ctx, ws.ID, owner.ID, func(s *Sys) error {
		s.From(rule)
		return s.Do("task.update", M{"id": "SVA-1", "priority": 1})
	}); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(M{"project": "SVA", "title": "Imported", "assignee": "@artist"})
	if _, err := try(Change{Type: "task.create", Args: raw, Quiet: true}, owner.ID); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(8 * 24 * time.Hour)
	if err := e.RollCycles(ctx); err != nil {
		t.Fatal(err)
	}
	do("task.update", M{"id": "SVA-1", "cycle": nil})
	clock = clock.Add(7 * 24 * time.Hour)
	if err := e.RollCycles(ctx); err != nil { // nothing left to roll over
		t.Fatal(err)
	}

	// Resources, and holds on them that pass on and run out.
	do("resource.create", M{"name": "gpu"})
	do("resource.acquire", M{"resource": "gpu", "task": "SVA-1"})
	as(artist, "resource.acquire", M{"resource": "gpu"})
	do("resource.release", M{"resource": "gpu"})
	clock = clock.Add(24 * time.Hour)
	if err := e.ExpireHolds(ctx); err != nil {
		t.Fatal(err)
	}
	do("resource.delete", M{"id": "gpu"})

	// What reaches outside.
	hook := do("webhook.create", M{"name": "out", "url": "https://example.com/hook"}).Ref
	do("webhook.update", M{"id": hook, "active": false})
	do("webhook.delete", M{"id": hook})
	integ := do("integration.create", M{"kind": "github", "name": "gh"}).Ref
	do("integration.update", M{"id": integ, "active": false})
	do("integration.delete", M{"id": integ})
	secret := do("secret.set", M{"name": "TOKEN", "value": "s3cret"}).Ref
	do("secret.set", M{"id": secret, "name": "TOKEN", "description": "for builds"})
	do("secret.send", M{"name": "TOKEN", "method": "POST", "url": "https://example.com/build"})
	do("secret.delete", M{"id": secret})

	// Pages, databases and their history.
	page := do("doc.create", M{"title": "Plan", "project": "SVA", "markdown": "# Plan\n\nFirst para.\n"}).Ref
	do("doc.create", M{"title": "Empty"})
	para := id.New()
	do("doc.edit", M{"doc": page, "ops": []M{{"op": "insert", "block": M{"id": para, "type": "paragraph", "content": "Second para."}}}})
	do("doc.edit", M{"doc": page, "ops": []M{{"op": "delete", "id": para}}})
	do("doc.snapshot", M{"doc": page, "label": "v1"})
	var ver core.DocVersion
	if err := st.In(ws.ID).Get(ctx, &ver, store.Eq("label", "v1")); err != nil {
		t.Fatal(err)
	}
	do("doc.write", M{"doc": page, "markdown": "# Plan\n\nAll new.\n"})
	do("doc.revert", M{"doc": page, "version": ver.ID})
	do("doc.update", M{"id": page, "title": "The plan"})
	do("message.create", M{"doc": page, "body": "on the page"})
	pcm := do("message.create", M{"doc": page, "body": "another"}).Ref
	do("message.update", M{"id": pcm, "resolved": true})
	do("message.delete", M{"id": pcm})
	do("attachment.add", M{"doc": page, "file": file("d.png")})
	mine := do("doc.create", M{"title": "Mine", "private": true}).Ref
	do("doc.update", M{"id": mine, "shared_with": []string{"@artist"}})
	do("doc.update", M{"id": mine, "shared_with": []string{}})
	do("doc.create", M{"title": "Details", "parent": page})
	do("doc.update", M{"id": page, "project": "OPS"})
	db := do("doc.create", M{"title": "Assets", "kind": "database"}).Ref
	prop := do("property.create", M{"database": db, "name": "Kind", "type": "select"}).Ref
	do("property.update", M{"id": prop, "database": db, "name": "Sort"})
	row := do("doc.create", M{"title": "Sword", "parent": db}).Ref
	do("doc.update", M{"id": row, "props": M{prop: "blade"}})
	do("property.update", M{"id": prop, "database": db, "rename_option": M{"from": "blade", "to": "edge"}})
	dbv := do("dbview.create", M{"database": db, "name": "Board", "type": "board"}).Ref
	do("dbview.update", M{"id": dbv, "database": db, "name": "Kanban"})
	do("dbview.delete", M{"id": dbv})
	do("property.delete", M{"id": prop})
	src := do("source.create", M{"title": "Docs", "repo": "/tmp/nowhere"}).Ref
	do("source.update", M{"id": src, "branch": "main"})
	do("source.delete", M{"id": src})
	do("doc.delete", M{"id": mine})
	do("doc.delete", M{"id": row})
	do("doc.restore", M{"id": row})

	// Taking things apart.
	do("label.delete", M{"id": "sound"})
	do("milestone.delete", M{"id": milestone})
	do("epic.delete", M{"id": epic})
	do("status.delete", M{"id": "Polish", "move_to": "Backlog"})
	do("cycle.delete", M{"id": cycle})
	do("template.delete", M{"id": tpl})
	do("view.delete", M{"id": view})
	do("preference.delete", M{"id": pref})
	do("rule.delete", M{"id": rule})
	do("samples.add", M{"agent": "@artist"})
	do("samples.remove", M{})
	do("project.delete", M{"id": "OPS"})

	// Upkeep: what a restore announces, and the trash emptied, with a task
	// in it.
	t1 := do("task.create", M{"project": "SVA", "title": "Restored"}).Ref
	thrown := do("task.create", M{"project": "SVA", "title": "Thrown away"}).Ref
	do("task.delete", M{"id": thrown})
	if err := e.RestoreFromBackup(ctx, ws.ID, "task", t1, func(store.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := e.RestoreFromBackup(ctx, ws.ID, "doc", page, func(store.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(60 * 24 * time.Hour)
	if _, _, err := e.PurgeTrash(ctx, 30*24*time.Hour); err != nil {
		t.Fatal(err)
	}

	// What is put back as it was: an inbox taken out and back in, and an
	// epic, a milestone and a cycle taken out of the trash.
	as(artist, "notification.read", M{"all": true, "archive": true})
	as(artist, "notification.read", M{"all": true, "unarchive": true})
	epic = do("epic.create", M{"project": "SVA", "name": "Stealth"}).Ref
	milestone = do("milestone.create", M{"epic": epic, "name": "Beta"}).Ref
	cycle = do("cycle.create", M{"project": "SVA", "starts_on": "2027-01-04", "ends_on": "2027-01-10"}).Ref
	do("epic.delete", M{"id": epic})
	do("milestone.delete", M{"id": milestone})
	do("cycle.delete", M{"id": cycle})
	do("epic.restore", M{"id": epic})
	do("milestone.restore", M{"id": milestone})
	do("cycle.restore", M{"id": cycle})

	// A mistake put right at once: the undo names the change it takes back,
	// and the inbox item that change made goes with it.
	wrong := do("task.create", M{"project": "SVA", "title": "Made by mistake", "assignee": "@artist"})
	raw, _ = json.Marshal(M{"id": wrong.Ref})
	if _, err := try(Change{Type: "task.delete", Args: raw, Undoes: wrong.ChangeID}, owner.ID); err != nil {
		t.Fatal(err)
	}

	// A thread on words of a page: the words get its marker, an edit that
	// takes them out detaches it, an undo puts it back, and deleting it
	// takes the marker off.
	notes := do("doc.create", M{"title": "Notes", "markdown": "The boss has three phases.\n"}).Ref
	var words core.Block
	if err := st.In(ws.ID).Get(ctx, &words, store.Eq("doc_id", notes)); err != nil {
		t.Fatal(err)
	}
	onWords := do("message.create", M{"doc": notes, "block": words.ID, "quote": "three phases", "body": "Four?"}).Ref
	if err := st.In(ws.ID).Get(ctx, &words, store.Eq("id", words.ID)); err != nil {
		t.Fatal(err)
	}
	do("doc.edit", M{"doc": notes, "ops": []M{{"op": "update", "id": words.ID, "content": "The boss is gone."}}})
	do("doc.edit", M{"doc": notes, "ops": []M{{"op": "update", "id": words.ID, "content": words.Content}}})
	do("message.delete", M{"id": onWords})

	// A chat: its own row travels as a chat's, what is said in it in its
	// thread, its events in the chat.
	mainChat := func(project string) string {
		t.Helper()
		var p core.Project
		if err := st.In(ws.ID).Get(ctx, &p, store.Eq("key", project)); err != nil {
			t.Fatal(err)
		}
		ch, there, err := MainChat(ctx, st.In(ws.ID), p.ID, "")
		if err != nil || !there {
			t.Fatalf("the main chat of %s: %v, %v", project, there, err)
		}
		return ch.Key()
	}
	chat := mainChat("SVA")
	do("chat.set_agent", M{"id": chat, "agent": "@artist"})
	do("chat.set_model", M{"id": chat, "effort": "high"})
	do("chat.reset", M{"id": chat})
	goal := as(artist, "goal.propose", M{"chat": chat, "epic": "Trains", "promises": []M{{"text": "The train moves", "proof": "Tryout"}}, "left_out": "Music", "ask": "@aram"}).Ref
	do("goal.agree", M{"epic": goal, "promises": []M{{"text": "The train moves", "proof": "Tryout"}, {"text": "It rains"}}, "review": "yes"})
	do("message.create", M{"chat": chat, "body": "Plan the boss fight\nin two parts"})
	weekly := do("schedule.create", M{"chat": chat, "body": "Plan the week", "timing": M{"kind": "once", "date": "2199-01-07", "time": "09:00", "zone": "Europe/Berlin"}}).Ref
	do("schedule.update", M{"id": weekly, "body": "Plan it", "paused": true})
	do("schedule.delete", M{"id": weekly})
	once := do("schedule.create", M{"chat": chat, "body": "Plan it", "timing": M{"kind": "once", "date": "2199-01-07", "time": "09:00", "zone": "Europe/Berlin"}}).Ref
	do("schedule.run", M{"id": once}) // its one time: it goes
	// The merges below are the only run's: the reply is stopped, then the
	// schedule's, which the stop left. A quiet message asks none.
	for {
		var asked core.Run
		if there, err := store.Find(ctx, st.In(ws.ID), &asked, store.In("state", core.OpenRunStates), store.Eq("agent_id", artist)); err != nil {
			t.Fatal(err)
		} else if !there {
			break
		}
		do("run.stop", M{"id": asked.ID})
	}

	// Merges and worktrees: a chat's run asks them, with its token, never
	// quiet (quiet is an admin's bringing in history), so not among the
	// changes whose events say so.
	byRun := func(a Actor, typ string, args any) *Result {
		t.Helper()
		raw, _ := json.Marshal(args)
		ch := Change{ID: id.New(), Type: typ, Args: raw}
		ran[typ] = true
		res, err := e.Apply(ctx, ws.ID, a, ch)
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		return res
	}
	eventMerges(t, e, hold, st, ws.ID, owner.ID, do, byRun)

	do("workspace.delete", M{"confirm": "events"})

	for _, typ := range ChangeTypes() {
		if !ran[typ] {
			t.Errorf("the scenario does not run %s: add it, so the events it writes are pinned too", typ)
		}
	}

	evs, err = st.In(ws.ID).Events(ctx, store.EventFilter{Limit: 100000})
	if err != nil {
		t.Fatal(err)
	}
	return evs, applied
}

// numbered gives each event as "type data", its ids numbered by first
// appearance.
func numbered(evs []core.Event) []string {
	ids := map[string]string{}
	number := func(s string) string {
		return uuidish.ReplaceAllStringFunc(s, func(u string) string {
			if n, ok := ids[u]; ok {
				return n
			}
			ids[u] = fmt.Sprintf("#%d", len(ids)+1)
			return ids[u]
		})
	}
	var lines []string
	for _, ev := range evs {
		data := bytes.TrimSpace(ev.Data)
		lines = append(lines, ev.Type+" "+number(treeBranch.ReplaceAllString(string(data), "$1-#")))
	}
	return lines
}

var uuidish = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// treeBranch is a branch Quadit made for a task, which ends in random digits.
var treeBranch = regexp.MustCompile(`(quadit/[A-Z0-9]+-\d+)-[0-9a-f]{12}`)

// openSecrets keeps secrets as they are, for a scenario that is not about
// sealing them.
type openSecrets struct{}

func (openSecrets) Seal(plain string) (string, error) { return plain, nil }
func (openSecrets) Digest(plain string) string        { return "d(" + plain + ")" }

// eventRuns is the scenario's part on the queue of work: the install's
// agents claim the artist's run the owner's words on SVA-1 asked for, in
// the project's source, and end it with a reply. The owner's next words
// make another run, which is stopped.
func eventRuns(t *testing.T, e *Engine, h *Hold, st store.Store, ws, owner, artist string, do func(typ string, args any) *Result) {
	t.Helper()
	ctx := context.Background()
	type M = map[string]any
	testdb.Agents(t, st, ws, "SVA")
	r := e.Runner(ctx, h)
	// The scenario's open request on SVA's source, which keeps its runs,
	// is refused by the holder.
	work, err := r.Pending(seam.Fence(h.Fence()))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range work.Requests {
		if err := errors.Join(r.Take(seam.Fence(h.Fence()), q.ID), r.Answer(seam.Fence(h.Fence()), q.ID, seam.Answer{State: "refused", Reason: "not_found"})); err != nil {
			t.Fatal(err)
		}
	}
	g, wait, err := r.Grant(seam.Fence(h.Fence()), id.New())
	if err != nil || g == nil {
		t.Fatalf("grant: %v, %v", wait, err)
	}
	if err := errors.Join(r.Preparing(g.Ref), r.Launched(g.Ref)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Accept(g.Ref, seam.Accepted{ID: id.New(), ProgramSession: id.New(), SessionGen: g.Session.Generation}); err != nil {
		t.Fatal(err)
	}
	if err := r.End(g.Ref, seam.Ended{ID: id.New(), State: core.RunDone, Final: "It explodes now.", SessionGen: g.Session.Generation}); err != nil {
		t.Fatal(err)
	}
	if err := r.Reaped(g.Ref.Fence, g.Ref.ClaimID); err != nil {
		t.Fatal(err)
	}
	do("message.create", M{"task": "SVA-1", "body": "@artist louder, please"})
	var next core.Run
	if err := st.In(ws).Get(ctx, &next, store.Eq("agent_id", artist), store.In("state", core.OpenRunStates)); err != nil {
		t.Fatal(err)
	}
	do("run.stop", M{"id": next.ID})
	// The latest run on SVA-1 is asked again and stopped; then the
	// conversation starts afresh.
	var sva1 core.Task
	if err := st.In(ws).Get(ctx, &sva1, store.Eq("key", "SVA-1")); err != nil {
		t.Fatal(err)
	}
	var latest []core.Run
	if err := st.In(ws).List(ctx, &latest, store.Q{Where: []store.Cond{store.Eq("agent_id", artist), store.Eq("thread_id", sva1.ThreadID)},
		Order: "-requested_at,-id", Limit: 1}); err != nil || len(latest) != 1 {
		t.Fatalf("the latest run on SVA-1: %v, %v", latest, err)
	}
	if latest[0].Open() {
		do("run.stop", M{"id": latest[0].ID})
	}
	again := do("run.retry", M{"id": latest[0].ID}).Ref
	do("run.stop", M{"id": again})
	do("session.fresh", M{"task": "SVA-1", "agent": "@artist"})
}

// eventMerges is the scenario's part on merges and worktrees: a chat's
// run asks a merge of a done task it handed off (canceled), and two
// --asks the holder checks and ends asked, whose merge decisions the
// person declines and closes; the tree is removed (another machine's
// removal, closed by its row), abandoned, and its loss accepted.
func eventMerges(t *testing.T, e *Engine, h *Hold, st store.Store, ws, owner string, do func(typ string, args any) *Result,
	byRun func(a Actor, typ string, args any) *Result) {
	t.Helper()
	ctx := context.Background()
	type M = map[string]any
	db := st.In(ws)
	r := e.Runner(ctx, h)
	fence := seam.Fence(h.Fence())
	ok := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	do("project.create", M{"key": "MRG", "name": "Merges"})
	testdb.Agents(t, st, ws, "MRG")
	var p core.Project
	ok("MRG", db.Get(ctx, &p, store.Eq("key", "MRG")))
	ok("its source", st.Write(ctx, ws, func(tx store.Tx) error {
		_, err := tx.Update(ctx, "project_sources", map[string]any{"mode": core.FolderWorktree, "base": "main", "merge_policy": core.MergeAuto,
			"push_policy": core.PushNever, "common_dir": "/src/MRG/.git", "common_id": "2:MRG", "base_ref": "refs/heads/main", "checked_binding": h.Binding()},
			store.Eq("project_id", p.ID), store.Null("retired_at"))
		return err
	}))
	do("agent.create", M{"program": "claude", "name": "Merger", "handle": "merger", "role": "member"})
	// Never quiet: a quiet chat asks no run of its agent.
	mergeChat, _, err := MainChat(ctx, db, p.ID, "")
	ok("the merging chat", err)
	chat := mergeChat.Key()
	do("chat.set_agent", M{"id": chat, "agent": "@merger"})
	raw, _ := json.Marshal(M{"chat": chat, "body": "Draw the gate, then merge it"})
	_, err = e.Apply(ctx, ws, Actor{UserID: owner, InstallAdmin: true}, Change{ID: id.New(), Type: "message.create", Args: raw})
	ok("a message there", err)
	g, wait, err := r.Grant(fence, id.New())
	if err != nil || g == nil || g.Chat.Key != chat {
		t.Fatalf("the merging chat's grant: %+v, %v, %v", g, wait, err)
	}
	ok("launch", errors.Join(r.Preparing(g.Ref), r.Launched(g.Ref)))
	_, err = r.Accept(g.Ref, seam.Accepted{ID: id.New(), ProgramSession: id.New(), SessionGen: g.Session.Generation})
	ok("accept", err)
	var token core.APIToken
	ok("its token", db.Get(ctx, &token, store.Eq("run_id", g.Ref.Run)))
	var run core.Run
	ok("its run", db.Get(ctx, &run, store.Eq("id", g.Ref.Run)))
	merger := Actor{UserID: run.AgentID, Run: run.ID, Token: token.ID}
	key := byRun(merger, "task.create", M{"project": "MRG", "title": "Draw the gate"}).Key
	do("task.update", M{"id": key, "status": "Done"})
	var task core.Task
	ok("the task", db.Get(ctx, &task, store.Eq("key", key)))
	var src core.ProjectSource
	ok("the source", db.Get(ctx, &src, store.Eq("project_id", p.ID), store.Null("retired_at")))
	base, head := strings.Repeat("0", 40), strings.Repeat("1", 40)
	now := e.Now()
	tree := core.Worktree{ID: id.New(), WorkspaceID: ws, ProjectID: p.ID, SourceID: src.ID, SourceRev: src.Rev, Binding: h.Binding(), TaskID: task.ID,
		Generation: 1, Slot: 1, AgentID: run.AgentID, Branch: "quadit/" + key + "-gate", Base: "main", BaseOID: base, Setup: "none", Isolation: core.IsolationHost, Disk: core.DiskMade,
		RunHead: head, RunHeadAt: now, SeenAt: now, CreatedAt: now, OpenedAt: now, UpdatedSeq: 1}
	ok("the tree", st.Write(ctx, ws, func(tx store.Tx) error { return tx.Insert(ctx, tree) }))

	merge := byRun(merger, "task.merge", M{"task": key, "request_id": id.New()}).Ref
	do("operation.cancel", M{"id": merge})
	asked := func() string {
		t.Helper()
		op := byRun(merger, "task.merge", M{"task": key, "ask": true, "request_id": id.New()}).Ref
		ok("start", r.Start(fence, seam.OpStart{ID: op, Kind: seam.OpMerge, Tree: tree.ID}))
		ok("checked", r.Step(fence, op, seam.StepNone, seam.StepChecked, seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: base, Head: head, PreviewTree: strings.Repeat("3", 40)}}))
		ok("asked", r.Finish(fence, op, seam.Outcome{State: seam.OpDone, Outcome: seam.Asked}))
		var link core.MergeApproval
		ok("the merge decision", db.Get(ctx, &link, store.Eq("ask_operation_id", op)))
		return link.DecisionID
	}
	do("decision.merge.pick", M{"id": asked(), "answer": "no"})
	do("decision.merge.close", M{"id": asked()})
	do("worktree.inspect", M{"worktree": tree.ID})
	removal := do("worktree.remove", M{"worktree": tree.ID, "request_id": id.New()}).Ref
	ok("foreign", st.Write(ctx, ws, func(tx store.Tx) error {
		_, err := tx.Update(ctx, "operations", map[string]any{"binding": h.Binding() + 100}, store.Eq("id", removal))
		return err
	}))
	do("operation.close", M{"id": removal, "words": "that machine is gone"})
	var seen core.Worktree
	ok("the tree", db.Get(ctx, &seen, store.Eq("id", tree.ID)))
	do("worktree.abandon", M{"worktree": tree.ID, "expect": M{"version": seen.UpdatedSeq}, "words": "kept"})
	ok("lost", st.Write(ctx, ws, func(tx store.Tx) error {
		_, err := tx.Update(ctx, "worktrees", map[string]any{"end_state": core.TreeLost, "disk": core.DiskGone, "ended_by": nil}, store.Eq("id", tree.ID))
		return err
	}))
	do("worktree.accept_loss", M{"worktree": tree.ID})
	ok("the end", r.End(g.Ref, seam.Ended{ID: id.New(), State: core.RunDone, Final: "Merged.", SessionGen: g.Session.Generation}))
	ok("the reap", r.Reaped(fence, g.Ref.ClaimID))
	eventReview(t, r, fence, st, ws, byRun)
}

// eventReview is the scenario's part on reviews: a task in MRG set to be
// reviewed is built and done, its review passes, and Quadit merges it.
func eventReview(t *testing.T, r *Runner, fence seam.Fence, st store.Store, ws string,
	byRun func(a Actor, typ string, args any) *Result) {
	t.Helper()
	ctx := context.Background()
	type M = map[string]any
	db := st.In(ws)
	ok := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	// Never quiet, as its assignment asks a run.
	var owner core.Member
	ok("the owner", db.Get(ctx, &owner, store.Eq("role", string(core.RoleOwner))))
	key := byRun(Actor{UserID: owner.UserID}, "task.create", M{"project": "MRG", "title": "Draw the moat", "assignee": "@merger", "review": "yes", "effort": "high"}).Key
	start := func() (*seam.Grant, Actor) {
		t.Helper()
		g, wait, err := r.Grant(fence, id.New())
		if err == nil && g != nil && g.Chat.Key != "" { // the merging chat hears of its task meanwhile
			ok("the chat's run", errors.Join(r.Preparing(g.Ref), r.Launched(g.Ref),
				r.End(g.Ref, seam.Ended{ID: id.New(), State: core.RunFailed, Reason: core.RunProgramError, SessionGen: g.Session.Generation}), r.Reaped(fence, g.Ref.ClaimID)))
			g, wait, err = r.Grant(fence, id.New())
		}
		if err != nil || g == nil || g.Task.Key != key {
			t.Fatalf("a grant on %s: %+v, %v, %v", key, g, wait, err)
		}
		ok("preparing", r.Preparing(g.Ref))
		if g.Tree.Disk == seam.DiskNone {
			facts := seam.TreeFacts{Branch: g.Tree.Branch, BaseOID: strings.Repeat("0", 40)}
			ok("the tree", errors.Join(r.WorktreeStep(g.Ref, g.Tree.ID, seam.DiskNone, seam.DiskMaking, facts),
				r.WorktreeStep(g.Ref, g.Tree.ID, seam.DiskMaking, seam.DiskMade, facts)))
		}
		ok("launch", r.Launched(g.Ref))
		_, err = r.Accept(g.Ref, seam.Accepted{ID: id.New(), ProgramSession: id.New(), SessionGen: g.Session.Generation})
		ok("accept", err)
		var token core.APIToken
		ok("its token", db.Get(ctx, &token, store.Eq("run_id", g.Ref.Run)))
		return g, Actor{UserID: token.UserID, Run: g.Ref.Run, Token: token.ID}
	}
	end := func(g *seam.Grant) {
		t.Helper()
		lines := 30
		ok("end", r.End(g.Ref, seam.Ended{ID: id.New(), State: core.RunDone, WorkedMS: 3000, Final: "Done.", SessionGen: g.Session.Generation,
			Tree: &wire.Tree{Head: strings.Repeat("4", 40), Ahead: 1, Lines: &lines}}))
		ok("reaped", r.Reaped(fence, g.Ref.ClaimID))
	}
	g, builder := start()
	byRun(builder, "task.update", M{"id": key, "status": "Done"})
	end(g)
	g, reviewer := start()
	byRun(reviewer, "review.finish", M{"verdict": "pass", "body": "The moat holds water."})
	end(g)
	// A goal's check: a task of its own, whose run says what it found.
	person := Actor{UserID: owner.UserID}
	epic := byRun(person, "epic.create", M{"project": "MRG", "name": "The moat"}).Ref
	byRun(person, "goal.agree", M{"epic": epic, "promises": []M{{"text": "The moat holds water"}}})
	byRun(person, "goal.check", M{"epic": epic})
	var checked core.Epic
	ok("the goal", db.Get(ctx, &checked, store.Eq("id", epic)))
	var check core.Task
	ok("its check", db.Get(ctx, &check, store.Eq("id", checked.Goal.Check.TaskID)))
	key = check.Key
	g, checker := start()
	byRun(checker, "goal.result", M{"promise": 1, "verdict": "pass", "note": "Filled it"})
	end(g)

	// An improvement: prepared, approved, one try kept and one cut off by its
	// person's stop.
	better := byRun(person, "improve.start", M{"project": "MRG", "what": "Make the moat fill faster", "agent": "@merger"})
	key = better.Key
	measured := func(head, outcome string, found seam.Measurement) {
		t.Helper()
		work, err := r.Pending(fence)
		ok("the work", err)
		for _, q := range work.Operations {
			if q.Kind != seam.OpMeasure {
				continue
			}
			lines := 30
			ok("the measurement", errors.Join(r.Start(fence, seam.OpStart{ID: q.ID, Kind: q.Kind, Tree: q.Tree, Version: q.Version}),
				r.Step(fence, q.ID, seam.StepNone, seam.StepSaved, seam.StepFacts{Saved: head}),
				r.Step(fence, q.ID, seam.StepSaved, seam.StepMeasured, seam.StepFacts{Measured: &found}),
				r.Finish(fence, q.ID, seam.Outcome{State: seam.OpDone, WorkedMS: 4000, Outcome: outcome, Tree: &wire.Tree{Head: head, Ahead: 1, Lines: &lines}})))
			return
		}
		t.Fatal("nothing is to be measured")
	}
	start0, best := strings.Repeat("0", 40), strings.Repeat("5", 40)
	g, improver := start()
	byRun(improver, "improve.propose", M{"what": "Time to fill", "unit": "s", "better": "lower", "script": "echo 9 > \"$QUADIT_MEASURED\"", "always": []string{"It holds water"}})
	end(g)
	measured(start0, seam.Measured, seam.Measurement{Values: []float64{9, 9, 9, 9, 9}, SlowestMS: 20})
	byRun(person, "improve.limits", M{"id": better.Ref, "limits": M{"tries": 5}})
	byRun(person, "improve.approve", M{"id": better.Ref})
	g, improver = start()
	byRun(improver, "improve.try", M{"idea": "A wider pipe"})
	end(g)
	measured(best, seam.MeasuredKept, seam.Measurement{Values: []float64{6}})
	g, improver = start()
	byRun(improver, "improve.try", M{"idea": "Two pipes", "learned": "Width helps"})
	byRun(person, "improve.stop", M{"id": better.Ref})
	ok("end", errors.Join(r.End(g.Ref, seam.Ended{ID: id.New(), State: core.RunStopped, WorkedMS: 3000, SessionGen: g.Session.Generation}), r.Reaped(fence, g.Ref.ClaimID)))
	measured(best, seam.Measured, seam.Measurement{Values: []float64{6}, Beside: []float64{9}})
}
