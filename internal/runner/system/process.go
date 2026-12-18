// Whose process a pid names. A runner records the program it started by
// its pid and the kernel's start of that process (the start time on
// macOS, the clock ticks since boot with the boot's id on Linux, the
// creation time on Windows), read from the kernel itself, nothing through
// PATH. Before anything is signaled the pair is read again: only a
// process that is still that one is ever signaled.

package system

import (
	"errors"
	"strconv"
	"strings"
)

// ProcessCheck is what a look at a recorded process found: one of four
// answers.
type ProcessCheck int

// The answers of a look at a recorded process.
const (
	ProcessAbsent  ProcessCheck = iota // no process has the pid: it ended
	ProcessOthers                      // a process with another start has the pid: not the one recorded
	ProcessOurs                        // the very process recorded
	ProcessUnknown                     // the kernel could not be asked, or the record names no process that can be the program's
)

func (c ProcessCheck) String() string {
	return [...]string{"gone", "another program's", "still running", "cannot tell"}[c]
}

// ErrNoProcess is the kernel saying no process has a pid.
var ErrNoProcess = errors.New("no such process")

// CheckProcess says whether the process pid is still the one started at
// start (ProcessStart's). A pid of 0 or 1 or below, or no start, names
// no program of a run: cannot tell, and so never signaled.
func CheckProcess(pid int, start string) ProcessCheck {
	if pid <= 1 || start == "" {
		return ProcessUnknown
	}
	now, err := ProcessStart(pid)
	switch {
	case errors.Is(err, ErrNoProcess):
		return ProcessAbsent
	case err != nil:
		return ProcessUnknown
	case now != start:
		return ProcessOthers
	}
	return ProcessOurs
}

// LeftMembers is what may be left of a group whose leader is gone: nothing
// when the leader started in another boot (the number is surely no longer
// that group's); else the group's members by its id, which cannot be told
// to be the program's (another group could have that id now), so are
// never signaled on their own word.
func LeftMembers(pgid int, start string) ([]int, error) {
	same, err := sameBoot(start)
	if err != nil {
		return nil, err
	}
	if !same {
		return nil, nil
	}
	return groupMembers(pgid)
}

// JoinPIDs is pids as a person reads them: 12, 13, 14.
func JoinPIDs(pids []int) string {
	words := make([]string, len(pids))
	for i, pid := range pids {
		words[i] = strconv.Itoa(pid)
	}
	return strings.Join(words, ", ")
}
