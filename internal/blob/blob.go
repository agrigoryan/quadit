// Package blob stores file contents. Local disk is the default; cloud
// stores implement the same interface.
//
//	blob.go          the Store interface, and Disk
//	open_<system>.go opening a file others may remove or replace while it is read, and replacing one
//	cloud.go         the Config, the cloud stores, Layered, Unusable and Move
//	cloud_<kind>.go  opening each cloud: s3, gcs, azure
package blob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
)

// ErrNotFound is returned for a key that holds nothing.
var ErrNotFound = errors.New("blob: not found")

// Store keeps bytes under keys. Keys use forward slashes.
type Store interface {
	// Put stores everything read from r under key, replacing what was there.
	Put(ctx context.Context, key string, r io.Reader, contentType string) error
	// Open returns a reader that can seek, so ranges can be served.
	Open(ctx context.Context, key string) (io.ReadSeekCloser, time.Time, error)
	Delete(ctx context.Context, key string) error
	// List calls each with every key under a prefix.
	List(ctx context.Context, prefix string, each func(key string, size int64) error) error
	// Files calls each with every key directly in dir (empty, or ending in
	// "/"), and none further down: the files of one folder, read without
	// reading what its folders hold.
	Files(ctx context.Context, dir string, each func(key string, size int64) error) error
	// Kind names the store for the admin area: "disk", "s3", ...
	Kind() string
	// Check says whether the store can be used now: nil, or why not. It
	// is cheap (a cloud store answers it with one request), so readiness
	// checks can ask it each time.
	Check(ctx context.Context) error
}

// Writable says whether a store can be used now and takes a write: it
// checks the store, then writes a small file and removes it. Asking does
// not make a folder that is not there.
func Writable(ctx context.Context, s Store) error {
	if err := s.Check(ctx); err != nil {
		return err
	}
	probe := ".probe-" + id.New()
	if err := s.Put(ctx, probe, strings.NewReader("ok"), "text/plain"); err != nil {
		return fmt.Errorf("the store refused a test write: %w", err)
	}
	_ = s.Delete(ctx, probe) // best effort: a leftover probe is a two-byte file and harms nothing
	return nil
}

// Disk stores files under a directory.
type Disk struct{ Root string }

// NewDisk returns a store rooted at dir, creating it if needed.
func NewDisk(dir string) (*Disk, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	return &Disk{Root: dir}, nil
}

// Kind names the store for the admin area: "disk".
func (d *Disk) Kind() string { return "disk" }

// Check says whether the store's folder is there.
func (d *Disk) Check(_ context.Context) error {
	info, err := os.Stat(d.Root)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("blob: " + d.Root + " is not a folder")
	}
	return nil
}

// path is where key is kept; a key that climbs out of the root, or names
// the root itself, is refused. Keys are slash-separated on every system.
func (d *Disk) path(key string) (string, error) {
	clean := path.Clean("/" + key)
	if strings.Contains(key, "..") || clean == "/" {
		return "", errors.New("blob: bad key")
	}
	return filepath.Join(d.Root, filepath.FromSlash(clean)), nil
}

// Put writes everything read from r under key, all at once: a reader
// never sees half a file.
func (d *Disk) Put(_ context.Context, key string, r io.Reader, _ string) error {
	p, err := d.path(key)
	if err != nil {
		return err
	}
	if err := makeFolders(filepath.Dir(p)); err != nil {
		return err
	}
	// Write beside the target and rename, so a reader never sees half a file.
	tmp, err := os.CreateTemp(filepath.Dir(p), ".put-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, r); err != nil {
		tmp.Close()
		return err
	}
	// On the disk before it takes the key: a crash after the rename leaves
	// the whole file, never an empty one under the name.
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := Replace(tmp.Name(), p); err != nil {
		return err
	}
	return syncDir(filepath.Dir(p))
}

// syncDir is SyncDir; a test watches what it syncs.
var syncDir = SyncDir

// makeFolders makes dir and the folders above it that are not there, and
// syncs each it made into its parent, so that a power loss leaves none
// out that a file was put in.
func makeFolders(dir string) error {
	var made []string
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(d); err == nil || filepath.Dir(d) == d {
			break
		}
		made = append(made, d)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	for _, d := range slices.Backward(made) {
		if err := syncDir(filepath.Dir(d)); err != nil {
			return err
		}
	}
	return nil
}

// SyncDir makes a folder's entries, the files moved or linked into it,
// last through a power loss, as a file's Sync does its bytes. Windows
// keeps them with the file system's own journal and has nothing to do.
func SyncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// Open opens the file kept under key, with the time it was last written.
func (d *Disk) Open(_ context.Context, key string) (io.ReadSeekCloser, time.Time, error) {
	p, err := d.path(key)
	if err != nil {
		return nil, time.Time{}, err
	}
	f, err := OpenFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, time.Time{}, ErrNotFound
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, time.Time{}, err
	}
	return f, st.ModTime(), nil
}

// Delete removes key; a key that holds nothing is not an error.
func (d *Disk) Delete(_ context.Context, key string) error {
	p, err := d.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// List calls each with every key under prefix, and its size, leaving out
// files being written. It reads from the folder the prefix names, not the
// whole store; a folder that is not there holds nothing.
func (d *Disk) List(_ context.Context, prefix string, each func(string, int64) error) error {
	start, err := d.folder(prefix[:strings.LastIndex(prefix, "/")+1])
	if err != nil {
		return err
	}
	return filepath.WalkDir(start, func(p string, e os.DirEntry, err error) error {
		if p == start && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || e.IsDir() || strings.HasPrefix(e.Name(), ".put-") {
			return err
		}
		rel, err := filepath.Rel(d.Root, p)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		if !strings.HasPrefix(key, prefix) {
			return nil
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		return each(key, info.Size())
	})
}

// Files calls each with every file directly in dir, and its size, leaving
// out files being written; a folder that is not there holds nothing.
func (d *Disk) Files(_ context.Context, dir string, each func(string, int64) error) error {
	p, err := d.folder(dir)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".put-") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		if err := each(dir+e.Name(), info.Size()); err != nil {
			return err
		}
	}
	return nil
}

// folder is the folder a key prefix that ends in "/" names: the root for
// none.
func (d *Disk) folder(dir string) (string, error) {
	if dir == "" {
		return d.Root, nil
	}
	return d.path(dir)
}
