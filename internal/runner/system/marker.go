package system

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

// GroupMarker is the variable every child of a group carries, its value
// the group record's id: what it starts inherits it, wherever it goes
// (another group, its descriptors closed). Gone requires that no process
// of this user carries it (where the system tells a process's
// environment), and a group whose leader is gone has only the members
// that carry it signaled (StuckGroup). A descendant that leaves its
// group, closes what it inherited and clears its environment is not
// found; on Linux neither is a process that made itself non-dumpable
// (its /proc entry is root's); on macOS neither is one whose environment
// the system does not show (Apple's own programs: /bin/sh, /bin/sleep,
// /usr/bin/git ...).
const GroupMarker = "QUADIT_GROUP"

// marked is env, or this process's when nil (os/exec's rule), with the
// marker of the group id in place of any other.
func marked(env []string, id string) []string {
	if env == nil {
		env = os.Environ()
	}
	env = slices.DeleteFunc(slices.Clone(env), func(kv string) bool { return strings.HasPrefix(kv, GroupMarker+"=") })
	return append(env, GroupMarker+"="+id)
}

// noneMarked proves that no process of this user carries the marker of
// id: what a group's members started is gone too, wherever it went.
func noneMarked(id string) error {
	ps, err := MarkedProcesses(id)
	if err != nil {
		return fmt.Errorf("%w: the processes that may carry its marker cannot be read: %w", ErrNotGone, err)
	}
	if len(ps) > 0 {
		return fmt.Errorf("%w: %d processes carry its marker (process %d first)", ErrNotGone, len(ps), ps[0].PID)
	}
	return nil
}
