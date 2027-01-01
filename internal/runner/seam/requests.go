package seam

import "github.com/agrigoryan/quadit/internal/runner/place"

// The arguments of each kind of request (Request.Args, JSON) and the
// bodies of their answers (Answer.Body, JSON).

// The states of an answer.
const (
	AnswerDone    = "done"
	AnswerRefused = "refused"
)

// The reasons of a refused answer the holder gives.
const (
	AnswerInUse       = "in_use"      // a place's lock is busy (source_*)
	AnswerStillHeld   = "still_held"  // a quarantined group is not gone
	AnswerBusy        = "busy"        // the chat folder's lock is busy
	AnswerInterrupted = "interrupted" // the holder stopped before it was done
	AnswerBadArgs     = "bad_args"    // the arguments cannot be read
	AnswerUnreadable  = "unreadable"  // what was to be read could not be
)

// SourceArgs are a source_set's, source_clear's or source_repin's: the
// place asked (set: the new one; repin and clear: the current one), and
// what of the current place the exclusive presence tries are taken on.
type SourceArgs struct {
	Source      string   `json:"source"`
	Kind        string   `json:"kind,omitempty"`          // ""/"local" or "git"
	NewSourceID string   `json:"new_source_id,omitempty"` // pre-allocated UUID for a server-managed git clone
	URL         string   `json:"url,omitempty"`           // remote git URL when kind == "git"
	Subfolder   string   `json:"subfolder,omitempty"`     // optional relative subfolder inside repo
	Path        string   `json:"path"`
	Mode        string   `json:"mode"`
	Base        string   `json:"base,omitempty"`
	Main        string   `json:"main,omitempty"`  // the current place's checkout; "" none
	Trees       []string `json:"trees,omitempty"` // the current place's live trees, by id
}

// QuarantineArgs are a quarantine_clear's: the group record by its id,
// and whether its members are signaled first (stop).
type QuarantineArgs struct {
	Record string `json:"record"`
	Stop   bool   `json:"stop"`
}

// StillHeld is a quarantine_clear refused still_held: what remains.
type StillHeld struct {
	Processes []HeldProcess `json:"processes"`
	// Unreadable are the group records of the agents' groups folder that
	// cannot be read, by their file's name (never what is in it): while
	// one is, every quarantine stays, everything held.
	Unreadable []string `json:"unreadable,omitempty"`
}

// HeldProcess is a process that keeps a group from being gone.
type HeldProcess struct {
	PID     int    `json:"pid"`
	Command string `json:"command"`
}

// SignInArgs are a sign_in's: the program to sign in.
type SignInArgs struct {
	Program string `json:"program"`
}

// SignInDone is a sign_in's answer: whether the program was signed in once
// its own sign-in had ended.
type SignInDone struct {
	SignedIn bool `json:"signed_in"`
}

// TreeArgs are a tree_inspect's.
type TreeArgs struct {
	Tree      string   `json:"tree"`
	Version   int64    `json:"version"`
	Source    OpSource `json:"source"`
	Branch    string   `json:"branch"`
	Isolation string   `json:"isolation,omitempty"`
}

// TreeSeen is a tree_inspect's answer: the facts, and what Observed made
// of them (none on a lost tree, which is not observed).
type TreeSeen struct {
	Disk  Disk                `json:"disk,omitempty"`
	Facts place.WorktreeFacts `json:"facts"`
}

// OpCloseArgs are an op_close's: the operation, its checkout, and the
// head the tip is read for.
type OpCloseArgs struct {
	Op     string   `json:"op"`
	Source OpSource `json:"source"`
	Head   string   `json:"head"`
}

// TipRead is an op_close's answer: the base tip read in the checkout,
// and whether it contains the head.
type TipRead struct {
	Tip      string `json:"tip"`
	Contains bool   `json:"contains"`
}

// Leftovers is a leftovers answer: the entries of work/, removed/ and
// chats/, for the engine to keep those no row names.
type Leftovers struct {
	Entries []Leftover `json:"entries"`
}

// Leftover is one entry: its path, its size (a folder's: its entries',
// walked without following links) and its modification time (Unix
// milliseconds).
type Leftover struct {
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
}
