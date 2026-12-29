//go:build unix && !darwin && !linux

package system

import "errors"

// errCannotTell is a system whose kernel a runner cannot ask for a
// process's start.
var errCannotTell = errors.New("the start of a process cannot be read on this system")

// ProcessInfo cannot be read here: a process recorded is never taken for
// the program's, so never signaled.
func processInfo(int) (string, bool, error) { return "", false, errCannotTell }

func groupLive(int) (int, error) { return 0, errCannotTell }

func processTable() ([]tableEntry, error) { return nil, errCannotTell }

func groupMembers(int) ([]int, error) { return nil, errCannotTell }
