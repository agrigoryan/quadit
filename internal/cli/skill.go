// The skill command: the skill this binary carries, printed.

package cli

import (
	"fmt"
	"io"

	"github.com/agrigoryan/quadit/integrations"
)

// skill prints the skill, for a person to put where their agent program
// reads skills. Nothing is written into a program's folders.
func skill(args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "usage: quadit skill   (prints the skill's text)")
		return 2
	}
	fmt.Fprint(stdout, integrations.Skill)
	return 0
}
