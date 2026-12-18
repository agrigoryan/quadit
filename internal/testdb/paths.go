package testdb

import (
	"path/filepath"
	"runtime"
	"strings"
)

// OSPath is the Unix path p ("/src/sva") as a full path of the system the
// tests run on: on Windows under the drive C:, with backslashes. A source's
// path is refused unless it is one.
func OSPath(p string) string {
	if runtime.GOOS == "windows" {
		return "C:" + filepath.FromSlash(p)
	}
	return p
}

// OSPathParts is OSPath(p) as a runner gives a canonical path: the volume
// with its separator, then each name.
func OSPathParts(p string) []string {
	parts := []string{filepath.VolumeName(OSPath(p)) + string(filepath.Separator)}
	if rest := strings.Trim(p, "/"); rest != "" {
		parts = append(parts, strings.Split(rest, "/")...)
	}
	return parts
}
