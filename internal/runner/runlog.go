package runner

import (
	"io"
	"os"
	"path/filepath"
	"sync"
)

// runLog is a run's log, <dir>/<run id>.log: what its program printed, a
// line each, marked with the output it came on. It is the only full record
// of a program's output, and it stays on the person's computer.
type runLog struct {
	mu      sync.Mutex
	f       *os.File
	written int64
}

// maxRunLog is the most a run's log holds; past it, one line says so and
// the rest is not kept (it is still read).
const maxRunLog = 16 << 20

// openRunLog opens the log of a run in dir, to add to it: a run's log is
// one for all its attempts. A log that cannot be opened is one that keeps
// nothing; the run works the same.
func openRunLog(dir, run string) *runLog {
	_ = os.MkdirAll(dir, 0o700) // no folder: the run has no log, and works the same
	f, err := os.OpenFile(filepath.Join(dir, run+".log"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return &runLog{}
	}
	l := &runLog{f: f}
	if st, err := f.Stat(); err == nil {
		l.written = st.Size()
	}
	return l
}

// Line adds a line of text, after its mark ("out", "err", "attempt").
func (l *runLog) Line(mark, text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil || l.written > maxRunLog {
		return
	}
	line := mark + " " + text + "\n"
	if l.written += int64(len(line)); l.written > maxRunLog {
		line = "log (the rest of this run's output is not kept: the log is full)\n"
	}
	_, _ = io.WriteString(l.f, line) // a log line lost loses nothing else
}

// Close closes the log.
func (l *runLog) Close() {
	if l.f != nil {
		l.f.Close()
	}
}
