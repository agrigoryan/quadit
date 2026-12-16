// Whose process a pid names. A runner records the program it started by
// its pid and the kernel's start of that process (the start time on
// macOS, the clock ticks since boot with the boot's id on Linux, the
// creation time on Windows), read from the kernel itself, nothing through
// PATH. Before anything is signaled the pair is read again: only a
// process that is still that one is ever signaled.

package runner

import "errors"

// processCheck is what a look at a recorded process found: one of four
// answers.
type processCheck int

const (
	processAbsent  processCheck = iota // no process has the pid: it ended
	processOthers                      // a process with another start has the pid: not the one recorded
	processOurs                        // the very process recorded
	processUnknown                     // the kernel could not be asked, or the record names no process that can be the program's
)

func (c processCheck) String() string {
	return [...]string{"gone", "another program's", "still running", "cannot tell"}[c]
}

// errNoProcess is the kernel saying no process has a pid.
var errNoProcess = errors.New("no such process")

// checkProcess says whether the process pid is still the one started at
// start (processStart's). A pid of 0 or 1 or below, or no start, names
// no program of a run: cannot tell, and so never signaled.
func checkProcess(pid int, start string) processCheck {
	if pid <= 1 || start == "" {
		return processUnknown
	}
	now, err := processStart(pid)
	switch {
	case errors.Is(err, errNoProcess):
		return processAbsent
	case err != nil:
		return processUnknown
	case now != start:
		return processOthers
	}
	return processOurs
}
