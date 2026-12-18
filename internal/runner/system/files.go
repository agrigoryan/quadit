// The files a runner writes and reads: written whole and kept to their
// owner, read again while Windows holds one busy; and a lock another holds.

package system

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/agrigoryan/quadit/internal/privatefile"
)

// ErrLocked is a lock another holds.
var ErrLocked = errors.New("held by another")

// WriteJSONFile writes v as JSON to path (WriteFile).
func WriteJSONFile(path string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return WriteFile(path, raw)
}

// WriteFile writes a file of the runner's whole, its folder made first.
func WriteFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return privatefile.Write(path, data)
}

// ReadJSONFile reads the JSON of path into v (ReadFile).
func ReadJSONFile(path string, v any) error {
	raw, err := ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

// ReadFile reads a file the runner writes. Windows refuses to open a file
// while another holds it in a way that shuts others out (a sharing
// violation): the serving runner's rename over the file, or another read
// in a program that shares no writes; that is over in moments, so the read
// is tried again for a while (BusyFor) before the error is given.
func ReadFile(path string) ([]byte, error) {
	return ReadTrying(path, os.ReadFile, FileBusy)
}

// RemoveFile removes a file the runner writes, again while Windows holds
// it busy (a reader that shares no deletion) until BusyFor is over.
func RemoveFile(path string) error {
	until := time.Now().Add(BusyFor)
	for {
		err := os.Remove(path)
		if err == nil || !FileBusy(err) || time.Now().After(until) {
			return err
		}
		time.Sleep(busyPause)
	}
}

// BusyFor is how long a read is tried again while the file is busy, and
// busyPause the pause between tries.
const (
	BusyFor   = 200 * time.Millisecond
	busyPause = 20 * time.Millisecond
)

// ReadTrying reads path with read, again while busy says the error is the
// file being busy, until BusyFor is over.
func ReadTrying(path string, read func(string) ([]byte, error), busy func(error) bool) ([]byte, error) {
	until := time.Now().Add(BusyFor)
	for {
		raw, err := read(path)
		if err == nil || !busy(err) || time.Now().After(until) {
			return raw, err
		}
		time.Sleep(busyPause)
	}
}
