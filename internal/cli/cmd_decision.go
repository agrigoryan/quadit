// The decision commands: ask, approval, pick and unclear.

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ask opens a decision on a task: a question with options or, called as
// approval, a yes or no to a change. Files given with file=PATH go up first
// and come with the question (see askFiles).
func (r *runner) ask(in input) error {
	a, err := decisionArgs(in)
	if err != nil {
		return err
	}
	labels, files := questionParts(fieldsInOrder(in.rest))
	if opts := options(labels); len(opts) > 0 {
		a["options"] = opts
	}
	if len(files) > 0 {
		return r.askWithFiles(a, files, in.approval)
	}
	return r.change("decision.open", a, in.approval)
}

// decisionArgs are a new decision's arguments from what was typed, less
// its options and files.
func decisionArgs(in input) (map[string]any, error) {
	a, err := argsFrom(in.f, "option", "why", "file")
	if err != nil {
		return nil, err
	}
	a[ownerArg(in.pos[0])], a["question"] = in.pos[0], strings.Join(in.pos[1:], " ")
	if in.name == "approval" {
		a["kind"] = "approval"
		// args='{"id":"SVA-12"}': what exactly is to be approved.
		if raw := firstValue(in.f["args"]); raw != "" {
			var args map[string]any
			if err := json.Unmarshal([]byte(raw), &args); err != nil {
				return nil, fmt.Errorf("args must be a JSON object, the arguments the change will be sent with: %w", err)
			}
			a["args"] = args
		} else if _, ok := a["action"]; ok {
			a["args"] = map[string]any{"id": in.pos[0]} // the usual case: the action is on this task
		}
	}
	if w := in.f["why"]; len(w) > 0 {
		a["recommendation"] = w[0]
	}
	return a, nil
}

// options reads a question's options, each written option=LABEL or
// option=LABEL::DESCRIPTION.
func options(given []string) []map[string]any {
	var opts []map[string]any
	for _, o := range given {
		label, desc, _ := strings.Cut(o, "::")
		opt := map[string]any{"label": label}
		if desc != "" {
			opt["description"] = desc
		}
		opts = append(opts, opt)
	}
	return opts
}

// pick answers a decision: with one of its options, by number or label,
// or with an outcome. A merge decision (a chat's agent asking to merge)
// takes yes or no, also written approved or declined: it is answered with
// decision.merge.pick, once the server says it is one (yes and no are
// otherwise an option's label).
func (r *runner) pick(in input) error {
	a, err := argsFrom(in.f)
	if err != nil {
		return err
	}
	a["id"] = in.pos[0]
	choice := strings.Join(in.pos[1:], " ")
	answer := map[string]string{"yes": "yes", "approved": "yes", "no": "no", "declined": "no"}[choice]
	switch choice {
	case "approved", "declined", "none":
		a["outcome"] = choice
	default:
		if n, err := strconv.Atoi(choice); err == nil {
			a["option"] = n
		} else {
			a["option"] = choice
		}
	}
	err = r.change("decision.pick", a, in.approval)
	if answer == "" || !isMergeDecision(err) {
		return err
	}
	return r.change("decision.merge.pick", map[string]any{"id": in.pos[0], "answer": answer}, in.approval)
}

// closeQuestion closes a question that is no longer needed, open or sent
// back, with a short note saying why when one is given; a merge decision
// with decision.merge.close, once the server says it is one (it takes no
// note).
func (r *runner) closeQuestion(in input) error {
	a := map[string]any{"id": in.pos[0]}
	if note := strings.Join(in.pos[1:], " "); note != "" {
		a["note"] = note
	}
	err := r.change("decision.close", a, in.approval)
	if !isMergeDecision(err) {
		return err
	}
	return r.change("decision.merge.close", map[string]any{"id": in.pos[0]}, in.approval)
}

// isMergeDecision is a change on a decision refused because the decision
// is a merge one, answered and closed by its own changes.
func isMergeDecision(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Reason == reasonMergeDecision
}

// reasonMergeDecision is the server's refusal of a decision's change on a
// merge decision (engine.ReasonMergeDecision).
const reasonMergeDecision = "merge_decision"

// unclear answers a decision by saying the question is not clear, and why.
func (r *runner) unclear(in input) error {
	return r.change("decision.unclear", map[string]any{"id": in.pos[0], "note": strings.Join(in.pos[1:], " ")}, in.approval)
}
