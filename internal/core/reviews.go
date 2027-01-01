// Reviews: another agent checks a task's change before it merges.

package core

// Which changes are reviewed before they merge (ProjectSettings.Review).
const (
	ReviewWhenAsked = ""      // only one somebody asked it of
	ReviewLarge     = "large" // every change but a small one
	ReviewEvery     = "every"
)

// ReviewRules are every value of ProjectSettings.Review.
var ReviewRules = []string{ReviewWhenAsked, ReviewLarge, ReviewEvery}

// What was said of one task (Task.Review); "" leaves it to the project.
const (
	ReviewYes = "yes"
	ReviewNo  = "no"
)

// ReviewSmallDefault is how many added and removed lines a small change
// has at most, in a project that does not say; ReviewSmallMost the most
// one may say.
const (
	ReviewSmallDefault = 20
	ReviewSmallMost    = 10_000
)

// ReviewRounds is how many versions of a change are reviewed in a row
// before a person is asked.
const ReviewRounds = 3

// The most a reviewer notes beside what holds a change up: more would be a
// second review nobody asked for.
const (
	ReviewNotesMost    = 3
	ReviewNoteTextMost = 300
)

// SmallLines is how many lines a small change of the project has at most.
func (s *ProjectSettings) SmallLines() int {
	if s == nil || s.ReviewSmall == 0 {
		return ReviewSmallDefault
	}
	return s.ReviewSmall
}

// ReviewRule is which changes of the project are reviewed.
func (s *ProjectSettings) ReviewRule() string {
	if s == nil {
		return ReviewWhenAsked
	}
	return s.Review
}

// Where a review stands (Review.State).
const (
	ReviewAsked      = "asked"      // its reviewer is at it, or about to be
	ReviewPassed     = "passed"     // this version may merge
	ReviewNeedsFix   = "needs_fix"  // it went back to the agent that made it
	ReviewFailed     = "failed"     // it could not be carried out (Reason)
	ReviewSuperseded = "superseded" // no longer needed: another version, the task opened again, or nobody wants it
)

// ReviewStates are every state of a review.
var ReviewStates = []string{ReviewAsked, ReviewPassed, ReviewNeedsFix, ReviewFailed, ReviewSuperseded}

// A reviewer's verdict (Review.Verdict); "" until it gave one.
const (
	VerdictPass = "pass"
	VerdictFix  = "fix"
)

// Why a change is reviewed, or is not (Review.Why, and the reads').
const (
	ReviewWhyAsked = "asked" // said of the task itself
	ReviewWhyGoal  = "goal"  // said of the goal the task belongs to
	ReviewWhyEvery = "every" // the project reviews every change
	ReviewWhyLarge = "large" // the project reviews all but small ones
	ReviewWhyFix   = "fix"   // an earlier version of it was reviewed
	ReviewWhySmall = "small" // not reviewed: a small change
	ReviewWhyNone  = "none"  // not reviewed: nobody asked
)

// ReviewWhys are every reason above.
var ReviewWhys = []string{ReviewWhyAsked, ReviewWhyGoal, ReviewWhyEvery, ReviewWhyLarge, ReviewWhyFix, ReviewWhySmall, ReviewWhyNone}

// Why a review could not be carried out (Review.Reason, state failed).
const (
	ReviewStopped     = "stopped"     // a person stopped it
	ReviewInterrupted = "interrupted" // Quadit stopped under it, and waits for a person
	ReviewNoVerdict   = "no_verdict"  // the reviewer ended without a verdict, twice
)

// Review is another agent's check of one version (Head) of a task's
// change, before it merges.
type Review struct {
	ID          string `json:"id" db:"id"`
	WorkspaceID string `json:"-" db:"workspace_id"`
	TaskID      string `json:"task_id" db:"task_id"`
	WorktreeID  string `json:"worktree_id" db:"worktree_id"`
	Head        string `json:"head" db:"head"`
	Round       int    `json:"round" db:"round"` // 1, and one more for each fix reviewed after it
	ReviewerID  string `json:"reviewer_id" db:"reviewer_id"`
	BuilderID   string `json:"builder_id" db:"builder_id"`
	AskedBy     string `json:"asked_by" db:"asked_by"` // the person its runs are for
	Why         string `json:"why" db:"why"`
	State       string `json:"state" db:"state"`
	// Verdict is what the reviewer said, taken as its run ends: until then
	// the review is still asked.
	Verdict   string `json:"verdict,omitempty" db:"verdict"`
	MessageID string `json:"message_id,omitempty" db:"message_id,null"` // what it wrote
	// Notes hold nothing up and are nobody's work: a person may read them.
	Notes      []string `json:"notes,omitempty" db:"notes,json"`
	Reason     string   `json:"reason,omitempty" db:"reason"`
	CreatedAt  int64    `json:"created_at" db:"created_at"`
	EndedAt    int64    `json:"ended_at,omitempty" db:"ended_at,null"`
	UpdatedSeq int64    `json:"updated_seq" db:"updated_seq"`
}
