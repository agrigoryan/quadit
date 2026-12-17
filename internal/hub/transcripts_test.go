package hub

import (
	"testing"
)

// moved says whether ch holds a wake-up, taking it.
func moved(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestAFollowerHearsItsRunMoveAndNoOther(t *testing.T) {
	tr := NewTranscripts()
	ch, stop := tr.Follow("r1")
	defer stop()
	tr.Moved("r2")
	if moved(ch) {
		t.Fatal("woken by another run")
	}
	tr.Moved("r1")
	if !moved(ch) {
		t.Fatal("not woken by its run")
	}
	if moved(ch) {
		t.Fatal("one move woke it twice")
	}
}

// A writer never waits for a follower: moves that come while the follower
// is busy are one wake-up, there when it looks.
func TestMovesWhileAFollowerIsBusyNeverWaitAndAreOneWakeUp(t *testing.T) {
	tr := NewTranscripts()
	ch, stop := tr.Follow("r1")
	defer stop()
	for range 1000 {
		tr.Moved("r1")
	}
	if !moved(ch) || moved(ch) {
		t.Fatal("a busy follower's moves are not one wake-up")
	}
}

func TestAFollowerThatStoppedIsForgotten(t *testing.T) {
	tr := NewTranscripts()
	a, stopA := tr.Follow("r1")
	b, stopB := tr.Follow("r1")
	stopA()
	tr.Moved("r1")
	if moved(a) || !moved(b) {
		t.Fatal("a follower that stopped was woken, or one still following was not")
	}
	stopB()
	stopB() // stopping twice is no harm
	if n := len(tr.followers); n != 0 {
		t.Fatalf("%d runs still kept with no one following", n)
	}
}
