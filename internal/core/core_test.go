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
