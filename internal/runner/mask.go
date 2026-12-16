// The run token kept out of what a run writes and sends.

package runner

import (
	"strconv"
	"strings"
)

// masked is text with the run token taken out.
func (r *run) masked(text string) string {
	if r.mask == nil {
		return text
	}
	return r.mask.Replace(text)
}

// lineWithheld stands in the log for a line of the program's that would
// give the run token however it was masked.
const lineWithheld = "[a line holding the run token in a form not masked was left out]"

// loggable is a line of the program's (its output or its errors) as the
// log may hold it: the run token masked as it is written; a line that
// still gives it once its escapes are read (\u0071 for q, say) is
// withheld whole. The readers are given the line as the program wrote it.
func (r *run) loggable(line []byte) string {
	if r.mask == nil {
		return string(line)
	}
	s := r.mask.Replace(string(line))
	if strings.Contains(s, `\`) && strings.Contains(unescaped(s), r.token) {
		return lineWithheld
	}
	return s
}

// unescaped is s with its escapes read: \uXXXX, \xXX and a backslash
// before any other character.
func unescaped(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		width := map[byte]int{'u': 4, 'x': 2}[s[i+1]]
		if width > 0 && i+2+width <= len(s) {
			if n, err := strconv.ParseUint(s[i+2:i+2+width], 16, 32); err == nil {
				b.WriteRune(rune(n))
				i += 1 + width
				continue
			}
		}
		b.WriteByte(s[i+1])
		i++
	}
	return b.String()
}
