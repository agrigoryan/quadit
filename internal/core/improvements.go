// Improvements: a number an agent makes better, try by try.

package core

// Better is which way a number gets better.
type Better string

// The two ways a number gets better.
const (
	LowerIsBetter  Better = "lower"
	HigherIsBetter Better = "higher"
)

// Betters are both ways.
var Betters = []Better{LowerIsBetter, HigherIsBetter}

// Gain is how much better now is than was, below 0 for worse.
func (b Better) Gain(was, now float64) float64 {
	if b == HigherIsBetter {
		return now - was
	}
	return was - now
}

// ImproveLimits are when an improvement ends by itself. An agent suggests
// them before it starts; only a person sets them.
type ImproveLimits struct {
	// Endless has it go on until a person stops it: no other limit holds.
	Endless bool `json:"endless,omitempty"`
	// Target is the number it is to reach, nil for as good as it gets.
	Target *float64 `json:"target,omitempty"`
	// Tries is how many tries it makes at most.
	Tries int `json:"tries,omitempty"`
	// Minutes is how long it works at most: time spent waiting, for a usage
	// limit to pass or a computer to wake, is not counted.
	Minutes int `json:"minutes,omitempty"`
}

// What an improvement's limits are when nobody says, and may be at most.
const (
	ImproveTries       = 30
	ImproveMinutes     = 8 * 60
	ImproveTriesMost   = 1000
	ImproveMinutesMost = 30 * 24 * 60
)

// ImproveStale is how many tries in a row without a gain end one that is not
// endless: it has run out of ideas.
const ImproveStale = 10

// Why an improvement ended.
const (
	ImproveReached   = "target"   // the number is at its target
	ImproveNoTries   = "tries"    // it made as many tries as it may
	ImproveNoTime    = "time"     // it worked as long as it may
	ImproveNoGain    = "no_gain"  // ImproveStale tries in a row gained nothing
	ImproveByPerson  = "person"   // a person stopped it
	ImproveNotViable = "unusable" // it could not be measured any more
)

// ImproveEnds are every reason above.
var ImproveEnds = []string{ImproveReached, ImproveNoTries, ImproveNoTime, ImproveNoGain, ImproveByPerson, ImproveNotViable}

// ImproveProgress is how far an improvement is.
type ImproveProgress struct {
	Best     float64 // what the best version so far measures
	Tries    int     // how many tries ended
	Stale    int     // how many of the last ones in a row gained nothing
	WorkedMS int64   // how long it worked
}

// Over is which of the limits ends an improvement that is as far as p, "" for
// none: it goes on.
func (l ImproveLimits) Over(better Better, p ImproveProgress) string {
	switch {
	case l.Endless:
		return ""
	case l.Target != nil && better.Gain(*l.Target, p.Best) >= 0:
		return ImproveReached
	case p.Tries >= l.Tries:
		return ImproveNoTries
	case p.WorkedMS >= int64(l.Minutes)*60_000:
		return ImproveNoTime
	case p.Stale >= ImproveStale:
		return ImproveNoGain
	}
	return ""
}
