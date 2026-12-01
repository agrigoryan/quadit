// Small helpers on names that several sources share: status categories,
// priorities, estimates and project keys.

package importer

import (
	"regexp"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
)

// category guesses a status category from a status's name.
func category(name string) string {
	n := strings.ToLower(name)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(n, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("cancel", "duplicate", "won't", "wont"):
		return core.CatCanceled
	case has("done", "complete", "closed", "resolved", "shipped", "merged"):
		return core.CatDone
	case has("progress", "doing", "review", "started", "wait", "blocked", "hold"):
		// A task waiting or blocked is one that has started; who it waits on
		// is its waiting_on.
		return core.CatStarted
	case has("backlog", "icebox", "triage", "someday"):
		return core.CatBacklog
	}
	return core.CatUnstarted
}

// priorityNames gives our number for a priority's name elsewhere.
var priorityNames = map[string]int{"urgent": 1, "highest": 1, "high": 2, "medium": 3, "normal": 3, "low": 4, "lowest": 4}

// estimateOf reads an estimate as an export writes it: a number of points
// (cut to a whole one), or a T-shirt size, which stands for its number.
// Anything else, or nothing, is no estimate.
func estimateOf(cell string) *int {
	whole, _, _ := strings.Cut(cell, ".")
	if n, ok := core.EstimatePoints(whole); ok {
		return &n
	}
	return nil
}

var keyClean = regexp.MustCompile(`[^A-Z0-9]`)

// KeyFrom makes a project key out of a name.
func KeyFrom(name string) string {
	k := keyClean.ReplaceAllString(strings.ToUpper(name), "")
	if len(k) > 6 {
		k = k[:6]
	}
	for len(k) < 2 || k[0] < 'A' || k[0] > 'Z' {
		k = "P" + k
	}
	return k
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
