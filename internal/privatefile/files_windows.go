package privatefile

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// createPrivate makes a new file in dir, its name prefix and a random
// end, kept to the person running the program from the moment it is made.
// On Windows file modes say nothing about who may read a file: it is made
// with an access list that lets in only that person and the system's own
// accounts (SYSTEM, Administrators), as their profile folder does, and
// takes nothing from the folder it is in (P: protected).
func createPrivate(dir, prefix string) (*os.File, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + user.User.Sid.String() + ")(A;;GA;;;SY)(A;;GA;;;BA)")
	if err != nil {
		return nil, err
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	for range 100 {
		var b [8]byte
		_, _ = rand.Read(b[:]) // crypto/rand does not fail
		name := filepath.Join(dir, prefix+hex.EncodeToString(b[:]))
		p, err := windows.UTF16PtrFromString(name)
		if err != nil {
			return nil, err
		}
		h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if errors.Is(err, windows.ERROR_FILE_EXISTS) {
			continue
		}
		if err != nil {
			return nil, &os.PathError{Op: "create", Path: name, Err: err}
		}
		return os.NewFile(uintptr(h), name), nil
	}
	return nil, &os.PathError{Op: "create", Path: filepath.Join(dir, prefix+"*"), Err: os.ErrExist}
}

// replaceFile renames from over to, which may exist, through to the disk.
// A reader that has to open (Go opens files without letting them be
// renamed over meanwhile) holds it back a moment: it is tried again for a
// while (replaceTrying).
func replaceFile(from, to string) error {
	return replaceTrying(from, to, moveFile, renameHeld)
}

// moveFile renames from over to, which may exist, through to the disk.
func moveFile(from, to string) error {
	src, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	if err := windows.MoveFileEx(src, dst, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

// renameHeld says whether a rename failed for the file being open in
// another: refused access, or a sharing violation.
func renameHeld(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION)
}

// syncDir does nothing on Windows, which has no flush of a folder's
// entries: a rename is written through to the disk (replaceFile).
func syncDir(string) error { return nil }
