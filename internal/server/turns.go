package server

// Heavy work a request starts, a few at a time.

import (
	"context"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
)

// turns lets a few of one kind of heavy work run at once: decoding a large
// image for its preview, ffmpeg making a clip's sheet of stills, a headless
// browser taking a picture. Each holds hundreds of megabytes or a process
// while it runs, so a burst of them would take the server's memory. The
// rest wait their turn while their request lasts, and at most a while: one
// that does not get a turn by then is told the server is busy
// (auth.ErrBusy, a 503 with Retry-After), so a flood of them does not keep
// every caller waiting without end.
type turns struct {
	free chan struct{}
	wait time.Duration
}

// newTurns makes turns for at most atOnce at a time, each waited for at
// most wait.
func newTurns(atOnce int, wait time.Duration) turns {
	return turns{free: make(chan struct{}, atOnce), wait: wait}
}

// take waits for a turn, or gives ctx's error when it ends first, or
// auth.ErrBusy after the wait.
func (t turns) take(ctx context.Context) error {
	timer := time.NewTimer(t.wait)
	defer timer.Stop()
	select {
	case t.free <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return auth.ErrBusy
	}
}

// give ends a turn taken.
func (t turns) give() { <-t.free }

// How many of each kind of heavy work run at once. A preview decodes an
// image of up to 60 million pixels, 240 MB; a sheet is an ffmpeg process;
// a picture is a Chrome. Two of each is about a gigabyte at the worst, and
// keeps a second upload or render from waiting behind the first.
const (
	previewsAtOnce = 2
	sheetsAtOnce   = 2
	picturesAtOnce = 2
)

// busyWait is how long a request waits for a turn at heavy work, or to
// check a password, before it is told the server is busy (Config.BusyWait).
const busyWait = 10 * time.Second
