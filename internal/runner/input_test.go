package runner

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func inputPipe(t *testing.T) (*programInput, *os.File) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	in := newProgramInput(write)
	t.Cleanup(func() { in.cut(); read.Close() })
	return in, read
}

// What a talk writes reaches the program whole and in order, more than a
// pipe holds of it too, and the program meets its input's end only after.
func TestAnInputIsWrittenWholeThenClosed(t *testing.T) {
	t.Parallel()
	in, read := inputPipe(t)
	done := make(chan error, 1)
	go func() { done <- in.write() }()
	long := strings.Repeat("x", 1<<20)
	in.WriteLine([]byte("one"))
	in.WriteLine([]byte(long)) // nobody reads yet: the writer of lines does not wait
	in.Close()
	in.WriteLine([]byte("after its end"))
	got, err := io.ReadAll(read)
	if err != nil || string(got) != "one\n"+long+"\n" {
		t.Fatalf("read %d bytes, %v", len(got), err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// A program that never reads holds nothing up: cut ends the write under
// way, which says so; one that is gone does too.
func TestAnInputNotReadIsLetGoOf(t *testing.T) {
	t.Parallel()
	for name, letGo := range map[string]func(in *programInput, read *os.File){
		"cut":             func(in *programInput, _ *os.File) { in.cut() },
		"the reader gone": func(_ *programInput, read *os.File) { read.Close() },
	} {
		in, read := inputPipe(t)
		done := make(chan error, 1)
		go func() { done <- in.write() }()
		in.WriteLine([]byte(strings.Repeat("x", 1<<20)))
		time.Sleep(20 * time.Millisecond) // the pipe is full
		letGo(in, read)
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s: a line not taken whole was not said", name)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: still writing", name)
		}
	}
}
