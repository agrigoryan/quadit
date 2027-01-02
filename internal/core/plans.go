// How much of a person's plan with a provider is used, as the provider's
// program tells it.

package core

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// PlanLimit is one limit of a plan: so much use within a window of time.
type PlanLimit struct {
	// Of is what it counts, in the provider's words ("Gemini Models"), ""
	// for all that is done with the plan.
	Of string `json:"of,omitempty"`
	// Minutes is how long its window is, 0 when not known.
	Minutes int `json:"minutes,omitempty"`
	// Used is how much of it is used, 0 to 100.
	Used float64 `json:"used"`
	// ResetsAt is when it starts afresh, 0 when not said: one not used yet.
	ResetsAt int64 `json:"resets_at,omitempty"`
}

// The most of a plan's limits that is kept.
const (
	planLimitsMost  = 20
	planLimitOfMost = 60
)

// CleanPlanLimits are a program's limits as Quadit keeps them: never nil.
func CleanPlanLimits(listed []PlanLimit) []PlanLimit {
	out := slices.Clone(listed[:min(len(listed), planLimitsMost)])
	for i, l := range out {
		of := strings.Join(strings.Fields(strings.ToValidUTF8(l.Of, "")), " ")
		if utf8.RuneCountInString(of) > planLimitOfMost {
			of = string([]rune(of)[:planLimitOfMost])
		}
		out[i] = PlanLimit{Of: of, Minutes: max(l.Minutes, 0), Used: min(max(l.Used, 0), 100), ResetsAt: max(l.ResetsAt, 0)}
	}
	return append([]PlanLimit{}, out...)
}
