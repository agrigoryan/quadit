// What a launcher says back of a program it was to start.

package system

import (
	"errors"
	"time"
)

// LaunchFolderMoved is what a launcher says back when the folder it is in
// is not the one it was given: it starts nothing then.
const LaunchFolderMoved = "folder"

// LaunchStalled is a launcher that said nothing within LaunchWithin: it
// may have started the program, or may yet, so the attempt goes on as if
// it did (its watchdog and its stop see to it); LaunchWithin bounds the
// wait.
const (
	LaunchStalled = "stalled"
	LaunchWithin  = 30 * time.Second
)

// ErrFolderMoved is a program not started: its folder is no longer the one
// added.
var ErrFolderMoved = errors.New("the folder is no longer the one added")
