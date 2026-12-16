// What an agent's model, effort and instructions may be: one rule, which
// the server holds them to when they are set and a computer holds a run's
// to before it starts the program.

package core

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// What an agent's model, effort and instructions may be. Model and effort
// are passed to the program as they are, so each is held to a form that
// cannot be read as anything else on its command line.
const (
	AgentModelMost        = 100
	AgentInstructionsMost = 8000
)

var agentEffortForm = regexp.MustCompile(`^[a-z]{1,16}$`)

// AgentRunProblem is what is wrong, if anything, with an agent's model,
// effort and instructions: the field, and why. A model that is not one
// short line or that starts with "-" (a program would read it as a
// switch), an effort that is not a lower-case word, or instructions too
// long or holding a control character other than a newline or a tab.
// Empty model, effort and instructions leave the program's own.
func AgentRunProblem(model, effort, instructions string) (field, why string) {
	switch {
	case model != "" && (utf8.RuneCountInString(model) > AgentModelMost || !utf8.ValidString(model) ||
		strings.ContainsFunc(model, unicode.IsControl) || strings.HasPrefix(model, "-")):
		return "model", fmt.Sprintf("a model is one line of at most %d characters, not starting with -, passed to the program as it is", AgentModelMost)
	case effort != "" && !agentEffortForm.MatchString(effort):
		return "effort", "an effort is a word of 1 to 16 lower-case letters (low, medium, high), passed to the program as it is"
	case utf8.RuneCountInString(instructions) > AgentInstructionsMost:
		return "instructions", fmt.Sprintf("instructions are at most %d characters", AgentInstructionsMost)
	case !utf8.ValidString(instructions) || strings.ContainsFunc(instructions, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }):
		return "instructions", "instructions are text: no control character but newlines and tabs"
	}
	return "", ""
}
