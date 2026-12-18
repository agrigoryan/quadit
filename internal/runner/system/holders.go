package system

import "errors"

// HeldBy is a process that keeps a group from being gone: a member of
// its id, or a holder of its hold file. Start is the kernel's start of it
// (ProcessStart's), read with it, so that it is signaled only while it is
// still that process.
type HeldBy struct {
	PID     int
	Start   string
	Command string
}

// ErrCannotList is a system where the holders of a file cannot be found:
// none is signaled, and the proofs decide (a holder keeps the hold
// locked, so the group is never taken for gone).
var ErrCannotList = errors.New("the processes that hold a file cannot be found on this system")
