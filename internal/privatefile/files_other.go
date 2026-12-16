//go:build !windows

package privatefile

import "os"

// createPrivate makes a new file in dir, its name prefix and a random
// end, that only its owner may read or write (os.CreateTemp makes it so,
// and a umask can only take away).
func createPrivate(dir, prefix string) (*os.File, error) {
	return os.CreateTemp(dir, prefix+"*")
}

// replaceFile renames from over to, which may exist. Whether the rename
// reaches the disk at once is syncDir's.
func replaceFile(from, to string) error { return os.Rename(from, to) }

// syncDir flushes a folder's entries to the disk: a rename survives a
// power loss.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
