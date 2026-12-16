// Reading a program's output a line at a time: its standard output as the
// protocol (StreamReader), its standard error and its error events for
// the words an attempt that did not end well is classified by.

package runner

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
// (EvUnreadable), but the run goes on.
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

// tail keeps the end of what is added, up to keptStderr bytes.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) add(line []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(append(t.buf, line...), '\n')
	if len(t.buf) > keptStderr {
		t.buf = t.buf[len(t.buf)-keptStderr:]
	}
}

func (t *tail) bytes() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]byte(nil), t.buf...)
}
