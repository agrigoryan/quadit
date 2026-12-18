package place

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/agrigoryan/quadit/internal/runner/system"
)

// metaMost is the most a metadata file git keeps (a ref, HEAD, a gitdir
// file) is read to: past it, the file is refused, never read whole.
const metaMost = 64 << 10

// errOverMost is a metadata file past what it may be read to.
var errOverMost = errors.New("it holds more than it may be read to")

// readMeta reads a metadata file git keeps: never through a link at its
// last component, never a pipe or a device, at most most bytes.
func readMeta(path string, most int64) ([]byte, error) {
	f, err := system.OpenRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readBounded(f, path, most)
}

// readBounded reads f, a regular file, to at most most bytes.
func readBounded(f *os.File, path string, most int64) ([]byte, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if st.Size() > most {
		return nil, fmt.Errorf("%s: %w (%d bytes)", path, errOverMost, most)
	}
	data, err := io.ReadAll(io.LimitReader(f, most+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > most {
		return nil, fmt.Errorf("%s: %w (%d bytes)", path, errOverMost, most)
	}
	return data, nil
}

// errLinkOnTheWay is a link at a component between a root and what is
// reached under it.
var errLinkOnTheWay = errors.New("a link lies on the way")

// Beneath is root opened for what lies under it (os.Root: nothing reached
// escapes it), every component on the way to what is reached checked no
// link (Lstat), so a link put where a folder of git's was (worktrees/, an
// admin dir) redirects nothing.
type Beneath struct{ *os.Root }

// OpenBeneath opens root.
func OpenBeneath(root string) (Beneath, error) {
	r, err := os.OpenRoot(root)
	return Beneath{r}, err
}

// Check is nil when no component of rel is a link (the last included),
// and each but the last a folder; else errLinkOnTheWay, or the Lstat's
// error (fs.ErrNotExist for one absent).
func (b Beneath) Check(rel string) error {
	parts := strings.Split(filepath.ToSlash(filepath.Clean(rel)), "/")
	for i := range parts {
		at := filepath.Join(parts[:i+1]...)
		st, err := b.Lstat(at)
		if err != nil {
			return err
		}
		if st.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s: %w", at, errLinkOnTheWay)
		}
		if i < len(parts)-1 && !st.IsDir() {
			return fmt.Errorf("%s is no folder", at)
		}
	}
	return nil
}

// ReadMeta is readMeta of rel under b, no link on the way.
func (b Beneath) ReadMeta(rel string, most int64) ([]byte, error) {
	if err := b.Check(rel); err != nil {
		return nil, err
	}
	f, err := b.OpenFile(rel, os.O_RDONLY|system.OpenNoWait, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readBounded(f, rel, most)
}

// ReadDir lists the folder rel under b, no link on the way.
func (b Beneath) ReadDir(rel string) ([]fs.DirEntry, error) {
	if err := b.Check(rel); err != nil {
		return nil, err
	}
	f, err := b.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

// RemoveAll removes rel under b and all it holds, no link on the way to
// it (what it holds is removed without following any: os.Root).
func (b Beneath) RemoveAll(rel string) error {
	if err := b.Check(rel); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return b.Root.RemoveAll(rel)
}

// framed is git's one line of output, or a file of git's that holds one
// path (gitdir, .git), with only its framing newline taken off: every
// other byte, a space at its end included, is the path's.
func framed(b []byte) string {
	s := strings.TrimSuffix(string(b), "\n")
	if os.PathSeparator == '\\' {
		s = strings.TrimSuffix(s, "\r") // no Windows path ends in a carriage return
	}
	return s
}
