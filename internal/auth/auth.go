// Package auth holds the credential primitives: password hashes, random
// tokens and their stored hashes, and sealing secrets at rest.
//
//	auth.go   passwords, tokens and the Sealer
//	totp.go   two-step codes (TOTP)
package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/argon2"
)

// argonCost is the work and memory one Argon2id hash takes. It is written
// into each hash, so a hash is checked at the cost it was made with, and
// the cost of new hashes can change.
type argonCost struct {
	time    uint32
	memory  uint32 // in KiB
	threads uint8
}

// serverCost is 64 MB and 3 passes, as OWASP suggests for 2024 onward with
// memory to spare.
var serverCost = argonCost{time: 3, memory: 64 * 1024, threads: 2}

// testCost is what a test binary hashes with: under the race detector one
// hash at serverCost takes half a second, and the tests make hundreds.
var testCost = argonCost{time: 1, memory: 64, threads: 2}

// cost is what new hashes take: testCost only in a test binary, which is
// the one place testing.Testing reports true.
func cost() argonCost {
	if testing.Testing() {
		return testCost
	}
	return serverCost
}

const argonKeyLen = 32

// Passwords hashes and checks passwords, a few at a time. Each takes
// serverCost's 64 MB for a moment, so many at once (a burst of sign-ins, a
// member confirming one change after another) would take the server's
// memory; one waits for its turn while its context lasts, and at most a
// while (ErrBusy), so a flood of sign-ins does not keep the rest waiting
// without end. A server keeps one for all its requests.
type Passwords struct {
	turns chan struct{}
	wait  time.Duration
}

// ErrBusy is a turn at work done a few at a time not had in the while a
// caller waits: every turn was taken all along. The caller is told to try
// again in a moment.
var ErrBusy = errors.New("the server is busy; try again in a moment")

// NewPasswords returns Passwords that hash or check at most atOnce
// passwords at a time, each waiting at most wait for its turn.
func NewPasswords(atOnce int, wait time.Duration) *Passwords {
	return &Passwords{turns: make(chan struct{}, atOnce), wait: wait}
}

// Hash returns an Argon2id hash of password in the standard encoded form,
// or ctx's error when it ended while waiting for a turn.
func (p *Passwords) Hash(ctx context.Context, password string) (string, error) {
	if err := p.take(ctx); err != nil {
		return "", err
	}
	defer p.give()
	return HashPassword(password)
}

// Check reports whether password matches an encoded hash, or gives ctx's
// error when it ended while waiting for a turn. A hash that is empty or
// does not read (an account with no password, or no account at all) takes
// as long as a real one and matches nothing: how long a sign-in takes
// does not tell whether the account is there or has a password.
func (p *Passwords) Check(ctx context.Context, encoded, password string) (bool, error) {
	if err := p.take(ctx); err != nil {
		return false, err
	}
	defer p.give()
	return checkPassword(encoded, password), nil
}

// take waits for a turn, or for ctx to end, or gives ErrBusy after wait.
func (p *Passwords) take(ctx context.Context) error {
	timer := time.NewTimer(p.wait)
	defer timer.Stop()
	select {
	case p.turns <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ErrBusy
	}
}

// give ends a turn.
func (p *Passwords) give() { <-p.turns }

// HashPassword returns an Argon2id hash in the standard encoded form. It
// is for a command that sets one password and ends; a server hashes
// through Passwords.
func HashPassword(password string) (string, error) { return hashAt(password, cost()) }

// hashAt is HashPassword at a cost.
func hashAt(password string, c argonCost) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, c.time, c.memory, c.threads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", c.memory, c.time, c.threads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

// checkPassword reports whether password matches an encoded hash. One that
// does not read is checked against nothing at the cost of a new hash.
func checkPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	var m, t uint32
	var p uint8
	var salt, want []byte
	readable := len(parts) == 6 && parts[1] == "argon2id"
	if readable {
		_, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p)
		var err1, err2 error
		salt, err1 = base64.RawStdEncoding.DecodeString(parts[4])
		want, err2 = base64.RawStdEncoding.DecodeString(parts[5])
		readable = err == nil && err1 == nil && err2 == nil && m <= 1<<21 && t <= 20
	}
	if !readable {
		c := cost()
		argon2.IDKey([]byte(password), make([]byte, 16), c.time, c.memory, c.threads, argonKeyLen)
		return false
	}
	got := argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// CheckPasswordRules refuses passwords too weak to accept.
func CheckPasswordRules(password string) error {
	if len(password) < 10 {
		return errors.New("a password needs at least 10 characters")
	}
	if len(password) > 256 {
		return errors.New("a password is at most 256 characters")
	}
	return nil
}

// Random returns n random bytes as URL-safe text.
func Random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // the system has no randomness: nothing safe can be done
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// Hash returns the hex SHA-256 of a token. Tokens are long and random, so a
// plain hash is enough to store them safely.
func Hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// NewAPIToken returns a new API token and the prefix shown for it later.
// The token is "qd_" + 8 visible characters + "_" + the secret part.
func NewAPIToken() (token, prefix string) {
	prefix = "qd_" + Random(6)
	return prefix + "_" + Random(30), prefix
}

// tokenShaped matches what has the shape of a token of NewAPIToken's
// making: its prefix, then 8 and 40 characters of base64url.
var tokenShaped = regexp.MustCompile(`qd_[A-Za-z0-9_-]{8}_[A-Za-z0-9_-]{40}`)

// IsAPIToken reports whether s is a token of NewAPIToken's shape, and
// nothing else: the run token a computer is given must be one, so what
// blanks and masks tokens surely finds it.
func IsAPIToken(s string) bool {
	return strings.HasPrefix(s, "qd_") && tokenShaped.FindString(s) == s
}

// HiddenToken is what BlankTokens puts in a token's place.
const HiddenToken = "qd_[hidden]"

// BlankTokens is s with everything shaped like a Quadit token blanked:
// words a program wrote (a step, its last message) that are kept and
// shown may hold one it printed.
func BlankTokens(s string) string {
	if !strings.Contains(s, "qd_") {
		return s
	}
	return tokenShaped.ReplaceAllString(s, HiddenToken)
}

// Sealer encrypts secrets kept in the database (integration tokens, mail
// passwords) with the install's key, and digests those that are only
// compared.
type Sealer struct {
	aead      cipher.AEAD
	digestKey []byte
}

// NewSealer derives a sealer from the install secret.
func NewSealer(secret []byte) (*Sealer, error) {
	key := sha256.Sum256(append([]byte("quadit seal v1\n"), secret...))
	digestKey := sha256.Sum256(append([]byte("quadit digest v1\n"), secret...))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	return &Sealer{aead: aead, digestKey: digestKey[:]}, err
}

// Digest is a keyed digest of plain: the same for the same plain, and
// without the install's key no way to find a plain that gives it, however
// short or guessable plain is.
func (s *Sealer) Digest(plain string) string {
	mac := hmac.New(sha256.New, s.digestKey)
	mac.Write([]byte(plain))
	return hex.EncodeToString(mac.Sum(nil))
}

// Seal encrypts plain. The result is safe to store as text.
func (s *Sealer) Seal(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return "v1:" + base64.RawStdEncoding.EncodeToString(s.aead.Seal(nonce, nonce, []byte(plain), nil)), nil
}

// Open decrypts what Seal made.
func (s *Sealer) Open(sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(sealed, "v1:"))
	if err != nil || len(raw) < s.aead.NonceSize() {
		return "", errors.New("sealed value is damaged")
	}
	plain, err := s.aead.Open(nil, raw[:s.aead.NonceSize()], raw[s.aead.NonceSize():], nil)
	if err != nil {
		return "", errors.New("sealed value cannot be opened with this install's secret")
	}
	return string(plain), nil
}
