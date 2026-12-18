package system

// HoldHolders cannot be found on Windows yet (the Windows pass): the
// proofs decide.
func HoldHolders(string) ([]HeldBy, error) { return nil, ErrCannotList }

// ProcessCommand cannot be read on Windows yet.
func ProcessCommand(int) string { return "" }

// GroupProcesses cannot be listed on Windows yet.
func GroupProcesses(int) ([]HeldBy, error) { return nil, ErrCannotList }

// Signal is never sent on Windows yet.
func (h HeldBy) Signal(groupSignal) bool { return false }
