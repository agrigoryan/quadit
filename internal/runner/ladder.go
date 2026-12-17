// Stopping a program with everything it started: its process group is
// sent a signal at a time, each given a while to work, until nothing of
// the group is left.

package runner

import "time"

// groupSignal is a signal a ladder sends to a process group.
type groupSignal int

// The signals a ladder sends, gentlest first. On Windows every one ends
// the group outright (processGroup.signal).
const (
	sigInterrupt groupSignal = iota
	sigTerminate
	sigKill
)

// ladderStep is one signal of a ladder and how long it is given to work.
type ladderStep struct {
	sig    groupSignal
	within time.Duration
}

// ladders are the ways a group is stopped, and how often a ladder looks
// whether the group is gone.
type ladders struct {
	stop  []ladderStep  // a member's stop, the idle watchdog: the program is asked first
	infra []ladderStep  // the runner stopping, a lapsed claim, recovering what a runner left: quick
	force []ladderStep  // a member's force stop: killed at once
	poll  time.Duration // how often a ladder looks whether the group is gone
}

// ladderCut cuts a ladder short: once when closes, the ladder gives way
// at once to steps.
type ladderCut struct {
	when  <-chan struct{}
	steps []ladderStep
}

// defaultLadders are the ladders a runner uses.
func defaultLadders() ladders {
	return ladders{
		stop:  []ladderStep{{sigInterrupt, 10 * time.Second}, {sigTerminate, 5 * time.Second}, {sigKill, time.Second}},
		infra: []ladderStep{{sigTerminate, 2 * time.Second}, {sigKill, time.Second}},
		force: []ladderStep{{sigKill, 2 * time.Second}},
		poll:  20 * time.Millisecond,
	}
}

// ladder stops a process group: each step's signal to the whole group,
// then the step's time for the group to be gone, before the next. Each
// signal goes only to a group whose leader is still the process recorded.
// With leaderEnded, the leader is the runner's own, reaped once the
// ladder is done; without, it is not the runner's to reap. A cut that
// closes makes the ladder give way to its steps at once (the runner
// itself stopping, a force stop), the first cut given first. It says
// whether the group is gone: false when something of it may still run
// (its last step passed with the group there, or its leader could no
// longer be told).
func (l ladders) ladder(group *processGroup, steps []ladderStep, leaderEnded <-chan struct{}, cuts ...ladderCut) bool {
	for _, step := range steps {
		if !group.signal(step.sig) {
			// Not sent: the group is gone, or it cannot be told (its
			// leader not the process recorded before any signal, its
			// members not to be read after).
			return group.gone()
		}
		deadline := time.Now().Add(step.within)
		for {
			if !chanOpen(leaderEnded) && !group.alive() {
				return true
			}
			if !time.Now().Before(deadline) {
				break
			}
			for _, cut := range cuts {
				if closed(cut.when) {
					return l.ladder(group, cut.steps, leaderEnded)
				}
			}
			time.Sleep(l.poll)
		}
	}
	return !chanOpen(leaderEnded) && !group.alive()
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
