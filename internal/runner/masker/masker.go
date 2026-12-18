// Package masker keeps secrets out of what the runner writes and sends:
// program output, transcripts, logs and git's error words. Its values are
// registered explicitly by whoever knows them (the server's database URL
// and secret, the app key, each run token at its grant, each
// program-family value given to a program, each storage credential); it
// never guesses a secret from a variable's name.
//
// What it cannot mask: a secret it was not given, and one a program
// prints split across lines or cut. A text that gives a secret once its
// escapes are read is withheld whole.
package masker

import (
	"cmp"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// MinValue is the shortest value registered: a shorter one is too likely
// to be any text's letters, and masking it would mangle everything.
const MinValue = 8

// ErrTooShort is a value shorter than MinValue.
var ErrTooShort = errors.New("a value to mask must be at least 8 bytes")

// The words a value is masked with.
const (
	RunToken = "[run token]"
	Secret   = "[secret]"
)

// The words for a text, or a log line, that would give a secret however
// it was masked.
const (
	TextWithheld = "[withheld: it held a secret in a form not masked]"
	LineWithheld = "[a line holding a secret in a form not masked was left out]"
)

// Masker is the one masker: values registered, and what replaces each.
type Masker struct {
	mu      sync.RWMutex
	words   map[string]string // value → the words it is masked with
	repl    *strings.Replacer
	secrets []string // the values, longest first
}

// New is a masker with nothing registered.
func New() *Masker {
	m := &Masker{words: map[string]string{}}
	m.rebuild()
	return m
}

// Register masks value with words (RunToken, Secret) from now on. A value
// registered again keeps its first words.
func (m *Masker) Register(value, words string) error {
	if len(value) < MinValue {
		return ErrTooShort
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.words[value]; !ok {
		m.words[value] = words
		m.rebuild()
	}
	return nil
}

// Forget stops masking value (a run token once its claim is reaped).
func (m *Masker) Forget(value string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.words[value]; ok {
		delete(m.words, value)
		m.rebuild()
	}
}

// rebuild makes the replacer again: the longest value first, so one that
// holds another is masked whole.
func (m *Masker) rebuild() {
	m.secrets = slices.Collect(func(yield func(string) bool) {
		for v := range m.words {
			if !yield(v) {
				return
			}
		}
	})
	slices.SortFunc(m.secrets, func(a, b string) int { return cmp.Or(cmp.Compare(len(b), len(a)), strings.Compare(a, b)) })
	pairs := make([]string, 0, 2*len(m.secrets))
	for _, s := range m.secrets {
		pairs = append(pairs, s, m.words[s])
	}
	m.repl = strings.NewReplacer(pairs...)
}

func (m *Masker) current() (*strings.Replacer, []string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.repl, m.secrets
}

// Text is s with every value masked, before anything cuts it; a text that
// still gives one once its escapes are read is TextWithheld.
func (m *Masker) Text(s string) string {
	repl, secrets := m.current()
	s = repl.Replace(s)
	if Hides(s, secrets...) {
		return TextWithheld
	}
	return s
}

// Line is a log line with every value masked; one that still gives one
// once its escapes are read is LineWithheld.
func (m *Masker) Line(s string) string {
	repl, secrets := m.current()
	s = repl.Replace(s)
	if Hides(s, secrets...) {
		return LineWithheld
	}
	return s
}

// Unfinished is a masked text still being said, as HeldBack shows it.
func (m *Masker) Unfinished(s string) string {
	_, secrets := m.current()
	return HeldBack(s, secrets...)
}

// unescapesMost is how many times Hides reads a text's escapes.
const unescapesMost = 8

// Hides is whether s gives one of secrets once its escapes are read,
// again and again until nothing changes: a text still changing after
// unescapesMost readings is taken to hide one.
func Hides(s string, secrets ...string) bool {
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

// HeldBack is a text still being said without its end when that end may
// be the first letters of a secret: shown when what follows says it is
// not one, masked when it is. An end of fewer than heldMost letters is
// taken for one only where a word begins (the s of "tests" is not).
func HeldBack(s string, secrets ...string) string {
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
