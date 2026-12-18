package sqlstore

import (
	"slices"
	"testing"
)

// TestAFolderHoldsAnotherByComponents checks the overlap's comparison on
// components of either system's form, case-folded or not.
func TestAFolderHoldsAnotherByComponents(t *testing.T) {
	for _, c := range []struct {
		outer, inner []string
		fold, want   bool
	}{
		{[]string{`C:\`, "src"}, []string{`C:\`, "src", "game"}, false, true},
		{[]string{`C:\`, "src", "game"}, []string{`C:\`, "src"}, false, false}, // held, not holding
		{[]string{`C:\`, "Src"}, []string{`c:\`, "src", "game"}, true, true},   // the drive and names folded
		{[]string{`C:\`, "Src"}, []string{`c:\`, "src", "game"}, false, false},
		{[]string{`C:\`, "src"}, []string{`D:\`, "src"}, true, false}, // another drive
		{[]string{`\\host\share\`, "a"}, []string{`\\HOST\Share\`, "a"}, true, true},
		{[]string{"/", "Users", "É"}, []string{"/", "users", "é", "x"}, true, true},
		{[]string{"/", "src", "gam"}, []string{"/", "src", "game"}, true, false}, // whole components
	} {
		if got := pathHolds(c.outer, c.inner, c.fold); got != c.want {
			t.Errorf("%q holds %q (fold %v): %v, want %v", c.outer, c.inner, c.fold, got, c.want)
		}
	}
	if parts, ok := pathComponents(osPath("/Users/x/../y/")); !ok || !slices.Equal(parts[1:], []string{"Users", "y"}) {
		t.Errorf("the components: %q, %v", parts, ok)
	}
	if _, ok := pathComponents("relative/path"); ok {
		t.Error("a relative path has no components")
	}
}
