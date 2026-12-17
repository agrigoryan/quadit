// The run token, and the other secrets the runner knows of, kept out of
// what a run writes and sends.
//
// What is masked: the run token; the computer's token; and the value of
// every variable of the program's environment whose name says it holds a
// secret (secretWords) and that is at least minSecret long: a provider's
// key, a sign-in token. What cannot be: a secret the runner does not
// know of (one a tool reads from a file and prints), one shorter than
// minSecret, and one a program prints split across lines or cut.

package runner

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// secretWords are what a variable's name holds when its value is a
// secret, whatever their case.
var secretWords = []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL"}

// minSecret is the shortest value masked as a secret: shorter ones are too
// likely to be any text's words.
const minSecret = 12

// The words a secret is masked with: the run token's own, and one naming
// nothing for the others.
const (
	tokenMasked  = "[run token]"
	secretMasked = "[secret]"
)

// newMask is what masks a run's secrets: the run token, the computer's,
// and the secrets of the program's environment; and every secret, the run
// token first, for the escaped forms (hides).
func newMask(runToken, computerToken string, env []string) (*strings.Replacer, []string) {
	secrets := []string{}
	if len(computerToken) >= minSecret {
		secrets = append(secrets, computerToken)
	}
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		upper := strings.ToUpper(name)
		if len(value) >= minSecret && slices.ContainsFunc(secretWords, func(w string) bool { return strings.Contains(upper, w) }) {
			secrets = append(secrets, value)
		}
	}
	// The longest first, so that one holding another is masked whole.
	slices.SortFunc(secrets, func(a, b string) int { return cmp.Or(cmp.Compare(len(b), len(a)), strings.Compare(a, b)) })
	secrets = slices.DeleteFunc(slices.Compact(secrets), func(s string) bool { return s == runToken })
	pairs := []string{runToken, tokenMasked}
	for _, s := range secrets {
		pairs = append(pairs, s, secretMasked)
	}
	return strings.NewReplacer(pairs...), append([]string{runToken}, secrets...)
}

// masked is text with the run's secrets taken out, before anything cuts
// it: what an item, a reply or an error says. A text that still gives one
// once its escapes are read, at any depth, is withheld whole
// (textWithheld).
func (r *run) masked(text string) string {
	if r.mask == nil {
		return text
	}
	s := r.mask.Replace(text)
	if hides(s, r.secrets...) {
		return textWithheld
	}
	return s
}

// textWithheld stands for a text of the program's that would give a
// secret however it was masked; lineWithheld, in the log, for such a
// line.
const (
	textWithheld = "[withheld: it held a secret in a form not masked]"
	lineWithheld = "[a line holding a secret in a form not masked was left out]"
)

// loggable is a line of the program's (its output or its errors) as the
// log may hold it: the run token masked as it is written; a line that
// still gives it once its escapes are read (\u0071 for q, say), however
// many times escaped, is withheld whole. The readers are given the line as
// the program wrote it.
func (r *run) loggable(line []byte) string {
	if r.mask == nil {
		return string(line)
	}
	s := r.mask.Replace(string(line))
	if hides(s, r.secrets...) {
		return lineWithheld
	}
	return s
}

// unescapesMost is how many times hides reads a text's escapes.
const unescapesMost = 8

// hides is whether s gives one of secrets once its escapes are read,
// again and again until nothing changes: a text still changing after
// unescapesMost readings is taken to hide one.
func hides(s string, secrets ...string) bool {
	for range unescapesMost {
		if !strings.Contains(s, `\`) {
			return false
		}
		next := unescaped(s)
		if next == s {
			return false
		}
		if slices.ContainsFunc(secrets, func(secret string) bool { return strings.Contains(next, secret) }) {
			return true
		}
		s = next
	}
	return true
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

// heldBack is a text still being said without its end when that end may
// be the first letters of a secret: shown when what follows says it is
// not one, masked when it is. An end of fewer than heldMost letters is
// taken for one only where a word begins (the s of "tests" is not).
func heldBack(s string, secrets ...string) string {
	for changed := true; changed; {
		changed = false
		for _, secret := range secrets {
			for k := min(len(secret)-1, len(s)); k > 0; k-- {
				if strings.HasSuffix(s, secret[:k]) && (k >= heldMost || !wordGoesOn(s[:len(s)-k])) {
					s, changed = s[:len(s)-k], true
					break
				}
			}
		}
	}
	return s
}

// heldMost is how long an end must be to be held back inside a word.
const heldMost = 6

// wordGoesOn is whether s ends in a letter or a digit: what follows it
// is the same word's.
func wordGoesOn(s string) bool {
	r, _ := utf8.DecodeLastRuneInString(s)
	return s != "" && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

// unfinished is a masked text still being said, as heldBack shows it.
func (r *run) unfinished(text string) string { return heldBack(text, r.secrets...) }
