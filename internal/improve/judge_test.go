package improve

import (
	"math/rand/v2"
	"testing"
)

// decide measures as Next says, best and try giving the next value of each,
// and says how the try ended and how often it was measured in all.
func decide(better Better, at float64, start []float64, best, try func() float64) (Step, int) {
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

func TestANumberThatNeverVariesNeedsOneMeasurement(t *testing.T) {
	start := []float64{120, 120, 120, 120, 120}
	for _, c := range []struct {
		better Better
		try    float64
		want   Step
	}{
		{Lower, 119, Keep}, {Lower, 120, Undo}, {Lower, 121, Undo},
		{Higher, 121, Keep}, {Higher, 120, Undo}, {Higher, 119, Undo},
	} {
		if got, n := decide(c.better, 120, start, always(120), always(c.try)); got != c.want || n != 1 {
			t.Errorf("%s is better, 120 → %v: %s after %d, want %s after 1", c.better, c.try, got, n, c.want)
		}
	}
}

func TestAClearlyWorseTryIsMeasuredOnce(t *testing.T) {
	start := []float64{10, 10.2, 9.9, 10.1, 9.8}
	if got, n := decide(Lower, 10, start, always(10), always(14)); got != Undo || n != 1 {
		t.Errorf("%s after %d, want undo after 1", got, n)
	}
}

// A computer busy with something else makes everything slower: the try is held
// against the best version as it measures now, not as it did then.
func TestAComputerThatGotSlowerDoesNotUndoAGoodTry(t *testing.T) {
	start := []float64{10, 10.6, 9.6, 10.4, 9.4}
	if got, _ := decide(Lower, 10, start, always(14), always(10.1)); got != Keep {
		t.Errorf("a try far ahead of the best, both measured on a slower computer: %s, want keep", got)
	}
	if got, _ := decide(Lower, 14, start, always(10), always(10)); got != Undo {
		t.Errorf("a try no better than the best, both measured on a faster computer: %s, want undo", got)
	}
}

func TestLuckIsRarelyKeptAndARealGainMostlyIs(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	kept := func(better Better, gained float64) float64 {
		const tries = 5000
		n := 0
		if better == Lower {
			gained = -gained
		}
		for range tries {
			version := func(at float64) func() float64 { return func() float64 { return at + r.NormFloat64() } }
			var start []float64
			for range StartRuns {
				start = append(start, version(100)())
			}
			if step, _ := decide(better, Middle(start), start, version(100), version(100+gained)); step == Keep {
				n++
			}
		}
		return float64(n) / tries
	}
	for _, better := range []Better{Lower, Higher} {
		if got := kept(better, 0); got > 0.05 {
			t.Errorf("%s is better: %.3f of the tries that change nothing are kept, want 0.05 at most", better, got)
		}
		if got := kept(better, 2); got < 0.65 {
			t.Errorf("%s is better: %.3f of the tries that gain twice the spread are kept, want 0.65 at least", better, got)
		}
		if got := kept(better, 4); got < 0.98 {
			t.Errorf("%s is better: %.3f of the tries that gain four times the spread are kept, want 0.98 at least", better, got)
		}
	}
}

func TestATryAlwaysEnds(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	wild := func() float64 { return r.ExpFloat64() * 1000 }
	for range 2000 {
		if _, n := decide(Lower, 500, []float64{wild(), wild(), wild(), wild(), wild()}, wild, wild); n > 2*rounds {
			t.Fatalf("measured %d times, want %d at most", n, 2*rounds)
		}
	}
}

func TestReachedIsAtTheTargetOrPastIt(t *testing.T) {
	for _, c := range []struct {
		better        Better
		target, value float64
		want          bool
	}{{Lower, 5, 5, true}, {Lower, 5, 4, true}, {Lower, 5, 6, false}, {Higher, 5, 6, true}, {Higher, 5, 4, false}} {
		if got := Reached(c.better, c.target, c.value); got != c.want {
			t.Errorf("%s is better, target %v, value %v: %v", c.better, c.target, c.value, got)
		}
	}
}
