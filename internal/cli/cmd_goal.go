// quadit goal: what a larger piece of work must deliver. An agent proposes
// it in a chat; once everything made for it is merged, the run that checks
// it says of each promise whether it holds.

package cli

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// goalUsage is what quadit goal takes.
const goalUsage = `goal C-7 NAME promise="WHAT::PROOF" ... [left_out=TEXT] [review=yes|no] [project=KEY] | goal check NAME|ID | goal check P1 pass|fail|unchecked [NOTE] [file=PATH ...]`

// promiseNumber is a promise by its number, P3, and what follows it.
var promiseNumber = regexp.MustCompile(`^[Pp](\d+)(?::\s*(.+))?$`)

// goal proposes a goal in a chat or, with check, checks one: all of it, or
// what the check found of one promise.
func (r *runner) goal(in input) error {
	if in.pos[0] == "check" {
		return r.goalCheck(in)
	}
	a, err := argsFrom(in.f, "promise")
	if err != nil {
		return err
	}
	if ownerArg(in.pos[0]) != "chat" || len(in.f["promise"]) == 0 {
		return errors.New("usage: quadit " + goalUsage)
	}
	a["chat"], a["epic"], a["promises"] = in.pos[0], strings.Join(in.pos[1:], " "), promises(in.f["promise"])
	return r.change("goal.propose", a, in.approval)
}

// promises reads a goal's promises, each written promise=WHAT::PROOF, or
// promise="P3: WHAT::PROOF" to put another wording in the place of P3.
func promises(given []string) []map[string]any {
	out := make([]map[string]any, len(given))
	for i, g := range given {
		text, proof, _ := strings.Cut(g, "::")
		p := map[string]any{"text": strings.TrimSpace(text)}
		if m := promiseNumber.FindStringSubmatch(strings.TrimSpace(text)); m != nil && m[2] != "" {
			p["n"], _ = strconv.Atoi(m[1])
			p["text"] = m[2]
		}
		if proof = strings.TrimSpace(proof); proof != "" {
			p["proof"] = proof
		}
		out[i] = p
	}
	return out
}

func (r *runner) goalCheck(in input) error {
	m := promiseNumber.FindStringSubmatch(in.pos[1])
	if m == nil || m[2] != "" || len(in.pos) < 3 {
		return r.change("goal.check", map[string]any{"epic": strings.Join(in.pos[1:], " ")}, in.approval)
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return errors.New("usage: quadit " + goalUsage)
	}
	a := map[string]any{"promise": n, "verdict": in.pos[2]}
	if note := strings.Join(in.pos[3:], " "); note == "-" {
		if a["note"], err = readStdin(); err != nil {
			return err
		}
	} else if note != "" {
		a["note"] = note
	}
	if err := r.attachUploads(a, in.f["file"]); err != nil {
		return err
	}
	return r.change("goal.result", a, in.approval)
}
