//go:build windows

package system

import "fmt"

// groupEmpty: on Windows a group is its job, which ends with the server
// that made it, so only the leader recorded can be left. The known gap
// until every child is made inside its job: what a leader started is
// not looked at.
func groupEmpty(rec GroupRecord) error {
	switch CheckProcess(rec.Pgid, rec.LeaderStart) {
	case ProcessAbsent, ProcessOthers:
		return nil
	case ProcessOurs:
		return fmt.Errorf("%w: its process still runs", ErrNotGone)
	}
	return fmt.Errorf("%w: its process cannot be looked at", ErrNotGone)
}
