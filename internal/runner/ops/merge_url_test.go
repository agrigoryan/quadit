package ops

import "testing"

func TestOnlyAnAddressWithACredentialIsRefused(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]bool{
		"https://tok@host/x.git": true, "https://u:p@host/x.git": true, "ssh://git:pw@host/x.git": true,
		"ssh://git@host/x.git": false, "git@host:x.git": false, "https://host/x.git": false, "/srv/x.git": false,
	} {
		if credentialURL(raw) != want {
			t.Errorf("%s: %v", raw, !want)
		}
	}
}
