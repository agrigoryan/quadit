package core

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// FoldPaths says whether this system's folders are named without regard to
// case: Windows and macOS by default. Where a volume is in fact
// case-sensitive, two folders whose names differ only in case read as one,
// failing closed for overlap checks.
var FoldPaths = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

// PathComponents is an absolute path of this system as its components: the
// volume with its separator ("/" on Unix, `C:\` on Windows), then each
// name; ok is false for a path that is not absolute.
func PathComponents(p string) (parts []string, ok bool) {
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

// PathComponentsHold says whether the folder of components outer is inner
// or holds it, component by component, each compared case-folded when fold
// is set.
func PathComponentsHold(outer, inner []string, fold bool) bool {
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

// PathHolds reports whether outer and inner are both absolute paths and
// outer is inner or holds it by whole path components.
func PathHolds(outer, inner string) bool {
	o, ok1 := PathComponents(outer)
	i, ok2 := PathComponents(inner)
	return ok1 && ok2 && PathComponentsHold(o, i, FoldPaths)
}

// PathsOverlap reports whether either absolute path holds the other (or
// they are the same folder).
func PathsOverlap(a, b string) bool {
	pa, ok1 := PathComponents(a)
	pb, ok2 := PathComponents(b)
	return ok1 && ok2 && (PathComponentsHold(pa, pb, FoldPaths) || PathComponentsHold(pb, pa, FoldPaths))
}

// ResolvePath resolves symlinks along the longest existing ancestor of an
// absolute path p and re-appends any non-existent trailing components.
// This handles both non-existent roots under a symlinked parent (such as
// /tmp or /var on macOS, or a symlink pointing at DataDir) and roots that
// were later unmounted/removed.
func ResolvePath(p string) (string, bool) {
	if !filepath.IsAbs(p) {
		return "", false
	}
	cur := filepath.Clean(p)
	var tail []string
	for {
		if realP, err := filepath.EvalSymlinks(cur); err == nil {
			out := filepath.Clean(realP)
			for _, seg := range slices.Backward(tail) {
				out = filepath.Join(out, seg)
			}
			return out, true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

// PathInRoots reports whether path lies inside (or equals) at least one of
// roots by whole path components.
func PathInRoots(path string, roots []string) bool {
	for _, r := range roots {
		if PathHolds(r, path) {
			return true
		}
	}
	return false
}

// CanonicalInRoots reports whether a canonical (symlink-resolved) path lies
// inside at least one of roots: either the root as written or the root
// resolved through its longest existing ancestor's symlinks (for systems
// such as macOS where /var and /tmp are symlinks to /private/...).
func CanonicalInRoots(canon string, roots []string) bool {
	for _, r := range roots {
		if PathHolds(r, canon) {
			return true
		}
		if realR, ok := ResolvePath(r); ok && PathHolds(realR, canon) {
			return true
		}
	}
	return false
}
