// Reading a program's output a line at a time: its standard output as the
// protocol (StreamReader), its standard error and its error events for
// the words an attempt that did not end well is classified by.

package agent

import (
	"bufio"
	"errors"
	"io"
	"strings"
	"sync"
)

// maxLine is the longest output line read as the protocol; a longer one
// is passed over (it still counts as output).
const maxLine = 16 << 20

// EachLine calls each for every line read from rd, without its line
// break, until rd ends. A line longer than 16 MiB is given empty, and said
// discarded: it may have been a tool's, so the attempt is not repeated
// (evUnreadable), but the run goes on.
func EachLine(rd io.Reader, each func(line []byte, discarded bool)) {
	br := bufio.NewReaderSize(rd, 64<<10)
	var line []byte
	tooLong := false
	for {
		chunk, err := br.ReadSlice('\n')
		if !tooLong {
			line = append(line, chunk...)
			if len(line) > maxLine {
				tooLong, line = true, line[:0]
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if len(line) > 0 || tooLong || len(chunk) > 0 {
			each([]byte(strings.TrimRight(string(line), "\r\n")), tooLong)
		}
		line, tooLong = line[:0], false
		if err != nil {
			return
		}
	}
}

// keptStderr is how much of the end of a program's standard error, or of
// its error events, is kept to read its error words in.
const keptStderr = 64 << 10

// Tail keeps the end of what is added, up to keptStderr bytes.
type Tail struct {
	mu  sync.Mutex
	buf []byte
}

// Add adds a line.
func (t *Tail) Add(line []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(append(t.buf, line...), '\n')
	if len(t.buf) > keptStderr {
		t.buf = t.buf[len(t.buf)-keptStderr:]
	}
}

// Bytes is what is kept.
func (t *Tail) Bytes() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]byte(nil), t.buf...)
}

// OutputLine is one line of the protocol's output as read: its text, or,
// discarded, a line too long to read.
type OutputLine struct {
	Text      []byte
	Discarded bool
}

// maxQueued is the most bytes of lines read and not yet acted on: past
// it, the reading waits (and so does the program, once the pipe is full).
const maxQueued = 2 * maxLine

// maxQueuedLines is the most lines waiting, so that empty lines are not
// free.
const maxQueuedLines = 64 << 10

// LineQueue holds the lines read and not yet acted on, up to most bytes:
// what a line leads to holds back the reading of the pipe only that far.
type LineQueue struct {
	mu     sync.Mutex
	more   *sync.Cond // on mu: a line was added, or the queue ended
	room   *sync.Cond // on mu: a line was taken
	lines  []OutputLine
	queued int // the bytes of lines
	Most   int // bytes
	// MostLines is the most lines queued, whatever their size.
	MostLines int
	ended     bool
	// waiting: a line waits for room; abandoned: the queue was let go of
	// (abandon), and dropped, lines were left in it or not taken.
	waiting, abandoned, dropped bool
}

// NewLineQueue is a queue of lines, empty.
func NewLineQueue() *LineQueue {
	q := &LineQueue{Most: maxQueued, MostLines: maxQueuedLines}
	q.more = sync.NewCond(&q.mu)
	q.room = sync.NewCond(&q.mu)
	return q
}

// Add queues a line, waiting while the queue is full (a line alone is
// always taken).
func (q *LineQueue) Add(line OutputLine) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for !q.abandoned && len(q.lines) > 0 && (q.queued+len(line.Text) > q.Most || len(q.lines) >= q.MostLines) {
		q.waiting = true
		q.room.Wait()
	}
	q.waiting = false
	if q.abandoned {
		q.dropped = true
		return
	}
	q.lines = append(q.lines, line)
	q.queued += len(line.Text)
	q.more.Signal()
}

// Abandon lets go of the queue: a reader waiting for room, and the one
// taking lines, are woken; nothing more is queued or given.
func (q *LineQueue) Abandon() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.abandoned, q.ended = true, true
	q.dropped = q.dropped || len(q.lines) > 0 || q.waiting
	q.lines = nil
	q.room.Broadcast()
	q.more.Broadcast()
}

// Full reports whether a line waits for room: output not yet read.
func (q *LineQueue) Full() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.waiting
}

// Lost reports whether lines were let go of unread (abandon).
func (q *LineQueue) Lost() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.dropped
}

// End says no line comes after those queued.
func (q *LineQueue) End() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.ended = true
	q.more.Signal()
}

// Next waits for the next line; false once every line was taken and the
// queue ended.
func (q *LineQueue) Next() (OutputLine, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.lines) == 0 && !q.ended {
		q.more.Wait()
	}
	if len(q.lines) == 0 || q.abandoned {
		return OutputLine{}, false
	}
	line := q.lines[0]
	q.lines[0] = OutputLine{} // let the queue's array go of it
	q.lines = q.lines[1:]
	q.queued -= len(line.Text)
	q.room.Signal()
	return line, true
}
