package system

import "os"

// Become has program, another build of this one, do what this process was
// started for, with its arguments, environment and files, and does not
// return. It returns at once when program is "", is this very one, or
// cannot be started (in a container, where the server's binary is not).
func Become(program string) {
	if program == "" {
		return
	}
	self, err := os.Executable()
	if err != nil {
		return
	}
	here, err := os.Stat(self)
	if err != nil {
		return
	}
	if there, err := os.Stat(program); err != nil || os.SameFile(here, there) {
		return
	}
	become(program)
}
