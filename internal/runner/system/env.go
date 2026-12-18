// A variable's name as the system compares it.

package system

import (
	"runtime"
	"strings"
)

// EnvName is a variable's name as the system compares it: on Windows,
// whatever its case (Quadit_Url is QUADIT_URL).
func EnvName(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(name)
	}
	return name
}
