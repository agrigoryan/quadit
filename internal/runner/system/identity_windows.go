//go:build windows

// What a runner and the commands need of the file system on Windows:
// what names a file whatever its spelling.

package system

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// FolderIdentity is what names a file whatever its spelling: its volume's
// serial number and its file index, following links, as os.SameFile
// compares files on Windows. Two paths to one folder have one identity,
// however their case, separators or short names are written.
func FolderIdentity(path string) (string, error) {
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
	defer CloseHandle(h)
	return handleIdentity(h, path)
}

// handleIdentity is the identity of the file h holds open.
func handleIdentity(h windows.Handle, path string) (string, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return "", &os.PathError{Op: "identify", Path: path, Err: err}
	}
	return fmt.Sprintf("%x:%x:%x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), nil
}

// holdFolder opens the folder at path so that, while it is held, it can be
// neither renamed nor removed (its handle does not share delete, and asks
// to list it, so that its sharing counts), and gives its identity. The
// caller closes the handle.
func holdFolder(path string) (windows.Handle, string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, "", err
	}
	h, err := windows.CreateFile(name, windows.FILE_LIST_DIRECTORY, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return 0, "", &os.PathError{Op: "open", Path: path, Err: err}
	}
	identity, err := handleIdentity(h, path)
	if err != nil {
		CloseHandle(h)
		return 0, "", err
	}
	return h, identity, nil
}

// FileIdentity is the identity of the file f holds open (its volume and
// file index), whatever path it was opened by.
func FileIdentity(f *os.File) (string, error) {
	return handleIdentity(windows.Handle(f.Fd()), f.Name())
}
