// improve.*: what a person and an agent say of an improvement
// (core.Improvement): a person starts one, approves how it is measured,
// changes its limits and stops it; its agent proposes how to measure, and
// says what each try is. improve.go decides what happens next.

package engine

import (
	"cmp"
	"math"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// improveApprove is the change an improvement's decision asks to approve.
const improveApprove = "improve.approve"

func init() {
	register("improve.start", core.RoleMember, improveStart)
	register("improve.propose", core.RoleMember, improvePropose)
	register(improveApprove, core.RoleMember, improveApproved)
	proposals[improveApprove] = improveProposal
	register("improve.limits", core.RoleMember, improveLimits)
	register("improve.try", core.RoleMember, improveTry)
	register("improve.stop", core.RoleMember, improveStop)
}

// improveProposal is what holds of the decision that asks how an improvement
// is measured.
var improveProposal = proposal{
	with:     "improve.propose (quadit improve propose)",
	fixed:    conflictErr("this decision is on how an improvement is measured, as it was proposed: propose it again with what should change"),
	answered: (*cx).improveAnswered,
	gone:     (*cx).improveAskGone,
}

const (
	improveTextMost   = 500      // of what is measured, of one thing that must stay true, of an idea
	improveAlwaysMost = 20       // things that must stay true
	improveScriptMost = 64 << 10 // bytes of script
	improveUnitMost   = 20
)

type improveStartArgs struct {
	ID string `json:"id"`
	// Project is where; What is what to make better, in a person's words,
	// and Details anything to keep to.
	Project string `json:"project" quadit:"required,handler"`
	What    string `json:"what" quadit:"required"`
	Details string `json:"details"`
	// Agent is who works on it, in a run the run's own when left out, with Program, Model and Effort when they are not the
	// agent's own.
	Agent   string `json:"agent" quadit:"required,handler"`
	Program string `json:"program"`
	Model   string `json:"model"`
	Effort  string `json:"effort"`
}

// improveStart makes the task of a new improvement and gives it to its
// agent, who first works out how to measure.
func improveStart(c *cx, a improveStartArgs) error {
	person, err := c.improvesFor()
	if err != nil {
		return err
	}
	if a.Agent == "" && c.run != nil {
		a.Agent = c.run.AgentID
	}
	if a.Agent == "" {
		return invalid("agent", "say which agent works on it")
	}
	agent, err := c.memberRef("agent", a.Agent)
	if err != nil {
		return err
	}
	if agent.Kind != core.KindAgent {
		return invalid("agent", "an improvement is worked on by an agent; @%s is a person", agent.Handle)
	}
	project, err := c.project(a.Project)
	if err != nil {
		return err
	}
	var src core.ProjectSource
	if there, err := store.Find(c.ctx, c.tx, &src, store.Eq("project_id", project.ID), store.Null("retired_at")); err != nil {
		return err
	} else if !there || src.Mode != core.FolderWorktree {
		return &Error{Code: CodeConflict, Reason: "source_not_ready",
			Message: project.Key + " is not set up for agents to work in copies of its folder, which trying things out needs: set its folder so in the project's settings"}
	}
	iid, err := c.claimID("id", "improvement", a.ID)
	if err != nil {
		return err
	}
	if err := c.applyNested("task.create", map[string]any{"project": project.ID, "title": a.What, "description": a.Details, "assignee": agent.UserID,
		"program": a.Program, "model": a.Model, "effort": a.Effort}); err != nil {
		return err
	}
	var t core.Task
	if err := c.tx.Get(c.ctx, &t, store.Eq("id", c.subRef)); err != nil {
		return err
	}
	imp := core.Improvement{ID: iid, WorkspaceID: c.ws, TaskID: t.ID, PersonID: person, State: core.ImprovePreparing,
		Limits: core.ImproveLimits{Tries: core.ImproveTries, Minutes: core.ImproveMinutes}, CreatedAt: c.at}
	seq := c.tx.NextSeq()
	imp.UpdatedSeq = seq
	if err := c.tx.Insert(c.ctx, imp); err != nil {
		return err
	}
	if err := c.created(seq, "improvement", imp.ID, inTask(t), imp); err != nil {
		return err
	}
	c.key = t.Key
	return nil
}

// improvesFor is the person an improvement started here is for: the one who
// starts it, or whom the chat's run that does is for.
func (c *cx) improvesFor() (string, error) {
	switch {
	case c.run == nil && c.actor.Kind == core.KindPerson:
		return c.actor.UserID, nil
	case c.run == nil:
		return "", forbidden("an agent starts an improvement only in a run, for the person who asked it")
	}
	on, err := c.work(c.run.ThreadID)
	if err != nil {
		return "", err
	}
	if !on.IsChat() {
		return "", forbidden("improve.start is a chat's run to make: this run is a task's")
	}
	return c.run.AskedBy, nil
}

// limitArgs are limits as they are said: what is left out stays.
type limitArgs struct {
	// Endless has it go on until a person stops it.
	Endless Opt[bool] `json:"endless"`
	// Target is the number to reach; null for as good as it gets.
	Target  Opt[float64] `json:"target"`
	Tries   Opt[int]     `json:"tries"`
	Minutes Opt[int]     `json:"minutes"`
}

// on is l with what a says.
func (a limitArgs) on(l core.ImproveLimits) (core.ImproveLimits, error) {
	if a.Endless.Set {
		l.Endless = a.Endless.V
	}
	if a.Target.Set {
		l.Target = nil
		if !a.Target.Null {
			l.Target = &a.Target.V
		}
	}
	if a.Tries.Set {
		l.Tries = a.Tries.V
	}
	if a.Minutes.Set {
		l.Minutes = a.Minutes.V
	}
	switch {
	case l.Tries < 1 || l.Tries > core.ImproveTriesMost:
		return l, invalid("tries", "tries is from 1 to %d", core.ImproveTriesMost)
	case l.Minutes < 1 || l.Minutes > core.ImproveMinutesMost:
		return l, invalid("minutes", "minutes is from 1 to %d", core.ImproveMinutesMost)
	case l.Target != nil && (math.IsNaN(*l.Target) || math.IsInf(*l.Target, 0)):
		return l, invalid("target", "target is a number")
	}
	return l, nil
}

type improveProposeArgs struct {
	// Task is the improvement's, the run's when left out.
	Task   string `json:"task"`
	What   string `json:"what" quadit:"required"`
	Unit   string `json:"unit"`
	Better string `json:"better" quadit:"required"`
	Script string `json:"script" quadit:"required"`
	// Always is what must stay true whatever the number does.
	Always []string `json:"always"`
	// Limits are when it should end, as the person's words suggest.
	Limits limitArgs `json:"limits"`
	// Why says in a sentence why those limits.
	Why string `json:"why"`
}

// improvePropose is its agent's proposal of how to measure. Quadit measures
// the start with it once the run ends, and then asks the person.
func improvePropose(c *cx, a improveProposeArgs) error {
	imp, t, err := c.improvementOfRun(a.Task)
	if err != nil {
		return err
	}
	if imp.State != core.ImprovePreparing {
		return conflictErr("how %s is measured was settled already: only its person changes that", t.Key)
	}
	m := core.Measure{What: strings.TrimSpace(a.What), Unit: strings.TrimSpace(a.Unit), Better: core.Better(a.Better), Script: strings.ReplaceAll(a.Script, "\r\n", "\n")}
	switch {
	case m.What == "" || len(m.What) > improveTextMost:
		return invalid("what", "say what is measured in a few words, as a person would: at most %d characters", improveTextMost)
	case len(m.Unit) > improveUnitMost:
		return invalid("unit", "a unit is short: ms, MB, %%")
	case m.Better != core.LowerIsBetter && m.Better != core.HigherIsBetter:
		return oneOf("better", "way", a.Better, []string{string(core.LowerIsBetter), string(core.HigherIsBetter)})
	case strings.TrimSpace(m.Script) == "":
		return invalid("script", "the script is empty: it is what measures")
	case len(m.Script) > improveScriptMost:
		return invalid("script", "the script is more than %d KB: keep what it needs in the project and call it", improveScriptMost>>10)
	case len(a.Always) > improveAlwaysMost:
		return invalid("always", "at most %d things that must stay true", improveAlwaysMost)
	}
	if !strings.HasPrefix(m.Script, "#!") {
		m.Script = "#!/bin/sh\n" + m.Script
	}
	for _, s := range a.Always {
		if s = strings.TrimSpace(s); s == "" || len(s) > improveTextMost {
			return invalid("always", "each thing that must stay true is a short sentence")
		}
		m.Always = append(m.Always, s)
	}
	ask := core.ImproveAsk{Measure: m, Why: cutRunes(strings.TrimSpace(a.Why), improveTextMost)}
	if ask.Limits, err = a.Limits.on(imp.Limits); err != nil {
		return err
	}
	p := newPatch()
	p.put("asked", imp.Asked, &ask)
	return c.saveImprovement(&imp, t, p)
}

type improveApproveArgs struct {
	ID string `json:"id" quadit:"required"`
	// Decision is the question they saw, when it is to be that one: another
	// may have taken its place since.
	Decision string `json:"decision"`
	// Limits are the person's own, where they differ from those suggested.
	Limits limitArgs `json:"limits"`
}

// improveApproved is its person's word that it is measured as proposed, with
// the limits they set. It answers the decision that asks it.
func improveApproved(c *cx, a improveApproveArgs) error {
	imp, t, err := c.improvementToChange(a.ID)
	if err != nil {
		return err
	}
	if imp.State != core.ImproveAsked {
		return conflictErr("nothing of %s waits for approval now", t.Key)
	}
	if a.Decision != "" && a.Decision != imp.Asked.DecisionID {
		return conflictErr("how %s is measured was proposed anew since: look at the new proposal", t.Key)
	}
	ask := *imp.Asked
	if ask.Limits, err = a.Limits.on(ask.Limits); err != nil {
		return err
	}
	p := newPatch()
	p.put("asked", imp.Asked, &ask)
	if err := c.saveImprovement(&imp, t, p); err != nil {
		return err
	}
	if err := c.applyNested("decision.pick", map[string]any{"id": ask.DecisionID, "outcome": "approved"}); err != nil {
		return err
	}
	c.ref, c.key = imp.ID, t.Key
	return nil
}

// improveAnswered takes a person's answer to how an improvement is measured:
// agreed, its tries begin, by themselves; sent back, its agent hears why.
func (c *cx) improveAnswered(d core.Decision, _ Work, _ decisionPickArgs, agreed bool) (bool, error) {
	imp, t, err := c.improvementAsking(d)
	if err != nil {
		return false, err
	}
	if imp == nil {
		return false, conflictErr("this improvement was changed since: answer what is asked last")
	}
	if c.actor.Kind != core.KindPerson {
		return false, forbidden("how an improvement is measured is a person's to approve")
	}
	p := newPatch()
	p.put("asked", imp.Asked, (*core.ImproveAsk)(nil))
	if !agreed {
		p.put("state", imp.State, core.ImprovePreparing)
		return false, c.aside(func() error { return c.saveImprovement(imp, t, p) })
	}
	p.put("state", imp.State, core.ImproveRunning)
	p.put("measure", imp.Measure, &imp.Asked.Measure)
	p.put("limits", imp.Limits, imp.Asked.Limits)
	p.put("started_at", imp.StartedAt, c.at)
	return true, c.aside(func() error {
		if err := c.saveImprovement(imp, t, p); err != nil {
			return err
		}
		if err := c.startedTask(t); err != nil {
			return err
		}
		return c.improveOn(*imp, t)
	})
}

// improveAskGone: with its question closed or deleted nothing is measured
// until its agent proposes again.
func (c *cx) improveAskGone(d core.Decision) error {
	imp, t, err := c.improvementAsking(d)
	if err != nil || imp == nil {
		return err
	}
	p := newPatch()
	p.put("asked", imp.Asked, (*core.ImproveAsk)(nil))
	p.put("state", imp.State, core.ImprovePreparing)
	return c.aside(func() error { return c.saveImprovement(imp, t, p) })
}

// improvementAsking is the improvement decision d asks about, nil when it
// asks no more.
func (c *cx) improvementAsking(d core.Decision) (*core.Improvement, core.Task, error) {
	var t core.Task
	if there, err := store.Find(c.ctx, c.tx, &t, store.Eq("thread_id", d.ThreadID)); err != nil || !there {
		return nil, t, err
	}
	imp, there, err := c.reads().improvementOn(t.ID)
	if err != nil || !there || imp.State != core.ImproveAsked || imp.Asked == nil || imp.Asked.DecisionID != d.ID {
		return nil, t, err
	}
	return &imp, t, nil
}

type improveLimitsArgs struct {
	ID     string    `json:"id" quadit:"required"`
	Limits limitArgs `json:"limits" quadit:"required"`
}

// improveLimits sets when an improvement ends, before it starts or while it
// runs. One that is past them now ends with the try under way.
func improveLimits(c *cx, a improveLimitsArgs) error {
	imp, t, err := c.improvementToChange(a.ID)
	if err != nil {
		return err
	}
	p := newPatch()
	switch imp.State {
	case core.ImproveAsked:
		ask := *imp.Asked
		if ask.Limits, err = a.Limits.on(ask.Limits); err != nil {
			return err
		}
		p.put("asked", imp.Asked, &ask)
	case core.ImproveRunning:
		l, err := a.Limits.on(imp.Limits)
		if err != nil {
			return err
		}
		p.put("limits", imp.Limits, l)
	default:
		return conflictErr("%s has no limits to change now", t.Key)
	}
	if err := c.saveImprovement(&imp, t, p); err != nil {
		return err
	}
	return c.aside(func() error { return c.improveOn(imp, t) })
}

type improveTryArgs struct {
	// Task is the improvement's, the run's when left out.
	Task string `json:"task"`
	// Idea is what is tried and why it may help; Learned what the try before
	// showed.
	Idea    string `json:"idea" quadit:"required"`
	Learned string `json:"learned"`
}

// improveTry is its agent saying what the try under way is, and what it
// learned from the one before.
func improveTry(c *cx, a improveTryArgs) error {
	imp, t, err := c.improvementOfRun(a.Task)
	if err != nil {
		return err
	}
	tries, err := c.reads().triesOf(imp.ID)
	if err != nil {
		return err
	}
	under := core.TryUnderWay(tries)
	if under == nil || under.State != core.TryChanging {
		return conflictErr("no try of %s is under way", t.Key)
	}
	now := *under
	p := newPatch()
	p.put("idea", now.Idea, cutRunes(strings.TrimSpace(a.Idea), improveTextMost))
	if said := strings.TrimSpace(a.Learned); said != "" && len(tries) > 1 {
		before, q := tries[len(tries)-2], newPatch()
		q.put("lesson", before.Lesson, cutRunes(said, improveTextMost))
		if err := c.saveTry(&before, t, q); err != nil {
			return err
		}
	}
	if err := c.saveTry(&now, t, p); err != nil {
		return err
	}
	c.key = t.Key
	return nil
}

// improveStop is a person's stop: the try under way is given up, a
// measurement under way ends first, and what was gained so far stays.
func improveStop(c *cx, a idArgs) error {
	imp, t, err := c.improvementToChange(a.ID)
	if err != nil {
		return err
	}
	c.ref, c.key = imp.ID, t.Key
	if imp.State == core.ImproveEnded || imp.State == core.ImproveFinishing {
		return nil
	}
	if imp.State == core.ImproveRunning {
		return c.aside(func() error { return c.endFor(imp, t, core.ImproveByPerson) })
	}
	if err := c.dropImprovement(t); err != nil {
		return err
	}
	return c.aside(func() error { return c.moveTask(t, core.CatCanceled) })
}

// improvementToChange is an improvement a person names, by its id or its
// task's key, for a change to it.
func (c *cx) improvementToChange(ref string) (core.Improvement, core.Task, error) {
	var imp core.Improvement
	var t core.Task
	if c.actor.Kind != core.KindPerson || c.run != nil {
		return imp, t, forbidden("only a person changes, approves or stops an improvement: say in your reply what you would change")
	}
	var err error
	if looksLikeID(ref) {
		if there, err := store.Find(c.ctx, c.tx, &imp, store.Eq("id", ref)); err != nil {
			return imp, t, err
		} else if there {
			ref = imp.TaskID
		}
	}
	if t, err = c.task("id", ref); err != nil {
		return imp, t, err
	}
	if err := c.mayWriteIn(t.ProjectID); err != nil {
		return imp, t, err
	}
	imp, there, err := c.reads().improvementOn(t.ID)
	if err == nil && !there {
		err = conflictErr("%s is not an improvement", t.Key)
	}
	return imp, t, err
}

// improvementOfRun is the improvement the run of its agent works on, named
// by its task or by the run itself.
func (c *cx) improvementOfRun(ref string) (core.Improvement, core.Task, error) {
	var imp core.Improvement
	var t core.Task
	notIts := forbidden("%s is said by the agent that works on an improvement, in its run", c.change.Type)
	if c.run == nil {
		return imp, t, notIts
	}
	on, err := c.work(c.run.ThreadID)
	if err != nil {
		return imp, t, err
	}
	if on.Task == nil {
		return imp, t, notIts
	}
	if t, err = c.task("task", cmp.Or(ref, on.ID)); err != nil {
		return imp, t, err
	}
	if c.run.AgentID != t.AssigneeID {
		return imp, t, notIts
	}
	if t.ID != on.ID {
		return imp, t, forbidden("this run is on %s, not on %s", on.Key, t.Key)
	}
	imp, there, err := c.reads().improvementOn(t.ID)
	if err == nil && !there {
		err = notIts
	}
	return imp, t, err
}
