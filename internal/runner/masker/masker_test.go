package masker

import (
	"errors"
	"strings"
	"testing"
)

func TestOnlyRegisteredValuesAreMasked(t *testing.T) {
	t.Parallel()
	m := New()
	if got := m.Text("ANTHROPIC_API_KEY=sk-ant-0123456789"); got != "ANTHROPIC_API_KEY=sk-ant-0123456789" {
		t.Fatalf("masked by its name: %q", got)
	}
	if err := m.Register("sk-ant-0123456789", Secret); err != nil {
		t.Fatal(err)
	}
	if err := m.Register("qd_runtoken0123", RunToken); err != nil {
		t.Fatal(err)
	}
	if got := m.Text("key sk-ant-0123456789, token qd_runtoken0123"); got != "key [secret], token [run token]" {
		t.Fatalf("%q", got)
	}
	if err := m.Register("short", Secret); !errors.Is(err, ErrTooShort) {
		t.Fatalf("a short value: %v", err)
	}
	m.Forget("qd_runtoken0123")
	if got := m.Text("qd_runtoken0123"); got != "qd_runtoken0123" {
		t.Fatalf("forgotten, still masked: %q", got)
	}
}

// One value holding another is masked whole.
func TestTheLongestValueIsMaskedFirst(t *testing.T) {
	t.Parallel()
	m := New()
	_ = m.Register("secret-0123456789", Secret)
	_ = m.Register("secret-0123456789-more", RunToken)
	if got := m.Text("a secret-0123456789-more b"); got != "a [run token] b" {
		t.Fatalf("%q", got)
	}
}

// A secret in escapes is withheld whole; an unfinished text holds back an
// end that may begin one.
func TestASecretInEscapesIsWithheldAndAnEndThatMayBeginOneHeldBack(t *testing.T) {
	t.Parallel()
	m := New()
	_ = m.Register("qrunner_computer", Secret)
	if got := m.Text(`\u0071runner_computer`); got != TextWithheld {
		t.Fatalf("%q", got)
	}
	if got := m.Line(`\\x71runner_computer`); got != LineWithheld {
		t.Fatalf("%q", got)
	}
	if got := m.Text(`\u0071uiet`); got != `\u0071uiet` {
		t.Fatalf("%q", got)
	}
	if got := m.Unfinished("the key is qrunner_c"); got != "the key is " {
		t.Fatalf("%q", got)
	}
	if got := m.Unfinished("tests q"); !strings.HasSuffix(got, "tests ") {
		t.Fatalf("%q", got)
	}
}
