package ops

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

// repo is a repository whose main checkout is main/, with a data folder
// (work/, removed/) holding a task's tree at work/t1 on quadit/t1: in a
// home of its own, no configuration of the person's read.
type repo struct {
	t      *testing.T
	dir    string
	env    []string
	exe    string
	main   string
	tree   string
	branch string
	in     place.InspectInput
}

func newRepo(t *testing.T) *repo {
	t.Helper()
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	env := append(slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "GIT_") || strings.HasPrefix(kv, "HOME=") || strings.HasPrefix(kv, "XDG_CONFIG_HOME=") || strings.HasPrefix(kv, "QUADIT_")
	}), "HOME="+home, "XDG_CONFIG_HOME="+home, "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	tools, err := place.FindTools(context.Background(), system.EnvironmentOf(env), place.Ungrouped(place.GitRun{}), dir)
	if err != nil {
		t.Skip(err)
	}
	r := &repo{t: t, dir: dir, env: env, exe: tools.Git, main: filepath.Join(dir, "main"), branch: "quadit/t1"}
	data := filepath.Join(dir, "data")
	for _, d := range []string{"work", "removed"} {
		if err := os.MkdirAll(filepath.Join(data, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	r.tree = filepath.Join(data, "work", "t1")
	r.git(dir, "init", "-q", "-b", "main", r.main)
	r.write(r.main, "base.txt", "base\n")
	r.git(r.main, "add", "-A")
	r.git(r.main, "commit", "-q", "-m", "base")
	r.git(r.main, "worktree", "add", "-q", "-b", r.branch, r.tree)
	common := r.git(r.main, "rev-parse", "--path-format=absolute", "--git-common-dir")
	r.in = place.InspectInput{
		Git: place.Ungrouped(place.GitRun{Exe: r.exe}), ID: "t1", WorkDir: filepath.Join(data, "work"), WorkID: r.id(filepath.Join(data, "work")),
		RemovedDir: filepath.Join(data, "removed"), RemovedID: r.id(filepath.Join(data, "removed")),
		Common: common, CommonID: r.id(common), Branch: r.branch, Env: env,
	}
	return r
}

func (r *repo) id(path string) string {
	r.t.Helper()
	got, err := system.FolderIdentity(path)
	if err != nil {
		r.t.Fatal(err)
	}
	return got
}

func (r *repo) git(dir string, args ...string) string {
	r.t.Helper()
	out, err := r.gitErr(dir, args...)
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return out
}

func (r *repo) gitErr(dir string, args ...string) (string, error) {
	cmd := exec.Command(r.exe, args...)
	cmd.Dir, cmd.Env = dir, r.env
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (r *repo) write(dir, rel, content string) {
	r.t.Helper()
	path := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func there(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func (r *repo) branchThere() bool {
	_, err := r.gitErr(r.main, "rev-parse", "--verify", "-q", "refs/heads/"+r.branch)
	return err == nil
}

// link makes a symbolic link at path to target. Windows makes one only
// with the privilege to (an administrator, or Developer Mode): without
// it the test cannot hold there, and is skipped, saying so.
func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("Windows made no link without the privilege to: %v", err)
		}
		t.Fatal(err)
	}
}
