package fakeagent

import (
	"errors"
	"os/exec"
)

// escape is not played on Windows.
func escape(*exec.Cmd, bool) error { return errors.New("no escape on Windows") }
