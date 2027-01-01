package engine_test

// Which change types a run's token may make: every registered type is
// classed here by hand, and each class is tried.

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// The reasons a run may not make a change. A run acts as a member at most
// (engine.RunMember), however wide its agent's role and its person's.
const (
	administers = "it administers the workspace, its people, agents, projects or settings: a run acts as a member at most"
	ownsIt      = "it is the workspace owner's alone"
	stopsRuns   = "an agent does not stop runs: a person who may write the task does"
	retriesRuns = "an agent does not ask a run again: a person who may write the task does"
	freshens    = "an agent does not start a new session: a person who may write the task does"
	keepsChats  = "who answers in a chat, and from where, is for people"
	chatMerges  = "a merge is asked by a chat's run, never a task's"
	mergeIsOne  = "a merge decision is a person's to answer or close"
	schedules   = "a schedule posts in a chat: a chat's run makes and changes them (TestWhoseASchedulesWordsAre), a task's never"
	postsNow    = "a person posts a schedule's message now; an agent does what it says"
	reviewsOnly = "a verdict is a reviewer's: the run Quadit started to review the change gives it"
	agrees      = "a goal is a person's to agree to: a run proposes it"
	checksOnly  = "what a check of a goal found is said by the run that checks it"
	improvesIt  = "how an improvement is measured and what each try is are said by the agent that works on it"
	asksIts     = "whether and how long an improvement goes on is its person's to say"
	cancelsOps  = "an operation is canceled by the person who asked it or a project admin"
)

// refusedFor is what a run's token is told for each reason: the refusal
// says why, not some other fault of the request.
var refusedFor = map[string]string{
	administers: "forbidden [] %s needs the admin role; you are a member",
	ownsIt:      "forbidden [] %s needs the owner role; you are a member",
	stopsRuns:   "forbidden [] an agent cannot stop a run; a person who may write the task can",
	retriesRuns: "forbidden [] an agent cannot retry a run; a person who may write the task can",
	freshens:    "forbidden [] an agent cannot start a new session; a person who may write the task can",
	keepsChats:  "forbidden [] an agent cannot make %s: who answers in a chat, and from where, is for people",
	chatMerges:  "forbidden [] a merge is asked by a chat's run: this run is a task's",
	mergeIsOne:  "forbidden [] a merge decision is a person's: an agent neither answers nor closes one",
	schedules:   "forbidden [] %s is a chat's run to make: this run is a task's",
	postsNow:    "forbidden [] an agent does not run a schedule: do what it says instead",
	reviewsOnly: "forbidden [] a verdict is given by the run that reviews the change",
	checksOnly:  "forbidden [] what a check of a goal found is said by the run that checks it",
	agrees:      "forbidden [] a goal is a person's to agree to: propose it with goal.propose (quadit goal)",
	improvesIt:  "forbidden [] %s is said by the agent that works on an improvement, in its run",
	asksIts:     "forbidden [] only a person changes, approves or stops an improvement: say in your reply what you would change",
	cancelsOps:  "forbidden [] canceling another's operation is for a person who is an admin of the project",
}

// runClasses classes every registered change type for runs: "" says a run
// may make it, anything else is why a run may not. A new change type is
// classed here before its tests pass.
var runClasses = map[string]string{
	"agent.create": administers, "agent.update": administers,
	"attachment.add": "", "attachment.remove": "", "attachment.restore": "",
	"chat.set_agent": keepsChats, "chat.set_model": keepsChats, "chat.reset": keepsChats,
	"message.create": "", "message.delete": "", "message.update": "",
	"session.fresh": freshens,
	"cycle.create":  "", "cycle.delete": "", "cycle.restore": "", "cycle.update": "",
	"dbview.create": "", "dbview.delete": "", "dbview.update": "",
	"decision.merge.pick": mergeIsOne, "decision.merge.close": mergeIsOne,
	"decision.close": "", "decision.delete": "", "decision.open": "", "decision.pick": "", "decision.restore": "", "decision.unclear": "", "decision.update": "",
	"doc.create": "", "doc.delete": "", "doc.edit": "", "doc.restore": "", "doc.revert": "", "doc.snapshot": "", "doc.update": "", "doc.write": "",
	"emoji.create": "", "emoji.delete": "", "emoji.restore": "",
	"epic.create": "", "epic.delete": "", "epic.restore": "", "epic.update": "",
	"goal.agree": agrees, "goal.check": "", "goal.propose": schedules, "goal.result": checksOnly,
	"improve.approve": asksIts, "improve.limits": asksIts, "improve.stop": asksIts, "improve.propose": improvesIt, "improve.try": improvesIt,
	"improve.start":      schedules,
	"integration.create": administers, "integration.delete": administers, "integration.update": administers,
	"label.create": "", "label.delete": administers, "label.update": administers,
	"link.remove": "", "link.set": "",
	"member.add": administers, "member.remove": administers, "member.update": administers,
	"milestone.create": "", "milestone.delete": "", "milestone.restore": "", "milestone.update": "",
	"notification.read": "", "notify": "",
	"preference.create": administers, "preference.delete": administers, "preference.update": administers,
	"project.create": administers, "project.delete": administers, "project.update": administers,
	"project.source.check": administers, "project.source.clear": administers, "project.source.repin": administers,
	"project.source.set": administers,
	"property.create":    "", "property.delete": "", "property.update": "",
	"relation.add": "", "relation.remove": "",
	"resource.acquire": "", "resource.create": administers, "resource.delete": administers, "resource.release": "",
	"review.finish": reviewsOnly,
	"rule.create":   administers, "rule.delete": administers, "rule.update": administers,
	"run.retry":   retriesRuns,
	"run.stop":    stopsRuns,
	"samples.add": administers, "samples.remove": administers,
	"schedule.create": schedules, "schedule.update": schedules, "schedule.delete": schedules, "schedule.run": postsNow,
	"secret.delete": administers, "secret.send": "", "secret.set": administers,
	"source.create": administers, "source.delete": administers, "source.update": administers,
	"status.create": administers, "status.delete": administers, "status.update": administers,
	"task.create": "", "task.delete": "", "task.move": "", "task.release": "", "task.restore": "", "task.take": "", "task.update": "",
	"template.create": "", "template.delete": "", "template.update": "",
	"view.create": "", "view.delete": "", "view.update": "",
	"watch.set":      "",
	"webhook.create": administers, "webhook.delete": administers, "webhook.update": administers,
	"workspace.agents.set": administers, "workspace.delete": ownsIt, "workspace.update": administers,
	"task.merge":      chatMerges,
	"worktree.remove": administers, "worktree.abandon": administers, "worktree.accept_loss": administers,
	"worktree.inspect": administers,
	"operation.cancel": cancelsOps, "operation.close": administers,
}

// TestEveryChangeTypeIsClassedForRuns: each registered change type is
// classed in runClasses; a run's token makes each it may (as the scenario
// of every change type first sends it, or by a fixture of its own below,
// on what the run itself made) and is refused each it may not.
func TestEveryChangeTypeIsClassedForRuns(t *testing.T) {
	t.Parallel()
	st := testdb.SQLite(t)
	registered := engine.ChangeTypes()
	for _, typ := range registered {
		if _, ok := runClasses[typ]; !ok {
			t.Errorf("%s is not classed for runs: say in runClasses whether a run may make it", typ)
		}
	}
	for typ := range runClasses {
		if !slices.Contains(registered, typ) {
			t.Errorf("%s is classed for runs but not registered", typ)
		}
	}
	p := missingScenario(t, st)
	own := ownRunFixtures(t, st)
	for _, typ := range registered {
		why, classed := runClasses[typ]
		said, sent := p.runSaid[typ]
		switch {
		case !classed:
		case !sent:
			t.Errorf("%s was never sent by the scenario", typ)
		case why != "" && said != strings.ReplaceAll(refusedFor[why], "%s", typ):
			t.Errorf("%s: a run may not (%s), yet its token was not refused for it: %q", typ, why, said)
		case why == "" && said != "" && own[typ] == "":
			t.Errorf("%s: a run may, yet its token was refused (%s) and no fixture of its own makes it", typ, said)
		case why == "" && own[typ] != "" && own[typ] != "ok":
			t.Errorf("%s: a run may, yet its own fixture says: %s", typ, own[typ])
		}
	}
}

// ownRunFixtures makes, through a run's token, the changes a run may make
// only on what it made itself (or on what was asked of its agent): by
// change type, "ok" or why it was refused.
func ownRunFixtures(t *testing.T, st store.Store) map[string]string {
	t.Helper()
	ctx := context.Background()
	e := engine.New(st, openSecrets{})
	ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram-classes@example.com",
		OwnerHandle: "aram", WorkspaceSlug: "classes", WorkspaceName: "Classes"})
	if err != nil {
		t.Fatal(err)
	}
	r := newRunAs(t, e, st, ws.ID, owner.ID)
	out := map[string]string{}
	ref := ""
	do := func(typ string, args M) string {
		t.Helper()
		res, said := r.do(typ, args, false)
		if said == "" {
			said = "ok"
			if res != nil {
				ref = res.Ref
			}
		}
		if out[typ] == "" || out[typ] == "ok" {
			out[typ] = said
		}
		return ref
	}
	asOwner := func(typ string, args M) string {
		t.Helper()
		raw, _ := json.Marshal(args)
		res, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: typ, Args: raw})
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		return res.Ref
	}
	upload := func(name string) string {
		t.Helper()
		f := core.File{ID: id.New(), WorkspaceID: ws.ID, Name: name, ContentType: "image/png", Size: 3, StorageKey: "k/" + name,
			State: core.FileReady, UploadedBy: r.agent, Width: 2, Height: 2, CreatedAt: e.Now()}
		if err := st.Write(ctx, ws.ID, func(tx store.Tx) error { return tx.Insert(ctx, f) }); err != nil {
			t.Fatal(err)
		}
		return f.ID
	}

	att := do("attachment.add", M{"task": "RUN-1", "file": upload("a.png")})
	do("attachment.remove", M{"id": att})
	do("attachment.restore", M{"id": att})
	cm := do("message.create", M{"task": "RUN-1", "body": "Drawn."})
	do("message.update", M{"id": cm, "body": "Drawn, twice."})
	do("message.delete", M{"id": cm})
	dec := do("decision.open", M{"task": "RUN-1", "question": "Which one?", "ask": "@aram", "options": []M{{"label": "A"}, {"label": "B"}}})
	do("decision.update", M{"id": dec, "details": "both are fine"})
	asOwner("decision.pick", M{"id": dec, "option": 1})
	do("decision.unclear", M{"id": dec, "note": "which A?"})
	do("decision.delete", M{"id": dec})
	do("decision.restore", M{"id": dec})
	moot := do("decision.open", M{"task": "RUN-1", "question": "Which sky?", "ask": "@aram", "options": []M{{"label": "Day"}, {"label": "Night"}}})
	do("decision.close", M{"id": moot, "note": "settled in the comments"})
	asked := asOwner("decision.open", M{"task": "RUN-1", "question": "Which boss?", "ask": "@runner", "options": []M{{"label": "Big"}, {"label": "Small"}}})
	do("decision.pick", M{"id": asked, "option": 1})
	goal := asOwner("epic.create", M{"project": "RUN", "name": "The boss"})
	asOwner("goal.agree", M{"epic": goal, "promises": []M{{"text": "The boss falls"}}})
	do("goal.check", M{"epic": goal})
	emoji := do("emoji.create", M{"name": "boss", "file": upload("boss.png")})
	do("emoji.delete", M{"id": emoji})
	do("emoji.restore", M{"id": emoji})
	do("task.take", M{"id": "RUN-1"})
	do("task.release", M{"id": "RUN-1"})
	view := do("view.create", M{"name": "Mine", "project": "RUN", "query": M{"assignee": []string{"me"}}})
	do("view.update", M{"id": view, "description": "my tasks"})
	do("view.delete", M{"id": view})
	// A run sets watching for its agent alone: naming anyone else is refused.
	do("watch.set", M{"type": "task", "subject": "RUN-1", "watching": true, "user": "@runner"})
	if _, said := r.do("watch.set", M{"type": "task", "subject": "RUN-1", "watching": true, "user": "@aram"}, false); !strings.HasPrefix(said, "forbidden") {
		out["watch.set"] = "a run set watching for someone else: " + cmp.Or(said, "ok")
	}
	return out
}
