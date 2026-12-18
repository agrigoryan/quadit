//go:build unix

package system

import "fmt"

// groupEmpty says whether no process is left in the group's id: none that
// has not ended, read from the kernel. A group's id is no other group's
// while it has any member, so an empty reading is a proof; one that cannot
// be read is not. A non-empty reading may be another group that took the
// id since: never gone either way.
func groupEmpty(rec GroupRecord) error {
	n, err := GroupLive(rec.Pgid)
	if err != nil {
		return fmt.Errorf("%w: its members cannot be read: %w", ErrNotGone, err)
	}
	if n > 0 {
		return fmt.Errorf("%w: %d processes are in its group", ErrNotGone, n)
	}
	return nil
}
