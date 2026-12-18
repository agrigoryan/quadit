package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// gitRepo is a git repository in a temporary folder, with one commit of
// the files given.
func gitRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	for name, text := range files {
		write(t, filepath.Join(dir, name), text)
	}
	if len(files) > 0 {
		git(t, dir, "add", "-A")
		git(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "start")
	}
	return dir
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = dir, place.GitEnv(append(os.Environ(), testIdentity...)) // a test's own commits say who they are by
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// testGit is a git in dir with env, found on the test's PATH.
func testGit(t *testing.T, dir string, env []string) place.GitCall {
	t.Helper()
	exe, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	return place.UngroupedCall(place.GitCall{Exe: exe, Dir: dir, Env: env})
}

// testGitEnv is the environment the runner's git is given in a test: no
// configuration of the person's.
// testGitEnv is the runner's environment in the tests: TestMain's git,
// with no identity (gitWithoutIdentity).
func testGitEnv() []string { return os.Environ() }

func TestTheFilesARunChangedAreWhatChangedInItsFolderSinceItBegan(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t, map[string]string{"README.md": "# game\n", "main.go": "package main\n\nfunc main() {}\n", "old.txt": "a\nb\n",
		"dirty.txt": "1\n", "notes/kept.md": "x\n"})
	// Changed before the run: a tracked file edited, an untracked one.
	write(t, filepath.Join(dir, "dirty.txt"), "1\n2\n")
	write(t, filepath.Join(dir, "before.txt"), "already here\n")
	ctx := context.Background()
	st := place.GitNow(ctx, testGit(t, dir, testGitEnv()))
	if st == nil {
		t.Fatal("a repository read as none")
	}
	// The run: an edit, a new file, a file removed, a binary file, the
	// earlier change left alone, an ignored file.
	write(t, filepath.Join(dir, "README.md"), "# game\nhello\nworld\n")
	write(t, filepath.Join(dir, "new", "file.go"), "package new\n\nvar x = 1")
	if err := os.Remove(filepath.Join(dir, "old.txt")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "logo.png"), "\x89PNG\x00\x01\x02")
	write(t, filepath.Join(dir, ".gitignore"), "*.log\n")
	write(t, filepath.Join(dir, "debug.log"), "noise\n")
	files, more := st.Changed(ctx)
	want := []wire.FileChange{{Path: ".gitignore", Added: 1}, {Path: "README.md", Added: 2}, {Path: "logo.png"}, {Path: "new/file.go", Added: 3},
		{Path: "old.txt", Removed: 2}}
	if !reflect.DeepEqual(files, want) || more != 0 {
		t.Fatalf("changed %+v (%d more), want %+v", files, more, want)
	}
}

func TestTheFilesOfARunAreOnlyThoseOfItsFolderInTheRepository(t *testing.T) {
	t.Parallel()
	root := gitRepo(t, map[string]string{"game/a.txt": "a\n", "other/b.txt": "b\n"})
	dir := filepath.Join(root, "game")
	ctx := context.Background()
	st := place.GitNow(ctx, testGit(t, dir, testGitEnv()))
	write(t, filepath.Join(root, "game", "a.txt"), "a\nmore\n")
	write(t, filepath.Join(root, "other", "b.txt"), "b\nmore\n")
	write(t, filepath.Join(root, "game", "sub", "c.txt"), "c\n")
	files, _ := st.Changed(ctx)
	if want := []wire.FileChange{{Path: "a.txt", Added: 1}, {Path: "sub/c.txt", Added: 1}}; !reflect.DeepEqual(files, want) {
		t.Fatalf("changed %+v, want %+v", files, want)
	}
}

func TestARepositoryWithNoCommitCountsEverythingNewAndAFolderNotOneNothing(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t, nil)
	ctx := context.Background()
	st := place.GitNow(ctx, testGit(t, dir, testGitEnv()))
	if st == nil {
		t.Fatal("a repository with no commit read as none")
	}
	write(t, filepath.Join(dir, "a.txt"), "1\n2\n")
	git(t, dir, "add", "a.txt") // staged, not committed
	write(t, filepath.Join(dir, "b.txt"), "1\n")
	if files, _ := st.Changed(ctx); !reflect.DeepEqual(files, []wire.FileChange{{Path: "a.txt", Added: 2}, {Path: "b.txt", Added: 1}}) {
		t.Fatalf("changed %+v", files)
	}
	plain := t.TempDir()
	if st := place.GitNow(ctx, testGit(t, plain, append(testGitEnv(), "GIT_CEILING_DIRECTORIES="+filepath.Dir(plain)))); st != nil {
		t.Fatalf("a folder that is no repository read as one: %+v", st)
	}
	var none *place.GitState
	if files, more := none.Changed(ctx); files != nil || more != 0 {
		t.Fatalf("no repository changed %+v", files)
	}
}

func TestTheFilesOfARunAreAtMostTwoHundred(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t, map[string]string{"README.md": "x\n"})
	ctx := context.Background()
	st := place.GitNow(ctx, testGit(t, dir, testGitEnv()))
	for i := range 250 {
		write(t, filepath.Join(dir, "gen", strings.Repeat("f", 1+i%5)+string(rune('a'+i%26))+strings.Repeat("0", i/26)+".txt"), "x\n")
	}
	files, more := st.Changed(ctx)
	if len(files) != place.MaxFiles || more != 50 {
		t.Fatalf("%d files, %d more", len(files), more)
	}
}

func TestARunsEndNamesTheFilesItsProgramChanged(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", []fakeagent.Step{working[0], working[1], {Touch: "made.txt"},
		{Out: `{"type":"result","subtype":"success","is_error":false,"result":"Made it."}`}})
	dir := w.folders["SVA"]
	git(t, dir, "init", "-q")
	write(t, filepath.Join(dir, "README.md"), "# game\n")
	git(t, dir, "add", "-A")
	git(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "start")
	run := w.request(w.grant("SVA-12"))
	w.serve()
	end := w.waitEnd(t, run)
	if end.State != wire.StateDone || !reflect.DeepEqual(end.Files, []wire.FileChange{{Path: "made.txt", Added: 1}}) || end.FilesMore != 0 {
		t.Fatalf("the end %+v", end)
	}
}

// A new file is counted only as a regular file within its share of what
// is read: a binary one by a NUL anywhere in its first 8000 bytes, one
// past its share or past what is left of all not known (0).
func TestANewFilesLinesAreCountedWithinWhatIsRead(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "late-nul"), strings.Repeat("a\n", 2500)+"\x00")
	write(t, filepath.Join(dir, "text"), "a\nb\nc")
	write(t, filepath.Join(dir, "big"), strings.Repeat("a\n", place.MaxFileRead/2+1))
	left := int64(place.MaxNewFileRead)
	for name, want := range map[string]int{"late-nul": 0, "text": 3, "big": 0} {
		if got := place.LinesOf(filepath.Join(dir, name), &left); got != want {
			t.Fatalf("%s: %d lines, want %d", name, got, want)
		}
	}
	if left != place.MaxNewFileRead-5 { // only the text was read
		t.Fatalf("%d left", left)
	}
	none := int64(2)
	if got := place.LinesOf(filepath.Join(dir, "text"), &none); got != 0 {
		t.Fatalf("a file past what is left: %d lines", got)
	}
}

// git runs with nothing that could hang it or point it elsewhere: no
// configuration from the runner's environment, no prompt, no helper; it
// speaks English, whatever the runner's language.
func TestGitRunsWithNothingThatCouldHangOrRedirectIt(t *testing.T) {
	t.Parallel()
	env := place.GitEnv([]string{"PATH=/bin", "GIT_DIR=/x", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.fsmonitor", "GIT_CONFIG_VALUE_0=evil",
		"GIT_CONFIG_PARAMETERS='a.b=c'", "GIT_ASKPASS=/bin/ask", "GIT_EXTERNAL_DIFF=/bin/diff", "LC_ALL=fr_FR.UTF-8", "LANGUAGE=fr",
		"GIT_REPLACE_REF_BASE=refs/elsewhere/", "GIT_GRAFT_FILE=/x/grafts", "GIT_NO_REPLACE_OBJECTS=0"})
	want := []string{"PATH=/bin", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS=", "LC_MESSAGES=C", "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1"}
	if !reflect.DeepEqual(env, want) {
		t.Fatalf("env %q", env)
	}
}

// A scan whose time is over, or that is cut, tells no files; what git
// prints past its bound is not read.
func TestAScanCutTellsNoFiles(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t, map[string]string{"a.txt": "a\n"})
	st := place.GitNow(context.Background(), testGit(t, dir, testGitEnv()))
	write(t, filepath.Join(dir, "a.txt"), "b\n")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if files, more := st.Changed(ctx); files != nil || more != 0 {
		t.Fatalf("a cut scan told %+v", files)
	}
	var cut bool
	w := &place.BoundedBuffer{Most: 4, Over: func() { cut = true }}
	if _, err := w.Write([]byte("12345")); err == nil || !cut || !w.Full {
		t.Fatalf("past the bound: %v, cut %v", err, cut)
	}
}
