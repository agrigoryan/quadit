package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/integrations"
)

// TestTheSkillIsPrinted: `quadit skill` needs no server: it prints the skill
// this binary was built with.
func TestTheSkillIsPrinted(t *testing.T) {
	var out, errs bytes.Buffer
	if code := Run([]string{"skill"}, &out, &errs); code != 0 {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
	if out.String() != integrations.Skill || !strings.HasPrefix(out.String(), "---\nname: quadit\n") {
		t.Errorf("printed something other than the skill:\n%.200s", out.String())
	}
}

// TestTheSkillIsOnlyPrinted: `quadit skill install` writes nowhere.
func TestTheSkillIsOnlyPrinted(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // the home folder on Windows
	var out, errs bytes.Buffer
	if code := Run([]string{"skill", "install"}, &out, &errs); code != 2 {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
	if left, _ := os.ReadDir(home); len(left) != 0 {
		t.Fatalf("written into the home folder: %v", left)
	}
}
