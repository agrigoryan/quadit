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

// Where an improvement stands (Improvement.State).
const (
	ImprovePreparing = "preparing" // its agent works out how to measure
	ImproveAsked     = "asked"     // a person is asked to approve that
	ImproveRunning   = "running"
	ImproveEnded     = "ended" // Improvement.EndedFor says why
)

// ImproveStates are every state above.
var ImproveStates = []string{ImprovePreparing, ImproveAsked, ImproveRunning, ImproveEnded}

// Improvement is a task whose agent makes a number better, try by try. The
// task has its agent, model, branch, review and merge; this is what is
// measured, how far it got and when it ends.
type Improvement struct {
	ID          string `json:"id" db:"id"`
	WorkspaceID string `json:"-" db:"workspace_id"`
	TaskID      string `json:"task_id" db:"task_id"`
	// PersonID is who it is for: its runs are theirs, and they are asked.
	PersonID string `json:"person_id" db:"person_id"`
	State    string `json:"state" db:"state"`
	EndedFor string `json:"ended_for,omitempty" db:"ended_for"`
	// Measure is how it is measured as a person approved it, nil until then;
	// Asked is what waits for their word. The approved one holds meanwhile.
	Measure *Measure    `json:"measure,omitempty" db:"measure,json"`
	Asked   *ImproveAsk `json:"asked,omitempty" db:"asked,json"`
	// Limits are what it ends at, a person's to change while it runs.
	Limits ImproveLimits `json:"limits" db:"limits,json"`
	// StartHead is the commit it started from and Start what that measured.
	StartHead string    `json:"start_head,omitempty" db:"start_head"`
	Start     []float64 `json:"start,omitempty" db:"start_values,json"`
	// BestTryID is the last try kept, "" while the start is still the best.
	BestTryID string `json:"best_try_id,omitempty" db:"best_try_id,null"`
	// WorkedMS is how long it worked, waiting not counted.
	WorkedMS   int64 `json:"worked_ms,omitempty" db:"worked_ms"`
	CreatedAt  int64 `json:"created_at" db:"created_at"`
	StartedAt  int64 `json:"started_at,omitempty" db:"started_at,null"`
	EndedAt    int64 `json:"ended_at,omitempty" db:"ended_at,null"`
	UpdatedSeq int64 `json:"updated_seq" db:"updated_seq"`
}

// Measure is what an improvement measures, and how. Quadit keeps the script
// and runs it: the agent that makes the tries cannot change it.
type Measure struct {
	What   string `json:"what"`           // in a person's words: "time to open the board"
	Unit   string `json:"unit,omitempty"` // "ms"
	Better Better `json:"better"`
	Script string `json:"script"`
	// Always is what must stay true whatever the number does, in words; the
	// script checks it.
	Always []string `json:"always,omitempty"`
}

// ImproveAsk is a measure put to a person on a decision, with the limits its
// agent suggests and, in a sentence, why those.
type ImproveAsk struct {
	Measure    Measure       `json:"measure"`
	Limits     ImproveLimits `json:"limits"`
	Why        string        `json:"why,omitempty"`
	DecisionID string        `json:"decision_id"`
}

// Where a try stands (Try.State).
const (
	TryChanging  = "changing"  // its agent is at it
	TryMeasuring = "measuring" // Quadit checks and measures it
	TryKept      = "kept"
	TryUndone    = "undone" // no better than the best
	TryBroken    = "broken" // something that must stay true did not, or it gave no number
	TryCutOff    = "cut_off"
)

// TryStates are every state above.
var TryStates = []string{TryChanging, TryMeasuring, TryKept, TryUndone, TryBroken, TryCutOff}

// Try is one idea of an improvement: changed, measured, then kept or undone.
type Try struct {
	ID            string `json:"id" db:"id"`
	WorkspaceID   string `json:"-" db:"workspace_id"`
	ImprovementID string `json:"improvement_id" db:"improvement_id"`
	TaskID        string `json:"task_id" db:"task_id"` // the improvement's
	N             int    `json:"n" db:"n"`             // 1 for the first
	AgentID       string `json:"agent_id" db:"agent_id"`
	State         string `json:"state" db:"state"`
	// Idea is what its agent tried and Lesson what it learned, in its words.
	Idea   string `json:"idea,omitempty" db:"idea"`
	Lesson string `json:"lesson,omitempty" db:"lesson"`
	// Head is its commit, kept whether or not the try is.
	Head string `json:"head,omitempty" db:"head"`
	// Values are what it measured and BestValues what the best version did
	// beside it.
	Values     []float64 `json:"values,omitempty" db:"measured,json"`
	BestValues []float64 `json:"best_values,omitempty" db:"best_measured,json"`
	Note       string    `json:"note,omitempty" db:"note"` // what broke
	CreatedAt  int64     `json:"created_at" db:"created_at"`
	EndedAt    int64     `json:"ended_at,omitempty" db:"ended_at,null"`
	UpdatedSeq int64     `json:"updated_seq" db:"updated_seq"`
}
