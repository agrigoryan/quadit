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
	"strings"

	"github.com/agrigoryan/quadit/internal/runner/masker"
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
	tokenMasked  = masker.RunToken
	secretMasked = masker.Secret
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
// (masker.TextWithheld).
func (r *run) masked(text string) string {
	if r.mask == nil {
		return text
	}
	s := r.mask.Replace(text)
	if masker.Hides(s, r.secrets...) {
		return masker.TextWithheld
	}
	return s
}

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
	if masker.Hides(s, r.secrets...) {
		return masker.LineWithheld
	}
	return s
}

// unfinished is a masked text still being said, as heldBack shows it.
func (r *run) unfinished(text string) string { return masker.HeldBack(text, r.secrets...) }
