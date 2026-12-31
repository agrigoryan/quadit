// Goals: an epic that says what it must deliver, agreed with a person
// before agents start on it.

package core

import "slices"

// GoalPromise is one thing a goal must deliver, in a person's words, and how it
// is shown to hold. N names it for as long as the goal is there: P3 stays
// P3 when others come and go.
type GoalPromise struct {
	N     int    `json:"n"`
	Text  string `json:"text"`
	Proof string `json:"proof,omitempty"`
}

// The most a goal holds: more is more than one goal.
const (
	PromisesMost    = 20
	PromiseTextMost = 500
)

// Goal is what an epic must deliver (Epic.Goal, nil for an epic that
// promises nothing). Promises and LeftOut are the list a person agreed to,
// none until AgreedAt is set; until then the epic's tasks wait. A list
// proposed after that waits in Asked, and the agreed one holds meanwhile.
type Goal struct {
	Promises []GoalPromise `json:"promises,omitempty"`
	LeftOut  string        `json:"left_out,omitempty"`
	AgreedBy string        `json:"agreed_by,omitempty"`
	AgreedAt int64         `json:"agreed_at,omitempty"`
	// Review is whether every change made for the goal is reviewed before
	// it merges, as its person said: ReviewYes, ReviewNo, or "" as the
	// project is set.
	Review string `json:"review,omitempty"`
	// ThreadID is the chat the agreed list was proposed in, which hears how
	// the goal ends; "" for one a person wrote.
	ThreadID ThreadID `json:"thread_id,omitempty"`
	Asked    *GoalAsk `json:"asked,omitempty"`
	// Check is the last check of the whole goal, once its work is merged.
	Check *GoalCheck `json:"check,omitempty"`
}

// GoalAsk is a list put to a person, on a decision; SentBack once they
// asked for changes, until another is proposed.
type GoalAsk struct {
	Promises   []GoalPromise `json:"promises"`
	LeftOut    string        `json:"left_out,omitempty"`
	DecisionID string        `json:"decision_id"`
	SentBack   bool          `json:"sent_back,omitempty"`
	// Review is what the goal's Review starts as on the decision.
	Review string `json:"review,omitempty"`
}

// GoalCheck is one check of every promise of a goal on what was merged for
// it: a task of its own (TaskID), whose agent reports each. Round counts
// the checks in a row that found something broken, this one included; 0
// once another list was agreed since.
type GoalCheck struct {
	TaskID string `json:"task_id"`
	Round  int    `json:"round"`
	At     int64  `json:"at"` // when it was asked
	// Promises are the list as the check was asked it, and Tasks those whose
	// work was merged then: it says nothing of what came or changed since.
	Promises []GoalPromise   `json:"promises,omitempty"`
	Tasks    []string        `json:"tasks,omitempty"`
	Results  []PromiseResult `json:"results,omitempty"`
}

// Broken says that the check found a promise that does not hold.
func (c *GoalCheck) Broken() bool {
	return slices.ContainsFunc(c.Results, func(r PromiseResult) bool { return r.Verdict == PromiseFail })
}

// GoalRounds is how many checks in a row Quadit starts by itself.
const GoalRounds = 3

// What a check found of a promise (PromiseResult.Verdict).
const (
	PromisePass      = "pass"
	PromiseFail      = "fail"
	PromiseUnchecked = "unchecked" // it could not be checked, the note says why
)

// PromiseVerdicts are every verdict above.
var PromiseVerdicts = []string{PromisePass, PromiseFail, PromiseUnchecked}

// PromiseResult is what a check found of promise N. MessageID is the
// comment on the check's task that shows it, with its pictures.
type PromiseResult struct {
	N         int    `json:"n"`
	Verdict   string `json:"verdict"`
	Note      string `json:"note,omitempty"`
	MessageID string `json:"message_id,omitempty"`
}

// How far a promise is (engine.GoalOf).
const (
	PromiseNotStarted = "not_started"
	PromiseBuilding   = "building"
	PromiseInReview   = "in_review"
	PromiseBeingFixed = "being_fixed"
	PromiseToCheck    = "to_check" // its work is merged; it is checked with the whole goal
	PromiseProven     = "proven"
	PromiseBroken     = "broken"
	PromiseNotChecked = "not_checked" // the last check could not say
)

// PromiseStates are every state above.
var PromiseStates = []string{PromiseNotStarted, PromiseBuilding, PromiseInReview, PromiseBeingFixed, PromiseToCheck, PromiseProven, PromiseBroken, PromiseNotChecked}

// Holds says that nothing of the goal was agreed yet: its tasks wait.
func (g *Goal) Holds() bool { return g != nil && g.AgreedAt == 0 }

// Known are the promises the goal names now: those agreed, and those of a
// list being asked.
func (g *Goal) Known() []GoalPromise {
	if g == nil {
		return nil
	}
	all := slices.Clone(g.Promises)
	if g.Asked != nil {
		for _, p := range g.Asked.Promises {
			if !slices.ContainsFunc(all, func(q GoalPromise) bool { return q.N == p.N }) {
				all = append(all, p)
			}
		}
	}
	return all
}
