package server

// Heavy work a request starts, a few at a time.

import "context"

// turns lets a few of one kind of heavy work run at once: decoding a large
// image for its preview, ffmpeg making a clip's sheet of stills, a headless
// browser taking a picture. Each holds hundreds of megabytes or a process
// while it runs, so a burst of them would take the server's memory. The
// rest wait their turn while their request lasts, as a caller of these
// waits for the answer anyway; none is refused for being one too many.
type turns chan struct{}

// newTurns makes turns for at most atOnce at a time.
func newTurns(atOnce int) turns { return make(turns, atOnce) }

// take waits for a turn, or gives ctx's error when it ends first.
func (t turns) take(ctx context.Context) error {
	select {
	case t <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// give ends a turn taken.
func (t turns) give() { <-t }

// How many of each kind of heavy work run at once. A preview decodes an
// image of up to 60 million pixels, 240 MB; a sheet is an ffmpeg process;
// a picture is a Chrome. Two of each is about a gigabyte at the worst, and
// keeps a second upload or render from waiting behind the first.
const (
	previewsAtOnce = 2
	sheetsAtOnce   = 2
	picturesAtOnce = 2
)
