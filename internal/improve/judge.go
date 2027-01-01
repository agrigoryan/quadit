// Package improve decides whether a try at making a number better is worth
// keeping. It hides how: how often to measure, how much a measurement varies
// by itself, and how much better is better than luck. Whoever measures asks
// Next what to do until it says how the try ended, and needs to know none of
// that; whoever records the try asks it the same with the same numbers.
package improve

import (
	"math"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
)

// StartRuns is how many times the start is measured, before any try: how far
// those lie apart is how much the measurement varies by itself.
const StartRuns = 5

// EndRuns is how many times the start and the best are measured at the end,
// side by side, to say what was gained: once where a measurement never
// varies, as no version's measured so far did.
func EndRuns(versions ...[]float64) int {
	if slices.ContainsFunc(versions, func(values []float64) bool { return !steady(values) }) {
		return StartRuns
	}
	return 1
}

// Measured is what was measured for one try so far, each in the order it was:
// finite numbers only, as a try that gives none is broken and not judged.
type Measured struct {
	// Start are the StartRuns measurements of the start.
	Start []float64
	// Best are those of the best version so far, taken anew for this try.
	Best []float64
	// Try are the try's own.
	Try []float64
}

// Step is what to do next for a try.
type Step string

// The steps: two that ask for one more measurement, and the two ends.
const (
	MeasureTry  Step = "measure_try"
	MeasureBest Step = "measure_best"
	Keep        Step = "keep"
	Undo        Step = "undo"
)

// The rule's numbers, chosen by simulating tries. Where measurements vary
// evenly, about 4 in 100 tries that change nothing are kept (6 once the start
// tells nothing, see far), and 4 in 5 of those that gain twice what the
// measurement varies by. Where one is now and then far too high, about 2 in
// 100 and 1 in 3: it is luck that must not be kept, a gain missed can be
// tried again.
const (
	rounds     = 5    // how often the try and the best are measured, in turns, at most
	fewRounds  = 3    // after so many, a try that is plainly good or no good ends
	needed     = 1.5  // a gain counts past so many spreads
	plainly    = 2    // and is plain past so many times what is needed
	farTimes   = 1.5  // what the start varied by tells of a version up to so many times larger or smaller
	spreadUnit = 1.38 // from a mean distance to a standard deviation, for as few values as these
)

// Next is what to do for a try with what was measured so far. best is the
// middle of what the best version measured when it was kept.
//
// A measurement that never varies needs one look to see that a try is no
// better, and one more at each version to see that it is: a time in whole
// milliseconds may be the same five times and still vary. Any other is taken in turns
// with the best version's, as a computer that got slower or faster since then
// would otherwise decide.
func Next(better core.Better, best float64, m Measured) Step {
	if len(m.Try) == 0 {
		return MeasureTry
	}
	if steady(m.Start) {
		switch {
		case better.Gain(best, m.Try[0]) <= 0:
			return Undo
		case len(m.Best) == 0:
			return MeasureBest
		case len(m.Try) == 1:
			return MeasureTry
		case m.Best[0] == best && steady(m.Best) && steady(m.Try):
			return Keep
		}
	}
	start := m.Start
	if far(best, Middle(start)) {
		start = nil
	}
	if len(m.Best) == 0 && len(start) > 0 && better.Gain(best, m.Try[0]) < -spread(start) {
		return Undo // clearly worse
	}
	if len(m.Best) < len(m.Try) {
		return MeasureBest
	}
	if len(m.Best) >= fewRounds {
		won := better.Gain(Middle(m.Best), Middle(m.Try))
		enough := needed * spread(start, m.Best, m.Try)
		switch {
		case won <= 0, len(m.Best) >= rounds && won <= enough:
			return Undo
		case len(m.Best) >= rounds, won > plainly*enough:
			return Keep
		}
	}
	return MeasureTry
}

// far reports whether the best version is so far from the start that how much
// the start varied says nothing of it: what took 700 ms, give or take 5,
// varies by far less once it takes 2.
func far(best, start float64) bool {
	best, start = math.Abs(best), math.Abs(start)
	return max(best, start) > farTimes*min(best, start)
}

// Middle is the value a version is said to have: the middle one measured. It
// is 0 for none.
func Middle(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	v := slices.Sorted(slices.Values(values))
	half := len(v) / 2
	if len(v)%2 == 1 {
		return v[half]
	}
	return v[half-1] + (v[half]-v[half-1])/2
}

// steady reports whether every one of values is the same.
func steady(values []float64) bool {
	return !slices.ContainsFunc(values, func(v float64) bool { return v != values[0] })
}

// spread is how much a measurement varies by itself: how far, on average, one
// lies from the middle of its version's, brought to a standard deviation.
func spread(versions ...[]float64) float64 {
	sum, n := 0.0, 0
	for _, values := range versions {
		middle := Middle(values)
		for _, v := range values {
			sum, n = sum+math.Abs(v-middle), n+1
		}
	}
	return spreadUnit * sum / float64(max(n, 1))
}
