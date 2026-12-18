package cli

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	agentrunner "github.com/agrigoryan/quadit/internal/runner"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// gitRepoAt makes a git repository with one commit at dir, with no
// configuration of the person's: its subfolders subs are in the commit.
func gitRepoAt(t *testing.T, dir string, subs ...string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	for _, sub := range append(subs, ".") {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, sub, "README.md"), []byte("# a\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"commit", "-q", "-m", "start"}} {
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)...)
		cmd.Dir, cmd.Env = dir, append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
}

// A folder in a git repository works in worktrees unless in place is
// asked: a subfolder of it too, the program starting in the same
// subfolder of each worktree.
func TestAFolderInARepositoryIsAddedForWorktrees(t *testing.T) {
	w := newToolWorld(t)
	srv := newComputerServer(t)
	writeJSON(t, w.base, map[string]string{"url": srv.url, "token": personToken})
	game := filepath.Join(w.work, "game")
	gitRepoAt(t, game, "web")
	web := filepath.Join(game, "web")
	if err := os.MkdirAll(web, 0o700); err != nil {
		t.Fatal(err)
	}
	var said bytes.Buffer
	rc := &runnerCommand{ctx: t.Context(), dir: testRunnerDir(t), out: &said}
	if err := rc.addWith(folderRules{home: filepath.Dir(w.work)}, adding{project: "sva", folder: web}); err != nil {
		t.Fatal(err)
	}
	if b := srv.body("PUT /runner/folders/sva"); b["mode"] != "worktree" || b["base"] != nil || b["merge"] != "auto" || b["push"] != "after_merge" {
		t.Fatalf("the folder sent: %v", b)
	}
	setup, err := agentrunner.ReadSetup(testRunnerDir(t))
	if err != nil {
		t.Fatal(err)
	}
	canon, _ := filepath.EvalSymlinks(game)
	if f := setup.Folders[0]; f.Mode != wire.ModeWorktree || f.Repo != canon || f.Sub != "web" || f.Base != "" || f.Merge != "" || f.Push != "" {
		t.Fatalf("the folder kept: %+v", f)
	}
	if !strings.Contains(said.String(), "each task in a worktree of its own made from origin's default branch") ||
		!strings.Contains(said.String(), "a chat's agent merges a finished task's branch into the base in your checkout without asking, then pushes the base to origin (--merge, --push change it)") {
		t.Fatalf("add said: %s", said.String())
	}
	// Its merge and push asked: sent, kept and said; in place they are
	// refused, saying why, and nothing is sent.
	said.Reset()
	if err := rc.addWith(folderRules{home: filepath.Dir(w.work)}, adding{project: "sva", folder: web, merge: "ask", push: "never"}); err != nil {
		t.Fatal(err)
	}
	if b := srv.body("PUT /runner/folders/sva"); b["mode"] != "worktree" || b["merge"] != "ask" || b["push"] != "never" {
		t.Fatalf("the folder sent: %v", b)
	}
	if setup, err = agentrunner.ReadSetup(testRunnerDir(t)); err != nil || setup.Folders[0].Merge != "ask" || setup.Folders[0].Push != "never" {
		t.Fatalf("the folder kept: %+v, %v", setup.Folders, err)
	}
	if !strings.Contains(said.String(), "merges a task's branch into the base in your checkout once you approve it and never pushes") {
		t.Fatalf("add said: %s", said.String())
	}
	for _, a := range []adding{{project: "sva", folder: game, mode: "in_place", merge: "ask"}, {project: "sva", folder: game, mode: "in_place", push: "never"}} {
		if err := rc.addWith(folderRules{home: filepath.Dir(w.work)}, a); err == nil || !strings.Contains(err.Error(), "--merge and --push are for worktree mode") {
			t.Fatalf("in place with %+v: %v", a, err)
		}
	}
	if b := srv.body("PUT /runner/folders/sva"); b["merge"] != "ask" {
		t.Fatalf("sent meanwhile: %v", b)
	}
	// Added again in place, with a base: refused; in place: kept so.
	if err := rc.addWith(folderRules{home: filepath.Dir(w.work)}, adding{project: "sva", folder: game, mode: "in_place", base: "main"}); err == nil || !strings.Contains(err.Error(), "--base is for worktree mode") {
		t.Fatalf("in place with a base: %v", err)
	}
	if err := rc.addWith(folderRules{home: filepath.Dir(w.work)}, adding{project: "sva", folder: game, mode: "in_place"}); err != nil {
		t.Fatal(err)
	}
	if b := srv.body("PUT /runner/folders/sva"); b["mode"] != "in_place" || b["merge"] != nil || b["push"] != nil {
		t.Fatalf("the folder sent: %v", b)
	}
	// A base the repository does not have is refused; one it has is sent.
	if err := rc.addWith(folderRules{home: filepath.Dir(w.work)}, adding{project: "sva", folder: game, base: "nowhere"}); err == nil || !strings.Contains(err.Error(), "the base nowhere is not a branch") {
		t.Fatalf("a base not there: %v", err)
	}
	if err := rc.addWith(folderRules{home: filepath.Dir(w.work)}, adding{project: "sva", folder: game, base: "main"}); err != nil {
		t.Fatal(err)
	}
	if b := srv.body("PUT /runner/folders/sva"); b["mode"] != "worktree" || b["base"] != "main" {
		t.Fatalf("the folder sent: %v", b)
	}
}

// Added again at the same path, a folder keeps what is not asked again:
// a flag left out never turns pushing on again, nor its base or mode
// back. The same project at another path takes the defaults.
func TestAFolderAddedAgainKeepsWhatIsNotAsked(t *testing.T) {
	w := newToolWorld(t)
	srv := newComputerServer(t)
	writeJSON(t, w.base, map[string]string{"url": srv.url, "token": personToken})
	game, other := filepath.Join(w.work, "game"), filepath.Join(w.work, "other")
	gitRepoAt(t, game)
	gitRepoAt(t, other)
	gitT := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir, cmd.Env = game, append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	gitT("branch", "dev")
	var said bytes.Buffer
	rc := &runnerCommand{ctx: t.Context(), dir: testRunnerDir(t), out: &said}
	rules := folderRules{home: filepath.Dir(w.work)}
	add := func(args string) map[string]any {
		t.Helper()
		a, ok := addArgs(strings.Fields(args))
		if !ok {
			t.Fatalf("%q not taken", args)
		}
		said.Reset()
		if err := rc.addWith(rules, a); err != nil {
			t.Fatalf("%s: %v", args, err)
		}
		return srv.body("PUT /runner/folders/sva")
	}
	kept := func() agentrunner.LocalFolder {
		t.Helper()
		setup, err := agentrunner.ReadSetup(testRunnerDir(t))
		if err != nil || len(setup.Folders) != 1 {
			t.Fatalf("the folders kept: %+v, %v", setup.Folders, err)
		}
		return setup.Folders[0]
	}
	if b := add("sva " + game + " --base dev --push never"); b["base"] != "dev" || b["merge"] != "auto" || b["push"] != "never" {
		t.Fatalf("the folder sent: %v", b)
	}
	// Only --merge ask, as the Computers page shows it: pushing stays off.
	if b := add("sva " + game + " --merge ask"); b["mode"] != "worktree" || b["base"] != "dev" || b["merge"] != "ask" || b["push"] != "never" {
		t.Fatalf("the folder sent: %v", b)
	}
	if f := kept(); f.Base != "dev" || f.Merge != "ask" || f.Push != "never" {
		t.Fatalf("the folder kept: %+v", f)
	}
	if !strings.Contains(said.String(), "made from dev; a chat's agent merges a task's branch into the base in your checkout once you approve it and never pushes (--merge, --push change it); pushing kept as it was: never pushes; the base dev kept as it was (--base= for origin's default)") {
		t.Fatalf("add said: %s", said.String())
	}
	// B3: a change is written here before the server is told, so what a
	// run here does never waits on the server; told later when it fails.
	var whenTold agentrunner.LocalFolder
	srv.set(func(s *computerServer) { s.onFolder = func() { whenTold = kept() } })
	add("sva " + game + " --push after_merge")
	if whenTold.Push != "after_merge" {
		t.Fatalf("the folder here when the server was told: %+v", whenTold)
	}
	srv.set(func(s *computerServer) { s.onFolder = nil; s.removed = true })
	a, _ := addArgs([]string{"sva", game, "--push", "never"})
	if err := rc.addWith(rules, a); err == nil || !strings.Contains(err.Error(), "is changed on this computer, but the server could not be told") || kept().Push != "never" {
		t.Fatalf("the server down: %v, %+v", err, kept())
	}
	srv.set(func(s *computerServer) { s.removed = false })
	// Nothing asked: all kept, and said so.
	if b := add("sva " + game); b["base"] != "dev" || b["merge"] != "ask" || b["push"] != "never" ||
		!strings.Contains(said.String(), "; merging and pushing kept as they were: asks first, never pushes; the base dev kept") {
		t.Fatalf("the folder sent: %v; add said: %s", b, said.String())
	}
	// Asked back to the defaults, by saying them.
	if b := add("sva " + game + " --merge auto --push after_merge --base="); b["base"] != nil || b["merge"] != "auto" || b["push"] != "after_merge" {
		t.Fatalf("the folder sent: %v", b)
	}
	if f := kept(); f.Base != "" || f.Merge != "auto" || f.Push != "after_merge" || strings.Contains(said.String(), "kept as") {
		t.Fatalf("the folder kept: %+v; add said: %s", f, said.String())
	}
	// In place, kept in place when added again with nothing asked.
	add("sva " + game + " --mode in_place")
	if b := add("sva " + game); b["mode"] != "in_place" || !strings.Contains(said.String(), "in place kept as it was: --mode worktree changes it") {
		t.Fatalf("the folder sent: %v; add said: %s", b, said.String())
	}
	add("sva " + game + " --push never")
	// The same project at another path: the defaults.
	if b := add("sva " + other); b["mode"] != "worktree" || b["base"] != nil || b["merge"] != "auto" || b["push"] != "after_merge" || strings.Contains(said.String(), "kept as") {
		t.Fatalf("the folder sent: %v; add said: %s", b, said.String())
	}
	if f := kept(); f.Merge != "" || f.Push != "" {
		t.Fatalf("the folder kept: %+v", f)
	}
}

// A folder in no repository works in place; worktree mode is refused for
// it, saying why.
func TestAFolderInNoRepositoryWorksInPlace(t *testing.T) {
	w := newToolWorld(t)
	srv := newComputerServer(t)
	writeJSON(t, w.base, map[string]string{"url": srv.url, "token": personToken})
	plain := filepath.Join(w.work, "plain")
	if err := os.MkdirAll(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	rc := &runnerCommand{ctx: t.Context(), dir: testRunnerDir(t), out: io.Discard}
	if err := rc.addWith(folderRules{home: filepath.Dir(w.work)}, adding{project: "sva", folder: plain, mode: "worktree"}); err == nil ||
		!strings.Contains(err.Error(), "cannot work in worktrees: it is in no git repository with a commit") {
		t.Fatalf("worktree mode in no repository: %v", err)
	}
	if slices.Contains(srv.sent(), "PUT /runner/folders/sva as computer") {
		t.Fatal("a folder refused was sent")
	}
	if err := rc.addWith(folderRules{home: filepath.Dir(w.work)}, adding{project: "sva", folder: plain}); err != nil {
		t.Fatal(err)
	}
	if b := srv.body("PUT /runner/folders/sva"); b["mode"] != "in_place" || b["merge"] != nil || b["push"] != nil {
		t.Fatalf("the folder sent: %v", b)
	}
}

// A folder that is, holds or lies inside another project's folder is
// refused, and one repository through two folders of worktree mode (W2).
func TestFoldersThatWouldShareFilesAreRefused(t *testing.T) {
	w := newToolWorld(t)
	srv := newComputerServer(t)
	writeJSON(t, w.base, map[string]string{"url": srv.url, "token": personToken})
	repo := filepath.Join(w.work, "repo")
	gitRepoAt(t, repo, "a", "b", filepath.Join("a", "inner"))
	a, b := filepath.Join(repo, "a"), filepath.Join(repo, "b")
	for _, d := range []string{a, b, filepath.Join(a, "inner")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	rules := folderRules{home: filepath.Dir(w.work)}
	rc := &runnerCommand{ctx: t.Context(), dir: testRunnerDir(t), out: io.Discard}
	if err := rc.addWith(rules, adding{project: "sva", folder: a}); err != nil {
		t.Fatal(err)
	}
	for folder, words := range map[string]string{
		a:                         "is the folder of SVA already",
		filepath.Join(a, "inner"): "lies inside",
		repo:                      "holds",
		b:                         "is in the same repository as",
		testRunnerDir(t):          "Quadit's own runner folder",
	} {
		if err := rc.addWith(rules, adding{project: "gam", folder: folder}); err == nil || !strings.Contains(err.Error(), words) {
			t.Fatalf("%s: %v, want %q", folder, err, words)
		}
	}
	if slices.Contains(srv.sent(), "PUT /runner/folders/gam as computer") {
		t.Fatal("a folder refused was sent")
	}
	// In place beside it, in the same repository: nothing shared.
	if err := rc.addWith(rules, adding{project: "gam", folder: b, mode: "in_place"}); err != nil {
		t.Fatal(err)
	}
	// The project's own folder, moved within: no other's.
	if err := rc.addWith(rules, adding{project: "sva", folder: filepath.Join(a, "inner")}); err != nil {
		t.Fatal(err)
	}
}

func TestAddTakesItsModeBaseMergeAndPushOnce(t *testing.T) {
	t.Parallel()
	for args, want := range map[string]adding{
		"sva ~/x":                                 {project: "sva", folder: "~/x"},
		"sva ~/x --mode worktree --base main":     {project: "sva", folder: "~/x", mode: "worktree", base: "main", baseSet: true},
		"--mode=in_place sva ~/x":                 {project: "sva", folder: "~/x", mode: "in_place"},
		"sva ~/x --base=release/2":                {project: "sva", folder: "~/x", base: "release/2", baseSet: true},
		"sva ~/x --base=":                         {project: "sva", folder: "~/x", baseSet: true},
		"sva ~/x --merge ask --push=never":        {project: "sva", folder: "~/x", merge: "ask", push: "never"},
		"--merge=auto sva --push after_merge ~/x": {project: "sva", folder: "~/x", merge: "auto", push: "after_merge"},
	} {
		if got, ok := addArgs(strings.Fields(args)); !ok || got != want {
			t.Errorf("%q: %+v, %v", args, got, ok)
		}
	}
	for _, args := range []string{"sva", "sva ~/x --mode", "sva ~/x --mode bogus", "sva ~/x --base a --base b", "sva ~/x more", "sva ~/x --base= --base=",
		"sva ~/x --merge", "sva ~/x --merge always", "sva ~/x --push now", "sva ~/x --merge ask --merge auto", "sva ~/x --push="} {
		if _, ok := addArgs(strings.Fields(args)); ok {
			t.Errorf("%q taken", args)
		}
	}
}

// The runner's own folder inside the checkout of a subfolder added for
// worktrees is refused: its worktrees would be made in the checkout.
func TestARunnerFolderInsideTheCheckoutIsRefusedForWorktrees(t *testing.T) {
	w := newToolWorld(t)
	srv := newComputerServer(t)
	repo := filepath.Join(w.work, "repo")
	gitRepoAt(t, repo, "web")
	web := filepath.Join(repo, "web")
	if err := os.MkdirAll(web, 0o700); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(repo, ".quadit", "claude.json")
	if err := os.MkdirAll(filepath.Dir(base), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUADIT_CONFIG", base)
	writeJSON(t, base, map[string]string{"url": srv.url, "token": personToken})
	rc := &runnerCommand{ctx: t.Context(), dir: testRunnerDir(t), out: io.Discard}
	if err := rc.addWith(folderRules{home: filepath.Dir(w.work)}, adding{project: "sva", folder: web}); err == nil || !strings.Contains(err.Error(), "lies inside the checkout") {
		t.Fatalf("added: %v", err)
	}
	if err := rc.addWith(folderRules{home: filepath.Dir(w.work)}, adding{project: "sva", folder: web, mode: "in_place"}); err != nil {
		t.Fatal(err)
	}
}

// A project's own folder is told by its id: a key this computer knows
// that names another project now exempts nothing.
func TestAFolderOfAKeyThatNamesAnotherProjectNowIsAnothers(t *testing.T) {
	w := newToolWorld(t)
	srv := newComputerServer(t)
	writeJSON(t, w.base, map[string]string{"url": srv.url, "token": personToken})
	a := filepath.Join(w.work, "a")
	if err := os.MkdirAll(filepath.Join(a, "inner"), 0o700); err != nil {
		t.Fatal(err)
	}
	rules := folderRules{home: filepath.Dir(w.work)}
	rc := &runnerCommand{ctx: t.Context(), dir: testRunnerDir(t), out: io.Discard}
	if err := rc.addWith(rules, adding{project: "gam", folder: a}); err != nil {
		t.Fatal(err)
	}
	setup, err := agentrunner.ReadSetup(rc.dir)
	if err != nil {
		t.Fatal(err)
	}
	setup.Folders[0].Project = "SVA" // GAM's key when it was added; SVA names another project now
	if err := agentrunner.WriteSetup(rc.dir, setup); err != nil {
		t.Fatal(err)
	}
	if err := rc.addWith(rules, adding{project: "sva", folder: filepath.Join(a, "inner")}); err == nil || !strings.Contains(err.Error(), "lies inside") {
		t.Fatalf("added: %v", err)
	}
	if setup, _ := agentrunner.ReadSetup(rc.dir); len(setup.Folders) != 1 {
		t.Fatalf("kept %+v", setup.Folders)
	}
}

// worktree remove takes a task's id as well as its key: an id is matched
// with the id a worktree was made for, whatever its project's key is now.
// A worktree that holds what exists nowhere else is refused with exit 3
// (the desktop app goes by it); any other failure exits 1.
func TestAWorktreeIsRemovedByItsTasksIdAndExits3WhenItHoldsWork(t *testing.T) {
	w := newToolWorld(t)
	dir := testRunnerDir(t)
	if err := agentrunner.WriteSetup(dir, agentrunner.Setup{Server: "https://quadit.example", Workspace: wire.SetupWorkspace{ID: acme.ID, Name: "Acme"},
		Computer: "0199cccc-0000-7000-8000-000000000001", Name: "Test Mac", MachineID: "3f9c0a7d5e21b864", Token: computerToken}); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(w.work, "game")
	gitRepoAt(t, repo)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = repo, append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	task := "0199dddd-0000-7000-8000-000000000001"
	path := filepath.Join(dir, "work", task)
	git("worktree", "add", "-q", "-b", "quadit/SVA-1-a-task", path)
	if err := os.WriteFile(filepath.Join(path, "work.txt"), []byte("not committed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeJSON(t, path+".json", map[string]any{"format": 1, "id": task, "machine": "3f9c0a7d5e21b864", "project_id": "0199bbbb-0000-7000-8000-000000000001",
		"project": "SVA", "task": task, "key": "SVA-1", "branch": "quadit/SVA-1-a-task", "base": "main", "base_ref": "refs/heads/main",
		"base_commit": git("rev-parse", "HEAD"), "path": path, "repo": repo, "folder": "x", "label": path, "slot": 1})

	// The task's key now (its project's key changed) names no worktree.
	if code, out := quadit("runner", "worktree", "remove", "GAME-1"); code != 1 || !strings.Contains(out, "holds no worktree of GAME-1") {
		t.Fatalf("by the key now (exit %d): %s", code, out)
	}
	if code, out := quadit("runner", "worktree", "remove", task); code != exitWorktreeHolds || !strings.Contains(out, "--discard") {
		t.Fatalf("by its id, holding work (exit %d): %s", code, out)
	}
	if code, out := quadit("runner", "worktree", "remove", task, "--discard"); code != 0 {
		t.Fatalf("by its id, discarded (exit %d): %s", code, out)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the worktree is there: %v", err)
	}
}

// A subfolder not in the repository's commit (ignored, or not committed
// yet) is in no worktree made from it: it works in place unless asked,
// saying why; worktree asked of it is refused and nothing is added. A
// committed one works in worktrees (TestAFolderInARepositoryIsAddedForWorktrees).
func TestASubfolderNotInTheCommitWorksInPlace(t *testing.T) {
	w := newToolWorld(t)
	srv := newComputerServer(t)
	writeJSON(t, w.base, map[string]string{"url": srv.url, "token": personToken})
	repo := filepath.Join(w.work, "repo")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("results/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitRepoAt(t, repo)
	ignored, untracked := filepath.Join(repo, "results", "game"), filepath.Join(repo, "notes")
	for _, d := range []string{ignored, untracked} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "a.txt"), []byte("a\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rules := folderRules{home: filepath.Dir(w.work)}
	var said bytes.Buffer
	rc := &runnerCommand{ctx: t.Context(), dir: testRunnerDir(t), out: &said}
	if err := rc.addWith(rules, adding{project: "sva", folder: untracked, mode: "worktree"}); err == nil || !strings.Contains(err.Error(), "it is not in the repository's commit (ignored or not committed yet)") {
		t.Fatalf("worktree asked of an untracked folder: %v", err)
	}
	if slices.Contains(srv.sent(), "PUT /runner/folders/sva as computer") {
		t.Fatal("a folder refused was sent")
	}
	if s, err := agentrunner.ReadSetup(testRunnerDir(t)); err == nil && len(s.Folders) > 0 {
		t.Fatalf("a folder refused was kept: %+v", s.Folders)
	}
	if err := rc.addWith(rules, adding{project: "sva", folder: ignored}); err != nil {
		t.Fatal(err)
	}
	if b := srv.body("PUT /runner/folders/sva"); b["mode"] != "in_place" || b["merge"] != nil || b["push"] != nil {
		t.Fatalf("the folder sent: %v", b)
	}
	if !strings.Contains(said.String(), "one run at a time (it is not in the repository's commit (ignored or not committed yet): agents work in the folder itself)") {
		t.Fatalf("add said: %s", said.String())
	}
}
