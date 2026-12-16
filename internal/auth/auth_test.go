package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// A test binary hashes at testCost (see cost), so the cost the server
// hashes at is checked here, once.
func TestTheServerHashesAtFullCost(t *testing.T) {
	h, err := hashAt("correct horse", serverCost)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("hash = %s, want Argon2id at 64 MB, 3 passes, 2 threads", h)
	}
	if !checkPassword(h, "correct horse") || checkPassword(h, "wrong") {
		t.Fatal("a hash at the server's cost does not check out")
	}
}

// TestPasswordsAreHashedAFewAtATime: while every turn is taken, a hash or
// a check waits, and gives up when its context ends, or after a while
// (ErrBusy); a hash that is not there matches nothing.
func TestPasswordsAreHashedAFewAtATime(t *testing.T) {
	p := NewPasswords(1, time.Hour)
	h, err := p.Hash(t.Context(), "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := p.Check(t.Context(), h, "correct horse"); !ok || err != nil {
		t.Fatalf("the right password: %v %v", ok, err)
	}
	for _, encoded := range []string{"", "$argon2id$v=19$m=nope$x$y"} {
		if ok, err := p.Check(t.Context(), encoded, "correct horse"); ok || err != nil {
			t.Fatalf("checked against %q: %v %v", encoded, ok, err)
		}
	}

	if err := p.take(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := p.Hash(ctx, "correct horse"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a hash while the only turn is taken: %v", err)
	}
	if _, err := p.Check(ctx, h, "correct horse"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a check while the only turn is taken: %v", err)
	}
	p.give()
	if _, err := p.Hash(t.Context(), "correct horse"); err != nil {
		t.Fatalf("once the turn is given back: %v", err)
	}

	impatient := NewPasswords(1, 20*time.Millisecond)
	if err := impatient.take(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := impatient.Check(t.Context(), h, "correct horse"); !errors.Is(err, ErrBusy) {
		t.Fatalf("a check that waited its while: %v", err)
	}
}
func TestATokenOfNewAPITokensMakingHasItsForm(t *testing.T) {
	for range 100 {
		if token, _ := NewAPIToken(); !IsAPIToken(token) {
			t.Fatalf("%q is not of the form", token)
		}
	}
	token, _ := NewAPIToken()
	for _, s := range []string{"", "qrun_x", "type", token + " ", " " + token, token + "x", strings.Replace(token, "qd_", "qx_", 1), token[:len(token)-1] + "\""} {
		if IsAPIToken(s) {
			t.Fatalf("%q taken for a token", s)
		}
	}
}
