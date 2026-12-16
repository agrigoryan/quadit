// The rules a folder must pass to be tied to a workspace (quadit use): a
// folder a program may work in with full access.

package cli

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	agentrunner "github.com/agrigoryan/quadit/internal/runner"
)

// fileIdentity is what names a file whatever its spelling, as the runner
// reads it.
func fileIdentity(path string) (string, error) { return agentrunner.FolderIdentity(path) }

// folderRules are the rules a folder must pass for a program to run in it
// with full access: not the home folder nor above it, not a whole drive,
// nothing at or under a system folder.
type folderRules struct {
	home  string   // the person's home folder
	roots []string // the system folders
}

// systemRoots are the folders a program is never run in, nor anywhere
// under them: on Windows, Windows itself, where programs are installed and
// keep what they share, and what the system keeps at a drive's top.
func systemRoots() []string {
	if runtime.GOOS != "windows" {
		return []string{"/System", "/Library", "/Applications", "/usr", "/bin", "/sbin", "/etc", "/var", "/private",
			"/opt", "/tmp", "/dev", "/proc", "/sys", "/boot", "/lib", "/lib64", "/snap", "/nix", "/root", "/cores"}
	}
	drive := cmp.Or(os.Getenv("SystemDrive"), "C:") + `\`
	roots := []string{cmp.Or(os.Getenv("SystemRoot"), drive+"Windows"), drive + "Program Files", drive + "Program Files (x86)", drive + "ProgramData",
		drive + "$Recycle.Bin", drive + "System Volume Information", drive + "Recovery", drive + "PerfLogs"}
	for _, name := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "ProgramData"} {
		if dir := os.Getenv(name); dir != "" && !slices.Contains(roots, dir) {
			roots = append(roots, dir)
		}
	}
	return roots
}

// check gives the canonical form of path (absolute, links resolved) and
// its label for servers (the home folder written ~), or refuses it in the
// words a person reads.
func (rules folderRules) check(path string) (canon, label string, err error) {
	canon, label, _, err = rules.approve(path)
	return canon, label, err
}

// approve is check, and the identity of the folder it approved: the one
// to keep, so that a folder swapped after the check is never the one kept.
func (rules folderRules) approve(path string) (canon, label, identity string, err error) {
	path = plainPath(path)
	if !filepath.IsAbs(path) {
		return "", "", "", errors.New("folder= must be an absolute path")
	}
	path = filepath.Clean(path)
	shown := rules.shown(path)
	canon, err = filepath.EvalSymlinks(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "", "", fmt.Errorf("%s does not exist", shown)
		}
		return "", "", "", fmt.Errorf("%s: %w", shown, err)
	}
	if st, err := os.Stat(canon); err != nil || !st.IsDir() {
		return "", "", "", fmt.Errorf("%s is not a folder", shown)
	}
	// Folders are compared by identity, never by spelling: on a volume that
	// does not tell case apart, /LIBRARY is /Library.
	self, err := fileIdentity(canon)
	if err != nil {
		return "", "", "", fmt.Errorf("%s: %w", shown, err)
	}
	homes := identitiesUp(resolved(rules.home)) // the home folder, then each folder above it
	switch {
	case len(homes) > 0 && self == homes[0]:
		return "", "", "", fmt.Errorf("%s is your home folder: pick the project's own folder", shown)
	case slices.Contains(homes, self):
		return "", "", "", fmt.Errorf("%s is above your home folder: pick the project's own folder", shown)
	case filepath.Dir(canon) == canon:
		return "", "", "", fmt.Errorf("%s is a whole drive: pick the project's own folder", shown)
	}
	var roots []string
	for _, root := range rules.roots {
		if id, err := fileIdentity(root); err == nil {
			roots = append(roots, id)
		}
	}
	for _, id := range identitiesUp(canon) {
		if slices.Contains(roots, id) {
			return "", "", "", fmt.Errorf("%s is a system folder: pick the project's own folder", shown)
		}
	}
	return canon, rules.label(canon), self, nil
}

// systemFolderRules are the rules on this computer: its home folder and
// its system folders.
func systemFolderRules() (folderRules, error) {
	home, err := os.UserHomeDir()
	return folderRules{home: home, roots: systemRoots()}, err
}

// plainPath is a path in its plain form: on Windows, a path in its long
// form is the plain one (\\?\C:\x is C:\x, and \\?\UNC\server\share is
// \\server\share); elsewhere every path is plain.
func plainPath(path string) string {
	if runtime.GOOS != "windows" {
		return path
	}
	rest, ok := strings.CutPrefix(path, `\\?\`)
	if !ok {
		return path
	}
	if share, ok := strings.CutPrefix(rest, `UNC\`); ok {
		return `\\` + share
	}
	return rest
}

// identitiesUp are the identities of a folder and of each folder above
// it, up to the root.
func identitiesUp(dir string) []string {
	var ids []string
	for {
		if id, err := fileIdentity(dir); err == nil {
			ids = append(ids, id)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ids
		}
		dir = parent
	}
}

// label is a canonical folder as servers see it: the home folder written
// ~, the rest in the system's own form (~/devel/game; on Windows
// ~\devel\game, D:\work\site).
func (rules folderRules) label(canon string) string {
	return underHome(canon, resolved(rules.home))
}

// shown is a path as a refusal says it: under the home folder, with ~.
func (rules folderRules) shown(path string) string {
	for _, home := range []string{filepath.Clean(rules.home), resolved(rules.home)} {
		if shown := underHome(path, home); shown != path {
			return shown
		}
	}
	return path
}

// underHome is path written from ~ when it is home or under it.
func underHome(path, home string) string {
	if path == home {
		return "~"
	}
	sep := string(filepath.Separator)
	if rest, ok := strings.CutPrefix(path, strings.TrimSuffix(home, sep)+sep); ok {
		return "~" + sep + rest
	}
	return path
}

// resolved is path with its links resolved, or as it is when that fails.
func resolved(path string) string {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	return filepath.Clean(path)
}
