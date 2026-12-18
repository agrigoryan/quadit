//go:build unix

package system

import "os"

// programNames are the files a program at path may be: path itself.
func programNames(path string, _ Environment) []string { return []string{path} }

// runnable is whether path is a regular file with an executable bit.
func runnable(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0
}
