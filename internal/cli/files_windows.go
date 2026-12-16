//go:build windows

// What the command needs of the file system on Windows: what names a file
// whatever its spelling, and a file replaced whole.

package cli

import (
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// fileIdentity is what names a file whatever its spelling: its volume's
// serial number and its file index, following links, as os.SameFile
// compares files on Windows. Two paths to one folder have one identity,
// however their case, separators or short names are written.
func fileIdentity(path string) (string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	// No access asked: the file's information needs none, and nothing
	// else opening it is kept out.
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer closeHandle(h)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return "", &os.PathError{Op: "identify", Path: path, Err: err}
	}
	return fmt.Sprintf("%x:%x:%x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), nil
}

// replaceFile renames from over to, which may exist, through to the disk.
// A reader that has to open (Go opens files without letting them be
// renamed over meanwhile) holds it back a moment: it is tried again for a
// while.
func replaceFile(from, to string) error {
	src, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := windows.MoveFileEx(src, dst, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
		busy := errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION)
		if !busy || time.Now().After(deadline) {
			if err != nil {
				return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
			}
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// syncDir does nothing on Windows, which has no flush of a folder's
// entries: a rename is written through to the disk (replaceFile).
func syncDir(string) error { return nil }

// closeHandle lets a handle go; one that cannot be closed has nothing more
// to give.
func closeHandle(h windows.Handle) { _ = windows.CloseHandle(h) }
