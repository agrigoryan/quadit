package system

// MarkedProcesses is not read on Windows: a group's job holds what it
// starts (the job is the proof there), so no process is found by its
// marker.
func MarkedProcesses(string) ([]HeldBy, error) { return nil, nil }
