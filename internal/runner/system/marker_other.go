//go:build unix && !darwin && !linux

package system

// MarkedProcesses cannot be read here: no group is proven gone by it.
func MarkedProcesses(string) ([]HeldBy, error) { return nil, errCannotTell }
