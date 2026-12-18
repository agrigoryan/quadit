//go:build windows

package system

import (
	"os"
	"path/filepath"
	"strings"
)

// programNames are the files a program at path may be: path with each of
// PATHEXT's extensions (.COM;.EXE;.BAT;.CMD when it has none), or path as
// it is when it already has one of them.
func programNames(path string, env Environment) []string {
	exts, ok := env.Get("PATHEXT")
	if !ok || exts == "" {
		exts = ".COM;.EXE;.BAT;.CMD"
	}
	var names []string
	for _, ext := range filepath.SplitList(exts) {
		if ext == "" {
			continue
		}
		if strings.EqualFold(filepath.Ext(path), ext) {
			return []string{path}
		}
		names = append(names, path+strings.ToLower(ext))
	}
	return names
}

// runnable is whether path is a regular file.
func runnable(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}
