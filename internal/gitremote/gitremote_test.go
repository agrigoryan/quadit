package gitremote

import "testing"

// TestWhatARepositorysAddressMayBe: an install admin names a repository by
// https, http or ssh (scp-like too, a host in brackets as well), or by a
// path on the server; wherever it leads. What git would read as an option,
// a transport helper or a transport the server does not use, a line break,
// and a name or token in an https address are refused.
func TestWhatARepositorysAddressMayBe(t *testing.T) {
	for repo, taken := range map[string]bool{
		"https://8.8.8.8/owner/docs.git":               true,
		"http://8.8.8.8/docs":                          true,
		"ssh://git@8.8.8.8/owner/docs.git":             true,
		"git+ssh://8.8.8.8/docs":                       true,
		"git@8.8.8.8:owner/docs.git":                   true,
		"[2606:4700:4700::1111]:docs.git":              true,
		"git@[2606:4700:4700::1111]:docs.git":          true,
		"[2606::1]:docs.git":                           true,
		"git@[::1]:docs.git":                           true,
		"/srv/docs.git":                                true,
		"docs.git":                                     true,
		"file:///srv/docs.git":                         true,
		`file://D:\tmp\origin.git`:                     true,
		"FILE:///D:/tmp/origin.git":                    true,
		`C:\docs`:                                      true,
		"http://127.0.0.1:8080/internal":               true,
		"git@10.0.0.7:docs.git":                        true,
		"https://no-such-host.invalid/docs.git":        true,
		"-oProxyCommand=x@[2606:4700:4700::1111]:docs": false,
		"--upload-pack=touch /tmp/x":                   false,
		"-c":                                           false,
		"ext::sh -c touch% /tmp/x":                     false,
		"fd::17":                                       false,
		"git://8.8.8.8/docs.git":                       false,
		"ftp://8.8.8.8/docs.git":                       false,
		"ssh://-oProxyCommand=x/docs":                  false,
		"-oProxyCommand=x@8.8.8.8:docs":                false,
		"https://8.8.8.8/docs\n":                       false,
		"https://ghp_token@8.8.8.8/owner/docs.git":     false,
		"https://bot:secret@8.8.8.8/owner/docs.git":    false,
	} {
		if err := Check(repo); (err == nil) != taken {
			t.Errorf("%q: err = %v, want taken %v", repo, err, taken)
		}
	}
}
