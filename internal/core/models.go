// The models an agent program offers, as the program itself lists them, and
// how a reasoning level is held to what a model takes.

package core

import (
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
	at := slices.IndexFunc(models, func(m Model) bool {
		return model == "" && m.Default || model != "" && (m.ID == model || m.Same == model)
	})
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
