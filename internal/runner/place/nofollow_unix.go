//go:build unix

package place

import (
	"errors"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// ModeKnown says whether this system has an executable bit to compare.
const ModeKnown = true

// treeRoot is a folder read without following links: every path under it
// is reached by an openat chain from its descriptor, each folder opened
// O_NOFOLLOW|O_DIRECTORY, so a link at any component is seen as a link,
// never gone through.
type treeRoot struct {
	fd int
}

func openTree(path string) (*treeRoot, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return &treeRoot{fd: fd}, nil
}

func (t *treeRoot) close() { _ = unix.Close(t.fd) }

// parent opens the folder holding rel's last component, by the chain. A
// component that is not a folder (a link, a file) stops it: blocked names
// it, and no descriptor is given. One not there is absent.
func (t *treeRoot) parent(rel string) (fd int, last, blocked string, absent bool, err error) {
	parts := strings.Split(rel, "/")
	fd, err = unix.Dup(t.fd)
	if err != nil {
		return -1, "", "", false, err
	}
	for i, comp := range parts[:len(parts)-1] {
		next, err := unix.Openat(fd, comp, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		_ = unix.Close(fd)
		switch {
		case errors.Is(err, unix.ELOOP), errors.Is(err, unix.ENOTDIR):
			return -1, "", strings.Join(parts[:i+1], "/"), false, nil
		case errors.Is(err, unix.ENOENT):
			return -1, "", "", true, nil
		case err != nil:
			return -1, "", "", false, &os.PathError{Op: "open", Path: strings.Join(parts[:i+1], "/"), Err: err}
		}
		fd = next
	}
	return fd, parts[len(parts)-1], "", false, nil
}

// look is what rel is, without following any link; with open, a regular
// file is also given open (O_NOFOLLOW|O_NONBLOCK: never a pipe waited on),
// checked to be the file looked at.
func (t *treeRoot) look(rel string, open bool) (entryFact, *os.File, error) {
	dir, last, blocked, absent, err := t.parent(rel)
	switch {
	case err != nil:
		return entryFact{}, nil, err
	case blocked != "":
		return entryFact{Kind: KindBlocked, BlockedAt: blocked}, nil, nil
	case absent:
		return entryFact{Kind: KindAbsent}, nil, nil
	}
	defer func() { _ = unix.Close(dir) }()
	var st unix.Stat_t
	if err := unix.Fstatat(dir, last, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return entryFact{Kind: KindAbsent}, nil, nil
		}
		return entryFact{}, nil, &os.PathError{Op: "lstat", Path: rel, Err: err}
	}
	f := entryFact{Size: st.Size, MtimeNS: st.Mtim.Nano()}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		f.Kind, f.Exec = KindFile, st.Mode&0o111 != 0
	case unix.S_IFLNK:
		f.Kind = KindLink
		buf := make([]byte, st.Size+1)
		n, err := unix.Readlinkat(dir, last, buf)
		if err != nil {
			return entryFact{}, nil, &os.PathError{Op: "readlink", Path: rel, Err: err}
		}
		if n > int(st.Size) {
			return entryFact{}, nil, &os.PathError{Op: "readlink", Path: rel, Err: errChanging}
		}
		f.Target = buf[:n]
		return f, nil, nil
	case unix.S_IFDIR:
		f.Kind = KindDir
		return f, nil, nil
	default:
		f.Kind = KindOther
		return f, nil, nil
	}
	if !open {
		return f, nil, nil
	}
	fd, err := unix.Openat(dir, last, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return entryFact{}, nil, &os.PathError{Op: "open", Path: rel, Err: err}
	}
	var again unix.Stat_t
	if err := unix.Fstat(fd, &again); err != nil || again.Ino != st.Ino || again.Dev != st.Dev || again.Mode&unix.S_IFMT != unix.S_IFREG {
		_ = unix.Close(fd)
		return entryFact{}, nil, &os.PathError{Op: "open", Path: rel, Err: errChanging}
	}
	return f, os.NewFile(uintptr(fd), rel), nil
}

// list is the names in the folder rel ("" the root), reached by the chain.
func (t *treeRoot) list(rel string) ([]string, error) {
	var fd int
	if rel == "" {
		d, err := unix.Dup(t.fd)
		if err != nil {
			return nil, err
		}
		fd = d
	} else {
		dir, last, blocked, absent, err := t.parent(rel)
		switch {
		case err != nil:
			return nil, err
		case blocked != "" || absent:
			return nil, &os.PathError{Op: "open", Path: rel, Err: errChanging}
		}
		fd, err = unix.Openat(dir, last, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		_ = unix.Close(dir)
		if err != nil {
			return nil, &os.PathError{Op: "open", Path: rel, Err: err}
		}
	}
	f := os.NewFile(uintptr(fd), rel)
	defer f.Close()
	return f.Readdirnames(-1)
}
