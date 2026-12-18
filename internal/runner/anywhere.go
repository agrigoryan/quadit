// A chat of no project (C18c, C18d): its run works in a folder of the
// chat's own, which the runner makes and keeps, with every project folder
// of this computer open to its program, and takes no project folder's
// turn.

package runner

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/agrigoryan/quadit/internal/id"
)

// chatsDir is where the folders of the chats of no project lie, beside
// the worktrees: in the runner's own folder, kept to its owner, in no
// project's repository.
func chatsDir(dir string) string { return filepath.Join(dir, "chats") }

// chatFolderPath is a chat's folder: by its key and its id, both of a form
// that is a file's name on every system (C-7-<uuid>; never a name Windows
// keeps for a device). Stable, as the program's session hangs on it.
func chatFolderPath(dir, key, chatID string) string {
	return filepath.Join(chatsDir(dir), key+"-"+chatID)
}

// chatLockKey is the lock key of a chat's folder: its runs one at a time,
// and never a project folder's lock.
func chatLockKey(path string) string { return "chat\x00" + path }

// attachedFolder is a project folder open to a chat of no project: the
// main checkout of the folder added, whatever its mode.
type attachedFolder struct {
	Project string // the project's key, as the setup has it
	Path    string
	Label   string
	Mode    string // ModeInPlace or ModeWorktree
	Merge   string // how quadit runner merge merges into it (C8b)
}

// anywherePlace is the chat's folder, made when it is not there yet, and
// the project folders open to it: those of the setup still there and
// still the very folders added, each once, by its project's key.
func (r *run) anywherePlace() (LocalFolder, ending, bool) {
	c := r.c
	if !chatKeyForm.MatchString(c.Chat.Key) || !id.Valid(c.Chat.ID) {
		return LocalFolder{}, failed(ReasonStartFailed, fmt.Sprintf("The chat's key %q or id is not of a form Quadit names a folder by, so it did not start on %s.", c.Chat.Key, r.setup.Name),
			"the chat's key or id is not of a form its folder is named by"), false
	}
	path := chatFolderPath(r.s.cfg.Dir, c.Chat.Key, c.Chat.ID)
	if err := os.MkdirAll(path, 0o700); err != nil {
		return LocalFolder{}, failed(ReasonStartFailed, "Quadit could not make the chat's folder on "+r.setup.Name+": "+err.Error(), "the chat's folder: "+err.Error()), false
	}
	start, err := FolderIdentity(path)
	if err != nil {
		return LocalFolder{}, failed(ReasonStartFailed, "Quadit could not read the chat's folder on "+r.setup.Name+": "+err.Error(), "the chat's folder: "+err.Error()), false
	}
	r.startID = start
	r.attached = attachedTo(r.setup, r.s.home)
	return LocalFolder{Path: path, Label: homeLabel(r.s.home, path), Identity: chatLockKey(path)}, ending{}, true
}

// attachedTo is every project folder of the setup open to a chat of no
// project, by project key: one whose key is not of a project's form, or
// that is gone or no longer the folder added, is left out.
func attachedTo(setup Setup, home string) []attachedFolder {
	var out []attachedFolder
	for _, f := range setup.Folders {
		// A path the prompt cannot name on one line is left out.
		if !projectKeyForm.MatchString(f.Project) || strings.ContainsFunc(f.Path, unicode.IsControl) ||
			slices.ContainsFunc(out, func(a attachedFolder) bool { return a.Project == f.Project }) {
			continue
		}
		if now, err := FolderIdentity(f.Path); err != nil || f.Identity == "" || now != f.Identity {
			continue
		}
		out = append(out, attachedFolder{Project: f.Project, Path: f.Path, Label: cmp.Or(f.Label, homeLabel(home, f.Path)), Mode: f.mode(), Merge: f.merge()})
	}
	slices.SortFunc(out, func(a, b attachedFolder) int { return cmp.Compare(a.Project, b.Project) })
	return out
}

// attachedPaths are the paths of the folders open to the run's program.
func (r *run) attachedPaths() []string {
	var out []string
	for _, a := range r.attached {
		out = append(out, a.Path)
	}
	return out
}

// attachedGit is the git state of each folder open to the run, by its
// project's key: nil for one that is not in a repository.
type attachedGit struct {
	project string
	state   *gitState
}

func (r *run) attachedNow(ctx context.Context) []attachedGit {
	var out []attachedGit
	for _, a := range r.attached {
		out = append(out, attachedGit{a.Project, gitNow(ctx, a.Path, r.s.env)})
	}
	return out
}

// changedIn is what changed in the folders open to the run while it ran,
// each file with its project's key, folders in order of their keys; at
// most maxFiles in all, and how many more.
func changedIn(ctx context.Context, before []attachedGit) ([]FileChange, int) {
	var out []FileChange
	more := 0
	for _, b := range before {
		files, n := b.state.changed(ctx)
		more += n
		for _, f := range files {
			if len(out) == maxFiles {
				more++
				continue
			}
			f.Project = b.project
			out = append(out, f)
		}
	}
	return out, more
}
