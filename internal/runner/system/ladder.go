// Stopping a program with everything it started: its process group is
// sent a signal at a time, each given a while to work, until nothing of
// the group is left.

package system

import (
	"time"
)

// groupSignal is a signal a ladder sends to a process group.
type groupSignal int

// The signals a ladder sends, gentlest first. On Windows every one ends
// the group outright (ProcessGroup.signal).
const (
	SigInterrupt groupSignal = iota
	SigTerminate
	SigKill
)

// LadderStep is one signal of a ladder and how long it is given to work.
type LadderStep struct {
	Sig    groupSignal
	Within time.Duration
}

// Ladders are the ways a group is stopped, and how often a ladder looks
// whether the group is gone.
type Ladders struct {
	Stop  []LadderStep  // a member's stop, the idle watchdog: the program is asked first
	Infra []LadderStep  // the runner stopping, a lapsed claim, recovering what a runner left: quick
	Force []LadderStep  // a member's force stop: killed at once
	Poll  time.Duration // how often a ladder looks whether the group is gone
}

// LadderCut cuts a ladder short: once when closes, the ladder gives way
// at once to steps.
type LadderCut struct {
	When  <-chan struct{}
	Steps []LadderStep
}

// DefaultLadders are the ladders a runner uses.
func DefaultLadders() Ladders {
	return Ladders{
		Stop:  []LadderStep{{SigInterrupt, 10 * time.Second}, {SigTerminate, 5 * time.Second}, {SigKill, time.Second}},
		Infra: []LadderStep{{SigTerminate, 2 * time.Second}, {SigKill, time.Second}},
		Force: []LadderStep{{SigKill, 2 * time.Second}},
		Poll:  20 * time.Millisecond,
	}
}

// Ladder stops a process group: each step's signal to the whole group,
// then the step's time for the group to be gone, before the next. Each
// signal goes only to a group whose leader is still the process recorded.
// What the program started outside the group and left running as it ended
// is ended then (endLeft).
// With LeaderEnded, the leader is the runner's own, reaped once the
// ladder is done; without, it is not the runner's to reap. A cut that
// closes makes the ladder give way to its steps at once (the runner
// itself stopping, a force stop), the first cut given first. It says
// whether the group is gone: false when something of it may still run
// (its last step passed with the group there, or its leader could no
// longer be told).
func (l Ladders) Ladder(group *ProcessGroup, steps []LadderStep, leaderEnded <-chan struct{}, cuts ...LadderCut) bool {
	for _, step := range steps {
		if !group.Signal(step.Sig) {
			// Not sent: the group is gone, or it cannot be told (its
			// leader not the process recorded before any signal, its
			// members not to be read after).
			return group.gone()
		}
		deadline := time.Now().Add(step.Within)
		for {
			if !ChanOpen(leaderEnded) {
				group.endLeft()
				if !group.Alive() {
					return true
				}
			}
			if !time.Now().Before(deadline) {
				break
			}
			for _, cut := range cuts {
				select {
				case <-cut.When:
					return l.Ladder(group, cut.Steps, leaderEnded)
				default:
				}
			}
			time.Sleep(l.Poll)
		}
	}
	return !ChanOpen(leaderEnded) && !group.Alive()
}

// ChanOpen reports whether ch is a channel not closed yet (nil: none, so
// not open).
func ChanOpen(ch <-chan struct{}) bool {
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
