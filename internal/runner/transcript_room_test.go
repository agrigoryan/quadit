package runner

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// R27: texts still being said, past the cap all together, do not keep the
// program's lines waiting once all of them was written: what is kept to
// be masked whole is not what waits for the sender.
func TestTextsBeingSaidPastTheCapDoNotWaitOnceWritten(t *testing.T) {
	t.Parallel()
	tr := newTestTranscript()
	text := strings.Repeat("x", wire.MaxGrowing)
	for i := range maxBuffered/wire.MaxGrowing + 2 {
		tr.said([]agent.Event{agent.TextGrew{ID: "b" + strconv.Itoa(i), Text: text}})
	}
	for {
		batch, ok := tr.take()
		if !ok {
			break
		}
		tr.sent(batch)
	}
	waited := make(chan struct{})
	go func() {
		tr.waitRoom()
		close(waited)
	}()
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		tr.close()
		t.Fatal("the lines wait though everything was written")
	}
}
