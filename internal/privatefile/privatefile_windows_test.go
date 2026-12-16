package privatefile

import (
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The file's access list, read by its entries' SIDs (its text names some
// by alias: the built-in Administrator, as CI runs, is LA): the person
// running the program, SYSTEM and Administrators, each allowed all, and
// nothing taken from the folder (protected).
func TestAFileIsKeptToItsOwnerByItsAccessList(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runner.json")
	if err := Write(path, []byte(`{"token":"x"}`)); err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil {
		t.Fatal(err)
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("the access list takes from the folder's: %s", sd)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		t.Fatal(err)
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatal(err)
	}
	want := []*windows.SID{user.User.Sid, system, admins}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if int(dacl.AceCount) != len(want) {
		t.Fatalf("the access list has %d entries: %s", dacl.AceCount, sd)
	}
	for i, sid := range want {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(i), &ace); err != nil {
			t.Fatal(err)
		}
		got := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		// GENERIC_ALL, as the file was made with, is stored as the file's
		// every right (FA: 0x1F01FF).
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !got.Equals(sid) || ace.Mask != 0x1F01FF {
			t.Fatalf("entry %d is %v of type %d with %#x, want %v allowed all: %s", i, got, ace.Header.AceType, ace.Mask, sid, sd)
		}
	}
}
