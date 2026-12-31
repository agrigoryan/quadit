package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestRefusalsOfMissingArguments pins how every change type refuses an
// argument that is left out, as testdata/missing.golden. One scenario sends
// each change type once, with arguments that are accepted; just before it
// does, it checks (as a dry run) the request with nothing in it, and for
// each argument it sent, the request without that argument with the others
// as they were. Where that is refused, it checks it again with every other
// argument given a wrong value, which shows whether "it is missing" is said
// before anything else wrong. Run with QUADIT_UPDATE_MISSING=1 to write the
// file again.
func TestRefusalsOfMissingArguments(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		got := missingScenario(t, st).lines
		const file = "testdata/missing.golden"
		if os.Getenv("QUADIT_UPDATE_MISSING") != "" && strings.HasSuffix(t.Name(), "/sqlite") {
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
		for i := 0; i < len(got) || i < len(want); i++ {
			if g, w := lineOf(got, i), lineOf(want, i); g != w {
				t.Fatalf("line %d differs from %s:\n got  %s\n want %s", i+1, file, g, w)
			}
		}
	})
}

// TestRequiredArgumentsAreTheOnesRefused holds the catalog's "required" (the
// quadit:"required" tags) to what the changes do. A required argument left
// out of an otherwise accepted request is refused, naming it. An argument
// that is not required either was not needed by the scenario's accepted
// request, or could be left out of it, or is needed only sometimes: those
// are listed here with the reason.
func TestRequiredArgumentsAreTheOnesRefused(t *testing.T) {
	t.Parallel()
	sometimes := map[string]string{
		"task.create project":       "or the parent's project",
		"task.create title":         "or the template's title",
		"message.create task":       "or chat, doc, epic, block, decision or option",
		"decision.open task":        "or chat",
		"goal.agree promises":       "not when only its reviews are set",
		"goal.propose project":      "only for a new epic, out of a project's chat",
		"goal.propose chat":         "not in a chat's run",
		"goal.result note":          "not needed of one that holds",
		"link.set task":             "or epic",
		"attachment.add task":       "or chat, message, decision, option or doc",
		"decision.pick option":      "not when the outcome sends the question back",
		"notification.read all":     "or ids, or task, or chat",
		"link.set url":              "only for a url link; the others need ref",
		"secret.set value":          "only for a new secret",
		"integration.create kind":   "integration.update reads the same arguments, where it may be left out",
		"review.finish body":        "what must be fixed is said in problems, each with how it shows",
		"rule.create name":          "rule.update reads the same arguments, where it may be left out",
		"rule.create action":        "rule.update reads the same arguments, where it may be left out",
		"rule.update id":            "rule.create reads the same arguments, where it is made up when left out",
		"integration.update id":     "integration.create reads the same arguments, where it is made up when left out",
		"source.create repo":        "source.update reads the same arguments, where it may be left out",
		"source.update id":          "source.create reads the same arguments, where it is made up when left out",
		"property.create database":  "property.update reads the same arguments, where it may be left out",
		"property.create name":      "property.update reads the same arguments, where it may be left out",
		"property.update id":        "property.create reads the same arguments, where it is made up when left out",
		"dbview.create database":    "dbview.update reads the same arguments, where it may be left out",
		"dbview.update id":          "dbview.create reads the same arguments, where it is made up when left out",
		"project.source.set expect": "null when the project has no source yet",
		"project.source.set path":   "only for a local source; a git source gives url instead",
	}
	testdb.Each(t, func(t *testing.T, st store.Store) {
		p := missingScenario(t, st)
		for _, ci := range engine.Catalog() {
			for _, a := range ci.Args {
				key := ci.Type + " " + a.Name
				sent := slices.Contains(p.sent[ci.Type], a.Name)
				switch reason, listed := sometimes[key]; {
				case a.Required && !sent:
					t.Errorf("%s is required, yet the scenario's request did without it", key)
				case a.Required && !p.refused[ci.Type][a.Name]:
					t.Errorf("%s is required, yet a request without it is accepted", key)
				case a.Required && listed:
					t.Errorf("%s is required, and also listed as needed only sometimes (%s)", key, reason)
				case !a.Required && p.refused[ci.Type][a.Name] && !listed:
					t.Errorf("%s is refused when left out: tag it required, or list here why it is needed only sometimes", key)
				case !a.Required && listed && !p.refused[ci.Type][a.Name]:
					t.Errorf("%s is listed as needed sometimes, yet the scenario does without it: take it off the list", key)
				}
			}
		}
	})
}

// runProbe sets up, in workspace ws, a run of an admin agent's (with no
// change needing approval) for the owner, claimed by a computer of the
// owner's, and gives a function that says why that run's token would not
// be let make a change ("" when it would), as a dry run.
func runProbe(t *testing.T, e *engine.Engine, st store.Store, ws, owner string) func(typ string, args map[string]any) string {
	t.Helper()
	r := newRunAs(t, e, st, ws, owner)
	return func(typ string, args map[string]any) string {
		_, said := r.do(typ, args, true)
		return said
	}
}

// runAs is a run of an admin agent's (handle runner, with no change
// needing approval) for the owner on task RUN-1, claimed by a computer of
// the owner's: do makes a change with its token.
type runAs struct {
	t     *testing.T
	e     *engine.Engine
	ws    string
	agent string
	run   string
	token string
}

func newRunAs(t *testing.T, e *engine.Engine, st store.Store, ws, owner string) *runAs {
	t.Helper()
	ctx := context.Background()
	apply := func(typ string, args M) *engine.Result {
		raw, _ := json.Marshal(args)
		res, err := e.Apply(ctx, ws, engine.Actor{UserID: owner}, engine.Change{ID: id.New(), Type: typ, Args: raw})
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		return res
	}
	agent := apply("agent.create", M{"program": "claude", "name": "Runner", "handle": "runner", "role": "admin", "scope": M{"needs_approval": []string{}}}).Ref
	apply("project.create", M{"key": "RUN", "name": "Runs"})
	apply("task.create", M{"project": "RUN", "title": "Work in a run", "assignee": "@runner"})
	testdb.Agents(t, st, ws, "RUN")
	// Taken up at once, so that a slow machine does not lapse the claim.
	g := launch(t, e, st)
	var token core.APIToken
	if err := st.In(ws).Get(ctx, &token, store.Eq("run_id", g.Ref.Run)); err != nil {
		t.Fatal(err)
	}
	return &runAs{t: t, e: e, ws: ws, agent: agent, token: token.ID, run: g.Ref.Run}
}

// do makes a change with the run's token (as a dry run when dry): its
// result, or why it was refused.
func (r *runAs) do(typ string, args map[string]any, dry bool) (*engine.Result, string) {
	r.t.Helper()
	ctx := context.Background()
	raw, _ := json.Marshal(args)
	res, err := r.e.Batch(ctx, r.ws, engine.Actor{UserID: r.agent, Run: r.run, Token: r.token}, []engine.Change{{ID: id.New(), Type: typ, Args: raw}}, dry)
	var ee *engine.Error
	switch {
	case err == nil && len(res) == 1:
		return res[0], ""
	case err == nil:
		return nil, ""
	case errors.As(err, &ee):
		return nil, uuidLike.ReplaceAllString(fmt.Sprintf("%s [%s] %s", ee.Code, ee.Field, ee.Message), "<id>")
	}
	r.t.Fatalf("%s through a run: %v", typ, err)
	return nil, ""
}

func lineOf(lines []string, i int) string {
	if i < len(lines) {
		return lines[i]
	}
	return "(none)"
}

// probes is what the scenario found: the golden lines, and for each change
// type the arguments it was sent with and which of them it refused to go
// without.
type probes struct {
	lines   []string
	byRun   []string                   // the change types a run's token was let make, as tried (runProbe)
	runSaid map[string]string          // change type -> the refusal of a run's token, "" for none
	sent    map[string][]string        // change type -> the arguments of its accepted request
	refused map[string]map[string]bool // change type -> argument -> refused when left out
}

var uuidLike = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// missingScenario sends every change type once, probing each first.
func missingScenario(t *testing.T, st store.Store) *probes {
	ctx := context.Background()
	e := engine.New(st, openSecrets{})
	ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram-missing@example.com",
		OwnerHandle: "aram", WorkspaceSlug: "missing", WorkspaceName: "Missing"})
	if err != nil {
		t.Fatal(err)
	}
	p := &probes{sent: map[string][]string{}, refused: map[string]map[string]bool{}, runSaid: map[string]string{}}
	catalog := map[string][]engine.ArgInfo{}
	for _, ci := range engine.Catalog() {
		catalog[ci.Type] = ci.Args
	}
	byRun := runProbe(t, e, st, ws.ID, owner.ID)
	// runs are the scenario's own runs, by the name it sends their changes
	// as: their tokens make them.
	runs := map[string]engine.Actor{}
	actorOf := func(actor string) engine.Actor {
		if a, ok := runs[actor]; ok {
			return a
		}
		return engine.Actor{UserID: actor, InstallAdmin: true}
	}
	refusal := func(actor, typ string, args map[string]any) string {
		raw, _ := json.Marshal(args)
		_, err := e.Batch(ctx, ws.ID, actorOf(actor), []engine.Change{{ID: id.New(), Type: typ, Args: raw}}, true)
		if err == nil {
			return "ok"
		}
		var ee *engine.Error
		if !errors.As(err, &ee) {
			t.Fatalf("%s %v: %v", typ, args, err)
		}
		return uuidLike.ReplaceAllString(fmt.Sprintf("%s [%s] %s", ee.Code, ee.Field, ee.Message), "<id>")
	}
	// beforeApply, by change type, readies the world for its request once
	// its refusals were tried.
	beforeApply := map[string]func(){}
	as := func(actor, typ string, args map[string]any) *engine.Result {
		t.Helper()
		if _, done := p.sent[typ]; !done {
			p.runSaid[typ] = byRun(typ, args)
			if p.runSaid[typ] == "" {
				p.byRun = append(p.byRun, typ)
			}
			p.sent[typ] = slices.Sorted(maps.Keys(args))
			p.refused[typ] = map[string]bool{}
			p.lines = append(p.lines, typ+" {}: "+refusal(actor, typ, map[string]any{}))
			for _, name := range p.sent[typ] {
				without := maps.Clone(args)
				delete(without, name)
				r := refusal(actor, typ, without)
				p.refused[typ][name] = r != "ok"
				p.lines = append(p.lines, typ+" -"+name+": "+r)
				if r == "ok" {
					continue
				}
				wrong := map[string]any{}
				for _, a := range catalog[typ] {
					if v, ok := wrongValue(a.Type); ok && a.Name != name {
						wrong[a.Name] = v
					}
				}
				p.lines = append(p.lines, typ+" -"+name+" others wrong: "+refusal(actor, typ, wrong))
			}
		}
		if hook := beforeApply[typ]; hook != nil {
			hook()
		}
		raw, _ := json.Marshal(args)
		// A credential of the actor's own, not narrowed: a source on this
		// machine is the owner's to make (an install admin's).
		res, err := e.Apply(ctx, ws.ID, actorOf(actor), engine.Change{ID: id.New(), Type: typ, Args: raw})
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		return res
	}
	do := func(typ string, args M) *engine.Result {
		t.Helper()
		return as(owner.ID, typ, args)
	}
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
	get := func(v any, conds ...store.Cond) {
		t.Helper()
		if err := st.In(ws.ID).Get(ctx, v, conds...); err != nil {
			t.Fatal(err)
		}
	}

	// The workspace and who is in it.
	do("workspace.update", M{"name": "Missing and more"})
	do("workspace.agents.set", M{"enabled": true, "parallel": 2})
	artist := do("agent.create", M{"program": "claude", "name": "Artist", "handle": "artist", "role": "admin", "scope": M{"needs_approval": []string{}}}).Ref
	do("agent.update", M{"id": "@artist", "description": "draws"})
	do("member.update", M{"id": "@artist", "title": "Painter"})
	if _, _, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Bea", OwnerEmail: "bea-missing@example.com",
		OwnerHandle: "bea", WorkspaceSlug: "elsewhere", WorkspaceName: "Elsewhere"}); err != nil {
		t.Fatal(err)
	}
	do("member.add", M{"user": "bea-missing@example.com", "handle": "bea", "role": "member"})
	do("member.remove", M{"id": "@bea"})

	// Projects and what sorts their tasks.
	do("project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	do("project.create", M{"key": "OPS", "name": "Operations"})
	do("project.update", M{"id": "OPS", "description": "the boring part"})
	sources(t, e, st, ws.ID, do)
	merges(t, e, st, ws.ID, runs, do, as)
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
	tpl := do("template.create", M{"project": "SVA", "name": "Bug", "title": "Bug: "}).Ref
	do("template.update", M{"id": tpl, "description": "what broke"})
	view := do("view.create", M{"name": "Mine", "project": "SVA", "query": M{"assignee": []string{"me"}}, "shared": true}).Ref
	do("view.update", M{"id": view, "description": "my tasks"})
	pref := do("preference.create", M{"body": "Prefer small commits", "project": "SVA"}).Ref
	do("preference.update", M{"id": pref, "body": "Prefer small, clear commits"})

	// Tasks and what happens in them.
	do("task.create", M{"project": "SVA", "title": "Explosion effect", "assignee": "@artist", "labels": []string{"art"}})
	do("task.create", M{"project": "SVA", "title": "Sword sound"})
	do("task.create", M{"project": "SVA", "title": "Title screen"})
	do("task.update", M{"id": "SVA-1", "title": "Big explosion"})
	as(artist, "task.take", M{"id": "SVA-1"})
	as(artist, "task.release", M{"id": "SVA-1"})
	do("watch.set", M{"type": "task", "subject": "SVA-2", "watching": true})
	rel := do("relation.add", M{"task": "SVA-1", "type": "blocks", "other": "SVA-2"}).Ref
	do("relation.remove", M{"id": rel})
	link := do("link.set", M{"task": "SVA-1", "kind": "url", "url": "https://example.com/notes"}).Ref
	do("link.remove", M{"id": link})
	cm := do("message.create", M{"task": "SVA-1", "body": "Looks good"}).Ref
	do("message.update", M{"id": cm, "body": "Looks very good"})
	do("message.delete", M{"id": cm})
	att := do("attachment.add", M{"task": "SVA-1", "file": file("b.png")}).Ref
	do("attachment.remove", M{"id": att})
	do("attachment.restore", M{"id": att})
	emoji := do("emoji.create", M{"name": "boss", "file": picture("boss.png")}).Ref
	do("emoji.delete", M{"id": emoji})
	do("emoji.restore", M{"id": emoji})
	dec := do("decision.open", M{"task": "SVA-1", "question": "Which one?", "ask": "@artist", "options": []M{{"label": "A"}, {"label": "B"}}}).Ref
	do("decision.update", M{"id": dec, "details": "both are fine"})
	as(artist, "decision.pick", M{"id": dec, "option": 1})
	do("decision.unclear", M{"id": dec, "note": "which A?"})
	do("decision.delete", M{"id": dec})
	do("decision.restore", M{"id": dec})
	moot := do("decision.open", M{"task": "SVA-1", "question": "Which sky?", "ask": "@artist", "options": []M{{"label": "Day"}, {"label": "Night"}}}).Ref
	as(artist, "decision.close", M{"id": moot, "note": "settled in the comments"})
	do("notify", M{"user": "@artist", "message": "have a look"})
	as(artist, "notification.read", M{"all": true})
	// The run the owner's words on SVA-1 asked of the artist: a stop ends it.
	var run core.Run
	if err := st.In(ws.ID).Get(ctx, &run, store.Eq("agent_id", artist), store.In("state", core.OpenRunStates)); err != nil {
		t.Fatal(err)
	}
	do("run.stop", M{"id": run.ID})
	// Asked again, stopped again, and the conversation starts afresh.
	again := do("run.retry", M{"id": run.ID}).Ref
	do("run.stop", M{"id": again})
	do("session.fresh", M{"task": "SVA-1", "agent": "@artist"})
	do("chat.set_agent", M{"id": "C-1", "agent": "@artist"})
	do("chat.set_model", M{"id": "C-1", "effort": "high"})
	do("chat.reset", M{"id": "C-1"})
	do("goal.propose", M{"chat": "C-1", "epic": "Trains", "project": "SVA", "promises": []M{{"text": "The train moves"}}, "left_out": "Music"})
	do("goal.agree", M{"epic": epic, "promises": []M{{"text": "Swords clash", "proof": "Tryout"}}, "review": "yes"})
	weekly := do("schedule.create", M{"chat": "C-1", "body": "Plan the week", "timing": M{"kind": "daily", "time": "09:00", "days": []string{"mon"}, "zone": "Europe/Berlin"}}).Ref
	do("schedule.update", M{"id": weekly, "body": "Plan it", "paused": true})
	do("schedule.run", M{"id": weekly})
	do("schedule.delete", M{"id": weekly})
	do("task.move", M{"id": "SVA-3", "project": "OPS"})
	do("task.delete", M{"id": "SVA-2"})
	do("task.restore", M{"id": "SVA-2"})
	do("rule.create", M{"name": "Ping", "match": M{"event_types": []string{"task.updated"}}, "action": M{"kind": "notify", "user_id": owner.ID, "message": "x"}})
	var rule core.Rule
	get(&rule, store.Eq("name", "Ping"))
	do("rule.update", M{"id": rule.ID, "name": "Ping me"})

	// Resources.
	do("resource.create", M{"name": "gpu"})
	do("resource.acquire", M{"resource": "gpu"})
	do("resource.release", M{"resource": "gpu"})
	do("resource.delete", M{"id": "gpu"})

	// What reaches outside.
	hook := do("webhook.create", M{"name": "out", "url": "https://example.com/hook"}).Ref
	do("webhook.update", M{"id": hook, "active": false})
	do("webhook.delete", M{"id": hook})
	integ := do("integration.create", M{"kind": "github", "name": "gh"}).Ref
	do("integration.update", M{"id": integ, "active": false})
	do("integration.delete", M{"id": integ})
	secret := do("secret.set", M{"name": "TOKEN", "value": "s3cret"}).Ref
	do("secret.send", M{"name": "TOKEN", "method": "POST", "url": "https://example.com/{{secret}}"})
	do("secret.delete", M{"id": secret})

	// Pages, databases and their history.
	page := do("doc.create", M{"title": "Plan", "markdown": "# Plan\n\nFirst para.\n"}).Ref
	do("doc.edit", M{"doc": page, "ops": []M{{"op": "insert", "block": M{"type": "paragraph", "content": "Second para."}}}})
	do("doc.snapshot", M{"doc": page, "label": "v1"})
	var ver core.DocVersion
	get(&ver, store.Eq("label", "v1"))
	do("doc.write", M{"doc": page, "markdown": "# Plan\n\nAll new.\n"})
	do("doc.revert", M{"doc": page, "version": ver.ID})
	do("doc.update", M{"id": page, "title": "The plan"})
	db := do("doc.create", M{"title": "Assets", "kind": "database"}).Ref
	prop := do("property.create", M{"database": db, "name": "Kind", "type": "select"}).Ref
	do("property.update", M{"id": prop, "name": "Sort"})
	dbv := do("dbview.create", M{"database": db, "name": "Board", "type": "board"}).Ref
	do("dbview.update", M{"id": dbv, "name": "Kanban"})
	do("dbview.delete", M{"id": dbv})
	do("property.delete", M{"id": prop})
	src := do("source.create", M{"title": "Docs", "repo": "/tmp/nowhere"}).Ref
	do("source.update", M{"id": src, "branch": "main"})
	do("source.delete", M{"id": src})
	do("doc.delete", M{"id": db})
	do("doc.restore", M{"id": db})

	// Taking things apart.
	do("label.delete", M{"id": "sound"})
	do("milestone.delete", M{"id": milestone})
	do("epic.delete", M{"id": epic})
	do("status.delete", M{"id": "Polish", "move_to": "Backlog"})
	do("cycle.delete", M{"id": cycle})
	do("epic.restore", M{"id": epic})
	do("milestone.restore", M{"id": milestone})
	do("cycle.restore", M{"id": cycle})
	do("template.delete", M{"id": tpl})
	do("view.delete", M{"id": view})
	do("preference.delete", M{"id": pref})
	do("rule.delete", M{"id": rule.ID})
	do("samples.add", M{"agent": "@artist"})
	do("samples.remove", M{})
	do("project.delete", M{"id": "OPS"})
	// The workspace goes to the trash once the agents hold nothing of it:
	// the claims still open (the run probe's among them, once it was
	// tried) end, reaped.
	beforeApply["workspace.delete"] = func() {
		now := e.Now()
		if err := st.Write(ctx, ws.ID, func(tx store.Tx) error {
			_, err := tx.Update(ctx, "runs", map[string]any{"state": core.RunFailed, "reason": core.RunInterrupted, "ended_at": now, "reaped_at": now},
				store.NotNull("claimed_at"), store.Null("reaped_at"), store.In("state", []string{core.RunClaimed, core.RunRunning}))
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	do("workspace.delete", M{"confirm": ws.Slug})

	for _, typ := range engine.ChangeTypes() {
		if _, ok := p.sent[typ]; !ok {
			t.Errorf("the scenario does not send %s: add it", typ)
		}
	}
	return p
}

// wrongValue is a value of an argument's type that no change accepts where
// it names something or must have a shape: text that names nothing and is
// no id, a negative number. Arguments of other types are left out.
func wrongValue(typ string) (any, bool) {
	switch strings.TrimSuffix(typ, "|null") {
	case "string":
		return "zz", true
	case "integer", "number":
		return -7, true
	case "[string]":
		return []string{"zz"}, true
	}
	return nil, false
}

// openSecrets keeps secrets as they are, for a test that reads none back.
type openSecrets struct{}

func (openSecrets) Seal(plain string) (string, error) { return plain, nil }
func (openSecrets) Digest(plain string) string        { return plain }

// TestEverySecretArgumentIsAnArgumentOfItsChange: the arguments core names
// as secrets, which an approval keeps as digests and shows blanked, are
// arguments of those changes, so none is missed by a typo or a rename.
func TestEverySecretArgumentIsAnArgumentOfItsChange(t *testing.T) {
	args := map[string][]string{}
	for _, ci := range engine.Catalog() {
		for _, a := range ci.Args {
			args[ci.Type] = append(args[ci.Type], a.Name)
		}
	}
	for action, names := range core.SecretArgs {
		for _, name := range names {
			if !slices.Contains(args[action], name) {
				t.Errorf("%s has no argument %q", action, name)
			}
		}
	}
}
