package core

import (
	"encoding/json"
	"testing"
)

// TestAnApprovalKeepsNoSecretButItsDigest: of an approval's arguments, a
// secret one is kept only as a digest; one sent in any other form (a
// string, a number, an object) is blanked, an empty one is left, and the
// rest are kept as they are.
func TestAnApprovalKeepsNoSecretButItsDigest(t *testing.T) {
	t.Parallel()
	for args, want := range map[string]string{
		`{"url":"https://x","secret":"plain"}`:         `{"secret":"•••","url":"https://x"}`,
		`{"url":"https://x","secret":12345}`:           `{"secret":"•••","url":"https://x"}`,
		`{"url":"https://x","secret":{"v":"plain"}}`:   `{"secret":"•••","url":"https://x"}`,
		`{"url":"https://x","secret":"digest:v1:abc"}`: `{"url":"https://x","secret":"digest:v1:abc"}`,
		`{"url":"https://x","secret":""}`:              `{"url":"https://x","secret":""}`,
		`{"url":"https://x","secret":null}`:            `{"url":"https://x","secret":null}`,
	} {
		if got := string(KeptArgs("webhook.create", json.RawMessage(args))); got != want {
			t.Errorf("KeptArgs(%s) = %s, want %s", args, got, want)
		}
	}
}

// TestARepositoryAddressIsShownWithoutItsToken: the name or token in an
// http(s) address is blanked wherever the address leaves the store, also in
// one net/url cannot read; any other address is shown as it is.
func TestARepositoryAddressIsShownWithoutItsToken(t *testing.T) {
	for repo, shown := range map[string]string{
		"https://ghp_token@github.com/o/docs.git":  "https://" + Blanked + "@github.com/o/docs.git",
		"HTTP://bot:secret@10.0.0.7/docs":          "HTTP://" + Blanked + "@10.0.0.7/docs",
		"https://bot:p%ZZss@github.com/o/docs.git": "https://" + Blanked + "@github.com/o/docs.git",
		"https://github.com/o/docs.git":            "https://github.com/o/docs.git",
		"https://github.com/o/a@b.git":             "https://github.com/o/a@b.git",
		"git@github.com:o/docs.git":                "git@github.com:o/docs.git",
		"ssh://git@github.com/o/docs.git":          "ssh://git@github.com/o/docs.git",
		`file://D:\tmp\origin.git`:                 `file://D:\tmp\origin.git`,
		"/srv/docs.git":                            "/srv/docs.git",
	} {
		if got := ShownRepo(repo); got != shown {
			t.Errorf("ShownRepo(%q) = %q, want %q", repo, got, shown)
		}
	}
}
