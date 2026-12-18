//go:build windows

package place

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ModeKnown says whether this system has an executable bit to compare:
// Windows has none, and the inventory says so.
const ModeKnown = false

// treeRoot is a folder read without going through links: on Windows each
// component is looked at (Lstat) before the next. Not proof against a
// change between two looks: the known gap until the chain is made of
// NtCreateFile calls relative to the parent's handle (§7.5, not verified).
type treeRoot struct {
	root string
}

func openTree(path string) (*treeRoot, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, &os.PathError{Op: "open", Path: path, Err: errors.New("not a folder")}
	}
	return &treeRoot{root: path}, nil
}

func (t *treeRoot) close() {}

func (t *treeRoot) look(rel string, open bool) (entryFact, *os.File, error) {
	parts := strings.Split(rel, "/")
	at := t.root
	for i, comp := range parts[:len(parts)-1] {
		at = filepath.Join(at, comp)
		st, err := os.Lstat(at)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return entryFact{Kind: KindAbsent}, nil, nil
		case err != nil:
			return entryFact{}, nil, err
		case !st.IsDir() || st.Mode()&fs.ModeSymlink != 0:
			return entryFact{Kind: KindBlocked, BlockedAt: strings.Join(parts[:i+1], "/")}, nil, nil
		}
	}
	at = filepath.Join(at, parts[len(parts)-1])
	st, err := os.Lstat(at)
	if errors.Is(err, fs.ErrNotExist) {
		return entryFact{Kind: KindAbsent}, nil, nil
	}
	if err != nil {
		return entryFact{}, nil, err
	}
	f := entryFact{Size: st.Size(), MtimeNS: st.ModTime().UnixNano()}
	switch {
	case st.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(at)
		if err != nil {
			return entryFact{}, nil, err
		}
		f.Kind, f.Target = KindLink, []byte(filepath.ToSlash(target))
		return f, nil, nil
	case st.IsDir():
		f.Kind = KindDir
		return f, nil, nil
	case !st.Mode().IsRegular():
		f.Kind = KindOther
		return f, nil, nil
	}
	f.Kind = KindFile
	if !open {
		return f, nil, nil
	}
	file, err := os.Open(at)
	if err != nil {
		return entryFact{}, nil, err
	}
	if again, err := file.Stat(); err != nil || !os.SameFile(st, again) {
		file.Close()
		return entryFact{}, nil, &os.PathError{Op: "open", Path: rel, Err: errChanging}
	}
	return f, file, nil
}

func (t *treeRoot) list(rel string) ([]string, error) {
	f, err := os.Open(filepath.Join(t.root, filepath.FromSlash(rel)))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Readdirnames(-1)
}
