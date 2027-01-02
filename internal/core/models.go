// The models an agent program offers, as the program itself lists them, and
// how a reasoning level is held to what a model takes.

package core

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Model is a model an agent program offers.
type Model struct {
	// ID is what the program is given for it (Member.Model).
	ID   string `json:"id"`
	Name string `json:"name"`
	// Same is another id the program takes for the same model today: the
	// full name an alias stands for. "" for none.
	Same string `json:"same,omitempty"`
	// Default is the one the program works with when it is given none.
	Default bool `json:"default,omitempty"`
	// Older is one the program itself keeps apart from those it suggests.
	Older bool `json:"older,omitempty"`
	// Levels are the reasoning levels it takes, the lightest first; none
	// for a model whose reasoning cannot be set.
	Levels []string `json:"levels,omitempty"`
}

// The most of a program's list that is kept.
const (
	modelsMost    = 200
	modelNameMost = 100
)

// CleanModels is a program's list as Quadit keeps it: without what an
// agent could not be given (AgentRunProblem), nor a model twice.
func CleanModels(listed []Model) []Model {
	var out []Model
	seen := map[string]bool{}
	for _, m := range listed {
		if bad, _ := AgentRunProblem(m.ID, "", ""); m.ID == "" || bad != "" || seen[m.ID] || len(out) == modelsMost {
			continue
		}
		seen[m.ID] = true
		m.Name = strings.Join(strings.Fields(strings.ToValidUTF8(m.Name, "")), " ")
		if m.Name == "" || utf8.RuneCountInString(m.Name) > modelNameMost {
			m.Name = m.ID
		}
		m.Levels = slices.DeleteFunc(slices.Clone(m.Levels), func(level string) bool {
			bad, _ := AgentRunProblem("", level, "")
			return level == "" || bad != ""
		})
		out = append(out, m)
	}
	return out
}

// WithoutDefault is models for an agent with an account of its own: the
// default is told of the machine's own sign-in, and an account's may be
// another.
func WithoutDefault(models []Model) []Model {
	out := slices.Clone(models)
	for i := range out {
		out[i].Default = false
	}
	return out
}

// offered is where among models the one an agent set to model works with
// is, -1 when it is not known.
func offered(models []Model, model string) int {
	return slices.IndexFunc(models, func(m Model) bool {
		return model == "" && m.Default || model != "" && (m.ID == model || m.Same == model)
	})
}

// ModelNamed is the model of models that a person or an agent means by
// name: its id, its other id or its name, in any case.
func ModelNamed(models []Model, name string) (Model, bool) {
	for _, is := range []func(Model) string{
		func(m Model) string { return m.ID }, func(m Model) string { return m.Same }, func(m Model) string { return m.Name },
	} {
		if at := slices.IndexFunc(models, func(m Model) bool { return name != "" && strings.EqualFold(is(m), name) }); at >= 0 {
			return models[at], true
		}
	}
	return Model{}, false
}

// ModelChoice is what was chosen for some work to be done with: a program,
// a model of it and a reasoning level, "" each for nothing chosen. A model
// is always one of a program, so it is never chosen without.
type ModelChoice struct{ Program, Model, Effort string }

// Chosen is what was chosen for t alone.
func (t Task) Chosen() ModelChoice { return ModelChoice{t.Program, t.Model, t.Effort} }

// Chosen is what was chosen for the replies in c.
func (c Chat) Chosen() ModelChoice { return ModelChoice{c.Program, c.Model, c.Effort} }

// Chosen is what was chosen for the replies to s.
func (s Schedule) Chosen() ModelChoice { return ModelChoice{s.Program, s.Model, s.Effort} }

// Works is what a run works with, in full: its program, its model and its
// reasoning level, "" for the program's own. Each is the first that was
// chosen of chosen, the nearest to the work first (a schedule's, then its
// chat's), else what agent is set to. What was chosen for another program
// than the one it comes to does not count, nor does a model that program
// offers no more; a level chosen without a program is for any. The level
// is one the model takes (LevelFor).
func Works(models map[string][]Model, agent Member, chosen ...ModelChoice) ModelChoice {
	var w ModelChoice
	for _, c := range chosen {
		w.Program = cmp.Or(w.Program, c.Program)
	}
	w.Program = cmp.Or(w.Program, agent.Program)
	offers := models[w.Program]
	own := w.Program == agent.Program
	if own && agent.AccountID != "" {
		offers = WithoutDefault(offers)
	}
	for _, c := range chosen {
		if c.Program != "" && c.Program != w.Program {
			continue
		}
		if w.Model == "" && c.Model != "" && offered(offers, c.Model) >= 0 {
			w.Model = c.Model
		}
		w.Effort = cmp.Or(w.Effort, c.Effort)
	}
	if own {
		w.Model, w.Effort = cmp.Or(w.Model, agent.Model), cmp.Or(w.Effort, agent.Effort)
	}
	w.Effort = LevelFor(offers, w.Model, w.Effort)
	return w
}

// Levels are the reasoning levels the programs know, the lightest first.
func Levels() []string { return slices.Clone(levelOrder) }

// levelOrder are the reasoning levels the programs know, the lightest
// first.
var levelOrder = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"}

// LevelFor is the reasoning level a program is given for an agent set to
// model and level ("" for the program's own): level itself where the model
// takes it, else the highest it takes below that, else "". The programs
// differ in what they do with a level a model does not take (one lowers
// it, another refuses the run), so Quadit asks for none. A model that is
// not among models is not known here: its level is given as it is.
func LevelFor(models []Model, model, level string) string {
	at := offered(models, model)
	if level == "" || at < 0 || slices.Contains(models[at].Levels, level) {
		return level
	}
	wanted, best := slices.Index(levelOrder, level), -1
	for _, l := range models[at].Levels {
		if rank := slices.Index(levelOrder, l); rank < wanted {
			best = max(best, rank)
		}
	}
	if best < 0 {
		return ""
	}
	return levelOrder[best]
}
