// goal.*: what an epic must deliver. An agent proposes a list of promises
// in a chat (goal.propose), and its person agrees to it, or asks for
// changes, on the decision that puts it to them (goalAnswered). A person
// writes or changes one themselves with goal.agree.

package engine

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// goalAgree is the change a proposed goal's decision asks to approve.
const goalAgree = "goal.agree"

func init() {
	register("goal.propose", core.RoleMember, goalPropose)
	register(goalAgree, core.RoleMember, goalAgreed)
	register("goal.check", core.RoleMember, goalCheckAsked)
	register("goal.result", core.RoleMember, goalResult)
}

// errGoalAsk is why the decision on a goal is not edited or found unclear:
// it covers the list it was asked with.
var errGoalAsk = conflictErr("this decision is on a goal, as it was proposed: propose the goal again with what should change")

type promiseArgs struct {
	// N keeps the promise the number it has; left out, one with the same
	// words keeps its own, and any other gets the next free one.
	N     int    `json:"n"`
	Text  string `json:"text"`
	Proof string `json:"proof"`
}

type goalProposeArgs struct {
	// Epic is the goal's epic, by its name or id; a name no epic of the
	// project has makes one.
	Epic string `json:"epic" quadit:"required,handler"`
	// Project is the epic's, the chat's when left out.
	Project  string        `json:"project"`
	Promises []promiseArgs `json:"promises" quadit:"required"`
	LeftOut  string        `json:"left_out"`
	// Chat is where the person is asked: in a chat's run, that chat.
	Chat string `json:"chat"`
	// Ask is who is asked: in a run, the person it is for.
	Ask string `json:"ask"`
	// Review is whether every change made for the goal is reviewed before
	// it merges, yes or no, when the person said so: the decision starts
	// from it.
	Review string `json:"review"`
}

// goalPropose puts a goal's list to the chat's person, on a decision that
// covers exactly that list. An earlier list still asked is no longer.
func goalPropose(c *cx, a goalProposeArgs) error {
	if c.run != nil {
		in, err := c.work(c.run.ThreadID)
		if err != nil {
			return err
		}
		if !in.IsChat() {
			return forbidden("goal.propose is a chat's run to make: this run is a task's")
		}
		a.Chat = cmp.Or(a.Chat, in.Key)
	}
	if a.Chat == "" {
		return invalid("chat", "a goal is proposed in an agent chat: say which, or write it yourself with goal.agree")
	}
	chat, err := c.chat("chat", a.Chat)
	if err != nil {
		return err
	}
	e, err := c.goalEpic(cmp.Or(a.Project, chat.ProjectID), a.Epic)
	if err != nil {
		return err
	}
	if err := c.mayWriteIn(e.ProjectID); err != nil {
		return err
	}
	if chat.ProjectID != "" && chat.ProjectID != e.ProjectID {
		return invalid("chat", "a goal is proposed in the agent chat of its own project, or in a person's own")
	}
	g := core.Goal{}
	if e.Goal != nil {
		g = *e.Goal
	}
	if a.Review != "" && a.Review != core.ReviewYes && a.Review != core.ReviewNo {
		return oneOf("review", "review", a.Review, []string{core.ReviewYes, core.ReviewNo})
	}
	list, err := promiseList(g.Known(), a.Promises)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return invalid("promises", "a goal needs at least one promise: what it must deliver")
	}
	leftOut := strings.TrimSpace(a.LeftOut)
	if g.AgreedAt != 0 && slices.Equal(list, g.Promises) && leftOut == g.LeftOut {
		return conflictErr("this is the goal as it was agreed: nothing to ask")
	}
	if err := c.closeGoalAsk(g.Asked); err != nil {
		return err
	}
	question := "Approve the goal “" + e.Name + "”?"
	if g.AgreedAt != 0 {
		question = "Approve the changed goal “" + e.Name + "”?"
	}
	c.proposing = true
	err = c.applyNested("decision.open", map[string]any{"chat": chat.Key(), "kind": core.DecisionApproval, "question": question, "ask": a.Ask,
		"details": goalText(list, leftOut), "action": goalAgree, "args": map[string]any{"epic": e.ID, "promises": list, "left_out": leftOut}})
	c.proposing = false
	if err != nil {
		return err
	}
	asked := c.subRef
	var d core.Decision
	if err := c.tx.Get(c.ctx, &d, store.Eq("id", asked)); err != nil {
		return err
	}
	if d.AskedID != "" {
		may, err := c.writesIn(d.AskedID, e.ProjectID)
		if err != nil {
			return err
		}
		if !may {
			return invalid("ask", "whoever is asked to approve a goal must be able to write in its project")
		}
	}
	g.Asked = &core.GoalAsk{Promises: list, LeftOut: leftOut, DecisionID: asked, Review: a.Review}
	if err := c.saveGoal(e, &g); err != nil {
		return err
	}
	// What only an earlier list named is gone, and its number free.
	return c.dropPromises(e, g.Known())
}

// goalEpic is the epic a goal is proposed for: by id, or by name in the
// project projectRef, made when it has none of that name.
func (c *cx) goalEpic(projectRef, ref string) (core.Epic, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return core.Epic{}, invalid("epic", "say which epic, by its name: one is made when there is none")
	}
	if looksLikeID(ref) {
		e, err := loadLive[core.Epic](c, "epic", "epic", ref)
		if err == nil && !c.system && !c.scope.MayRead(e.ProjectID) {
			return e, notFound("epic", ref)
		}
		return e, err
	}
	project, err := c.project(projectRef)
	if err != nil {
		return core.Epic{}, err
	}
	e, err := c.epic(project, "epic", ref)
	if !isRefusal(err) {
		return e, err
	}
	if err := c.applyNested("epic.create", map[string]any{"project": project.ID, "name": ref}); err != nil {
		return e, err
	}
	return e, c.tx.Get(c.ctx, &e, store.Eq("id", c.subRef))
}

// promiseList is a goal's list as given, each promise with its number:
// known are the promises the goal names already.
func promiseList(known []core.GoalPromise, given []promiseArgs) ([]core.GoalPromise, error) {
	if len(given) > core.PromisesMost {
		return nil, invalid("promises", "a goal has at most %d promises: more is more than one goal", core.PromisesMost)
	}
	next, taken := 1, map[int]bool{}
	for _, p := range known {
		next = max(next, p.N+1)
	}
	out := make([]core.GoalPromise, len(given))
	for i, p := range given {
		q := core.GoalPromise{N: p.N, Text: strings.TrimSpace(p.Text), Proof: strings.TrimSpace(p.Proof)}
		if q.Text == "" {
			return nil, invalid("promises", "promise %d says nothing", i+1)
		}
		if len(q.Text) > core.PromiseTextMost || len(q.Proof) > core.PromiseTextMost {
			return nil, invalid("promises", "promise %d is too long: say it in a sentence, %d characters at most", i+1, core.PromiseTextMost)
		}
		same := func(k core.GoalPromise) bool { return k.Text == q.Text }
		if q.N != 0 {
			same = func(k core.GoalPromise) bool { return k.N == q.N }
		}
		at := slices.IndexFunc(known, same)
		if q.N != 0 && at < 0 {
			return nil, invalid("promises", "there is no promise P%d to keep: leave its number out", q.N)
		}
		if at >= 0 {
			q.N = known[at].N
		}
		if taken[q.N] {
			return nil, invalid("promises", "promise P%d is given twice", q.N)
		}
		out[i] = q
		if q.N != 0 {
			taken[q.N] = true
		}
	}
	for i := range out {
		if out[i].N == 0 {
			out[i].N, next = next, next+1
		}
	}
	return out, nil
}

// goalText is a goal's list in words, for whoever reads the decision
// without its card.
func goalText(list []core.GoalPromise, leftOut string) string {
	var b strings.Builder
	for _, p := range list {
		fmt.Fprintf(&b, "- P%d: %s", p.N, p.Text)
		if p.Proof != "" {
			b.WriteString(" (" + p.Proof + ")")
		}
		b.WriteString("\n")
	}
	if leftOut != "" {
		b.WriteString("\nLeft out: " + leftOut + "\n")
	}
	return strings.TrimSpace(b.String())
}

// closeGoalAsk closes the decision a list is still asked with, or was sent
// back on: another list takes its place.
func (c *cx) closeGoalAsk(ask *core.GoalAsk) error {
	if ask == nil {
		return nil
	}
	var d core.Decision
	there, err := store.Find(c.ctx, c.tx, &d, store.Eq("id", ask.DecisionID), store.Live)
	if err != nil || !there || d.State != core.StateOpen && d.State != core.StateSentBack {
		return err
	}
	t, err := c.work(d.ThreadID)
	if err != nil {
		return err
	}
	if err := c.loadOptions(&d); err != nil {
		return err
	}
	return c.asReview(func() error { return c.closeQuestion(&d, t, "") })
}

// saveGoal writes epic e's goal, nil for none.
func (c *cx) saveGoal(e core.Epic, g *core.Goal) error {
	p := newPatch()
	p.put("goal", e.Goal, g)
	p.set["updated_at"] = c.at
	if g != nil && g.AgreedAt != 0 && e.State == core.EpicPlanned {
		p.put("state", e.State, core.EpicActive)
	}
	return c.save(p, target{table: "epics", entity: "epic", id: e.ID, place: inEpic(e)})
}

// goalAnswered takes a person's answer to the decision d on a goal: agreed,
// its list holds from now on; else it was sent back. A decision on a list
// that is no longer the one asked answers nothing.
func (c *cx) goalAnswered(d core.Decision, chat Work, a decisionPickArgs, agreed bool) error {
	e, err := c.goalOf(d)
	if err != nil {
		return err
	}
	if e == nil || e.Goal.Asked.SentBack {
		return conflictErr("this goal was changed since: answer the list proposed last")
	}
	if err := c.mayWriteIn(e.ProjectID); err != nil {
		return err
	}
	if a.Review != "" && (!agreed || a.Review != core.ReviewYes && a.Review != core.ReviewNo) {
		return oneOf("review", "review", a.Review, []string{core.ReviewYes, core.ReviewNo})
	}
	g := *e.Goal
	ask := *g.Asked
	if !agreed {
		ask.SentBack = true
		g.Asked = &ask
		return c.asReview(func() error { return c.saveGoal(*e, &g) })
	}
	g.ThreadID = chat.ThreadID
	return c.asReview(func() error { return c.agree(*e, g, ask.Promises, ask.LeftOut, cmp.Or(a.Review, ask.Review)) })
}

// goalOf is the epic whose goal decision d asks about, nil when it asks no
// more.
func (c *cx) goalOf(d core.Decision) (*core.Epic, error) {
	var args struct {
		Epic string `json:"epic"`
	}
	if err := json.Unmarshal(d.ActionArgs, &args); err != nil {
		return nil, err
	}
	var e core.Epic
	there, err := store.Find(c.ctx, c.tx, &e, store.Eq("id", args.Epic), store.Live)
	if err != nil || !there || e.Goal == nil || e.Goal.Asked == nil || e.Goal.Asked.DecisionID != d.ID {
		return nil, err
	}
	return &e, nil
}

// goalAskGone takes back the list decision d asks, as d is closed or
// deleted: the agreed one stays, and an epic with none has no goal.
func (c *cx) goalAskGone(d core.Decision) error {
	if d.Action != goalAgree {
		return nil
	}
	e, err := c.goalOf(d)
	if err != nil || e == nil {
		return err
	}
	g := *e.Goal
	g.Asked = nil
	left := &g
	if g.Holds() {
		left = nil
	}
	if err := c.saveGoal(*e, left); err != nil {
		return err
	}
	return c.dropPromises(*e, left.Known())
}

// agree has the actor agree, for epic e, to list: what goal g becomes. No
// task keeps a promise that is gone.
func (c *cx) agree(e core.Epic, g core.Goal, list []core.GoalPromise, leftOut, review string) error {
	was := g.Promises
	g.Promises, g.LeftOut, g.AgreedBy, g.AgreedAt, g.Asked = list, leftOut, c.actor.UserID, c.at, nil
	g.Review = cmp.Or(review, g.Review)
	if g.Check != nil {
		// What was found stands for the promises that stay as they were; the
		// checks count from here.
		check := *g.Check
		check.Round = 0
		check.Results = slices.DeleteFunc(slices.Clone(check.Results), func(r core.PromiseResult) bool {
			return !slices.ContainsFunc(list, func(p core.GoalPromise) bool { return p.N == r.N && slices.Contains(was, p) })
		})
		g.Check = &check
	}
	if err := c.saveGoal(e, &g); err != nil {
		return err
	}
	return c.dropPromises(e, list)
}

// dropPromises takes from the tasks of epic e every promise not in list.
func (c *cx) dropPromises(e core.Epic, list []core.GoalPromise) error {
	var tasks []core.Task // those in the trash too: they may come back
	if err := c.tx.List(c.ctx, &tasks, store.Q{Where: []store.Cond{store.Eq("epic_id", e.ID)}, Order: "id"}); err != nil {
		return err
	}
	for _, t := range tasks {
		left := slices.DeleteFunc(slices.Clone(t.Promises), func(n int) bool {
			return !slices.ContainsFunc(list, func(p core.GoalPromise) bool { return p.N == n })
		})
		if len(left) == len(t.Promises) {
			continue
		}
		p := newPatch()
		p.put("promises", t.Promises, left)
		if err := c.saveOther(t, p, core.EventData{}); err != nil {
			return err
		}
	}
	return nil
}

type goalAgreeArgs struct {
	Epic string `json:"epic" quadit:"required"`
	// Promises is the whole list; left out, it stays as agreed. An empty
	// one leaves the epic without a goal.
	Promises Opt[[]promiseArgs] `json:"promises"`
	LeftOut  Opt[string]        `json:"left_out"`
	// Review is whether every change made for the goal is reviewed before
	// it merges: yes, no, or null for as the project is set.
	Review Opt[string] `json:"review"`
}

// goalAgreed is a person's own word on a goal: they write it, change it, or
// say how its changes are reviewed. A list still asked of someone is no
// longer.
func goalAgreed(c *cx, a goalAgreeArgs) error {
	if c.actor.Kind != core.KindPerson || c.run != nil {
		return forbidden("a goal is a person's to agree to: propose it with goal.propose (quadit goal)")
	}
	e, err := c.readableEpic("epic", a.Epic)
	if err != nil {
		return err
	}
	if err := c.mayWriteIn(e.ProjectID); err != nil {
		return err
	}
	g := core.Goal{}
	if e.Goal != nil {
		g = *e.Goal
	}
	if a.Review.Set {
		if r := refOf(a.Review); r != "" && r != core.ReviewYes && r != core.ReviewNo {
			return oneOf("review", "review", r, []string{core.ReviewYes, core.ReviewNo})
		}
		g.Review = refOf(a.Review)
	}
	if !a.Promises.Set && !a.LeftOut.Set {
		if g.AgreedAt == 0 {
			return invalid("promises", "a goal needs at least one promise: what it must deliver")
		}
		return c.saveGoal(e, &g)
	}
	list, leftOut := g.Promises, g.LeftOut
	if a.Promises.Set {
		if list, err = promiseList(g.Known(), a.Promises.V); err != nil {
			return err
		}
	}
	if a.LeftOut.Set {
		leftOut = strings.TrimSpace(refOf(a.LeftOut))
	}
	if err := c.closeGoalAsk(g.Asked); err != nil {
		return err
	}
	if len(list) == 0 {
		if err := c.saveGoal(e, nil); err != nil {
			return err
		}
		return c.dropPromises(e, nil)
	}
	// Another person's own chat is not theirs to hear of the goal in.
	var chat core.Chat
	if there, err := store.Find(c.ctx, c.tx, &chat, store.Eq("thread_id", g.ThreadID)); err != nil {
		return err
	} else if there && chat.PersonID != "" && chat.PersonID != c.actor.UserID {
		g.ThreadID = ""
	}
	return c.agree(e, g, list, leftOut, "")
}

// taskPromises checks the promises a task in epic epicID is to keep, each
// one its goal names, and gives them in order.
func (c *cx) taskPromises(epicID string, ns []int) ([]int, error) {
	if len(ns) == 0 {
		return nil, nil
	}
	var e core.Epic
	if epicID != "" {
		if err := c.tx.Get(c.ctx, &e, store.Eq("id", epicID)); err != nil {
			return nil, err
		}
	}
	known := e.Goal.Known()
	if len(known) == 0 {
		return nil, invalid("promises", "promises are of a goal: put the task in an epic that has one (epic=NAME)")
	}
	ns = slices.Clone(ns)
	slices.Sort(ns)
	ns = slices.Compact(ns)
	for _, n := range ns {
		if !slices.ContainsFunc(known, func(p core.GoalPromise) bool { return p.N == n }) {
			return nil, invalid("promises", "“%s” has no promise P%d", e.Name, n)
		}
	}
	return ns, nil
}

// goalReview is what the goal t's change is made for says of its review,
// and who agreed to it: nothing when t's epic has none that was agreed.
// check says that t is the goal's check, which is no change to review.
func (r runReads) goalReview(t core.Task) (review, by string, check bool, err error) {
	if t.EpicID == "" {
		return "", "", false, nil
	}
	var e core.Epic
	if there, err := store.Find(r.ctx, r.db, &e, store.Eq("id", t.EpicID), store.Live); err != nil || !there || e.Goal == nil || e.Goal.AgreedAt == 0 {
		return "", "", false, err
	}
	return e.Goal.Review, e.Goal.AgreedBy, e.Goal.Check != nil && e.Goal.Check.TaskID == t.ID, nil
}

// readGoals reads into st which epics of its tasks wait for a person to
// agree to their goal: none of their tasks starts before that.
func (r runReads) readGoals(st *standing) error {
	st.goals = map[string]bool{}
	var ids []string
	for _, w := range st.tasks {
		if w.Task != nil && w.Task.EpicID != "" {
			ids = append(ids, w.Task.EpicID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	epics, err := store.ListIn[core.Epic](r.ctx, r.db, "id", ids, store.Live)
	if err != nil {
		return err
	}
	for _, e := range epics {
		st.goals[e.ID] = e.Goal.Holds()
	}
	return nil
}
