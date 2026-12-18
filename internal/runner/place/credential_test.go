package place

import (
	"slices"
	"testing"
)

func TestOnlyAnAddressWithACredentialIsRefused(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]bool{
		"https://tok@host/x.git": true, "https://u:p@host/x.git": true, "ssh://git:pw@host/x.git": true,
		"ssh://git@host/x.git": false, "git@host:x.git": false, "https://host/x.git": false, "/srv/x.git": false,
	} {
		if CredentialURL(raw) != want {
			t.Errorf("%s: %v", raw, !want)
		}
	}
}

func TestOnlyPassedValuesThatLookSecretAreGiven(t *testing.T) {
	t.Parallel()
	base := []string{"DEPLOY_TOKEN=t", "my_api_key=k", "DB_URL=https://u:p@h/x", "OAuth_Thing=o", "PLAIN=p", "HOST_URL=https://h/x",
		"NOT_PASSED_SECRET=x", "EMPTY_KEY=",
		"GIT_AUTHOR_NAME=an", "GIT_AUTHOR_EMAIL=ae", "GIT_COMMITTER_NAME=cn", "AUTHOR_AUTH=aa"}
	pass := []string{"DEPLOY_TOKEN", "my_api_key", "DB_URL", "OAuth_Thing", "PLAIN", "HOST_URL", "EMPTY_KEY", "GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "AUTHOR_AUTH"}
	got := PassedSecrets(base, pass)
	want := []string{"t", "k", "https://u:p@h/x", "o", "aa"}
	if !slices.Equal(got, want) {
		t.Fatalf("%q, want %q", got, want)
	}
}
