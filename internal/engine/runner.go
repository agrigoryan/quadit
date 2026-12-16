// What Quadit's runner says of itself, held to its forms: on each run it
// starts (session.start), and when it registers its computer and folders
// (the forms are exported for the server's routes of a computer).

package engine

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/agrigoryan/quadit/internal/core"
)

// Runner is the machine a runner works on, the label of its folder (the
// path stays on the machine) and the program it starts.
type Runner struct {
	MachineID   string // 16 lower-case hex, made once per machine
	MachineName string // what a person calls the machine: 1 to 64 characters
	Folder      string // the folder's label: 1 to 200 characters, a path from /, ~, a drive (C:\) or \\
	Program     string // one of core.Programs
}

var machineIDForm = regexp.MustCompile(`^[0-9a-f]{16}$`)

// folderLabelStart is how a folder's label starts, as the runner writes it
// on each system: from the root (/) or the home folder (~, then / or \\),
// or on Windows from a drive (C:\) or a network share (\\server\share).
var folderLabelStart = regexp.MustCompile(`^(/|~|[A-Za-z]:\\|\\\\)`)

// Check holds what the runner said to its forms, the machine's name trimmed
// first, and names the argument at fault. Every value shows on pages, so
// none may carry a control character.
func (r *Runner) Check() error {
	r.MachineName = strings.TrimSpace(r.MachineName)
	if err := CheckMachineID("machine_id", r.MachineID); err != nil {
		return err
	}
	if err := CheckMachineName("machine_name", r.MachineName); err != nil {
		return err
	}
	if err := CheckFolderLabel("folder", r.Folder); err != nil {
		return err
	}
	if !slices.Contains(core.Programs, r.Program) {
		return oneOf("program", "program", r.Program, core.Programs)
	}
	return nil
}

// CheckMachineID refuses, as the argument field, what is not a machine id:
// 16 lower-case hexadecimal characters, made once per computer.
func CheckMachineID(field, machineID string) error {
	if !machineIDForm.MatchString(machineID) {
		return invalid(field, "%s is the computer's machine id: 16 lower-case hexadecimal characters", field)
	}
	return nil
}

// CheckMachineName refuses, as the argument field, what is not a name a
// person calls a computer by: 1 to 64 characters, none of them a control
// character.
func CheckMachineName(field, name string) error {
	if !PlainText(name, 64) {
		return invalid(field, "%s is the computer's name: 1 to 64 characters, none of them a control character", field)
	}
	return nil
}

// CheckFolderLabel refuses, as the argument field, what is not the label
// of a folder on a computer: 1 to 200 characters starting with /, ~, a
// drive (C:\) or \\, none of them a control character.
func CheckFolderLabel(field, label string) error {
	if !PlainText(label, 200) || !folderLabelStart.MatchString(label) {
		return invalid(field, `%s is the folder's label: 1 to 200 characters starting with /, ~, a drive (C:\) or \\, none of them a control character`, field)
	}
	return nil
}

// CheckProgram refuses, as the argument field, a program no computer
// starts (core.Programs).
func CheckProgram(field, program string) error {
	if !slices.Contains(core.Programs, program) {
		return oneOf(field, "program", program, core.Programs)
	}
	return nil
}

// PlainText reports whether s is 1 to n characters with no control
// character among them: a value of one line, safe to show anywhere.
func PlainText(s string, n int) bool {
	return s != "" && utf8.RuneCountInString(s) <= n && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}
