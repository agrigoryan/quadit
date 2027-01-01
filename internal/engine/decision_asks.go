// Decisions a proposal asks: an approval of one exact thing its own change
// puts to a person (a goal's list, how an improvement is measured). What is
// particular to each is a line of proposals; the decisions themselves
// (ch_decisions.go) ask it and know none of them.

package engine

import (
	"encoding/json"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// proposals are the proposals there are, by the change their decision asks
// to approve (Decision.Action). It is filled in init, as its functions
// reach the changes that read it.
var proposals map[string]proposal

func init() {
	proposals = map[string]proposal{goalAgree: goalProposal, improveApprove: improveProposal}
}

// proposal is what holds of every decision a kind of proposal asks.
type proposal struct {
	// with is how it is put to a person, for one who tries to ask it with
	// decision.open.
	with string
	// fixed is why the decision is not edited or found unclear: it covers
	// what was proposed.
	fixed *Error
	// reviewed says its approval may say whether what follows is reviewed.
	reviewed bool
	// outlives says closing its task leaves it: another proposal settles it.
	outlives bool
	// answered does what a person's answer means: agreed or sent back. told
	// says what follows starts by itself, so that its asker is not also
	// woken with the answer.
	answered func(c *cx, d core.Decision, on Work, a decisionPickArgs, agreed bool) (told bool, err error)
	// gone takes back what the decision asks, as it is closed or deleted.
	gone func(c *cx, d core.Decision) error
}

// proposalGone takes back what decision d asks, when a proposal asked it.
func (c *cx) proposalGone(d core.Decision) error {
	if p, is := proposals[d.Action]; is {
		return p.gone(c, d)
	}
	return nil
}

// propose opens the decision of a proposal: an approval of change action
// with args, put to person ask on the work named by owner ("task" or "chat")
// and ref. The change's answer stays its own; the decision is given back.
func (c *cx) propose(owner, ref, action, question, details, ask string, args any) (core.Decision, error) {
	var d core.Decision
	raw, err := json.Marshal(args)
	if err != nil {
		return d, err
	}
	c.proposing = true
	err = c.applyNested("decision.open", map[string]any{owner: ref, "kind": core.DecisionApproval, "question": question, "ask": ask,
		"details": details, "action": action, "args": json.RawMessage(raw)})
	c.proposing = false
	if err != nil {
		return d, err
	}
	return d, c.tx.Get(c.ctx, &d, store.Eq("id", c.subRef))
}
