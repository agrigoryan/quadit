package agent

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

func TestALineTooLongIsSaidDiscarded(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", maxLine+10)
	var got []bool
	EachLine(strings.NewReader("ok\n"+long+"\nafter\n"), func(_ []byte, discarded bool) { got = append(got, discarded) })
	if !slices.Equal(got, []bool{false, true, false}) {
		t.Fatalf("got %v", got)
	}
}

func TestLinesAreGivenWithoutTheirBreaks(t *testing.T) {
	t.Parallel()
	var got []string
	EachLine(strings.NewReader("one\r\ntwo\n\nlast"), func(line []byte, _ bool) { got = append(got, string(line)) })
	if !slices.Equal(got, []string{"one", "two", "", "last"}) {
		t.Fatalf("got %q", got)
	}
}

func TestATailKeepsTheEndOfWhatWasAdded(t *testing.T) {
	t.Parallel()
	var kept Tail
	kept.Add([]byte("first"))
	kept.Add(bytes.Repeat([]byte("x"), keptStderr))
	kept.Add([]byte("last"))
	got := kept.Bytes()
	if len(got) != keptStderr || !bytes.HasSuffix(got, []byte("x\nlast\n")) || bytes.Contains(got, []byte("first")) {
		t.Fatalf("kept %d bytes ending %q", len(got), got[max(0, len(got)-20):])
	}
}
