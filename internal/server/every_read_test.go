package server_test

import (
	"archive/zip"
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/server"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// readsClock is the server's clock for the reads' workspace: it starts an
// hour before now, so that a read that goes by the wall clock instead
// answers otherwise (QUADIT_READS_SHIFT, a duration, moves it from now
// instead, to show that the answers do not depend on when they are read),
// and goes on a millisecond
// each time it is read, whatever the wall clock does. Whether a computer
// is online, why a run waits and whether a claim still holds are then the
// same however slowly the test runs (QUADIT_READS_PAUSE waits that long
// before the reads, to show it).
func readsClock(t *testing.T) func() time.Time {
	start := readsStart()
	var ticks atomic.Int64
	return func() time.Time { return start.Add(time.Duration(ticks.Add(1)) * time.Millisecond) }
}

// readsStart is when the reads' clock starts, once for the whole test: a run
// of several minutes may pass that clock's midnight, and a day named before
// it and one named after are then not the same.
var readsStart = sync.OnceValue(func() time.Time { return time.Now().Add(readsShift()) })

// readsShift is how far the reads' clock is from the wall clock.
func readsShift() time.Duration {
	shift, err := time.ParseDuration(cmp.Or(os.Getenv("QUADIT_READS_SHIFT"), "-1h"))
	if err != nil {
		panic("QUADIT_READS_SHIFT: " + err.Error())
	}
	return shift
}

// readsDay names the day n days from today by the reads' clock, which is
// the server's: by the wall clock it is another day for as long as the two
// are on either side of midnight (the first hour of a day in UTC, with the
// clock an hour behind), and a cycle made by one and charted by the other
// is then a day off.
func readsDay(n int) string {
	return readsStart().UTC().AddDate(0, 0, n).Format("2006-01-02")
}

// TestEveryReadAnswersEachCallerTheSame holds every read the server has to
// what it answers today, for four callers who may see different things: the
// workspace's admin, a member limited to one project, an admin's token
// limited to one project, and a read-only member. One workspace with a
// little of everything is made (richWorkspace), then every GET route is
// called as each of them and the status and body written to
// testdata/reads/<caller>.golden, with ids, times and addresses made the
// same on every run. A route the server has that the test does not call
// fails it, so a new read is recorded or says why it is not.
//
// The files are what "who may see what" is today. A change to one is either
// a mistake or a change of access, and is looked at line by line. Run with
// QUADIT_UPDATE_READS=1 to write them again; QUADIT_READS_GOT=dir writes
// what a failing run got there, to compare by hand.
//
// The files are SQLite's answers. Postgres finds and orders some things
// differently (search, rows made in the same change, lists read without an
// order), so there only the status of each answer is compared with them. To
// hold Postgres to its own bodies while changing the reads, name a
// directory for them in QUADIT_READS_DIR: its answers are written there,
// and compared with the lines of each answer in the order of their text.
func TestEveryReadAnswersEachCallerTheSame(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSiteWith(t, st, func(cfg *server.Config) { cfg.PrivateNetworks, cfg.Clock = loopback, readsClock(t) })
		rw := newRichWorkspace(t, s, st)
		if pause, _ := time.ParseDuration(os.Getenv("QUADIT_READS_PAUSE")); pause > 0 {
			time.Sleep(pause) // a slow machine, between the workspace and the reads
		}
		for _, who := range rw.callers {
			rec := &recording{rw: rw, who: who}
			rec.everyRead()
			compareWithRecorded(t, who.name+".golden", rec.out.String())
		}
		rw.everyGetRouteWasCalled()
		rw.aRunReadsNoChat()
	})
}

// compareWithRecorded compares a recording with its file, or writes the
// file when QUADIT_UPDATE_READS is set.
func compareWithRecorded(t *testing.T, name, got string) {
	t.Helper()
	sqlite := strings.Contains(t.Name(), "/sqlite")
	dir, form := os.Getenv("QUADIT_READS_DIR"), linesInAnyOrder
	if dir == "" {
		dir, form = "testdata/reads", statusesOf
	}
	if sqlite {
		form = func(rec string) string { return rec }
	}
	file := filepath.Join(dir, name)
	if os.Getenv("QUADIT_UPDATE_READS") != "" {
		if sqlite || dir != "testdata/reads" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := string(raw)
	if gotDir := os.Getenv("QUADIT_READS_GOT"); gotDir != "" && got != want {
		if err := os.WriteFile(filepath.Join(gotDir, name), []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, want = form(got), form(want)
	if got == want {
		return
	}
	gotAnswers, wantAnswers := strings.Split(got, "\n=== "), strings.Split(want, "\n=== ")
	for i := 0; i < len(gotAnswers) || i < len(wantAnswers); i++ {
		g, w := lineAt(gotAnswers, i), lineAt(wantAnswers, i)
		if g == w {
			continue
		}
		gl, wl := strings.Split(g, "\n"), strings.Split(w, "\n")
		for j := 0; j < len(gl) || j < len(wl); j++ {
			if lineAt(gl, j) != lineAt(wl, j) {
				t.Errorf("%s: the answer to %q changed at its line %d:\n got  %s\n want %s", file, gl[0], j, lineAt(gl, j), lineAt(wl, j))
				break
			}
		}
		return
	}
}

func lineAt(lines []string, i int) string {
	if i < len(lines) {
		return lines[i]
	}
	return "(none)"
}

var numberedID = regexp.MustCompile(`<id #\d+>`)

// statusesOf is a recording with only what was asked and the status of each
// answer, in the order of what was asked, and the ids that are numbered in
// the order they were met alike.
func statusesOf(rec string) string {
	answers := strings.Split(numberedID.ReplaceAllString(rec, "<id>"), "\n=== ")
	for i, answer := range answers {
		lines := strings.SplitN(answer, "\n", 3)
		answers[i] = strings.Join(lines[:min(2, len(lines))], "\n")
	}
	sort.Strings(answers)
	return strings.Join(answers, "\n=== ")
}

// linesInAnyOrder is a recording with the lines of each answer in the order
// of their text, and the numbered ids alike: what stays the same when a
// database orders a list its own way.
func linesInAnyOrder(rec string) string {
	answers := strings.Split(numberedID.ReplaceAllString(rec, "<id>"), "\n=== ")
	for i, answer := range answers {
		asked, body, _ := strings.Cut(answer, "\n")
		lines := strings.Split(body, "\n")
		for j := range lines {
			lines[j] = strings.TrimSuffix(lines[j], ",")
		}
		sort.Strings(lines)
		answers[i] = asked + "\n" + strings.Join(lines, "\n")
	}
	sort.Strings(answers)
	return strings.Join(answers, "\n=== ")
}

// caller is one of those the reads are recorded for.
type caller struct {
	name  string
	hc    *http.Client // signed in by cookie, or nil
	token string       // or an API token
}

// richWorkspace is a workspace with a little of everything a read can
// show, and the ids the recording asks by.
type richWorkspace struct {
	t  *testing.T
	s  *site
	st store.Store
	n  *normaliser

	callers []caller
	artist  string  // the token of the agent @artist, limited to SVA
	ops     string  // the token of the agent @ops
	agents  *agents // the install's agents, as the server runs them

	ids map[string]string // what the recording asks by: a name -> an id
	// called notes each GET route that was asked, as its pattern.
	called map[string]bool
	hook   *receiver
}

func (rw *richWorkspace) id(name string) string {
	rw.t.Helper()
	v, ok := rw.ids[name]
	if !ok {
		rw.t.Fatalf("the workspace has nothing called %q", name)
	}
	return v
}

// newRichWorkspace makes the workspace. The order of what it does is the
// order of the feed, so adding to it moves every position after: add at the
// end of a part, and write the files again.
func newRichWorkspace(t *testing.T, s *site, st store.Store) *richWorkspace {
	t.Helper()
	rw := &richWorkspace{t: t, s: s, st: st, n: newNormaliser(s.url), ids: map[string]string{}, called: map[string]bool{}}
	rw.n.replace(s.dir, "<data>")
	owner := s.owner
	// Rows that a list orders by when they were made are made in different
	// milliseconds, so the order is the same on every run.
	change := func(hc *http.Client, token, typ string, args any) map[string]any {
		t.Helper()
		time.Sleep(2 * time.Millisecond)
		return s.change(t, hc, token, typ, args)
	}
	made := func(name string, res map[string]any) string {
		t.Helper()
		ref, _ := res["ref"].(string)
		if ref == "" {
			t.Fatalf("%s: the change gave no ref: %v", name, res)
		}
		rw.ids[name] = ref
		rw.n.name(ref, name)
		return ref
	}
	do := func(name, typ string, args M) string { t.Helper(); return made(name, change(owner, "", typ, args)) }
	as := func(token, name, typ string, args M) string {
		t.Helper()
		return made(name, change(nil, token, typ, args))
	}
	day := readsDay

	// People, agents and projects.
	rw.n.name(s.ownerID(t), "@aram")
	do("project SVA", "project.create", M{"key": "SVA", "name": "Samurai vs Alien", "description": "The game.", "settings": M{"estimates": true}})
	do("project OPS", "project.create", M{"key": "OPS", "name": "Operations"})
	do("project ARC", "project.create", M{"key": "ARC", "name": "Archived project"})
	do("project DEL", "project.create", M{"key": "DEL", "name": "Deleted project"})
	bea, beaID := rw.invited("Bea", "bea@example.com")
	cy, cyID := rw.invited("Cy", "cy@example.com")
	_, deeID := rw.invited("Dee", "dee@example.com")
	rw.n.name(beaID, "@bea")
	rw.n.name(cyID, "@cy")
	rw.n.name(deeID, "@dee")
	change(owner, "", "member.update", M{"id": "@bea", "scope": M{"projects": []string{"SVA"}}})
	change(owner, "", "member.update", M{"id": "@cy", "scope": M{"read_only": true}})
	change(owner, "", "member.remove", M{"id": "@dee"})
	do("@artist", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist", "scope": M{"projects": []string{"SVA"}}, "handoff_limit": 5})
	do("@ops", "agent.create", M{"program": "claude", "name": "Ops bot", "handle": "ops"})
	token := func(body M) string {
		t.Helper()
		var tok struct{ Token string }
		time.Sleep(2 * time.Millisecond)
		s.call(t, owner, "", "POST", w+"/tokens", body, 201, &tok)
		return tok.Token
	}
	rw.artist = token(M{"user": "@artist", "name": "artist"})
	rw.ops = token(M{"user": "@ops", "name": "ops"})
	rw.callers = []caller{
		{name: "admin", hc: owner},
		{name: "member-one-project", hc: bea},
		{name: "token-one-project", token: token(M{"name": "sva only", "projects": []string{"SVA"}})},
		{name: "member-read-only", hc: cy},
	}

	// What projects have: statuses, labels, epics, milestones, cycles,
	// templates and standing preferences; one of each also deleted.
	do("status Review", "status.create", M{"project": "SVA", "name": "Review", "category": "started"})
	do("label bug", "label.create", M{"name": "bug"})
	do("label art", "label.create", M{"name": "art", "project": "SVA"})
	do("label infra", "label.create", M{"name": "infra", "project": "OPS"})
	do("label temp", "label.create", M{"name": "temp"})
	do("label gone", "label.create", M{"name": "gone", "project": "OPS"})
	change(owner, "", "label.delete", M{"id": rw.id("label gone")})
	do("epic Boss fight", "epic.create", M{"project": "SVA", "name": "Boss fight", "description": "The last level.", "target_on": day(30), "lead": "@aram"})
	do("epic Hardening", "epic.create", M{"project": "OPS", "name": "Hardening", "description": "Keys and backups."})
	do("epic Scrapped", "epic.create", M{"project": "SVA", "name": "Scrapped"})
	do("milestone Alpha", "milestone.create", M{"epic": rw.id("epic Boss fight"), "name": "Alpha", "target_on": day(14)})
	do("milestone Audit", "milestone.create", M{"epic": rw.id("epic Hardening"), "name": "Audit"})
	do("milestone Dropped", "milestone.create", M{"epic": rw.id("epic Scrapped"), "name": "Dropped"})
	do("milestone Removed", "milestone.create", M{"epic": rw.id("epic Boss fight"), "name": "Removed"})
	change(owner, "", "milestone.delete", M{"id": rw.id("milestone Removed")})
	change(owner, "", "epic.delete", M{"id": rw.id("epic Scrapped")})
	do("cycle SVA now", "cycle.create", M{"project": "SVA", "name": "Sprint", "starts_on": day(-3), "ends_on": day(10)})
	do("cycle SVA next", "cycle.create", M{"project": "SVA", "starts_on": day(11), "ends_on": day(24)})
	do("cycle OPS now", "cycle.create", M{"project": "OPS", "starts_on": day(-1), "ends_on": day(5)})
	do("cycle SVA gone", "cycle.create", M{"project": "SVA", "starts_on": day(25), "ends_on": day(30)})
	change(owner, "", "cycle.delete", M{"id": rw.id("cycle SVA gone")})
	do("template Bug report", "template.create", M{"name": "Bug report", "title": "Bug: ", "description": "Steps to reproduce"})
	do("template Sprite", "template.create", M{"project": "SVA", "name": "Sprite", "title": "Sprite: "})
	do("template Runbook", "template.create", M{"project": "OPS", "name": "Runbook", "title": "Runbook: "})
	do("template gone", "template.create", M{"project": "OPS", "name": "Gone"})
	change(owner, "", "template.delete", M{"id": rw.id("template gone")})
	do("preference short", "preference.create", M{"body": "Write short."})
	do("preference rings", "preference.create", M{"body": "Explosions are ring-shaped.", "project": "SVA", "labels": []string{"art"}})
	do("preference rotate", "preference.create", M{"body": "Rotate keys monthly.", "project": "OPS"})
	do("preference retired", "preference.create", M{"body": "Retired rule.", "project": "OPS"})
	change(owner, "", "preference.update", M{"id": rw.id("preference retired"), "retired": true})
	do("preference gone", "preference.create", M{"body": "Deleted rule."})
	change(owner, "", "preference.delete", M{"id": rw.id("preference gone")})

	// Tasks of the two projects, made in turn; sub-tasks; done, archived
	// and in the trash.
	task := func(args M) string {
		t.Helper()
		res := change(owner, "", "task.create", args)
		key, _ := res["key"].(string)
		return made("task "+key, res)
	}
	task(M{"project": "SVA", "title": "Boss design", "description": "Four phases.\n\nThe last one flies. See OPS-1.", "epic": "Boss fight", "milestone": "Alpha",
		"cycle": "current", "assignee": "@artist", "waiting_on": "@aram", "priority": 2, "labels": []string{"art", "bug"}, "estimate": 3, "due_on": day(5),
		"handoff_limit": 2})
	task(M{"project": "OPS", "title": "Rotate keys", "description": "Every key in the vault.", "epic": "Hardening", "milestone": "Audit", "cycle": "current",
		"assignee": "@aram", "labels": []string{"infra"}, "priority": 1})
	task(M{"project": "SVA", "title": "Explosion effect", "parent": "SVA-1", "assignee": "@bea", "labels": []string{"art"}})
	task(M{"project": "OPS", "title": "Back up nightly", "parent": "OPS-1", "assignee": "@ops", "waiting_on": "@cy"})
	task(M{"project": "SVA", "title": "Boss music", "epic": "Boss fight", "estimate": 2})
	task(M{"project": "OPS", "title": "Old server"})
	task(M{"project": "SVA", "title": "Old idea"})
	task(M{"project": "OPS", "title": "Shelved audit"})
	task(M{"project": "SVA", "title": "Shelved sketch"})
	task(M{"project": "OPS", "title": "Patch the kernel", "waiting_on": "@cy"})
	task(M{"project": "SVA", "title": "Review me", "status": "Review", "waiting_on": "@bea", "waiting_on_note": "needs a look"})
	task(M{"project": "ARC", "title": "In an archived project"})
	task(M{"project": "DEL", "title": "In a deleted project"})
	change(owner, "", "task.update", M{"id": "SVA-3", "status": "done"})
	change(owner, "", "task.update", M{"id": "OPS-5", "status": "done"})
	change(owner, "", "task.delete", M{"id": "SVA-4"})
	change(owner, "", "task.delete", M{"id": "OPS-3"})
	change(owner, "", "task.update", M{"id": "SVA-5", "archived": true})
	change(owner, "", "task.update", M{"id": "OPS-4", "archived": true})
	change(owner, "", "project.update", M{"id": "ARC", "archived": true})
	change(owner, "", "project.delete", M{"id": "DEL"})

	// Relations inside a project and across the two; links; one of each removed.
	do("relation SVA-1 blocks SVA-2", "relation.add", M{"task": "SVA-1", "type": "blocks", "other": "SVA-2"})
	do("relation SVA-1 relates OPS-1", "relation.add", M{"task": "SVA-1", "type": "relates", "other": "OPS-1"})
	do("relation OPS-1 blocks OPS-2", "relation.add", M{"task": "OPS-1", "type": "blocks", "other": "OPS-2"})
	do("relation OPS-2 duplicates SVA-3", "relation.add", M{"task": "OPS-2", "type": "duplicates", "other": "SVA-3"})
	do("relation removed", "relation.add", M{"task": "SVA-6", "type": "relates", "other": "SVA-1"})
	change(owner, "", "relation.remove", M{"id": rw.id("relation removed")})
	do("link SVA-1 pr", "link.set", M{"task": "SVA-1", "kind": "pr", "repo": "games/sva", "ref": "12", "title": "Boss phases", "url": "https://git.example.com/games/sva/pull/12", "state": "open", "checks": "passing"})
	do("link OPS-1 branch", "link.set", M{"task": "OPS-1", "kind": "branch", "repo": "games/ops", "ref": "rotate-keys"})
	do("link removed", "link.set", M{"task": "SVA-1", "kind": "url", "url": "https://example.com/gone"})
	change(owner, "", "link.remove", M{"id": rw.id("link removed")})

	// Decisions, comments and files.
	// uploadAs uploads a file as the caller of token (the owner for none):
	// a file is attached by whoever uploaded it.
	uploadAs := func(token, name, body string) string {
		t.Helper()
		var f struct{ ID, State string }
		time.Sleep(2 * time.Millisecond)
		hc := owner
		if token != "" {
			hc = nil
		}
		s.call(t, hc, token, "POST", w+"/files?name="+name, []byte(body), 201, &f)
		if f.State != "ready" {
			t.Fatalf("upload of %s = %+v", name, f)
		}
		rw.ids["file "+name] = f.ID
		rw.n.name(f.ID, "file "+name)
		return f.ID
	}
	file := func(name, body string) string { t.Helper(); return uploadAs("", name, body) }
	// option is the id of a decision's nth option, which a comment or a file
	// on it is given by.
	option := func(task, decision string, n int) string {
		t.Helper()
		var detail struct {
			Decisions []struct {
				ID      string
				Options []struct{ ID string }
			}
		}
		s.call(t, owner, "", "GET", w+"/tasks/"+task, nil, 200, &detail)
		for _, d := range detail.Decisions {
			if d.ID == rw.id(decision) {
				return d.Options[n-1].ID
			}
		}
		t.Fatalf("%s has no %s", task, decision)
		return ""
	}
	as(rw.artist, "decision SVA-1 explosion", "decision.open", M{"task": "SVA-1", "question": "Which explosion?", "details": "It is seen from far away.",
		"options": []M{{"label": "Ring", "description": "one clean ring"}, {"label": "Burst"}}, "recommended": 1})
	change(owner, "", "decision.pick", M{"id": rw.id("decision SVA-1 explosion"), "option": 2, "note": "reads better small"})
	as(rw.artist, "decision SVA-1 phases", "decision.open", M{"task": "SVA-1", "question": "How many phases?", "options": []M{{"label": "Three"}, {"label": "Four"}}, "ask": "@aram"})
	do("decision SVA-2 color", "decision.open", M{"task": "SVA-2", "question": "Which color?", "options": []M{{"label": "Red"}, {"label": "Blue"}}, "ask": "@bea"})
	as(rw.ops, "decision OPS-1 vault", "decision.open", M{"task": "OPS-1", "question": "Which vault?", "options": []M{{"label": "Ours"}, {"label": "Theirs"}}, "ask": "@aram"})
	change(owner, "", "decision.pick", M{"id": rw.id("decision OPS-1 vault"), "option": 1})
	as(rw.ops, "decision OPS-1 window", "decision.open", M{"task": "OPS-1", "question": "Which night?", "options": []M{{"label": "Monday"}, {"label": "Friday"}}, "ask": "@cy"})
	do("decision removed", "decision.open", M{"task": "SVA-1", "question": "Asked by mistake?", "options": []M{{"label": "Yes"}, {"label": "No"}}})
	change(owner, "", "decision.delete", M{"id": rw.id("decision removed")})
	do("decision OPS removed", "decision.open", M{"task": "OPS-2", "question": "Also by mistake?", "options": []M{{"label": "Yes"}, {"label": "No"}}})
	change(owner, "", "decision.delete", M{"id": rw.id("decision OPS removed")})
	do("comment SVA-1 owner", "message.create", M{"task": "SVA-1", "body": "@bea no rings please."})
	as(rw.artist, "comment SVA-1 result", "message.create", M{"task": "SVA-1", "body": "Drew the burst.", "kind": "result",
		"evidence": M{"checked": "at 1x and 2x", "measured": "12 frames", "not_verified": "on a phone"}, "attachments": []M{{"file": uploadAs(rw.artist, "burst.txt", "a burst"), "role": "after"}}})
	do("comment OPS-1 owner", "message.create", M{"task": "OPS-1", "body": "@cy check the vault first."})
	as(rw.ops, "comment OPS-1 ops", "message.create", M{"task": "OPS-1", "body": "Rotated the first ten.", "decision": rw.id("decision OPS-1 vault"), "option": option("OPS-1", "decision OPS-1 vault", 1)})
	do("comment removed", "message.create", M{"task": "SVA-1", "body": "Said by mistake."})
	change(owner, "", "message.delete", M{"id": rw.id("comment removed")})
	do("attachment SVA-1", "attachment.add", M{"task": "SVA-1", "file": file("notes.txt", "notes on the boss"), "caption": "the notes"})
	do("attachment OPS-1", "attachment.add", M{"task": "OPS-1", "file": file("vault.txt", "the vault's layout")})
	do("attachment option", "attachment.add", M{"decision": rw.id("decision SVA-1 explosion"), "option": option("SVA-1", "decision SVA-1 explosion", 1), "file": file("ring.txt", "a ring")})
	do("attachment OPS decision", "attachment.add", M{"decision": rw.id("decision OPS-1 window"), "file": file("nights.txt", "the nights")})
	do("attachment removed", "attachment.add", M{"task": "SVA-1", "file": file("gone.txt", "taken off")})
	change(owner, "", "attachment.remove", M{"id": rw.id("attachment removed")})
	do("attachment OPS removed", "attachment.add", M{"task": "OPS-1", "file": file("ops-gone.txt", "taken off too")})
	change(owner, "", "attachment.remove", M{"id": rw.id("attachment OPS removed")})
	file("loose.txt", "attached to nothing")

	// Pages: shared, private, private and shared with one person, tied to
	// a project, a database with rows in each project, generated ones, an
	// agent's memory, archived and in the trash.
	do("doc Handbook", "doc.create", M{"title": "Handbook", "markdown": "# Handbook\n\nHow we work. See OPS-5.\n"})
	do("doc Release notes", "doc.create", M{"parent": rw.id("doc Handbook"), "title": "Release notes", "markdown": "v0.1\n\n- a boss\n- a song\n"})
	do("doc Salary notes", "doc.create", M{"title": "Salary notes", "private": true, "markdown": "confidential, about SVA-5"})
	do("doc For Bea", "doc.create", M{"title": "For Bea", "private": true, "shared_with": []string{"@bea"}, "markdown": "between us, about SVA-2"})
	made("doc Bea's own", change(bea, "", "doc.create", M{"title": "Bea's own", "private": true, "markdown": "mine"}))
	do("doc SVA design", "doc.create", M{"title": "SVA design", "project": "SVA", "markdown": "The boss has four phases.\n"})
	do("doc SVA sub-page", "doc.create", M{"parent": rw.id("doc SVA design"), "title": "Phase one", "markdown": "It walks.\n"})
	do("doc OPS runbook", "doc.create", M{"title": "OPS runbook", "project": "OPS", "markdown": "Rotate, then restart. The vault is in the cellar. Like SVA-6.\n"})
	do("doc OPS sub-page", "doc.create", M{"parent": rw.id("doc OPS runbook"), "title": "Restarting", "markdown": "Slowly.\n"})
	do("doc OPS private", "doc.create", M{"title": "OPS secrets", "project": "OPS", "private": true, "shared_with": []string{"@bea"}, "markdown": "in OPS, shared with Bea"})
	do("doc Sprites", "doc.create", M{"title": "Sprites", "kind": "database", "project": "SVA"})
	do("property State", "property.create", M{"database": rw.id("doc Sprites"), "name": "State", "type": "select"})
	do("property Frames", "property.create", M{"database": rw.id("doc Sprites"), "name": "Frames", "type": "number"})
	do("dbview drawn", "dbview.create", M{"database": rw.id("doc Sprites"), "name": "Drawn", "type": "table"})
	do("row Boss idle", "doc.create", M{"parent": rw.id("doc Sprites"), "title": "Boss idle", "props": M{"State": "drawn", "Frames": 8}})
	do("row Boss attack", "doc.create", M{"parent": rw.id("doc Sprites"), "title": "Boss attack", "props": M{"State": "todo", "Frames": 12}, "markdown": "Wind up, then strike.\n"})
	do("row removed", "doc.create", M{"parent": rw.id("doc Sprites"), "title": "Boss removed", "props": M{"State": "todo"}})
	change(owner, "", "doc.delete", M{"id": rw.id("row removed")})
	do("doc Servers", "doc.create", M{"title": "Servers", "kind": "database", "project": "OPS"})
	do("property Rack", "property.create", M{"database": rw.id("doc Servers"), "name": "Rack", "type": "text"})
	do("row cellar", "doc.create", M{"parent": rw.id("doc Servers"), "title": "cellar-1", "props": M{"Rack": "A"}})
	do("doc Decision log", "doc.create", M{"title": "Decision log", "generated": "decision_log"})
	do("doc Open questions", "doc.create", M{"title": "Open questions", "generated": "open_questions", "project": "OPS"})
	do("doc Changelog", "doc.create", M{"title": "Changelog", "generated": "changelog", "project": "SVA"})
	do("doc archived", "doc.create", M{"title": "Archived page", "markdown": "kept, out of the way"})
	change(owner, "", "doc.update", M{"id": rw.id("doc archived"), "archived": true})
	do("doc removed", "doc.create", M{"title": "Removed page", "markdown": "in the trash"})
	change(owner, "", "doc.delete", M{"id": rw.id("doc removed")})
	do("doc OPS removed", "doc.create", M{"title": "Removed OPS page", "project": "OPS", "markdown": "in the trash too"})
	change(owner, "", "doc.delete", M{"id": rw.id("doc OPS removed")})
	change(owner, "", "doc.snapshot", M{"doc": rw.id("doc Handbook"), "label": "first"})
	var saved struct{ Versions []struct{ ID string } }
	s.call(t, owner, "", "GET", w+"/docs/"+rw.id("doc Handbook")+"/versions", nil, 200, &saved)
	rw.ids["version Handbook"] = saved.Versions[0].ID
	rw.n.name(saved.Versions[0].ID, "version Handbook")
	change(owner, "", "doc.write", M{"doc": rw.id("doc Handbook"), "markdown": "# Handbook\n\nHow we work now. See OPS-5.\n"})
	do("attachment Handbook", "attachment.add", M{"doc": rw.id("doc Handbook"), "file": file("handbook.txt", "the handbook's file")})
	do("attachment OPS runbook", "attachment.add", M{"doc": rw.id("doc OPS runbook"), "file": file("runbook.txt", "the runbook's file")})
	do("attachment Salary", "attachment.add", M{"doc": rw.id("doc Salary notes"), "file": file("salaries.txt", "who earns what")})
	do("comment Handbook", "message.create", M{"doc": rw.id("doc Handbook"), "body": "Is this still how we work?"})
	do("comment OPS runbook", "message.create", M{"doc": rw.id("doc OPS runbook"), "body": "The cellar floods."})
	s.call(t, nil, rw.artist, "POST", w+"/memory", M{"title": "Palette", "markdown": "Reds and golds."}, 201, nil)
	s.call(t, nil, rw.ops, "POST", w+"/memory", M{"title": "Vault", "markdown": "Third shelf."}, 201, nil)
	// A page made private after it had a sub-page, and one under that: they
	// are private with it.
	do("doc Plans", "doc.create", M{"title": "Plans", "markdown": "Where we go next.\n"})
	do("doc Plans sub-page", "doc.create", M{"parent": rw.id("doc Plans"), "title": "Quarter one", "markdown": "Ship the boss. See SVA-1.\n"})
	do("doc Plans sub-sub-page", "doc.create", M{"parent": rw.id("doc Plans sub-page"), "title": "Week one", "markdown": "Draw phase one, as the [[Handbook]] says.\n"})
	do("comment Week one", "message.create", M{"doc": rw.id("doc Plans sub-sub-page"), "body": "Phase one first."})
	do("attachment Week one", "attachment.add", M{"doc": rw.id("doc Plans sub-sub-page"), "file": file("week.txt", "the week's plan")})
	change(owner, "", "doc.update", M{"id": rw.id("doc Plans"), "private": true})

	// Pages kept in a git repository.
	repo := newSyncedRepo(t, s, map[string]string{"docs/GUIDE.md": "# Style guide\n\nPixels, not vectors.\n"})
	rw.n.replacePath(repo.origin, "<repository>")
	repo.src = do("source Game docs", "source.create", M{"title": "Game docs", "repo": repo.origin, "subdir": "docs"})
	if res := repo.sync(); res.PagesCreated != 1 {
		t.Fatalf("the first sync: %+v", res)
	}
	rw.ids["doc mirrored"] = s.pageID(t, "Style guide")
	rw.n.name(rw.ids["doc mirrored"], "doc mirrored")

	// Saved views: shared, the owner's own, another member's own, tied to
	// a project, one that names a label since deleted, and one deleted.
	do("view Art bugs", "view.create", M{"name": "Art bugs", "project": "SVA", "query": M{"label": []string{"art"}, "open": true}})
	do("view Mine", "view.create", M{"name": "Mine", "shared": false, "query": M{"assignee": []string{"me"}}})
	made("view Bea's", change(bea, "", "view.create", M{"name": "Bea's", "shared": false, "query": M{"waiting_on": "me"}}))
	do("view Ops infra", "view.create", M{"name": "Ops infra", "project": "OPS", "query": M{"label": []string{"infra"}}, "layout": "board"})
	do("view Stale", "view.create", M{"name": "Stale", "query": M{"label": []string{"temp"}, "status": []string{"todo"}}})
	change(owner, "", "label.delete", M{"id": rw.id("label temp")})
	do("view removed", "view.create", M{"name": "Removed view", "query": M{"open": true}})
	change(owner, "", "view.delete", M{"id": rw.id("view removed")})

	// Agents at work: runs, resources and who holds them, watchers.
	do("resource gpu", "resource.create", M{"name": "gpu", "description": "the one render machine"})
	do("resource staging", "resource.create", M{"name": "staging"})
	do("resource gone", "resource.create", M{"name": "old-box"})
	change(owner, "", "resource.delete", M{"id": rw.id("resource gone")})
	// Every hold the recording takes lasts a day, so that none runs out
	// while the reads are made, however slow the machine.
	as(rw.artist, "claim gpu artist", "resource.acquire", M{"resource": "gpu", "task": "SVA-1", "note": "rendering the boss", "minutes": 24 * 60})
	as(rw.ops, "claim staging ops", "resource.acquire", M{"resource": "staging", "task": "OPS-1", "minutes": 24 * 60})
	as(rw.ops, "claim gpu ops", "resource.acquire", M{"resource": "gpu", "task": "OPS-2", "note": "after the artist", "minutes": 24 * 60})
	// Agents' runs: the install's agents take the runs asked for, oldest
	// first; the first ends with a reply, the next runs on, the rest wait in
	// the queue.
	laptop := s.readyAgents(t, "SVA", "OPS")
	// Its runs work in worktrees of the projects' sources.
	laptop.worktrees(t, "SVA")
	laptop.worktrees(t, "OPS")
	// Each writes a transcript as it goes.
	transcript := func(name string, c *claimAnswer, items ...M) {
		t.Helper()
		rw.ids[name] = c.Claim.Run.ID
		rw.n.name(c.Claim.Run.ID, name)
		if status, _, err := laptop.write(t, c.Claim.Run.ID, c.Claim.Run.ClaimID, M{"items": items,
			"usage": M{"model": "opus", "input_tokens": 1200, "output_tokens": 300, "context_tokens": 4000, "context_window": 200000}, "stage": "working"}); status != 200 {
			t.Fatalf("the transcript of %s: %v", name, err)
		}
	}
	// A worktree of a task the agents made: SVA-1's, and OPS-1's, which a
	// reader of SVA alone does not see. Its grant made its row; it is
	// seen made, with these facts.
	tree := func(c *claimAnswer, branch, head string, ahead, dirty int) {
		t.Helper()
		now := time.Now().UnixMilli()
		n, err := st.In(laptop.ws).Update(t.Context(), "worktrees", map[string]any{"branch": branch, "disk": core.DiskMade, "seen_head": head,
			"ahead": ahead, "dirty": dirty, "seen_at": now, "opened_at": now}, store.Eq("task_id", c.Claim.Task.ID), store.Null("ended_at"))
		if err != nil || n != 1 {
			t.Fatalf("the tree of %s: %d, %v", c.Claim.Task.Key, n, err)
		}
	}
	if c := laptop.claim(t); c != nil {
		laptop.accept(t, c)
		tree(c, "quadit/SVA-1-boss", "1a2b3c4d", 2, 1)
		transcript("run done", c, M{"ordinal": 1, "kind": "text", "state": "ok", "body": "Sketching the **two** phases."},
			M{"ordinal": 2, "kind": "tool", "state": "ok", "tool": "Bash", "title": "ls art/", "body": "boss.png", "meta": M{"exit": 0, "ms": 40}},
			M{"ordinal": 3, "kind": "subagent", "state": "ok", "tool": "Task", "title": "Check the palette", "body": "It fits."},
			M{"ordinal": 4, "kind": "tool", "parent": 3, "state": "failed", "tool": "Read", "title": "palette.txt", "meta": M{"path": "art/palette.txt"}})
		laptop.endWith(t, c, M{"state": "done", "final": "Two phases drawn.",
			"model": "opus", "usage": M{"model": "opus", "input_tokens": 1500, "output_tokens": 400, "turns": 3}, "files": []M{{"path": "art/boss.png", "added": 0, "removed": 0}}})
	}
	if c := laptop.claim(t); c != nil {
		laptop.accept(t, c)
		tree(c, "quadit/OPS-1-deploy", "5e6f7a8b", 1, 0)
		transcript("run running", c, M{"ordinal": 1, "kind": "thinking", "state": "ok", "meta": M{"ms": 900}},
			M{"ordinal": 2, "kind": "tool", "state": "running", "tool": "Bash", "title": "go test ./..."})
	}
	var trees struct{ Worktrees []core.Worktree }
	s.call(t, owner, "", "GET", w+"/list/worktrees", nil, 200, &trees)
	for _, tree := range trees.Worktrees {
		rw.n.name(tree.ID, "worktree "+tree.Branch)
	}
	// A review of the change in each: SVA-1's found something to fix,
	// OPS-1's passed. Each is of a millisecond of its own, as they are read
	// latest first.
	for i, tree := range trees.Worktrees {
		if err := st.In(laptop.ws).Get(t.Context(), &tree, store.Eq("id", tree.ID)); err != nil {
			t.Fatal(err)
		}
		at := time.Now().UnixMilli() + int64(i)
		review := core.Review{ID: id.New(), WorkspaceID: laptop.ws, TaskID: tree.TaskID, WorktreeID: tree.ID, Head: tree.SeenHead, Round: 1,
			ReviewerID: s.ownerID(t), BuilderID: s.ownerID(t), AskedBy: s.ownerID(t), Why: core.ReviewWhyAsked, State: core.ReviewPassed, Verdict: core.VerdictPass,
			CreatedAt: at, EndedAt: at, UpdatedSeq: 1}
		if strings.HasPrefix(tree.Branch, "quadit/SVA-1") {
			review.State, review.Verdict, review.Notes = core.ReviewNeedsFix, core.VerdictFix, []string{"The old menu still says 2025."}
		}
		if err := st.In(laptop.ws).Insert(t.Context(), review); err != nil {
			t.Fatal(err)
		}
		rw.n.name(review.ID, "review of "+tree.Branch)
	}
	for i, key := range []string{"SVA-1", "OPS-1"} { // apart in time, as they are read latest first
		imp, tries := improves(t, st, key, time.Now().UnixMilli()+int64(i)*10)
		rw.n.name(imp.ID, "improvement "+key)
		for _, try := range tries {
			rw.n.name(try.ID, fmt.Sprintf("try %d of %s", try.N, key))
		}
	}
	// An operation on OPS-1's tree: the owner's removal, queued.
	for _, tree := range trees.Worktrees {
		if !strings.HasPrefix(tree.Branch, "quadit/OPS-1") {
			continue
		}
		if err := st.In(laptop.ws).Get(t.Context(), &tree, store.Eq("id", tree.ID)); err != nil {
			t.Fatal(err)
		}
		op := core.Operation{ID: id.New(), WorkspaceID: laptop.ws, Kind: core.OpRemove, Origin: core.OpByPerson, SourceID: tree.SourceID, WorktreeID: tree.ID,
			TaskID: tree.TaskID, Binding: tree.Binding, State: core.OpQueued, AskedBy: s.ownerID(t), RequestID: id.New(), Intent: strings.Repeat("a", 64),
			CreatedAt: time.Now().UnixMilli(), UpdatedSeq: 1}
		if err := st.In(laptop.ws).Insert(t.Context(), op); err != nil {
			t.Fatal(err)
		}
		rw.ids["operation"] = op.ID
		rw.n.name(op.ID, "operation removal")
	}
	change(nil, rw.artist, "task.take", M{"id": "SVA-1", "minutes": 24 * 60})
	change(owner, "", "watch.set", M{"subject": "OPS-1"})
	change(bea, "", "watch.set", M{"subject": "SVA-1"})
	change(owner, "", "watch.set", M{"subject": "OPS-2", "user": "@cy"})

	// What only admins list: rules, webhooks, integrations, secrets.
	rw.hook = newReceiver(t, "")
	rw.n.replace(rw.hook.srv.URL, "http://receiver.test")
	do("rule notify", "rule.create", M{"name": "tell the owner", "active": false, "match": M{"event_types": []string{"task.created"}, "project_id": rw.id("project OPS")},
		"action": M{"kind": "notify", "user_id": s.ownerID(t)}})
	do("rule gone", "rule.create", M{"name": "gone", "active": false, "match": M{"event_types": []string{"task.created"}}, "action": M{"kind": "notify", "user_id": s.ownerID(t)}})
	change(owner, "", "rule.delete", M{"id": rw.id("rule gone")})
	do("webhook OPS", "webhook.create", M{"name": "ops events", "url": rw.hook.srv.URL + "/ops", "event_types": []string{"never.matches"}, "project": "OPS"})
	do("webhook gone", "webhook.create", M{"name": "gone", "url": rw.hook.srv.URL + "/gone", "event_types": []string{"never.matches"}})
	change(owner, "", "webhook.delete", M{"id": rw.id("webhook gone")})
	// The integrations are off, so that nothing in the background tries to
	// reach GitHub for them while the reads are recorded.
	do("integration github", "integration.create", M{"kind": "github", "name": "sva on github", "project": "SVA", "secret": "ghp_secret", "active": false})
	do("integration OPS", "integration.create", M{"kind": "github", "name": "ops on github", "project": "OPS", "secret": "ghp_other", "active": false})
	do("secret DEPLOY_KEY", "secret.set", M{"name": "DEPLOY_KEY", "value": "s3cret", "description": "for the staging box", "agents": []string{"@ops"}})

	// What the dispatcher makes of the feed. A watched view: a task that
	// comes into it is news for whoever watches it and may see it.
	change(owner, "", "watch.set", M{"type": "view", "subject": rw.id("view Art bugs")})
	change(bea, "", "watch.set", M{"type": "view", "subject": rw.id("view Art bugs")})
	// A view of a project Bea may not read is not hers to follow; a page
	// of hers is.
	s.call(t, bea, "", "POST", w+"/changes", M{"id": id.New(), "type": "watch.set", "args": M{"type": "view", "subject": rw.id("view Ops infra")}}, 403, nil)
	change(bea, "", "watch.set", M{"type": "doc", "subject": rw.id("doc SVA design")})
	change(owner, "", "watch.set", M{"type": "view", "subject": rw.id("view Ops infra"), "user": "@cy"})
	rw.settle()
	change(nil, rw.artist, "task.update", M{"id": "SVA-6", "add_labels": []string{"art"}})
	rw.settle()
	change(nil, rw.ops, "task.update", M{"id": "OPS-1", "priority": 2})
	rw.settle()
	// A webhook: what it is sent for one comment.
	do("webhook comments", "webhook.create", M{"name": "comments", "url": rw.hook.srv.URL + "/comments", "event_types": []string{"message.created"}})
	as(rw.artist, "comment SVA-1 for the webhook", "message.create", M{"task": "SVA-1", "body": "Phase three is drawn."})
	rw.settle()
	rw.waitFor("the webhook's delivery", func() bool {
		var out struct{ Deliveries []core.WebhookDelivery }
		s.call(t, owner, "", "GET", w+"/list/deliveries", nil, 200, &out)
		return len(out.Deliveries) == 1 && out.Deliveries[0].State == core.DeliveryOK
	})
	// A chat: Bea's, with @artist, about SVA; its run hands a task off,
	// asks Bea a decision on the chat and answers. None of it is a task:
	// aChatShowsOnlyAsAChat reads every answer for it.
	inChat := func(hc *http.Client, name, project, agent, message string) {
		t.Helper()
		var chatID string
		rw.ids[name+" key"], chatID = s.ask(t, hc, project, agent, message)
		made(name, M{"ref": chatID})
	}
	inChat(bea, "chat", "SVA", "@artist", "Plan the second boss; split it up.")
	if c := laptop.claim(t); c != nil {
		rw.ids["run chat"] = c.Claim.Run.ID
		rw.n.name(c.Claim.Run.ID, "run chat")
		laptop.accept(t, c)
		as(c.Claim.Token, "task handed off", "task.create", M{"project": "SVA", "title": "Second boss: the arena", "assignee": "@bea"})
		as(c.Claim.Token, "decision chat", "decision.open", M{"chat": rw.id("chat"), "question": "One boss or two?", "ask": "@bea",
			"options": []M{{"label": "One"}, {"label": "Two"}}})
		laptop.endWith(t, c, M{"state": "done",
			"final": "Split in two: the arena is handed to Bea; one question is yours."})
	} else {
		t.Fatal("the agents did not claim the chat's run")
	}
	// A chat of the owner's with @ops about OPS, which Bea and the SVA
	// token may not read: its run hands a task of SVA to Bea, a hand-off
	// across projects (to a person: a run of an agent's there would end
	// by the clock, when it will), and asks the owner on the chat. Its
	// words are a marker the guard looks for (chatMarks). Then each chat's
	// question is answered.
	rw.agents = laptop
	inChat(owner, "chat OPS", "OPS", "@ops", "Watch the zqopswords at night.")
	c := laptop.claim(t)
	if c != nil && c.Claim.Chat.Key == rw.ids["chat OPS key"] {
		laptop.accept(t, c)
		as(c.Claim.Token, "task handed across", "task.create", M{"project": "SVA", "title": "Second boss: the night sky", "assignee": "@bea"})
		as(c.Claim.Token, "decision chat OPS", "decision.open", M{"chat": rw.id("chat OPS"), "question": "Night or day?", "ask": "@aram",
			"options": []M{{"label": "Night"}, {"label": "Day"}}})
		laptop.endWith(t, c, M{"state": "done",
			"final": "The night sky is the artist's."})
	} else {
		t.Fatalf("the agents did not claim the OPS chat's run: %s", c.seen())
	}
	// Bea closes the task handed off: the chat is told, on its activity
	// line and in its agent's inbox.
	change(bea, "", "task.update", M{"id": rw.id("task handed off"), "status": "Done"})
	rw.settle()
	change(bea, "", "decision.pick", M{"id": rw.id("decision chat"), "option": "Two"})
	change(owner, "", "decision.pick", M{"id": rw.id("decision chat OPS"), "option": "Night"})
	change(owner, "", "task.update", M{"id": rw.id("task handed across"), "status": "Done"})
	rw.settle()
	// A message at set times in each chat: Bea's, and the owner's on OPS,
	// a day so far that none is due while the test runs.
	once := M{"kind": "once", "date": "2199-01-01", "time": "09:00", "zone": "Europe/Berlin"}
	made("schedule", change(bea, "", "schedule.create", M{"chat": rw.id("chat key"), "body": "Say what is left of the second boss.", "timing": once}))
	made("schedule OPS", change(owner, "", "schedule.create", M{"chat": rw.id("chat OPS key"), "body": "The zqopswords, every night.", "timing": once}))

	// The last event: one every caller may see, so a reader of the live
	// stream knows where to stop.
	do("label last", "label.create", M{"name": "last"})
	rw.settle()
	return rw
}

// aRunReadsNoChat asks every read with the token of a run of another
// task than a chat, @artist's on SVA for the owner, and holds each answer
// to the chat guard alone (it is not recorded): the run reads what both
// its agent and its person may, so the OPS chat never shows, and the SVA
// chat only where a chat may.
func (rw *richWorkspace) aRunReadsNoChat() {
	s, t := rw.s, rw.t
	t.Helper()
	music, _ := s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Second boss: the music", "assignee": "@artist"})["key"].(string)
	// The agents take the runs oldest first: those before it are ended.
	token := ""
	for range 8 {
		c := rw.agents.claim(t)
		if c == nil {
			t.Fatal("no run of @artist's on a task to read with")
		}
		if c.owner().Key == music {
			token = c.Claim.Token
			break
		}
		rw.agents.accept(t, c)
		rw.agents.end(t, c, engine.RunEnd{State: core.RunDone, Final: "Done."})
	}
	rec := &recording{rw: rw, who: caller{name: "run-token", token: token}}
	for _, r := range rw.reads() {
		_, _, raw := rec.get(r.path)
		rw.aChatShowsOnlyAsAChat("run-token", r.route, r.path, raw)
	}
}

// invited makes a member signed in on a browser of their own.
func (rw *richWorkspace) invited(name, email string) (*http.Client, string) {
	rw.t.Helper()
	var inv struct{ Link string }
	rw.s.call(rw.t, rw.s.owner, "", "POST", w+"/invites", M{}, 201, &inv)
	b := browser()
	var joined struct {
		User struct{ ID string } `json:"user"`
	}
	rw.s.call(rw.t, b, "", "POST", "/api/v1/auth/invite/"+inv.Link[strings.LastIndex(inv.Link, "/")+1:], M{"name": name, "email": email, "password": "another-long-password"}, 200, &joined)
	return b, joined.User.ID
}

func (rw *richWorkspace) waitFor(what string, done func() bool) {
	rw.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			rw.t.Fatalf("waited too long for %s", what)
		}
	}
}

// settle waits until the dispatcher has handled every event there is, and
// what it wrote in turn.
func (rw *richWorkspace) settle() {
	rw.t.Helper()
	rw.waitFor("the dispatcher", func() bool {
		var wss []core.Workspace
		if err := rw.st.List(context.Background(), &wss, store.Where(store.Eq("slug", "games"))); err != nil || len(wss) != 1 {
			rw.t.Fatalf("reading the workspace: %v", err)
		}
		return wss[0].DispatchedSeq == wss[0].Seq
	})
}

// read is one GET the recording makes.
type read struct {
	// route is the pattern the server registers it under, with the
	// workspace as {ws}.
	route string
	// path is what is asked, after the workspace's address when the route is
	// inside one.
	path string
	// statusOnly records the status alone: the body is not the same twice
	// (counters, sizes on disk, a page of HTML).
	statusOnly bool
}

// reads lists what is asked of every GET route, in the order it is asked.
// A route in notRecorded is not asked, for the reason there.
func (rw *richWorkspace) reads() []read {
	id := rw.id
	inWS := func(route string, paths ...string) []read {
		var out []read
		for _, p := range paths {
			out = append(out, read{route: "GET /api/v1/w/{ws}" + route, path: w + p})
		}
		return out
	}
	var all []read
	add := func(rs ...read) { all = append(all, rs...) }

	// Outside any workspace.
	add(read{route: "GET /healthz", path: "/healthz"}, read{route: "GET /readyz", path: "/readyz"},
		read{route: "GET /metrics", path: "/metrics", statusOnly: true},
		read{route: "GET /api/v1/auth/config", path: "/api/v1/auth/config"},
		read{route: "GET /api/v1/auth/me", path: "/api/v1/auth/me"},
		read{route: "GET /api/v1/auth/sessions", path: "/api/v1/auth/sessions"},
		read{route: "GET /api/v1/auth/passkeys", path: "/api/v1/auth/passkeys"},
		read{route: "GET /api/v1/auth/second-step", path: "/api/v1/auth/second-step"},
		read{route: "GET /api/v1/auth/identities", path: "/api/v1/auth/identities"},
		read{route: "GET /api/v1/auth/invite/{token}", path: "/api/v1/auth/invite/not-a-token"},
		read{route: "GET /api/v1/auth/oauth/{provider}/start", path: "/api/v1/auth/oauth/github/start", statusOnly: true},
		read{route: "GET /api/v1/auth/oauth/{provider}/callback", path: "/api/v1/auth/oauth/github/callback", statusOnly: true},
		read{route: "GET /api/v1/auth/render-session", path: "/api/v1/auth/render-session?token=nope", statusOnly: true},
		read{route: "GET /api/v1/changes", path: "/api/v1/changes?format=text"},
		read{route: "GET /api/v1/version", path: "/api/v1/version"},
		read{route: "GET /api/v1/events/types", path: "/api/v1/events/types"},
		read{route: "GET /api/v1/openapi.json", path: "/api/v1/openapi.json", statusOnly: true},
		read{route: "GET /api/v1/push/key", path: "/api/v1/push/key", statusOnly: true},
		read{route: "GET /.well-known/oauth-protected-resource", path: "/.well-known/oauth-protected-resource"},
		read{route: "GET /.well-known/oauth-protected-resource/mcp", path: "/.well-known/oauth-protected-resource/mcp"},
		read{route: "GET /.well-known/oauth-authorization-server", path: "/.well-known/oauth-authorization-server"},
		read{route: "GET /oauth/authorize", path: "/oauth/authorize", statusOnly: true},
		read{route: "GET /desktop/finish", path: "/desktop/finish?code=nope&verifier=nope", statusOnly: true},
		read{route: "GET /mcp", path: "/mcp", statusOnly: true},
		read{route: "GET /api/v1/admin/settings", path: "/api/v1/admin/settings", statusOnly: true},
		read{route: "GET /api/v1/admin/audit", path: "/api/v1/admin/audit", statusOnly: true},
		read{route: "GET /api/v1/admin/users", path: "/api/v1/admin/users"},
		read{route: "GET /api/v1/admin/workspaces", path: "/api/v1/admin/workspaces", statusOnly: true},
		read{route: "GET /api/v1/admin/health", path: "/api/v1/admin/health", statusOnly: true},
		read{route: "GET /api/v1/admin/backups", path: "/api/v1/admin/backups"},
		read{route: "GET /api/v1/admin/backups/{id}/download", path: "/api/v1/admin/backups/" + id("project SVA") + "/download"},
		read{route: "GET /api/v1/admin/agents", path: "/api/v1/admin/agents", statusOnly: true},
		read{route: "GET /api/v1/admin/agents/workspaces", path: "/api/v1/admin/agents/workspaces", statusOnly: true},
		read{route: "GET /api/v1/host-requests/{id}", path: "/api/v1/host-requests/" + id("project SVA")},
	)
	add(inWS("/agents/host", "/agents/host")...)
	add(inWS("/agents/plans", "/agents/plans")...)
	add(inWS("/agents/accounts", "/agents/accounts")...)
	add(inWS("/projects/{key}/source", "/projects/SVA/source", "/projects/OPS/source", "/projects/NOPE/source")...)
	add(inWS("/operations/{id}", "/operations/"+id("operation"), "/operations/"+id("operation")+"?wait=0", "/operations/nonsense")...)

	// Orientation.
	add(inWS("/me", "/me", "/me?format=text")...)
	add(inWS("/my-work", "/my-work", "/my-work?format=text")...)
	add(inWS("/inbox", "/inbox", "/inbox?all=1", "/inbox?format=text&all=1", "/inbox?since=0&limit=2")...)
	add(inWS("/projects/{key}/layout", "/projects/SVA/layout", "/projects/SVA/layout?format=text", "/projects/OPS/layout", "/projects/OPS/layout?format=text",
		"/projects/ARC/layout", "/projects/DEL/layout", "/projects/NOPE/layout")...)
	add(inWS("/cursors/{name}", "/cursors/main")...)

	// Tasks: the list with each filter, one task in each form, the context pack.
	add(inWS("/tasks", "/tasks", "/tasks?format=text", "/tasks?raw=1", "/tasks?count=1", "/tasks?fields=key,title,project,description,id",
		"/tasks?project=SVA", "/tasks?project=OPS", "/tasks?project=OPS&format=text", "/tasks?project=SVA,OPS", "/tasks?project=ARC", "/tasks?project=DEL", "/tasks?project=NOPE",
		"/tasks?assignee=me", "/tasks?assignee=@artist,none", "/tasks?assignee=@nobody", "/tasks?creator=me", "/tasks?status=todo", "/tasks?status=Review", "/tasks?status=nope",
		"/tasks?category=started", "/tasks?category=nope", "/tasks?open=0", "/tasks?open=1", "/tasks?waiting_on=me", "/tasks?waiting_on=@bea", "/tasks?waiting_on=outside", "/tasks?waiting_on=none",
		"/tasks?held_by=@artist", "/tasks?label=art", "/tasks?label=infra", "/tasks?label=bug", "/tasks?label=nope", "/tasks?epic=Boss+fight", "/tasks?epic=Hardening", "/tasks?epic=none", "/tasks?epic=nope",
		"/tasks?cycle=current", "/tasks?cycle=next", "/tasks?cycle=none", "/tasks?cycle=1", "/tasks?cycle=99", "/tasks?milestone=Alpha", "/tasks?milestone=Audit", "/tasks?milestone=nope",
		"/tasks?priority=high", "/tasks?priority=1,2", "/tasks?priority=nope", "/tasks?due_before="+readsDay(30), "/tasks?due_after="+readsDay(30),
		"/tasks?mentions=@bea", "/tasks?mentions=me", "/tasks?watching=1", "/tasks?has_open_decision=1", "/tasks?asked=me", "/tasks?asked=@cy",
		"/tasks?changed_since=1", "/tasks?since=100", "/tasks?updated_since=100", "/tasks?parent=SVA-1", "/tasks?parent=OPS-1", "/tasks?top_level=1", "/tasks?q=boss", "/tasks?q=keys",
		"/tasks?keys=SVA-1,OPS-1,sva-2", "/tasks?trash=1", "/tasks?archived=1", "/tasks?sort=key", "/tasks?sort=-updated", "/tasks?sort=priority&limit=3", "/tasks?sort=nope",
		"/tasks?limit=2&offset=2", "/tasks?nope=1",
		"/tasks?view=art-bugs", "/tasks?view=Art+bugs", "/tasks?view="+id("view Art bugs"), "/tasks?view=mine", "/tasks?view=bea-s", "/tasks?view=ops-infra", "/tasks?view=ops-infra&format=text",
		"/tasks?view=stale", "/tasks?view=stale&format=text", "/tasks?view=stale&count=1", "/tasks?view=removed-view", "/tasks?view=nope", "/tasks?view=art-bugs&assignee=me")...)
	for _, key := range []string{"SVA-1", "OPS-1", "SVA-2", "OPS-2", "SVA-4", "OPS-3", "SVA-5", "OPS-4", "ARC-1", "DEL-1"} {
		add(inWS("/tasks/{ref}", "/tasks/"+key, "/tasks/"+key+"?format=text", "/tasks/"+key+"?raw=1")...)
	}
	add(inWS("/tasks/{ref}", "/tasks/"+id("task SVA-1"), "/tasks/"+id("task OPS-1"), "/tasks/SVA-1?since=150", "/tasks/OPS-1?since=0&compact=1", "/tasks/SVA-1?since=0&format=text",
		"/tasks/SVA-1?max_chars=10", "/tasks/SVA-1?full=1&format=text", "/tasks/NOPE-1", "/tasks/SVA-999", "/tasks/nonsense")...)
	add(inWS("/tasks/{ref}/runs", "/tasks/SVA-1/runs?ids=nope", "/tasks/OPS-1/runs?ids=nope", "/tasks/NOPE-1/runs?ids=nope")...)
	// A chat's own reads; asked for as a task, it says it is a chat.
	chat := id("chat key")
	add(inWS("/tasks/{ref}", "/tasks/"+chat)...)
	add(inWS("/chats/{ref}", "/chats/"+chat, "/chats/"+chat+"?format=text", "/chats/"+strings.ToLower(chat), "/chats/"+id("chat"), "/chats/"+chat+"?raw=1",
		"/chats/"+chat+"?since=0&compact=1", "/chats/C-999", "/chats/nonsense")...)
	add(inWS("/chats/{ref}/runs", "/chats/"+chat+"/runs?ids="+id("run chat"), "/chats/"+chat+"/runs?ids=nope")...)
	add(inWS("/chats/{ref}/run-outlook", "/chats/"+chat+"/run-outlook?agent=@artist")...)
	// Whose a thread is: as its owner's own read allows.
	threadOf := func(path, key string) string {
		rw.t.Helper()
		var out map[string]json.RawMessage
		rw.s.call(rw.t, rw.s.owner, "", "GET", w+path, nil, 200, &out)
		var row struct {
			ThreadID string `json:"thread_id"`
		}
		if err := json.Unmarshal(out[key], &row); err != nil || row.ThreadID == "" {
			rw.t.Fatalf("%s gives no thread: %s", path, out[key])
		}
		return row.ThreadID
	}
	add(inWS("/threads/{id}", "/threads/"+threadOf("/tasks/SVA-1?raw=1", "task"), "/threads/"+threadOf("/tasks/OPS-1?raw=1", "task"),
		"/threads/"+threadOf("/chats/"+chat+"?raw=1", "chat"), "/threads/"+threadOf("/docs/"+id("doc Handbook"), "doc"),
		"/threads/"+threadOf("/docs/"+id("doc Salary notes"), "doc"), "/threads/"+threadOf("/epics/"+id("epic Boss fight")+"?raw=1", "epic"),
		"/threads/"+id("task SVA-1"), "/threads/nonsense")...)
	add(inWS("/events", "/events?chat="+chat+"&after=0&compact=1")...)
	add(inWS("/tasks/{ref}/run-outlook", "/tasks/SVA-1/run-outlook?agent=@artist", "/tasks/OPS-1/run-outlook?agent=@ops", "/tasks/SVA-1/run-outlook?agent=@nobody")...)
	add(inWS("/projects/{key}/run-outlook", "/projects/SVA/run-outlook?agent=@artist", "/projects/OPS/run-outlook?agent=@ops", "/projects/NOPE/run-outlook?agent=@artist")...)
	// A run's transcript, whole and in pages; its live stream ends with the run.
	add(inWS("/runs/{id}/items", "/runs/"+id("run done")+"/items", "/runs/"+id("run done")+"/items?after=2", "/runs/"+id("run done")+"/items?limit=1",
		"/runs/"+id("run running")+"/items", "/runs/"+id("task SVA-1")+"/items", "/runs/nonsense/items")...)
	add(inWS("/runs/{id}/items/stream", "/runs/"+id("run done")+"/items/stream", "/runs/"+id("run done")+"/items/stream?after=4", "/runs/"+id("task SVA-1")+"/items/stream")...)
	add(inWS("/tasks/{ref}/context", "/tasks/SVA-1/context", "/tasks/SVA-1/context?format=text", "/tasks/SVA-2/context", "/tasks/SVA-2/context?format=text",
		"/tasks/OPS-2/context", "/tasks/OPS-2/context?format=text", "/tasks/SVA-3/context", "/tasks/SVA-5/context", "/tasks/SVA-6/context", "/tasks/SVA-6/context?format=text",
		"/tasks/OPS-5/context", "/tasks/SVA-999/context")...)

	add(inWS("/improvements", "/improvements", "/improvements?format=text", "/improvements?project=SVA", "/improvements?project=OPS", "/improvements?project=NOPE")...)
	add(inWS("/improvements/{ref}", "/improvements/SVA-1", "/improvements/SVA-1?format=text", "/improvements/OPS-1", "/improvements/SVA-999")...)

	// Decisions and search.
	add(inWS("/schedules", "/schedules", "/schedules?format=text", "/schedules?chat="+chat, "/schedules?chat=C-999")...)
	add(inWS("/chats", "/chats", "/chats?format=text", "/chats?limit=1&offset=1")...)
	add(inWS("/decisions", "/decisions", "/decisions?format=text", "/decisions?state=all", "/decisions?state=open", "/decisions?state=picked", "/decisions?state=nope",
		"/decisions?trash=1", "/decisions?project=SVA", "/decisions?project=OPS", "/decisions?project=NOPE", "/decisions?asked=me", "/decisions?asked=@cy", "/decisions?q=vault",
		"/decisions?since=0&state=all", "/decisions?limit=1&offset=1&state=all")...)
	add(inWS("/search", "/search?q=boss", "/search?q=boss&format=text", "/search?q=keys", "/search?q=vault", "/search?q=vault&format=text", "/search?q=phases", "/search?q=confidential",
		"/search?q=between", "/search?q=cellar", "/search?q=rotate", "/search?q=boss&kind=task", "/search?q=boss&kind=doc", "/search?q=vault&kind=comment", "/search?q=vault&kind=message", "/search?q=hardening&kind=epic",
		"/search?q=boss&limit=1", "/search?q=mistake", "/search?q=trash", "/search?q=", "/search")...)

	// The feed.
	// The feed: whole as rows once, then one line an event for each way of
	// narrowing it.
	add(inWS("/events", "/events?after=0&limit=2000", "/events?after=0&limit=2000&format=text", "/events?after=0&limit=2000&compact=1", "/events?after=0&limit=5",
		"/events?after=0&others=1&limit=20&compact=1", "/events?after=0&inbox=1", "/events?after=0&inbox=1&format=text", "/events?after=0&types=message.created,decision.opened&compact=1",
		"/events?after=0&task=SVA-1&compact=1", "/events?after=0&task=OPS-1&compact=1", "/events?after=0&doc="+id("doc Handbook"), "/events?after=0&doc="+id("doc OPS runbook"),
		"/events?after=0&doc="+id("doc Salary notes"), "/events?after=0&mine=1&compact=1", "/events?after=0&project=SVA&limit=2000&compact=1", "/events?after=0&project=OPS&limit=2000&compact=1",
		"/events?after=0&label=art&compact=1", "/events?after=0&assignee=me&compact=1", "/events?after=0&view=ops-infra&compact=1", "/events?after=0&view=stale&compact=1",
		"/events?cursor=main&compact=1", "/events?after=99999", "/events?after=0&nope=1")...)

	// The starting copy and each kind of row as stored.
	add(inWS("/bootstrap", "/bootstrap", "/bootstrap?part=open", "/bootstrap?part=rest", "/bootstrap?part=nope", "/bootstrap?fields=name,title", "/bootstrap?since=200")...)
	for _, name := range collectionNames {
		add(inWS("/list/{collection}", "/list/"+name, "/list/"+name+"?format=text", "/list/"+name+"?trash=1")...)
	}
	for _, name := range []string{"statuses", "labels", "epics", "cycles", "templates", "preferences", "webhooks", "integrations", "views", "members"} {
		add(inWS("/list/{collection}", "/list/"+name+"?project=SVA", "/list/"+name+"?project=OPS")...)
	}
	for _, name := range []string{"claims", "runs", "reviews", "improvements", "tries", "worktrees", "operations", "relations", "attachments", "links", "labels"} {
		add(inWS("/list/{collection}", "/list/"+name+"?task=SVA-1", "/list/"+name+"?task=OPS-1")...)
	}
	add(inWS("/list/{collection}", "/list/nope", "/list/milestones?epic="+id("epic Boss fight"), "/list/milestones?epic="+id("epic Hardening"), "/list/milestones?epic="+id("epic Scrapped"),
		"/list/labels?limit=2&offset=1", "/list/labels?since=10", "/list/labels?since=10&format=text", "/list/labels?fields=name", "/list/deliveries?webhook="+id("webhook comments"),
		"/list/runs?agent="+id("@ops"), "/list/claims?project=NOPE", "/list/links?task=NOPE-1")...)

	// Pages.
	add(inWS("/docs", "/docs", "/docs?format=text", "/docs?trash=1", "/docs?project=SVA", "/docs?project=OPS", "/docs?project=OPS&format=text", "/docs?project=NOPE",
		"/docs?since=0&format=text", "/docs?since=99999&format=text")...)
	for _, name := range []string{"doc Handbook", "doc Release notes", "doc Salary notes", "doc For Bea", "doc Bea's own", "doc SVA design", "doc SVA sub-page", "doc OPS runbook",
		"doc OPS sub-page", "doc OPS private", "doc Sprites", "row Boss attack", "doc Servers", "row cellar", "doc Decision log", "doc Open questions", "doc Changelog",
		"doc archived", "doc removed", "doc OPS removed", "doc mirrored", "doc Plans", "doc Plans sub-page", "doc Plans sub-sub-page"} {
		add(inWS("/docs/{id}", "/docs/"+id(name), "/docs/"+id(name)+"?format=md", "/docs/"+id(name)+"?format=text")...)
		add(inWS("/docs/{id}/versions", "/docs/"+id(name)+"/versions")...)
	}
	for _, name := range []string{"doc Sprites", "doc Servers", "doc Handbook", "doc Bea's own", "doc removed"} {
		add(inWS("/docs/{id}/rows", "/docs/"+id(name)+"/rows", "/docs/"+id(name)+"/rows?format=text")...)
	}
	for _, name := range []string{"doc Handbook", "doc OPS runbook", "doc Plans sub-sub-page", "doc Salary notes", "doc Bea's own"} {
		add(inWS("/docs/{id}/comments", "/docs/"+id(name)+"/comments", "/docs/"+id(name)+"/comments?format=text")...)
	}
	add(inWS("/docs/{id}", "/docs/"+id("project SVA"), "/docs/"+id("doc Handbook")+"?max_chars=10&format=text", "/docs/"+id("doc Handbook")+"?format=text&comments=0",
		"/docs/"+id("doc Handbook")+"?format=md&comments=1")...)
	add(inWS("/docs/{id}/versions/{version}", "/docs/"+id("doc Handbook")+"/versions/"+id("version Handbook"), "/docs/"+id("doc Handbook")+"/versions/"+id("version Handbook")+"?format=md",
		"/docs/"+id("doc OPS runbook")+"/versions/"+id("version Handbook"), "/docs/"+id("doc Handbook")+"/versions/"+id("project SVA"))...)
	add(inWS("/docs/{id}/rows", "/docs/"+id("doc Sprites")+"/rows?raw=1", "/docs/"+id("doc Sprites")+"/rows?view=Drawn", "/docs/"+id("doc Sprites")+"/rows?filter=State:drawn",
		"/docs/"+id("doc Sprites")+"/rows?sort=-Frames", "/docs/"+id("doc Sprites")+"/rows?view=nope", "/docs/"+id("doc Sprites")+"/rows?filter=Nope:1")...)
	add(inWS("/memory", "/memory", "/memory?format=text", "/memory?agent=@artist", "/memory?agent=@artist&format=text", "/memory?agent=@ops", "/memory?agent=@bea", "/memory?agent=@nobody")...)
	add(inWS("/sources", "/sources")...)

	// The dashboard, a cycle's chart, an epic and the agents.
	add(inWS("/dashboard", "/dashboard", "/dashboard?format=text", "/dashboard?project=SVA", "/dashboard?project=SVA&format=text", "/dashboard?project=OPS",
		"/dashboard?project=OPS&format=text", "/dashboard?project=ARC", "/dashboard?project=NOPE")...)
	add(inWS("/cycles/{id}/chart", "/cycles/"+id("cycle SVA now")+"/chart", "/cycles/"+id("cycle OPS now")+"/chart", "/cycles/"+id("cycle SVA gone")+"/chart", "/cycles/"+id("project SVA")+"/chart")...)
	add(inWS("/epics/{ref}", "/epics/"+id("epic Boss fight"), "/epics/"+id("epic Boss fight")+"?format=text", "/epics/"+id("epic Boss fight")+"?raw=1",
		"/epics/hardening", "/epics/Hardening?format=text", "/epics/"+id("epic Scrapped"), "/epics/Nope", "/epics/Boss%20fight?project=OPS")...)
	add(inWS("/epics/{ref}/goal", "/epics/"+id("epic Boss fight")+"/goal", "/epics/"+id("epic Hardening")+"/goal", "/epics/"+id("epic Scrapped")+"/goal")...)
	add(inWS("/epics/{ref}/activity", "/epics/"+id("epic Boss fight")+"/activity", "/epics/"+id("epic Hardening")+"/activity?limit=1", "/epics/"+id("epic Scrapped")+"/activity")...)
	add(inWS("/epics/{ref}/chart", "/epics/"+id("epic Boss fight")+"/chart", "/epics/"+id("epic Hardening")+"/chart", "/epics/"+id("project SVA")+"/chart")...)
	add(inWS("/agents", "/agents", "/agents?format=text")...)
	add(inWS("/agents/models", "/agents/models", "/agents/models?format=text")...)
	add(inWS("/agents/{id}/settings", "/agents/@ops/settings", "/agents/@artist/settings", "/agents/"+id("@ops")+"/settings", "/agents/@nobody/settings")...)

	// Files, tokens, secrets and the rest.
	for _, name := range []string{"file notes.txt", "file vault.txt", "file ring.txt", "file nights.txt", "file gone.txt", "file ops-gone.txt", "file burst.txt", "file loose.txt",
		"file handbook.txt", "file runbook.txt", "file salaries.txt", "file week.txt"} {
		add(inWS("/files/{id}", "/files/"+id(name))...)
		add(read{route: "GET /f/{id}/{name...}", path: "/f/" + id(name) + "/" + strings.TrimPrefix(name, "file ")})
	}
	add(read{route: "GET /f/{id}/{name...}", path: "/f/" + id("file notes.txt") + "/preview"})
	add(inWS("/files/{id}", "/files/"+id("project SVA"))...)
	add(read{route: "GET /f/{id}/{name...}", path: "/f/" + id("project SVA") + "/x.txt"})
	add(inWS("/tokens", "/tokens")...)
	add(inWS("/secrets", "/secrets", "/secrets?format=text")...)
	add(inWS("/invites", "/invites")...)
	add(inWS("/integrations/{id}/webhook", "/integrations/"+id("integration github")+"/webhook", "/integrations/"+id("integration OPS")+"/webhook", "/integrations/"+id("project SVA")+"/webhook")...)
	add(inWS("/audit", "/audit?limit=5", "/audit?action=workspace.exported")...)
	return all
}

// chatShows are the reads that may name a chat, why, and where in their
// answer (chatPlace): none of them shows it as a task. Every other read is
// held to never name one, by its key, its id or the words of its title and
// first message (aChatShowsOnlyAsAChat). The task routes name it only when
// it is asked for by name: its own page. An answer that is not JSON (a
// text form, the live stream) is held to the route alone.
var chatShows = map[string]chatPlaces{
	"GET /api/v1/w/{ws}/events": {"the feed: a copy follows a chat's events as it does a task's", []string{"events[]", "events[].entity_id", "events[].scope_id",
		"events[].data.id", "events[].data.key", "events[].data.row.id", "events[].data.row.key", "events[].data.row.title", "events[].data.row.body", "events[].data.row.task_id",
		"events[].data.row.chat_id", "events[].data.row.subject_id", "events[].data.row.snippet",
		"error.message"}}, // chat=C-7 refused to a run not in that chat names what was asked
	"GET /api/v1/w/{ws}/events/stream": {"the live feed, as the feed", nil},
	"GET /api/v1/w/{ws}/bootstrap": {"the starting copy: chats come in their own collection, and their runs, decisions, items, followers and hand-offs name them",
		[]string{"chats[].id", "chats[].key", "chats[].title", "runs[].task_id", "decisions[].task_id", "handoffs[].chat_id", "notifications[].task_id",
			"notifications[].title", "notifications[].snippet", "watchers[].subject_id", "schedules[].chat_id", "schedules[].body"}},
	"GET /api/v1/w/{ws}/inbox":        {"an item on a chat (a message, a decision asked) opens the chat", []string{"inbox[].chat", "inbox[].title", "inbox[].snippet"}},
	"GET /api/v1/w/{ws}/decisions":    {"a decision asked in a chat is a person's to answer, wherever decisions are listed", []string{"decisions[].chat"}},
	"GET /api/v1/w/{ws}/chats":        {"the chats' own list", []string{"chats[].id", "chats[].key", "chats[].title"}},
	"GET /api/v1/w/{ws}/schedules":    {"a schedule posts in a chat, and says which", []string{"schedules[].chat", "schedules[].body", "error.message"}},
	"GET /api/v1/w/{ws}/threads/{id}": {"a chat's thread is the chat's", []string{"chat."}},
	"export data/chats.json":          {"the export keeps the chats apart", nil},
	"export data/handoffs.json":       {"and their hand-offs", nil},
	"export data/schedules.json":      {"and what posts in them at set times", nil},
	"export data/messages.json":       {"what is said in a chat is messages, in its thread", nil},
	"export data/decisions.json":      {"a chat's questions are decisions, in its thread", nil},
	"export data/events.json":         {"the whole feed", nil},
}

// chatPlaces is why a read may name a chat, and the places in its JSON
// answer where it may (a path, "[]" for any item of a list; one ending in
// "." takes what is under it); nil: anywhere.
type chatPlaces struct {
	why string
	at  []string
}

// chatLists are the lists of /list/{collection} that may name a chat, and why.
var chatLists = map[string]string{
	"/list/runs": "a chat's runs are runs, each of its task",
}

// chatOwn are the routes of one chat, which name it, and of one task,
// which name a chat when it is the one asked for (to say it is a chat).
var chatOwn = map[string]bool{"GET /api/v1/w/{ws}/tasks/{ref}": true, "GET /api/v1/w/{ws}/tasks/{ref}/runs": true,
	"GET /api/v1/w/{ws}/tasks/{ref}/run-outlook": true, "GET /api/v1/w/{ws}/tasks/{ref}/context": true,
	"GET /api/v1/w/{ws}/chats/{ref}": true, "GET /api/v1/w/{ws}/chats/{ref}/runs": true, "GET /api/v1/w/{ws}/chats/{ref}/run-outlook": true}

// readsOPS are the callers who may read OPS, where the owner's chat is:
// the one-project callers, and a run's token on SVA, may not.
var readsOPS = map[string]bool{"admin": true, "member-read-only": true}

// chatMark is what names a chat in an answer: its key, its id, and words
// of its title and first message; ops says it is the OPS chat.
type chatMark struct {
	key, id string
	words   []string
	ops     bool
}

// chatMarks are the two chats with something said in them.
func (rw *richWorkspace) chatMarks() []chatMark {
	return []chatMark{
		{key: rw.ids["chat key"], id: rw.ids["chat"], words: []string{"split it up"}},
		{key: rw.ids["chat OPS key"], id: rw.ids["chat OPS"], words: []string{"zqopswords"}, ops: true},
	}
}

// pattern matches what names the chat.
func (m chatMark) pattern() *regexp.Regexp {
	alts := []string{`\b` + regexp.QuoteMeta(m.key) + `\b`, regexp.QuoteMeta(m.id)}
	for _, w := range m.words {
		alts = append(alts, regexp.QuoteMeta(w))
	}
	return regexp.MustCompile(strings.Join(alts, "|"))
}

// aChatShowsOnlyAsAChat fails a read that names a chat where it may not:
// one of a project the caller may not read, anywhere; another outside the
// reads and places that may name it (chatShows, chatOwn, chatLists).
func (rw *richWorkspace) aChatShowsOnlyAsAChat(who, route, path string, raw []byte) {
	rw.t.Helper()
	for _, m := range rw.chatMarks() {
		named := m.pattern()
		if !named.Match(raw) {
			continue
		}
		if m.ops && !readsOPS[who] {
			rw.t.Errorf("as %s, %s names the chat %s of a project it may not read: %s", who, rw.n.text(path), m.key, named.Find(raw))
			continue
		}
		if chatOwn[route] && slices.ContainsFunc([]string{"/tasks/", "/chats/"}, func(in string) bool {
			return strings.Contains(strings.ToUpper(path), strings.ToUpper(in+m.key)) || strings.Contains(path, in+m.id)
		}) {
			continue
		}
		if list, _, _ := strings.Cut(strings.TrimPrefix(path, w), "?"); route == "GET /api/v1/w/{ws}/list/{collection}" && chatLists[list] != "" {
			continue
		}
		places, ok := chatShows[route]
		if !ok {
			rw.t.Errorf("as %s, %s names the chat %s: a chat never shows as a task (add a reason to chatShows only if it is not one)", who, rw.n.text(path), m.key)
			continue
		}
		for _, at := range chatPlacesIn(raw, named) {
			if places.at != nil && !slices.ContainsFunc(places.at, func(p string) bool { return at == p || strings.HasSuffix(p, ".") && strings.HasPrefix(at, p) }) {
				rw.t.Errorf("as %s, %s names the chat %s at %s, where a chat may not stand (chatShows)", who, rw.n.text(path), m.key, at)
			}
		}
	}
}

// chatPlacesIn are the places in raw, a JSON answer, whose words, or whose
// name, named matches, as paths ("[]" for an item of a list); none when
// raw is not JSON.
func chatPlacesIn(raw []byte, named *regexp.Regexp) []string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	var out []string
	var walk func(v any, at string)
	walk = func(v any, at string) {
		switch v := v.(type) {
		case map[string]any:
			for k, e := range v {
				if named.MatchString(k) {
					out = append(out, at+"{key}")
				}
				walk(e, strings.TrimPrefix(at+"."+k, "."))
			}
		case []any:
			for _, e := range v {
				walk(e, at+"[]")
			}
		case string:
			if named.MatchString(v) {
				out = append(out, at)
			}
		}
	}
	walk(v, "")
	return out
}

// notRecorded are the GET routes the recording does not ask, and why.
var notRecorded = map[string]string{
	"GET /api/v1/w/{ws}/render":        "takes a picture with a browser, which a test run does not have; what it may show is decided by taskByRef and docByID, which the task and page reads record",
	"GET /api/v1/w/{ws}/events/stream": "recorded by its own reader (stream), which stops at the last event instead of waiting",
	"GET /api/v1/w/{ws}/export":        "recorded by its own reader (export), which unpacks the archive",
	"GET /licenses":                    "the same text for everyone, signed in or not, and checked by TestTheLicensesAreServed",
	"GET /api/v1/app/agents":           "the desktop app's alone, on a server it runs, checked by TestTheAppPausesTheAgentsToQuit",
}

// collectionNames are the lists /list/{collection} has, in the order they
// are asked; everyGetRouteWasCalled holds them to the ones the server has.
var collectionNames = []string{"members", "projects", "statuses", "labels", "epics", "milestones", "cycles", "templates", "preferences", "resources", "secrets", "claims",
	"runs", "reviews", "improvements", "tries", "worktrees", "operations", "project_sources", "workspace_agents", "relations", "attachments", "links", "webhooks", "deliveries", "rules", "integrations", "views", "emoji"}

func dayOffset(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format("2006-01-02") }

// everyGetRouteWasCalled fails when the server registers a GET route the
// recording neither asked nor excused.
func (rw *richWorkspace) everyGetRouteWasCalled() {
	rw.t.Helper()
	n := 0
	for _, route := range rw.s.srv.RoutePatterns() {
		if !strings.HasPrefix(route, "GET ") {
			continue
		}
		n++
		if !rw.called[route] && notRecorded[route] == "" {
			rw.t.Errorf("%s is a read the recording does not ask: add it to reads, or to notRecorded with the reason", route)
		}
	}
	if n < 50 {
		rw.t.Fatalf("found only %d GET routes", n)
	}
	// The lists: a wrong name is answered with the names there are.
	var refusal struct {
		Error struct{ Allowed []string }
	}
	rw.s.call(rw.t, rw.s.owner, "", "GET", w+"/list/nope", nil, 404, &refusal)
	asked := append([]string(nil), collectionNames...)
	sort.Strings(asked)
	if has := refusal.Error.Allowed; strings.Join(has, " ") != strings.Join(asked, " ") {
		rw.t.Errorf("the recording asks the lists %v, and the server has %v: bring collectionNames in line", asked, has)
	}
	for route := range rw.called {
		if notRecorded[route] != "" {
			rw.t.Errorf("%s is both asked and excused", route)
		}
	}
}

// recording is what one caller is answered, as text.
type recording struct {
	rw  *richWorkspace
	who caller
	out strings.Builder
}

// get asks one path as the caller and returns the status and the body.
func (rec *recording) get(path string) (int, http.Header, []byte) {
	rec.rw.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, rec.rw.s.url+path, nil)
	hc := rec.who.hc
	if hc == nil {
		hc = http.DefaultClient
		req.Header.Set("Authorization", "Bearer "+rec.who.token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		rec.rw.t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, raw
}

func (rec *recording) write(path string, status int, body string) {
	fmt.Fprintf(&rec.out, "\n=== GET %s\n%d\n%s", rec.rw.n.text(path), status, body)
	if !strings.HasSuffix(body, "\n") {
		rec.out.WriteString("\n")
	}
}

// everyRead asks everything, in order.
func (rec *recording) everyRead() {
	rw := rec.rw
	for _, r := range rw.reads() {
		rw.called[r.route] = true
		status, _, raw := rec.get(r.path)
		rw.aChatShowsOnlyAsAChat(rec.who.name, r.route, r.path, raw)
		body := ""
		if !r.statusOnly {
			body = rw.n.body(raw)
		}
		rec.write(r.path, status, body)
	}
	rec.taskPages()
	rec.stream()
	rec.export()
	rec.outside()
}

// taskPages walks the task list by cursor, two at a time.
func (rec *recording) taskPages() {
	path := w + "/tasks?sort=key&limit=4"
	for page := 1; page <= 6; page++ {
		status, _, raw := rec.get(path)
		rec.rw.aChatShowsOnlyAsAChat(rec.who.name, "GET /api/v1/w/{ws}/tasks", path, raw)
		rec.write(fmt.Sprintf("%s/tasks?sort=key&limit=4 (page %d by cursor)", w, page), status, rec.rw.n.body(raw))
		var out struct {
			Next string `json:"next_cursor"`
		}
		if json.Unmarshal(raw, &out) != nil || out.Next == "" {
			return
		}
		path = w + "/tasks?sort=key&limit=4&cursor=" + out.Next
	}
	rec.rw.t.Fatal("the task list did not end")
}

// stream reads the live stream from the start up to the workspace's last
// event, which every caller may see.
func (rec *recording) stream() {
	rw := rec.rw
	var wss []core.Workspace
	if err := rw.st.List(context.Background(), &wss, store.Where(store.Eq("slug", "games"))); err != nil || len(wss) != 1 {
		rw.t.Fatalf("reading the workspace: %v", err)
	}
	var last core.Event
	evs, err := rw.st.In(wss[0].ID).Events(context.Background(), store.EventFilter{Limit: 5000})
	if err != nil {
		rw.t.Fatal(err)
	}
	for _, ev := range evs {
		if ev.Type == "label.created" {
			last = ev
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, rw.s.url+w+"/events/stream?after=0", nil)
	hc := rec.who.hc
	if hc == nil {
		hc = http.DefaultClient
		req.Header.Set("Authorization", "Bearer "+rec.who.token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		rw.t.Fatalf("the live stream: %v", err)
	}
	defer resp.Body.Close()
	var got strings.Builder
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	stop := fmt.Sprintf("id: %d", last.Seq)
	for done := false; sc.Scan(); {
		line := sc.Text()
		got.WriteString(line + "\n")
		if done && line == "" {
			break // the blank line that ends the last event
		}
		done = done || line == stop
	}
	rw.aChatShowsOnlyAsAChat(rec.who.name, "GET /api/v1/w/{ws}/events/stream", w+"/events/stream", []byte(got.String()))
	rec.write(w+"/events/stream?after=0 (up to the last label made)", resp.StatusCode, rw.n.stream(got.String()))
}

// export unpacks the archive: the names of its files, and each file of text.
func (rec *recording) export() {
	rw := rec.rw
	status, head, raw := rec.get(w + "/export")
	if status != 200 {
		rec.write(w+"/export", status, rw.n.body(raw))
		return
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		rw.t.Fatalf("the export is not an archive: %v", err)
	}
	var names strings.Builder
	names.WriteString(head.Get("Content-Type") + "\n")
	for _, f := range zr.File {
		fmt.Fprintf(&names, "%s\n", rw.n.text(f.Name))
	}
	rec.write(w+"/export (the archive's files)", status, names.String())
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "files/") && f.Name != "files/NOT-INCLUDED.txt" {
			continue
		}
		rd, err := f.Open()
		if err != nil {
			rw.t.Fatal(err)
		}
		body, _ := io.ReadAll(rd)
		rd.Close()
		rw.aChatShowsOnlyAsAChat(rec.who.name, "export "+f.Name, w+"/export: "+f.Name, body)
		rec.write(w+"/export: "+f.Name, status, rw.n.body(body))
	}
}

// outside records what the server sends on its own for what the workspace
// did: the body of the webhook's delivery, as its receiver got it. (What a
// watched view made of a task that came into it is in each caller's inbox
// and feed.)
func (rec *recording) outside() {
	rw := rec.rw
	if rec.who.name != "admin" {
		return
	}
	rw.hook.mu.Lock()
	defer rw.hook.mu.Unlock()
	for i, payload := range rw.hook.got {
		raw, _ := json.Marshal(payload)
		// A chat's events are not sent out.
		rw.aChatShowsOnlyAsAChat(rec.who.name, "webhook", "(webhook delivery)", raw)
		rec.write(fmt.Sprintf("(webhook delivery %d of %d)", i+1, len(rw.hook.got)), 200, rw.n.body(raw))
	}
}

// normaliser makes an answer the same on every run: ids become names or
// numbers in the order they are first seen, times and dates become what
// they are relative to today, and the server's address becomes a fixed one.
type normaliser struct {
	names    map[string]string
	replaces []string
	// paths are this machine's paths that a line of text may show cut
	// short, each with what it becomes (replacePath).
	paths map[string]string
	days  map[string]string
}

func newNormaliser(baseURL string) *normaliser {
	n := &normaliser{names: map[string]string{}, paths: map[string]string{}, days: map[string]string{}}
	n.replace(baseURL, "http://quadit.test")
	n.replace(strings.TrimPrefix(baseURL, "http://"), "quadit.test")
	for offset := -40; offset <= 400; offset++ {
		n.days[readsDay(offset)] = fmt.Sprintf("<day%+d>", offset)
	}
	return n
}

func (n *normaliser) name(id, name string) { n.names[id] = "<" + name + ">" }

// replace has every from in a text become to. A Windows path's backslashes
// are doubled each time it is quoted: in JSON, in a line that quotes it,
// and in such a line carried in JSON. Those forms are replaced too, the
// most quoted first, so each is found before a less quoted one could be
// inside it.
func (n *normaliser) replace(from, to string) {
	if strings.Contains(from, `\`) {
		for _, times := range []int{4, 2} {
			n.replaces = append(n.replaces, strings.ReplaceAll(from, `\`, strings.Repeat(`\`, times)), to)
		}
	}
	n.replaces = append(n.replaces, from, to)
}

// replacePath is replace for a path of this machine. A line of text cuts a
// long one short ("/var/folders/…/T/TestEvery…"), and how much of it is
// left depends on where the machine keeps its temporary files, so the cut
// form becomes the same word: the answer is then the same on every machine.
func (n *normaliser) replacePath(path, to string) {
	n.replace(path, to)
	n.paths[path] = to
}

// windowsTailRE finds the rest of a Windows path after the part replaced
// (<data>\backups, or <data>\\backups in JSON).
var windowsTailRE = regexp.MustCompile(`(<[a-z]+>)((?:\\{1,2}[^"\\\s]+)+)`)

// backslashes is a run of them: a Windows path's one backslash, quoted
// once in a line and again in the JSON that carries the line.
var backslashes = regexp.MustCompile(`\\+`)

// cutShortRE finds what may be a path cut short: from a slash, or a
// Windows drive (its backslashes doubled each time it is quoted), to the
// mark of the cut.
var cutShortRE = regexp.MustCompile(`/[^"\\\s…]*…|[A-Za-z]:\\[^"\s…]*…`)

var (
	uuidRE    = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	rfc3339RE = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)`)
	minuteRE  = regexp.MustCompile(`\d{4}-\d\d-\d\d \d\d:\d\d`)
	shortRE   = regexp.MustCompile(`\b\d\d-\d\d \d\d:\d\d\b`)
	dayRE     = regexp.MustCompile(`\d{4}-\d\d-\d\d`)
	millisRE  = regexp.MustCompile(`\b1[7-9]\d{11}\b`)
	commitRE  = regexp.MustCompile(`\b[0-9a-f]{40}\b`)
	// A grant names a new tree's branch by the random end of its id (branchFor).
	branchRE  = regexp.MustCompile(`\bquadit/([A-Z][A-Z0-9]*-\d+)-[0-9a-f]{12}\b`)
	tokenRE   = regexp.MustCompile(`qd_[A-Za-z0-9_-]{8}`)
	cursorRE  = regexp.MustCompile(`cursor=[A-Za-z0-9_-]{20,}`)
	weekRE    = regexp.MustCompile(`\b\d{4}, week \d+\b`)
	isoWeekRE = regexp.MustCompile(`\b\d{4}-W\d\d\b`)
	// A month as a heading or a group says it (the decision log's "2026-11"), read after the days.
	monthRE = regexp.MustCompile(`\b20\d\d-(?:0[1-9]|1[0-2])([^-\d]|$)`)
	// A session remembers the address it was started from: the test's client reaches the server over either loopback.
	loopbackRE = regexp.MustCompile(`"ip":\s*"(127\.0\.0\.1|::1)"`)
)

// text makes one piece of text the same on every run.
func (n *normaliser) text(s string) string {
	s = strings.NewReplacer(n.replaces...).Replace(s)
	if filepath.Separator == '\\' {
		// The rest of a path replaced is written as on every other system.
		s = windowsTailRE.ReplaceAllStringFunc(s, func(path string) string {
			return strings.ReplaceAll(strings.ReplaceAll(path, `\\`, `/`), `\`, `/`)
		})
	}
	s = cutShortRE.ReplaceAllStringFunc(s, func(cut string) string {
		for path, to := range n.paths {
			if strings.HasPrefix(path, backslashes.ReplaceAllString(strings.TrimSuffix(cut, "…"), `\`)) {
				return to
			}
		}
		return cut
	})
	s = uuidRE.ReplaceAllStringFunc(s, func(id string) string {
		if _, ok := n.names[id]; !ok {
			n.names[id] = fmt.Sprintf("<id #%d>", len(n.names)+1)
		}
		return n.names[id]
	})
	s = rfc3339RE.ReplaceAllString(s, "<time>")
	s = minuteRE.ReplaceAllString(s, "<minute>")
	s = shortRE.ReplaceAllString(s, "<minute>")
	s = dayRE.ReplaceAllStringFunc(s, func(day string) string {
		if rel, ok := n.days[day]; ok {
			return rel
		}
		return day
	})
	s = millisRE.ReplaceAllString(s, "1700000000000")
	s = commitRE.ReplaceAllString(s, "<commit>")
	s = branchRE.ReplaceAllString(s, "quadit/$1-<tree>")
	s = cursorRE.ReplaceAllString(s, "cursor=<cursor>")
	s = tokenRE.ReplaceAllString(s, "qd_<prefix>")
	s = weekRE.ReplaceAllString(s, "<week>")
	s = isoWeekRE.ReplaceAllString(s, "<week>")
	s = monthRE.ReplaceAllString(s, "<month>$1")
	s = loopbackRE.ReplaceAllString(s, `"ip":"<loopback>"`)
	return s
}

// body is an answer's body: JSON with its keys in order and one value to a
// line, anything else as it is.
func (n *normaliser) body(raw []byte) string {
	text := n.text(string(raw))
	var v any
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil || dec.More() {
		return text
	}
	v = sameEveryRun("", v)
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(v); err != nil {
		return text
	}
	return b.String()
}

// unordered are the lists the server reads in no order of its own: which
// row comes first is the database's choice, and differs from run to run
// where the rows' ids are made from other ids.
var unordered = map[string]bool{"mentioned_in": true, "mentions": true}

// sameEveryRun is a decoded answer with the values no two runs share made
// alike, and its unordered lists put in the order of their text.
func sameEveryRun(key string, v any) any {
	switch val := v.(type) {
	case map[string]any:
		delete(val, "duration_ms") // how long a webhook's receiver took: there or not, and never the same
		for k, inner := range val {
			val[k] = sameEveryRun(k, inner)
		}
	case []any:
		for i, inner := range val {
			val[i] = sameEveryRun("", inner)
		}
		if unordered[key] {
			sort.Slice(val, func(i, j int) bool { return fmt.Sprint(val[i]) < fmt.Sprint(val[j]) })
		}
	case string:
		if key == "next_cursor" && val != "" {
			return "<cursor>"
		}
		if key == "last_commit" && val != "" {
			return "<commit>"
		}
		if key == "secret" && val != "" {
			return "<secret>"
		}
		if key == "week" {
			return weeksAgo(val)
		}
	}
	return v
}

// weeksAgo names the Monday a week starts on by how many weeks before this
// week it is. As a day it would differ with the day of the week the test is
// run on, and week by week.
func weeksAgo(day string) string {
	var offset int
	at, err := time.Parse("2006-01-02", day)
	if _, scanErr := fmt.Sscanf(day, "<day%d>", &offset); scanErr == nil {
		at, err = readsStart().UTC().Truncate(24*time.Hour).AddDate(0, 0, offset), nil
	}
	if err != nil {
		return day
	}
	today := readsStart().UTC().Truncate(24 * time.Hour)
	thisWeek := today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7))
	return fmt.Sprintf("<week-%d>", int(thisWeek.Sub(at).Hours()/24/7))
}

// stream is the live stream's text with each event's data as body gives
// it, on one line.
func (n *normaliser) stream(text string) string {
	var b strings.Builder
	for line := range strings.SplitSeq(text, "\n") {
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			var one bytes.Buffer
			if json.Compact(&one, []byte(n.body([]byte(data)))) == nil {
				b.WriteString("data: " + one.String() + "\n")
				continue
			}
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}
