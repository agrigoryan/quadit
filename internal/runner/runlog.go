package runner

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// runLog is a run's log, <dir>/<run id>.log: what its program printed, a
// line each, marked with the output it came on. It is the only full record
// of a program's output, and it stays on the person's computer.
//
// It is written by a goroutine of its own: a line is queued and never
// waited for, so a slow disk holds up nothing of the run (its watchdog,
// its stop, its end); lines that find the queue full are left out, and
// how many is said once there is room again.
type runLog struct {
	mu      sync.Mutex // never held while anything is written
	queue   chan logItem
	closed  bool
	dropped int
	mask    func(string) string // every line is masked before it is queued (nil: none)
}

// logItem is a line to write, or a mark whose channel closes once all
// before it was written (flush).
type logItem struct {
	line    string
	flushed chan struct{}
}

// maxRunLog is the most a run's log holds; past it, one line says so and
// the rest is not kept (it is still read).
const maxRunLog = 16 << 20

// logQueued is how many lines wait to be written at most; logFlush, how
// long the run waits for them before its end, and when it closes the log.
const (
	logQueued = 4096
	logFlush  = time.Second
)

// openRunLog opens the log of a run in dir, to add to it: a run's log is
// one for all its attempts. A log that cannot be opened is one that keeps
// nothing; the run works the same.
func openRunLog(dir, run string, mask func(string) string) *runLog {
	_ = os.MkdirAll(dir, 0o700) // no folder: the run has no log, and works the same
	f, err := os.OpenFile(filepath.Join(dir, run+".log"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return &runLog{}
	}
	var written int64
	if st, err := f.Stat(); err == nil {
		written = st.Size()
	}
	l := &runLog{queue: make(chan logItem, logQueued), mask: mask}
	go writeLog(f, written, l.queue)
	return l
}

// writeLog writes what comes on queue to f until queue is closed, then
// closes f.
func writeLog(f *os.File, written int64, queue <-chan logItem) {
	defer f.Close()
	for item := range queue {
		if item.flushed != nil {
			close(item.flushed)
			continue
		}
		if written > maxRunLog {
			continue
		}
		line := item.line
		if written += int64(len(line)); written > maxRunLog {
			line = "log (the rest of this run's output is not kept: the log is full)\n"
		}
		_, _ = io.WriteString(f, line) // a log line lost loses nothing else
	}
}

// Line adds a line of text, after its mark ("out", "err", "attempt").
func (l *runLog) Line(mark, text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.queue == nil || l.closed {
		return
	}
	if l.mask != nil {
		text = l.mask(text)
	}
	if l.dropped > 0 {
		select {
		case l.queue <- logItem{line: fmt.Sprintf("log (%d lines left out: the disk was slow)\n", l.dropped)}:
			l.dropped = 0
		default:
		}
	}
	select {
	case l.queue <- logItem{line: mark + " " + text + "\n"}:
	default:
		l.dropped++
	}
}

// flush waits, for d at most, until every line queued before it is
// written.
func (l *runLog) flush(d time.Duration) {
	l.mu.Lock()
	if l.queue == nil || l.closed {
		l.mu.Unlock()
		return
	}
	flushed := make(chan struct{})
	select {
	case l.queue <- logItem{flushed: flushed}:
	default:
		flushed = nil // full: the disk is slow, and is not waited for
	}
	l.mu.Unlock()
	if flushed != nil {
		within(flushed, d)
	}
}

// Close writes what is queued, waiting for it a bounded while, and closes
// the log; what it did not wait for is written and the file closed after.
func (l *runLog) Close() {
	l.flush(logFlush)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.queue != nil && !l.closed {
		l.closed = true
		close(l.queue)
	}
}
