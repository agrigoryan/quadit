// Stopping a program with everything it started: its process group is
// sent a signal at a time, each given a while to work, until nothing of
// the group is left.

package runner

import "time"

// GroupSignal is a signal a ladder sends to a process group.
type GroupSignal int

// The signals a ladder sends, gentlest first. On Windows every one ends
// the group outright (ProcessGroup.Signal).
const (
	SigInterrupt GroupSignal = iota
	SigTerminate
	SigKill
)

// LadderStep is one signal of a ladder and how long it is given to work.
type LadderStep struct {
	Sig    GroupSignal
	Within time.Duration
}

// Ladders are the two ways a group is stopped, and how often a ladder
// looks whether the group is gone.
type Ladders struct {
	Stop  []LadderStep  // a member's stop, the idle watchdog, a time cap: the program is asked first
	Infra []LadderStep  // the runner stopping, or recovering what a runner left: quick
	Poll  time.Duration // how often a ladder looks whether the group is gone
}

// DefaultLadders are the ladders a runner uses.
func DefaultLadders() Ladders {
	return Ladders{
		Stop:  []LadderStep{{SigInterrupt, 10 * time.Second}, {SigTerminate, 5 * time.Second}, {SigKill, time.Second}},
		Infra: []LadderStep{{SigTerminate, 2 * time.Second}, {SigKill, time.Second}},
		Poll:  20 * time.Millisecond,
	}
}

// Ladder stops a process group: each step's signal to the whole group,
// then the step's time for the group to be gone, before the next. With
// exited, the group's leader is reaped by whoever closes it; without,
// someone else already reaped it. When hurry closes, the ladder gives way
// to the Infra ladder at once: the runner itself is stopping.
func (l Ladders) Ladder(group *ProcessGroup, steps []LadderStep, exited, hurry <-chan struct{}) {
	for _, step := range steps {
		group.Signal(step.Sig)
		deadline := time.Now().Add(step.Within)
		for {
			if !chanOpen(exited) && !group.Alive() {
				return
			}
			if !time.Now().Before(deadline) {
				break
			}
			select {
			case <-hurry:
				l.Ladder(group, l.Infra, exited, nil)
				return
			case <-time.After(l.Poll):
			}
		}
	}
}

// chanOpen reports whether ch is a channel not closed yet (nil: none, so
// not open).
func chanOpen(ch <-chan struct{}) bool {
	if ch == nil {
		return false
	}
	select {
	case <-ch:
		return false
	default:
		return true
	}
}
