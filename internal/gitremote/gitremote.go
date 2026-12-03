// Package gitremote judges the address of a git repository that an install
// admin gave the server to sync pages with (a repository source): the forms
// of it the server takes, and how the server's git is run against it.
//
// It hides git's ways of writing an address (a URL, the scp-like
// user@host:path, a path on the server's disk, a transport helper's
// name::address). Where an address leads is not judged: only the people
// who run the install set a source up, and they may point it anywhere the
// server can go. What is refused is what would let an address run a
// command (one git reads as an option, a transport helper) or show a
// credential to the workspace (a name or token in an https address).
package gitremote

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
)

// Check refuses an address the server does not sync with, with a message
// for a person: one git would read as an option, a transport helper, an
// https one with a name or token in it, or one of no form git takes for a
// source (https, http, ssh, scp-like user@host:path, a path or file://).
func Check(repo string) error {
	if strings.HasPrefix(repo, "-") {
		return errors.New("a repository's address cannot start with -")
	}
	return parse(repo)
}

// Env is what git's environment holds for a source: the transports it may
// use, so that no address reaches one Check did not take. Set after any
// inherited variables, it takes their place.
func Env() []string { return []string{"GIT_ALLOW_PROTOCOL=https:http:ssh:file"} }

// parse reads a repository's address the way git does, and refuses one
// of no form a source takes.
func parse(repo string) error {
	notTaken := fmt.Errorf("%q is not an address the server syncs with: give an https or ssh address, such as https://github.com/owner/docs.git or git@github.com:owner/docs.git", core.ShownRepo(repo))
	if strings.TrimSpace(repo) != repo || strings.ContainsFunc(repo, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return notTaken
	}
	// name::address is a transport helper (ext::, fd::…), none of which a
	// source uses. A host in brackets ([2606::1]:docs.git) is not a name.
	if name, _, ok := strings.Cut(repo, "::"); ok && name != "" && !strings.ContainsAny(name, "/:@[") {
		return notTaken
	}
	if scheme, _, ok := strings.Cut(repo, "://"); ok {
		// A folder on the server's disk, however its system writes a
		// path: file://D:\docs.git on Windows is no URL to net/url.
		if strings.EqualFold(scheme, "file") {
			return nil
		}
		u, err := url.Parse(repo)
		if err != nil {
			return notTaken
		}
		switch strings.ToLower(u.Scheme) {
		case "https", "http":
			// A source's address is shown to the workspace's members.
			if u.User != nil {
				return errors.New("an address with a name or token in it (https://token@host/…) would be shown to everyone in the workspace: give the server's git a credential for the host (a credential helper), or use an ssh address with the server's key")
			}
		case "ssh", "git+ssh", "ssh+git":
		default:
			return notTaken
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
	return nil
}

// hostOf refuses a host, and its user, that ssh could read as an option.
func hostOf(host, user string, notTaken error) error {
	if host == "" || strings.HasPrefix(host, "-") || strings.HasPrefix(user, "-") {
		return notTaken
	}
	return nil
}

// isDrive reports whether s is a Windows drive's letter.
func isDrive(s string) bool {
	return len(s) == 1 && (s[0] >= 'a' && s[0] <= 'z' || s[0] >= 'A' && s[0] <= 'Z')
}
