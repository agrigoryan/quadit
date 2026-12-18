package sqlstore

import (
	"path/filepath"
	"runtime"
	"strings"
)

// foldPaths says whether this system's folders are named without regard
// to case: Windows and macOS by default. Where a volume is in fact
// case-sensitive, two folders whose names differ only in case read as
// one, which fails closed: an overlap is reported, never missed.
var foldPaths = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

// pathComponents is an absolute path of this system as its components:
// the volume with its separator ("/" on Unix, `C:\` on Windows), then each
// name; ok is false for a path that is not absolute.
func pathComponents(p string) (parts []string, ok bool) {
	if !filepath.IsAbs(p) {
		return nil, false
	}
	p = filepath.Clean(p)
	vol := filepath.VolumeName(p)
	parts = []string{vol + string(filepath.Separator)}
	if rest := strings.Trim(p[len(vol):], string(filepath.Separator)); rest != "" {
		parts = append(parts, strings.Split(rest, string(filepath.Separator))...)
	}
	return parts, true
}

// pathHolds says whether the folder of components outer is inner or holds
// it, component by component, each compared case-folded when fold is set.
func pathHolds(outer, inner []string, fold bool) bool {
	if len(outer) > len(inner) {
		return false
	}
	for i, c := range outer {
		if c != inner[i] && (!fold || !strings.EqualFold(c, inner[i])) {
			return false
		}
	}
	return true
}
