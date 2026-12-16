package privatefile

import (
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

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
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sddl := sd.String()
	if control&windows.SE_DACL_PROTECTED == 0 || !strings.Contains(sddl, user.User.Sid.String()) || strings.Contains(sddl, ";WD)") || strings.Contains(sddl, ";BU)") {
		t.Fatalf("the access list: %s", sddl)
	}
}
