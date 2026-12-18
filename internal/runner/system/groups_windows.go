//go:build windows

package system

import "fmt"

// groupEmpty: on Windows a group is its job, which nothing in it can
// leave (no breakaway is allowed) and which ends what it holds once
// closed. A group this process holds is proven by its job (jobProof);
// one it does not hold is proven by its leader gone here and by its hold
// file free (holdFree: the runner that had its job closed it, or ended).
func groupEmpty(rec GroupRecord) error {
	switch CheckProcess(rec.Pgid, rec.LeaderStart) {
	case ProcessAbsent, ProcessOthers:
		return nil
	case ProcessOurs:
		return fmt.Errorf("%w: its process still runs", ErrNotGone)
	}
	return fmt.Errorf("%w: its process cannot be looked at", ErrNotGone)
}
