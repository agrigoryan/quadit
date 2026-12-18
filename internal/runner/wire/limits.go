// The cuts of what an item of a transcript carries, and how much of them
// a runner holds: the server refuses more, and memory is bounded by them.

package wire

// The cuts of what an item carries: a server refuses more, and memory is
// bounded by them.
const (
	MaxTitle      = 200      // characters
	MaxTextBody   = 64 << 10 // the agent's words, a subagent's answer: the start kept
	MaxOutputBody = 4 << 10  // a command's output, any other tool's: the end kept
	MaxDiffBody   = 16 << 10 // an edit's diff: the start kept
	MaxMetaPath   = 1 << 10
	MaxItemsWrite = 100 // items in one write
	// MaxMeta is the most an item's meta may weigh as JSON: the server
	// takes 4 KiB, after it blanked the tokens of its path.
	MaxMeta = 3 << 10
	// MaxWriteBytes is the most a write may weigh as JSON: the server
	// reads a body of 16 MiB at most.
	MaxWriteBytes = 15 << 20
	// MaxOrdinal is the highest ordinal the server takes. The last is
	// kept for the notice that the transcript is full.
	MaxOrdinal = 10_000_000
	// MaxCount is the most a count the server takes may be (tokens,
	// lines, milliseconds, a cost): 2^53, read exactly as a float.
	MaxCount = 1 << 53
	// MaxHeld is the most bytes of items not yet sent that are kept: past
	// it the oldest that ended are let go of, and a notice says how many.
	MaxHeld = 16 << 20
	// MaxOpen is the most tool calls and subagents kept as running: past
	// it the ones kept are forgotten (their ends not known here), and are
	// held no longer than the server takes them.
	MaxOpen = 1024
	// MaxGrowing is the most of a text still being said that is kept as
	// it came, before it is masked and cut to MaxTextBody.
	MaxGrowing = 2 * MaxTextBody
)
