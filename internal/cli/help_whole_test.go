package cli

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestTheAgentsHelpNamesWholeCommands: every quadit command the agent's
// help writes out in full takes as many arguments as it needs (args), so
// that an agent that runs one as written is not told its usage instead.
// A mention of a command by its name alone, or ending in "…", is not one
// written out.
func TestTheAgentsHelpNamesWholeCommands(t *testing.T) {
	written := regexp.MustCompile(`quadit ([a-z]+)((?: (?:"[^"]*"|[^\s"(),;:]+))*)`)
	word := regexp.MustCompile(`"[^"]*"|\S+`)
	checked := 0
	for _, m := range written.FindAllStringSubmatch(helpAgent, -1) {
		i := slices.IndexFunc(commands, func(c command) bool { return slices.Contains(c.names, m[1]) })
		if i < 0 || strings.TrimSpace(m[2]) == "" || strings.Contains(m[2], "…") {
			continue
		}
		given := 0
		for _, a := range word.FindAllString(m[2], -1) {
			if !strings.Contains(a, "=") && !strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "[") {
				given++
			}
		}
		if given < commands[i].args {
			t.Errorf("help agent writes %q: %s takes %d arguments (%s)", m[0], m[1], commands[i].args, commands[i].usage)
		}
		checked++
	}
	if checked < 10 {
		t.Fatalf("only %d commands written out were found in the help", checked)
	}
}
