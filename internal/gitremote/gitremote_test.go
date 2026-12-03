package gitremote

import (
	"context"
	"net/netip"
	"testing"
)

// TestWhereARepositoryMayLead: anyone may name a public https, http or ssh
// repository; a path on the server, a file:// URL or a host on a private
// network only an install admin (Local), or an operator's allowed network;
// what git would read as an option, or a transport the server does not
// use, nobody.
func TestWhereARepositoryMayLead(t *testing.T) {
	ctx := context.Background()
	anyone, admin := Reach{}, Reach{Local: true}
	cases := []struct {
		repo          string
		anyone, admin bool
	}{
		{"https://8.8.8.8/owner/docs.git", true, true},
		{"http://8.8.8.8/docs", true, true},
		{"ssh://git@8.8.8.8/owner/docs.git", true, true},
		{"git+ssh://8.8.8.8/docs", true, true},
		{"git@8.8.8.8:owner/docs.git", true, true},
		{"[2606:4700:4700::1111]:docs.git", true, true},
		{"git@[2606:4700:4700::1111]:docs.git", true, true},
		{"[2606::1]:docs.git", true, true},
		{"git@[::1]:docs.git", false, true},
		{"-oProxyCommand=x@[2606:4700:4700::1111]:docs", false, false},
		{"/srv/docs.git", false, true},
		{"docs.git", false, true},
		{"file:///srv/docs.git", false, true},
		{`C:\docs`, false, true},
		{"http://127.0.0.1:8080/internal", false, true},
		{"https://localhost/docs.git", false, true},
		{"ssh://169.254.169.254/x", false, true},
		{"git@10.0.0.7:docs.git", false, true},
		{"--upload-pack=touch /tmp/x", false, false},
		{"-c", false, false},
		{"ext::sh -c touch% /tmp/x", false, false},
		{"fd::17", false, false},
		{"git://8.8.8.8/docs.git", false, false},
		{"ftp://8.8.8.8/docs.git", false, false},
		{"ssh://-oProxyCommand=x/docs", false, false},
		{"-oProxyCommand=x@8.8.8.8:docs", false, false},
		{"https://8.8.8.8/docs\n", false, false},
		{"https://ghp_token@8.8.8.8/owner/docs.git", false, false},
		{"https://bot:secret@8.8.8.8/owner/docs.git", false, false},
		{"https://no-such-host.invalid/docs.git", false, true},
	}
	for _, c := range cases {
		if err := anyone.Check(ctx, c.repo); (err == nil) != c.anyone {
			t.Errorf("anyone, %q: err = %v, want allowed %v", c.repo, err, c.anyone)
		}
		if err := admin.Check(ctx, c.repo); (err == nil) != c.admin {
			t.Errorf("an install admin, %q: err = %v, want allowed %v", c.repo, err, c.admin)
		}
	}
	lan := Reach{Networks: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}
	if err := lan.Check(ctx, "git@10.0.0.7:docs.git"); err != nil {
		t.Errorf("a host in an allowed network: %v", err)
	}
	if err := lan.Check(ctx, "/srv/docs.git"); err == nil {
		t.Error("an allowed network opens the server's disk")
	}
}
