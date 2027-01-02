// How far a goal is (GoalOf), and its last check: once everything made for
// it is merged, Quadit has an agent check each promise again on the whole
// (CheckGoals), on a task of its own, which the chat the goal was agreed in
// hears of. A promise that broke goes back to that chat, and once its fix
// is merged the goal is checked again.

package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// PromiseStanding is how far one promise of a goal is, by the tasks that
// are to keep it.
type PromiseStanding struct {
	core.GoalPromise
	State string `json:"state"` // one of core.PromiseStates
	// Tasks are the ids of the tasks that are to keep it, canceled ones
	// left out, oldest first.
	Tasks  []string            `json:"tasks,omitempty"`
	Result *core.PromiseResult `json:"result,omitempty"` // what the last check found, while it stands
	// Last is what the last check found, though work for it began or was
	// merged since.
	Last *core.PromiseResult `json:"last,omitempty"`
}

// FoundStates are the states a check's verdicts put a promise in.
var FoundStates = map[string]string{core.PromisePass: core.PromiseProven, core.PromiseFail: core.PromiseBroken, core.PromiseUnchecked: core.PromiseNotChecked}

// GoalStanding is how far an epic's goal is.
type GoalStanding struct {
	Promises []PromiseStanding `json:"promises"`
	// Checking: the check of the whole goal is under way, on task CheckTask.
	Checking  bool   `json:"checking,omitempty"`
	CheckTask string `json:"check_task,omitempty"`
	// Due: everything is merged, and what was not checked since is to be.
	Due bool `json:"due,omitempty"`
	// in are the ids of the tasks whose work is merged.
	in []string
}

// GoalOf says how far the goal of epic e is; nil for an epic without one.
// Its promises are those agreed, or, before that, those asked.
func GoalOf(ctx context.Context, db store.DB, e core.Epic, now int64) (*GoalStanding, error) {
	return runReads{ctx: ctx, db: db, at: now}.goalOf(e)
}

func (r runReads) goalOf(e core.Epic) (*GoalStanding, error) {
	g := e.Goal
	if g == nil {
		return nil, nil
	}
	list := g.Promises
	if g.Holds() && g.Asked != nil {
		list = g.Asked.Promises
	}
	var tasks []core.Task
	if err := r.db.List(r.ctx, &tasks, store.Q{Where: []store.Cond{store.Eq("epic_id", e.ID), store.Live}, Order: "created_at,id"}); err != nil {
		return nil, err
	}
	steps, err := r.goalSteps(tasks)
	if err != nil {
		return nil, err
	}
	out := &GoalStanding{}
	check := g.Check
	allDone := true
	for _, t := range tasks {
		switch {
		case check != nil && t.ID == check.TaskID:
			// Its status says it: closed, it is over, though its run may still end.
			st := core.Status{}
			if err := r.db.Get(r.ctx, &st, store.Eq("id", t.StatusID)); err != nil {
				return nil, err
			}
			out.CheckTask, out.Checking = t.ID, core.OpenCategory(st.Category)
		case steps[t.ID] == core.PromiseToCheck:
			out.in = append(out.in, t.ID)
		case steps[t.ID] != "":
			allDone = false
		}
	}
	due := false
	for _, p := range list {
		ps := PromiseStanding{GoalPromise: p, State: core.PromiseNotStarted}
		since := false // whether work for it was merged since the last check began
		for _, t := range tasks {
			if !slices.Contains(t.Promises, p.N) || steps[t.ID] == "" || check != nil && t.ID == check.TaskID {
				continue
			}
			ps.Tasks = append(ps.Tasks, t.ID)
			ps.State = furthest(ps.State, steps[t.ID], len(ps.Tasks) == 1)
			since = since || check != nil && (t.CompletedAt > check.At || !slices.Contains(check.Tasks, t.ID))
		}
		if check != nil && !out.Checking {
			if i := slices.IndexFunc(check.Results, func(res core.PromiseResult) bool { return res.N == p.N }); i >= 0 {
				ps.Last = &check.Results[i]
			}
			switch {
			case since || ps.State != core.PromiseToCheck:
			case ps.Last != nil:
				ps.Result, ps.State = ps.Last, FoundStates[ps.Last.Verdict]
			case check.Round != 0: // the check ended without a word on it
				ps.State = core.PromiseNotChecked
			}
		}
		switch ps.State {
		case core.PromiseToCheck:
			due = true
		case core.PromiseProven, core.PromiseNotChecked:
		default:
			allDone = false
		}
		out.Promises = append(out.Promises, ps)
	}
	out.Due = due && allDone && !out.Checking && !g.Holds() && g.Asked == nil && (check == nil || !check.Broken() || check.Round < core.GoalRounds)
	return out, nil
}

// goalStep is the order in which the state of one of a promise's tasks
// speaks for the promise: what needs a look first.
var goalStep = []string{core.PromiseBeingFixed, core.PromiseInReview, core.PromiseBuilding, core.PromiseNotStarted, core.PromiseToCheck}

// furthest is the state of a promise at was, with one more task of it at
// step: a promise some work of which is merged and the rest not begun is
// being built.
func furthest(was, step string, first bool) string {
	if first || was == step {
		return step
	}
	if slices.Contains([]string{was, step}, core.PromiseToCheck) && slices.Contains([]string{was, step}, core.PromiseNotStarted) {
		return core.PromiseBuilding
	}
	if slices.Index(goalStep, step) < slices.Index(goalStep, was) {
		return step
	}
	return was
}

// goalSteps says of each task how far its work is, as a promise's state:
// to_check once it is closed and its work merged; "" for one canceled.
func (r runReads) goalSteps(tasks []core.Task) (map[string]string, error) {
	out := map[string]string{}
	var statusIDs, ids []string
	for _, t := range tasks {
		statusIDs, ids = append(statusIDs, t.StatusID), append(ids, t.ID)
	}
	statuses, err := store.ListIn[core.Status](r.ctx, r.db, "id", statusIDs)
	if err != nil {
		return nil, err
	}
	category := map[string]string{}
	for _, s := range statuses {
		category[s.ID] = s.Category
	}
	var closed []core.Task
	for _, t := range tasks {
		if category[t.StatusID] == core.CatDone {
			closed = append(closed, t)
		}
	}
	unmerged, err := r.notMerged(closed)
	if err != nil {
		return nil, err
	}
	reviews, err := store.ListIn[core.Review](r.ctx, r.db, "task_id", ids)
	if err != nil {
		return nil, err
	}
	last := map[string]core.Review{}
	for _, rv := range reviews {
		if was, there := last[rv.TaskID]; !there || cmp.Or(cmp.Compare(rv.CreatedAt, was.CreatedAt), cmp.Compare(rv.ID, was.ID)) > 0 {
			last[rv.TaskID] = rv
		}
	}
	for _, t := range tasks {
		cat := category[t.StatusID]
		_, held := unmerged[t.ID]
		switch rv := last[t.ID]; {
		case cat == core.CatCanceled:
		case cat == core.CatDone && !held:
			out[t.ID] = core.PromiseToCheck
		case rv.State == core.ReviewAsked:
			out[t.ID] = core.PromiseInReview
		case rv.State == core.ReviewNeedsFix:
			out[t.ID] = core.PromiseBeingFixed
		case cat == core.CatDone || cat == core.CatStarted:
			out[t.ID] = core.PromiseBuilding
		default:
			out[t.ID] = core.PromiseNotStarted
		}
	}
	return out, nil
}

// restingEpics are the states of an epic whose goal is not checked by itself.
var restingEpics = []string{core.EpicDone, core.EpicCanceled, core.EpicPaused}

// CheckGoals starts the check of every goal, in every workspace, whose
// work is all merged. Every server's clock calls it: whether one is due
// and its start are one write, so each is checked once.
func (e *Engine) CheckGoals(ctx context.Context) error {
	var wss []core.Workspace
	if err := e.st.List(ctx, &wss, store.Where(store.Live)); err != nil {
		return err
	}
	var failed []error
	for _, ws := range wss {
		db := e.st.In(ws.ID)
		var epics []core.Epic
		if err := db.List(ctx, &epics, store.Q{Where: []store.Cond{store.NotNull("goal"), store.Live,
			store.NotIn("state", restingEpics)}, Order: "id"}); err != nil {
			failed = append(failed, err)
			continue
		}
		for _, ep := range epics {
			st, err := GoalOf(ctx, db, ep, e.now().UnixMilli())
			if err == nil && st != nil && st.Due {
				err = e.runWrite(ctx, ws.ID, "goal.check", func(c *cx) error { return c.checkDue(ep.ID) })
			}
			if err != nil {
				failed = append(failed, fmt.Errorf("the goal of epic %s of %s: %w", ep.ID, ws.Slug, err))
			}
		}
	}
	return errors.Join(failed...)
}

// checkDue starts the check of epic eid's goal, if it is still due, for
// the person who agreed to it, while they may work there.
func (c *cx) checkDue(eid string) error {
	var e core.Epic
	if there, err := store.Find(c.ctx, c.tx, &e, store.Eq("id", eid), store.Live, store.NotIn("state", restingEpics)); err != nil || !there {
		return err
	}
	st, err := c.reads().goalOf(e)
	if err != nil || st == nil || !st.Due {
		return err
	}
	if there, err := store.Find(c.ctx, c.tx, &core.Project{}, store.Eq("id", e.ProjectID), store.Live, store.Null("archived_at")); err != nil || !there {
		return err
	}
	if may, err := c.writesIn(e.Goal.AgreedBy, e.ProjectID); err != nil || !may {
		return err
	}
	if err := c.as(e.Goal.AgreedBy); err != nil {
		return err
	}
	// The work is for them, as if they gave it.
	c.asker, c.asksFor = e.Goal.AgreedBy, e.Goal.AgreedBy
	// The check goes on with the work it checks.
	if c.root, err = c.reads().rootOfEpic(e.ID); err != nil {
		return err
	}
	_, err = c.checkGoal(e, st.in)
	return err
}

// checkGoal makes the task that checks goal of e, by the actor, for an
// agent as reviews choose one, and gives it to the goal's chat to hear of;
// false when no agent can check now. The work of the tasks in is merged: it
// is what the check sees.
func (c *cx) checkGoal(e core.Epic, in []string) (bool, error) {
	var pr core.Project
	if err := c.tx.Get(c.ctx, &pr, store.Eq("id", e.ProjectID)); err != nil {
		return false, err
	}
	var last []core.Task
	if err := c.tx.List(c.ctx, &last, store.Q{Where: []store.Cond{store.Eq("epic_id", e.ID), store.NotNull("completed_at"), store.Live}, Order: "-completed_at,id", Limit: 1}); err != nil {
		return false, err
	}
	builder, built := "", ""
	if len(last) > 0 {
		builder, built = last[0].AssigneeID, last[0].Program
	}
	agent, err := c.e.reviewerFor(c.reads(), pr, builder, built)
	if err != nil || agent == "" {
		return false, err
	}
	g := *e.Goal
	branch, err := c.goalBranch(in)
	if err != nil {
		return false, err
	}
	about := "Check each promise of this goal again, on everything merged for it:\n\n" + quoted(goalText(g.Promises, ""))
	if err := c.applyNested("task.create", map[string]any{"project": pr.ID, "title": quoted("Check the goal “" + e.Name + "”"), "epic": e.ID,
		"assignee": agent, "description": about, "merge_into": branch}); err != nil {
		return false, err
	}
	var t core.Task
	if err := c.tx.Get(c.ctx, &t, store.Eq("id", c.subRef)); err != nil {
		return false, err
	}
	check := core.GoalCheck{TaskID: t.ID, Round: 1, At: c.at, Promises: g.Promises, Tasks: in}
	if g.Check != nil && g.Check.Broken() {
		check.Round = g.Check.Round + 1
	}
	g.Check = &check
	return true, c.aside(func() error {
		if err := c.saveGoal(e, &g); err != nil {
			return err
		}
		return c.chatOfCheck(e, t)
	})
}

// goalBranch is the branch a goal is checked on: the one all the work of the
// tasks in was merged into, "" for the project's.
func (c *cx) goalBranch(in []string) (string, error) {
	merged, err := store.ListIn[core.Worktree](c.ctx, c.tx, "task_id", in, store.Eq("end_state", core.TreeMerged))
	if err != nil || len(merged) == 0 {
		return "", err
	}
	branch := merged[0].Base
	if slices.ContainsFunc(merged, func(w core.Worktree) bool { return w.Base != branch }) {
		return "", nil // what was merged apart is in the project's branch by now, or is not all there
	}
	return branch, nil
}

// quoted is a person's or an agent's text as Quadit repeats it: whoever it
// names is not called on again.
func quoted(text string) string { return strings.ReplaceAll(text, "@", "@\u2060") }

// chatOfCheck has the chat e's goal was agreed in, or its project's, hear
// how task t, its check, turns out, as of a task it handed off.
func (c *cx) chatOfCheck(e core.Epic, t core.Task) error {
	var ch core.Chat
	there := false
	var err error
	if e.Goal.ThreadID != "" {
		there, err = store.Find(c.ctx, c.tx, &ch, store.Eq("thread_id", e.Goal.ThreadID))
	}
	if err == nil && !there {
		ch, there, err = MainChat(c.ctx, c.tx, e.ProjectID, "")
	}
	if err != nil || !there || ch.AgentID == "" {
		return err
	}
	if has, err := store.Find(c.ctx, c.tx, &core.Handoff{}, store.Eq("thread_id", ch.ThreadID), store.Eq("task_id", t.ID)); err != nil || has {
		return err // the chat's own run asked for it
	}
	h := core.Handoff{ID: id.New(), WorkspaceID: c.ws, ThreadID: ch.ThreadID, TaskID: t.ID, AskedBy: e.Goal.AgreedBy, How: core.HandoffCreated, CreatedAt: c.at}
	if err := ClaimID(c.ctx, c.tx, c.ws, "handoff", h.ID); err != nil {
		return err
	}
	h.UpdatedSeq = c.tx.NextSeq()
	if err := c.tx.Insert(c.ctx, h); err != nil {
		return err
	}
	key := ch.Key()
	return c.emit(event{seq: h.UpdatedSeq, typ: "handoff.created", entity: "handoff", entityID: h.ID, place: inChat(ch), data: core.EventData{Row: h, Key: &key, OtherKey: t.Key}})
}

// checkedBy is the epic whose goal task t checks, nil for any other task.
func (c *cx) checkedBy(t core.Task) (*core.Epic, error) {
	if t.EpicID == "" {
		return nil, nil
	}
	var e core.Epic
	there, err := store.Find(c.ctx, c.tx, &e, store.Eq("id", t.EpicID), store.Live)
	if err != nil || !there || e.Goal == nil || e.Goal.Check == nil || e.Goal.Check.TaskID != t.ID {
		return nil, err
	}
	return &e, nil
}

type goalCheckArgs struct {
	Epic string `json:"epic" quadit:"required"`
}

// goalCheckAsked checks a goal now, whatever is still open: what a person,
// or a chat's agent for them, asks for.
func goalCheckAsked(c *cx, a goalCheckArgs) error {
	e, err := c.readableEpic("epic", a.Epic)
	if err != nil {
		return err
	}
	if err := c.mayWriteIn(e.ProjectID); err != nil {
		return err
	}
	if person, _, _ := c.asking(); person == "" {
		return forbidden("a goal is checked for a person: an agent asks for it in a run")
	}
	st, err := c.reads().goalOf(e)
	if err != nil {
		return err
	}
	switch {
	case st == nil || e.Goal.Holds():
		return conflictErr("“%s” has no goal that was agreed, so there is nothing to check", e.Name)
	case st.Checking:
		return conflictErr("“%s” is being checked already", e.Name)
	}
	started, err := c.checkGoal(e, st.in)
	if err == nil && !started {
		return conflictErr("no agent can check it now")
	}
	c.ref = e.ID
	return err
}

type goalResultArgs struct {
	Promise int    `json:"promise" quadit:"required"`
	Verdict string `json:"verdict" quadit:"required"`
	Note    string `json:"note"`
	// Attachments are the files that show it, as a message's.
	Attachments []attachArgs `json:"attachments"`
}

// foundWords open the comment that says what a check found of a promise.
var foundWords = map[string]string{core.PromisePass: "holds", core.PromiseFail: "is broken", core.PromiseUnchecked: "could not be checked"}

// goalResult says what a check found of one promise, with a comment on the
// check's task that shows it; said again, the last word counts.
func goalResult(c *cx, a goalResultArgs) error {
	only := forbidden("what a check of a goal found is said by the run that checks it")
	if c.run == nil {
		return only
	}
	t, err := c.work(c.run.ThreadID)
	if err != nil {
		return err
	}
	if t.IsChat() {
		return only
	}
	e, err := c.checkedBy(*t.Task)
	if err != nil {
		return err
	}
	if e == nil || c.actor.UserID != t.AssigneeID {
		return only
	}
	if open, err := c.isOpen(*t.Task); err != nil {
		return err
	} else if !open {
		return conflictErr("this check is over: its task is closed")
	}
	g := *e.Goal
	i := slices.IndexFunc(g.Promises, func(p core.GoalPromise) bool { return p.N == a.Promise })
	if i < 0 {
		return invalid("promise", "“%s” has no promise P%d", e.Name, a.Promise)
	}
	if !slices.Contains(g.Check.Promises, g.Promises[i]) {
		return conflictErr("P%d was changed since this check began: leave it out, it is checked again after this one", a.Promise)
	}
	if !slices.Contains(core.PromiseVerdicts, a.Verdict) {
		return oneOf("verdict", "verdict", a.Verdict, core.PromiseVerdicts)
	}
	note := strings.TrimSpace(a.Note)
	if note == "" && a.Verdict != core.PromisePass {
		return invalid("note", "say what is wrong with it, or why it could not be checked")
	}
	body := fmt.Sprintf("**P%d %s:** %s", a.Promise, foundWords[a.Verdict], quoted(g.Promises[i].Text))
	if note != "" {
		body += "\n\n" + note
	}
	if err := c.applyNested("message.create", map[string]any{"task": t.Key, "body": body, "attachments": a.Attachments}); err != nil {
		return err
	}
	check := *g.Check
	check.Results = slices.DeleteFunc(slices.Clone(check.Results), func(r core.PromiseResult) bool { return r.N == a.Promise })
	check.Results = append(check.Results, core.PromiseResult{N: a.Promise, Verdict: a.Verdict, Note: note, MessageID: c.subRef})
	slices.SortFunc(check.Results, func(x, y core.PromiseResult) int { return x.N - y.N })
	g.Check = &check
	c.key = t.Key
	return c.saveGoal(*e, &g)
}
