// Words as they are sent to the server: on one line, without what does
// not show, cut to a most.

package wire

import (
	"strings"
	"unicode"
)

// LineOf is words written by someone else as one line: each run of
// spaces, line breaks and controls one space, the characters that do not
// show (unseen) left out, no space at either end. Every one-line value a
// member or a program wrote is put so before it is quoted or cut.
func LineOf(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r) || unicode.IsControl(r):
			return ' '
		case Unseen(r):
			return -1
		}
		return r
	}, s)), " ")
}

// Unseen is a character words lose when they are shown: a format
// character (bidi controls, zero-width marks), but the joiners an emoji or
// a script needs.
func Unseen(r rune) bool {
	return unicode.Is(unicode.Cf, r) && r != '\u200c' && r != '\u200d'
}

// OneLine is s on one line, without control characters, at most most
// characters: a title as a transcript carries it.
func OneLine(s string, most int) string {
	s = LineOf(s)
	if r := []rune(s); len(r) > most {
		s = string(r[:most-1]) + "…"
	}
	return s
}

// FirstLine is the first line of s that holds anything.
func FirstLine(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		if strings.TrimSpace(line) != "" {
			return line
		}
	}
	return ""
}
