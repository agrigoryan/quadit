package cli

import "testing"

// On Windows a name with a drive (D:report.txt), a stream (a.txt:x) or a
// device's (CON) is not a file in the folder: the file's id is its name.
func TestAWindowsFileNameStaysInTheFolder(t *testing.T) {
	for name, want := range map[string]string{
		"D:report.txt": testFileID + ".txt",
		"a.txt:hidden": testFileID,
		"CON":          testFileID,
		"report.txt":   "report.txt",
	} {
		if got := safeFileName(name, testFileID); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}
