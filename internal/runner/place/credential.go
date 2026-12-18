package place

import (
	"net/url"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/runner/system"
)

// CredentialURL is whether a URL (a remote's, a variable's value)
// carries a credential: a password in its userinfo, or any userinfo on http(s), where a token
// alone in it is the common form (https://<token>@host/…). An ssh user
// (git@host:…, ssh://git@host/…) is none.
func CredentialURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return false // scp-like (git@host:path) or a path: no password can be in it
	}
	if _, has := u.User.Password(); has {
		return true
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "ftp", "ftps":
		return true
	}
	return false
}

// secretWords are what a variable's name holds when its value is likely
// a secret (case aside).
var secretWords = []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL", "AUTH"}

// secretWord is whether the name (upper case) holds w: AUTH only where
// it is not AUTHOR's (GIT_AUTHOR_NAME is no secret, and masking it would
// shred every line naming the author).
func secretWord(name, w string) bool {
	for i := strings.Index(name, w); i >= 0; {
		if w != "AUTH" || !strings.HasPrefix(name[i+len(w):], "OR") {
			return true
		}
		next := strings.Index(name[i+1:], w)
		if next < 0 {
			return false
		}
		i += 1 + next
	}
	return false
}

// PassedSecrets are the values of base that pass lets through (PassNamed)
// and are likely secrets: the variable's name holds one of secretWords,
// or the value is a URL with a credential in it (CredentialURL). The
// masker is given them before anything of a claim runs; the caller
// leaves out those too short to mask.
func PassedSecrets(base, pass []string) []string {
	var out []string
	for _, kv := range base {
		name, value, _ := strings.Cut(kv, "=")
		upper := strings.ToUpper(system.EnvName(name))
		if value == "" || !PassNamed(system.EnvName(name), pass) {
			continue
		}
		if slices.ContainsFunc(secretWords, func(w string) bool { return secretWord(upper, w) }) || CredentialURL(value) {
			out = append(out, value)
		}
	}
	return out
}
