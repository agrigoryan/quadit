// Package gitremote judges the address of a git repository that someone
// gave the server to sync pages with (a repository source): the forms of it
// the server takes, and whether the server may reach it for them.
//
// It hides git's ways of writing an address (a URL, the scp-like
// user@host:path, a path on the server's disk, a transport helper's
// name::address) and how the host one names is judged: by package
// outbound's rules, as every address a user chose is, so that a source
// cannot point the server's git at the server itself, at another
// workspace's working copy on its disk, or at its private network.
package gitremote

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/outbound"
)

// Reach is how far a source's repository may lead, by who set it.
type Reach struct {
	// Local lets it lead anywhere the server's git can go: a path on the
	// server's disk or a file:// URL, and a host on the machine itself or
	// on a private network. Only an install admin, who runs the machine
	// anyway, gets it.
	Local bool
	// Networks are the private networks the server's operator opened to
	// what users set (QUADIT_ALLOW_PRIVATE_NETWORKS); they are reached
	// without Local.
	Networks []netip.Prefix
}

// Check refuses an address the server may not sync with for this reach,
// with a message for a person. Without Local the address is an https,
// http or ssh one (scp-like user@host:path too) whose host resolves to
// public addresses or to the allowed networks, looked up now: the same
// address may resolve elsewhere later, so it is checked again before each
// sync.
func (r Reach) Check(ctx context.Context, repo string) error {
	if strings.HasPrefix(repo, "-") {
		return errors.New("a repository's address cannot start with -")
	}
	host, local, err := parse(repo)
	if err != nil {
		return err
	}
	if r.Local {
		return nil
	}
	if local {
		return errors.New("only an install admin may sync with a repository on the server's own disk; give an https or ssh address")
	}
	if err := outbound.CheckHost(ctx, host, r.Networks); err != nil {
		if blocked, ok := errors.AsType[*outbound.BlockedError](err); ok {
			return fmt.Errorf("%s leads to %s, a private or local address: only an install admin may sync with a repository there, unless whoever runs the server allows that network (QUADIT_ALLOW_PRIVATE_NETWORKS)", host, blocked.Addr)
		}
		return fmt.Errorf("%s could not be looked up, so the server cannot tell where it leads; check the address", host)
	}
	return nil
}

// Env is what git's environment holds for this reach: the transports it
// may use, and, when the address must stay public, no following of an
// http redirect, which could lead where Check did not look. Set after any
// inherited variables, it takes their place.
func (r Reach) Env() []string {
	if r.Local {
		return []string{"GIT_ALLOW_PROTOCOL=https:http:ssh:file"}
	}
	return []string{"GIT_ALLOW_PROTOCOL=https:http:ssh",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.followRedirects", "GIT_CONFIG_VALUE_0=false"}
}

// parse reads a repository's address the way git does, and gives the host
// it names, or local for a path on the server's disk.
func parse(repo string) (host string, local bool, err error) {
	notTaken := fmt.Errorf("%q is not an address the server syncs with: give an https or ssh address, such as https://github.com/owner/docs.git or git@github.com:owner/docs.git", core.ShownRepo(repo))
	if strings.TrimSpace(repo) != repo || strings.ContainsFunc(repo, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return "", false, notTaken
	}
	// name::address is a transport helper (ext::, fd::…), none of which a
	// source uses. A host in brackets ([2606::1]:docs.git) is not a name.
	if name, _, ok := strings.Cut(repo, "::"); ok && name != "" && !strings.ContainsAny(name, "/:@[") {
		return "", false, notTaken
	}
	if strings.Contains(repo, "://") {
		u, err := url.Parse(repo)
		if err != nil {
			return "", false, notTaken
		}
		switch strings.ToLower(u.Scheme) {
		case "file":
			return "", true, nil
		case "https", "http":
			// A source's address is shown to the workspace's members.
			if u.User != nil {
				return "", false, errors.New("an address with a name or token in it (https://token@host/…) would be shown to everyone in the workspace: give the server's git a credential for the host (a credential helper), or use an ssh address with the server's key")
			}
		case "ssh", "git+ssh", "ssh+git":
		default:
			return "", false, notTaken
		}
		return hostOf(u.Hostname(), u.User.Username(), notTaken)
	}
	// user@host:path, git's scp-like form: a colon before any slash, or
	// after a host in brackets ([::1]:path, git@[::1]:path), so the user
	// comes off first. A letter and a colon is a Windows drive, a path.
	user, rest := "", repo
	if at := strings.Index(repo, "@"); at >= 0 && !strings.ContainsAny(repo[:at], "/:[") {
		user, rest = repo[:at], repo[at+1:]
	}
	host, _, colon := strings.Cut(rest, ":")
	if strings.HasPrefix(rest, "[") {
		host, _, colon = strings.Cut(rest, "]:")
	}
	if colon && !strings.Contains(host, "/") && (user != "" || !isDrive(host)) {
		return hostOf(strings.Trim(host, "[]"), user, notTaken)
	}
	return "", true, nil
}

// hostOf is a URL's host, refused when it or its user could be read by
// ssh as an option.
func hostOf(host, user string, notTaken error) (string, bool, error) {
	if host == "" || strings.HasPrefix(host, "-") || strings.HasPrefix(user, "-") {
		return "", false, notTaken
	}
	return host, false, nil
}

// isDrive reports whether s is a Windows drive's letter.
func isDrive(s string) bool {
	return len(s) == 1 && (s[0] >= 'a' && s[0] <= 'z' || s[0] >= 'A' && s[0] <= 'Z')
}
