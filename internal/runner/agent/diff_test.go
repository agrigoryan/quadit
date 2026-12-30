package agent

import (
	"strings"
	"testing"
)

// A file's text before and after gives the hunks a person reads: the lines
// that changed, three around them, near ones in one hunk.
func TestAChangeIsShownByItsHunks(t *testing.T) {
	t.Parallel()
	lines := func(s ...string) string { return strings.Join(s, "\n") + "\n" }
	for name, c := range map[string]struct {
		before, after, want string
		added, removed      int
	}{
		"nothing changed":        {"a\n", "a\n", "", 0, 0},
		"a line, short file":     {"one\ntwo\nthree\n", "one\nTWO\nthree\n", "@@ -1,3 +1,3 @@\n one\n-two\n+TWO\n three", 1, 1},
		"a new file":             {"", "hi\n", "@@ -0,0 +1,1 @@\n+hi", 1, 0},
		"a file emptied":         {"hi\n", "", "@@ -1,1 +0,0 @@\n-hi", 0, 1},
		"added at the end":       {"a\nb\n", "a\nb\nc\n", "@@ -1,2 +1,3 @@\n a\n b\n+c", 1, 0},
		"removed at the start":   {"a\nb\n", "b\n", "@@ -1,2 +1,1 @@\n-a\n b", 0, 1},
		"a last line ended":      {"a\nb", "a\nb\n", "@@ -1,2 +1,2 @@\n a\n-b\n\\ No newline at end of file\n+b", 1, 1},
		"two far apart":          {lines("1", "2", "3", "4", "5", "6", "7", "8", "9"), lines("x", "2", "3", "4", "5", "6", "7", "8", "y"), "@@ -1,4 +1,4 @@\n-1\n+x\n 2\n 3\n 4\n@@ -6,4 +6,4 @@\n 6\n 7\n 8\n-9\n+y", 2, 2},
		"two near, what is kept": {lines("a", "b", "c"), lines("x", "b", "y"), "@@ -1,3 +1,3 @@\n-a\n+x\n b\n-c\n+y", 2, 2},
	} {
		var res ToolResult
		d := &DiffWriter{}
		d.Change(c.before, c.after)
		d.Told(&res)
		if res.Diff != c.want || res.Added != c.added || res.Removed != c.removed || res.DiffCut {
			t.Errorf("%s: %+v\nwant\n%s", name, res, c.want)
		}
	}
	// Two texts too long to compare line by line are one change.
	var res ToolResult
	long := &DiffWriter{}
	long.Change("same\n"+strings.Repeat("a\n", 3000)+"b\n", "same\n"+strings.Repeat("c\n", 3000)+"b\n")
	long.Told(&res)
	if res.Added != 3000 || res.Removed != 3000 || !strings.HasPrefix(res.Diff, "@@ -1,3002 +1,3002 @@\n same\n-a") {
		t.Errorf("a long change: +%d -%d %.60q", res.Added, res.Removed, res.Diff)
	}
	// Two files changed by one call are one diff.
	var both ToolResult
	two := &DiffWriter{}
	two.Change("a\n", "b\n")
	two.Change("", "c\n")
	two.Told(&both)
	if both.Diff != "@@ -1,1 +1,1 @@\n-a\n+b\n@@ -0,0 +1,1 @@\n+c" || both.Added != 2 || both.Removed != 1 {
		t.Errorf("two changes: %+v", both)
	}
}
