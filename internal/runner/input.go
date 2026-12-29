package runner

import (
	"fmt"
	"os"
	"sync"
)

// programInput is a program's standard input as its talk writes it
// (agent.Input). Lines are queued and written by a goroutine of their own
// (write), so what reads the program's output never waits for the program
// to read its input: a program that waits on the one while Quadit waits on
// the other would hold both up for good. A program that reads nothing, or
// something it started that holds the pipe, holds nothing up either: cut
// ends a write still going.
type programInput struct {
	pipe    *os.File
	closing sync.Once

	mu    sync.Mutex
	more  *sync.Cond
	lines [][]byte
	over  bool // nothing more is taken
}

func newProgramInput(pipe *os.File) *programInput {
	in := &programInput{pipe: pipe}
	in.more = sync.NewCond(&in.mu)
	return in
}

// WriteLine queues a line.
func (in *programInput) WriteLine(line []byte) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if !in.over {
		in.lines = append(in.lines, append(line, '\n'))
		in.more.Signal()
	}
}

// Close lets go of the input once every line queued was written.
func (in *programInput) Close() {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.over = true
	in.more.Signal()
}

// next is the next line to write, waited for; false once there is none and
// none will come.
func (in *programInput) next() ([]byte, bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	for len(in.lines) == 0 && !in.over {
		in.more.Wait()
	}
	if len(in.lines) == 0 {
		return nil, false
	}
	line := in.lines[0]
	in.lines = in.lines[1:]
	return line, true
}

// write writes the lines as they come, until Close or cut, then closes the
// pipe. An error is a line the program did not take whole: it ended, or was
// let go of. A line cut short is none of its protocol's, so it acts on no
// part of one.
func (in *programInput) write() error {
	defer in.shut()
	for {
		line, ok := in.next()
		if !ok {
			return nil
		}
		if n, err := in.pipe.Write(line); err != nil {
			in.Close()
			return fmt.Errorf("the program did not take all it was given (%d of a line's %d bytes): %w", n, len(line), err)
		}
	}
}

// cut lets go of the input now, whatever waits: the attempt ended.
func (in *programInput) cut() {
	in.mu.Lock()
	in.over, in.lines = true, nil
	in.more.Signal()
	in.mu.Unlock()
	in.shut()
}

func (in *programInput) shut() { in.closing.Do(func() { in.pipe.Close() }) }
