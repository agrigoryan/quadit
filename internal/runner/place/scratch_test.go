package place

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/system"
)

// scratch is a repository with a linked worktree on its own branch, in a
// home of its own: no configuration of the person's is read.
type scratch struct {
	t      *testing.T
	env    []string
	exe    string // git, found once
	main   string // the main checkout
	tree   string // P
	branch string
}

func newScratch(t *testing.T, initArgs ...string) *scratch {
	t.Helper()
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	env := append(slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		u := system.EnvName(name)
		return strings.HasPrefix(u, "GIT_") || u == "HOME" || u == "XDG_CONFIG_HOME" || u == "USERPROFILE"
	}), "HOME="+home, "XDG_CONFIG_HOME="+home, "USERPROFILE="+home,
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	tools, err := FindTools(context.Background(), system.EnvironmentOf(env), Ungrouped(GitRun{}), dir)
	if err != nil {
		t.Skip(err)
	}
	s := &scratch{t: t, env: env, exe: tools.Git, main: filepath.Join(dir, "main"), tree: filepath.Join(dir, "work", "t1"), branch: "quadit/t1"}
	s.git(dir, append([]string{"init", "-q", "-b", "main"}, append(initArgs, s.main)...)...)
	s.write(s.main, "base.txt", "base\n")
	s.git(s.main, "add", "-A")
	s.git(s.main, "commit", "-q", "-m", "base")
	s.git(s.main, "worktree", "add", "-q", "-b", s.branch, s.tree)
	return s
}

func (s *scratch) git(dir string, args ...string) string {
	s.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = dir, s.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		s.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// gitIn runs git with stdin.
func (s *scratch) gitIn(dir, stdin string, args ...string) string {
	s.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, s.env, strings.NewReader(stdin)
	out, err := cmd.Output()
	if err != nil {
		s.t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

func (s *scratch) write(dir, rel, content string) {
	s.t.Helper()
	path := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func (s *scratch) commit(msg string) string {
	s.t.Helper()
	s.write(s.tree, msg+".txt", msg+"\n")
	s.git(s.tree, "add", "-A")
	s.git(s.tree, "commit", "-q", "-m", msg)
	return s.git(s.tree, "rev-parse", "HEAD")
}

func (s *scratch) admin() string { return s.git(s.tree, "rev-parse", "--absolute-git-dir") }

func (s *scratch) inventory(caps ...Caps) (*Inventory, error) {
	in := InventoryInput{Git: Ungrouped(GitRun{Exe: s.exe}), Tree: s.tree, Branch: s.branch, Env: s.env}
	if len(caps) > 0 {
		in.Caps = caps[0]
	}
	return TakeInventory(context.Background(), in)
}

func (s *scratch) take() *Inventory {
	s.t.Helper()
	inv, err := s.inventory()
	if err != nil {
		s.t.Fatal(err)
	}
	return inv
}

func (s *scratch) refused(want RefusalReason) {
	s.t.Helper()
	_, err := s.inventory()
	r, ok := AsRefusal(err)
	if !ok || r.Reason != want {
		s.t.Fatalf("refused %v, not %s", err, want)
	}
}

func change(inv *Inventory, path string) (WorkingChange, bool) {
	for _, c := range inv.Working {
		if c.Fact.Path == path {
			return c, true
		}
	}
	return WorkingChange{}, false
}

// personal are the admin dir's entries the inventory takes for a
// person's.
func (s *scratch) personal() []string {
	s.t.Helper()
	var out []string
	for _, f := range s.take().Admin {
		out = append(out, f.Path)
	}
	return out
}
