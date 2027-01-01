// The talk with a program: what a runner writes on its standard input and
// what it reads on its standard output, both lines of the program's own
// protocol. Each program's file holds its half of it (claude.go, codex.go, antigravity.go).

package agent

import "encoding/json"

// Talk is one attempt's talk with its program. It is told each line the
// program prints and says what it means (Line), and it alone writes to the
// program and lets go of its input: a program given no more input ends once
// its work is done, so when a run is over is each program's protocol to say.
// Its calls are made one at a time.
type Talk interface {
	// Begin writes what starts the run: whatever the protocol asks first,
	// then the prompt, now or once the program answered.
	Begin(prompt Message)
	// Line reads a line; one not in UTF-8, or not of the protocol's form,
	// is unreadable (UnreadableLine) and is as a line lost.
	Line(line []byte) []Event
	// Lost says a line came that could not be read (too long): whatever
	// it was, it may have been the end's frame, so what an earlier frame
	// said of the end does not hold unless a later one says it again.
	Lost()
	// Say gives the program a message while it works: false when its work
	// is over, and nothing was written. Once the program says that it took
	// the message, Line tells it (MessageTaken); one it never says so of may
	// or may not have reached the agent. A message that comes as the turn
	// ends begins another turn, whose answer is added to the run's.
	Say(m Message) bool
	// End is called once the program has exited and its output is drained,
	// with its exit status (-1: ended by a signal) and its standard error,
	// and gives the outcome.
	End(exit int, stderr []byte) Outcome
}

// Message is a text given to a program: the prompt, or one while it works.
// ID is a UUID the runner makes for this one giving of it, never used
// again: a program says it again when it takes the message, and Claude Code
// passes over one whose id its session already has, saying it took it and
// doing nothing (2.1.348).
type Message struct {
	ID, Text string
	// Check says it is Quadit's own word on what the agent waits for, not a
	// person's: what the agent said before it, waiting, is no answer.
	Check bool
}

// Input is a program's standard input as a Talk writes it. Neither call
// waits for the program to read.
type Input interface {
	// WriteLine writes a line; after Close, nothing.
	WriteLine(line []byte)
	// Close lets go of the input once what was written before has gone.
	Close()
}

// writeJSON writes v as a line.
func writeJSON(in Input, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		panic("a line of a program's protocol does not encode: " + err.Error()) // built of plain texts and maps
	}
	in.WriteLine(raw)
}
