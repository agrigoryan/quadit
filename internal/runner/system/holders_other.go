//go:build unix && !darwin && !linux

package system

// HoldHolders cannot be found here: the proofs decide.
func HoldHolders(string) ([]HeldBy, error) { return nil, ErrCannotList }

// ProcessCommand cannot be read here.
func ProcessCommand(int) string { return "" }

// GroupProcesses cannot be listed here.
func GroupProcesses(int) ([]HeldBy, error) { return nil, ErrCannotList }
