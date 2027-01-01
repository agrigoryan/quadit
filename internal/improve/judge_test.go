package improve

import (
	"math/rand/v2"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
)

// decide measures as Next says, best and try giving the next value of each,
// and says how the try ended and how often it was measured in all.
func decide(better core.Better, at float64, start []float64, best, try func() float64) (Step, int) {
	m := Measured{Start: start}
	for n := 0; ; n++ {
		switch step := Next(better, at, m); step {
		case MeasureTry:
			m.Try = append(m.Try, try())
		case MeasureBest:
			m.Best = append(m.Best, best())
		default:
			return step, n
		}
	}
}

func always(v float64) func() float64 { return func() float64 { return v } }

func TestANumberThatNeverVariesNeedsFewMeasurements(t *testing.T) {
	start := []float64{120, 120, 120, 120, 120}
	for _, c := range []struct {
		better core.Better
		try    float64
		want   Step
		after  int
	}{
		{core.LowerIsBetter, 119, Keep, 3}, {core.LowerIsBetter, 120, Undo, 1}, {core.LowerIsBetter, 121, Undo, 1},
		{core.HigherIsBetter, 121, Keep, 3}, {core.HigherIsBetter, 120, Undo, 1}, {core.HigherIsBetter, 119, Undo, 1},
	} {
		if got, n := decide(c.better, 120, start, always(120), always(c.try)); got != c.want || n != c.after {
			t.Errorf("%s is better, 120 → %v: %s after %d, want %s after %d", c.better, c.try, got, n, c.want, c.after)
		}
	}
}

// A time in whole milliseconds may be the same five times at the start and
// still vary: one lucky look keeps no try.
func TestAStartThatHappenedNotToVaryProvesNoGain(t *testing.T) {
	start := []float64{100, 100, 100, 100, 100}
	n := 0
	lucky := func() float64 { n++; return []float64{99, 102, 101, 102, 102}[(n-1)%5] }
	if got, _ := decide(core.LowerIsBetter, 100, start, always(100), lucky); got != Undo {
		t.Errorf("99 once and 102 after that: %s, want undo", got)
	}
}

func TestAClearlyWorseTryIsMeasuredOnce(t *testing.T) {
	start := []float64{10, 10.2, 9.9, 10.1, 9.8}
	if got, n := decide(core.LowerIsBetter, 10, start, always(10), always(14)); got != Undo || n != 1 {
		t.Errorf("%s after %d, want undo after 1", got, n)
	}
}

// A computer busy with something else makes everything slower: the try is held
// against the best version as it measures now, not as it did then.
func TestAComputerThatGotSlowerDoesNotUndoAGoodTry(t *testing.T) {
	start := []float64{10, 10.6, 9.6, 10.4, 9.4}
	if got, _ := decide(core.LowerIsBetter, 10, start, always(14), always(10.1)); got != Keep {
		t.Errorf("a try far ahead of the best, both measured on a slower computer: %s, want keep", got)
	}
	if got, _ := decide(core.LowerIsBetter, 14, start, always(10), always(10)); got != Undo {
		t.Errorf("a try no better than the best, both measured on a faster computer: %s, want undo", got)
	}
}

// Once most of the time is gone, what the start varied by is more than all
// that is left: it is no measure of a try any more.
func TestAfterALargeGainASmallOneStillCounts(t *testing.T) {
	start := []float64{692.45, 689.58, 689.28, 688.87, 687.66}
	at := func(values ...float64) func() float64 {
		i := 0
		return func() float64 { i++; return values[(i-1)%len(values)] }
	}
	best := []float64{2.40, 2.54, 2.51, 2.44, 2.44}
	if got, _ := decide(core.LowerIsBetter, 2.34, start, at(best...), at(1.82, 1.86, 1.90, 1.84, 1.88)); got != Keep {
		t.Errorf("2.44 → 1.86, each varying by 0.05: %s, want keep", got)
	}
	if got, _ := decide(core.LowerIsBetter, 2.34, start, at(best...), at(2.43, 2.52, 2.41, 2.50, 2.45)); got != Undo {
		t.Errorf("2.44 → 2.45: %s, want undo", got)
	}
	// A number that grew varies by more than the start did: one look is no proof that a try is worse.
	if got, _ := decide(core.HigherIsBetter, 1000, []float64{10, 10.1, 9.9, 10.1, 9.9}, at(1000, 1010, 990), at(995, 1105, 1100, 1095, 1098)); got != Keep {
		t.Errorf("1000 → 1098, its first look lower by luck: %s, want keep", got)
	}
}

func TestLuckIsRarelyKeptAndARealGainMostlyIs(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	kept := func(better core.Better, from, gained float64) float64 {
		const tries = 5000
		n := 0
		if better == core.LowerIsBetter {
			gained = -gained
		}
		for range tries {
			version := func(at float64) func() float64 { return func() float64 { return at + r.NormFloat64() } }
			var start []float64
			for range StartRuns {
				start = append(start, version(from)())
			}
			if step, _ := decide(better, 100, start, version(100), version(100+gained)); step == Keep {
				n++
			}
		}
		return float64(n) / tries
	}
	// The best as it was at the start, and far from there.
	for _, from := range []float64{100, 1000} {
		for _, better := range core.Betters {
			if got := kept(better, from, 0); got > 0.07 {
				t.Errorf("%s is better, from %v: %.3f of the tries that change nothing are kept, want 0.07 at most", better, from, got)
			}
			if got := kept(better, from, 2); got < 0.65 {
				t.Errorf("%s is better, from %v: %.3f of the tries that gain twice the spread are kept, want 0.65 at least", better, from, got)
			}
			if got := kept(better, from, 4); got < 0.98 {
				t.Errorf("%s is better, from %v: %.3f of the tries that gain four times the spread are kept, want 0.98 at least", better, from, got)
			}
		}
	}
}

func TestATryAlwaysEnds(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	wild := func() float64 { return r.ExpFloat64() * 1000 }
	for range 2000 {
		if _, n := decide(core.LowerIsBetter, 500, []float64{wild(), wild(), wild(), wild(), wild()}, wild, wild); n > 2*rounds {
			t.Fatalf("measured %d times, want %d at most", n, 2*rounds)
		}
	}
}
