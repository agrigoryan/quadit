package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/ops"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/seam/seamtest"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

func TestPhase5DContainerCommandHardeningAndURLRewrite(t *testing.T) {
	t.Parallel()
	if got := system.ContainerURL("http://127.0.0.1:4780"); got != "http://host.docker.internal:4780" {
		t.Fatalf("ContainerURL loopback = %q", got)
	}
	if got := system.ContainerURL("https://quadit.example.com"); got != "https://quadit.example.com" {
		t.Fatalf("ContainerURL external = %q", got)
	}
	if got := system.ContainerURL("http://127.0.0.1:4781", []string{"QUADIT_CONTAINER_URL=http://172.17.0.1:4781"}); got != "http://172.17.0.1:4781" {
		t.Fatalf("ContainerURL override = %q", got)
	}

	fakeDocker, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	home := t.TempDir()
	objs := t.TempDir()
	envDir := t.TempDir()
	secret := "sk-ant-super-secret-container-999"
	hostEnv := []string{"PATH=/usr/local/bin:/usr/bin", "HOME=/Users/operator", "DOCKER_HOST=unix:///run/user/1000/docker.sock"}

	cmd, cleanup, err := system.ContainerCommand(context.Background(), system.ContainerSpec{
		Docker:       fakeDocker,
		HostEnv:      hostEnv,
		EnvDir:       envDir,
		DirTag:       "deadbeef01234567",
		Name:         "quadit-run-abc-1",
		Image:        "ghcr.io/acme/agent:v1",
		WorkHost:     work,
		WorkSub:      "apps/web",
		WorkReadOnly: true,
		HomeHost:     home,
		ObjectsHost:  objs,
		Env: []string{
			"PATH=/usr/bin",
			"HOME=/Users/host",
			"QUADIT_MAIN_CHECKOUT=/secret/host/repo",
			"QUADIT_URL=http://127.0.0.1:4780",
			"QUADIT_TOKEN=qd_token_12345678",
			"ANTHROPIC_API_KEY=" + secret,
		},
		Program: "claude",
		Args:    []string{"--print"},
	})
	if err != nil {
		t.Fatal(err)
	}
	joinedArgs := strings.Join(cmd.Args, " ")
	// Secrets MUST NOT appear in argv!
	if strings.Contains(joinedArgs, secret) || strings.Contains(joinedArgs, "qd_token_12345678") {
		cleanup()
		t.Fatalf("secret leaked into docker argv: %s", joinedArgs)
	}
	// Hardening flags, labels, read-only mount, and env-file MUST be present.
	wantFlags := []string{
		"--rm", "--init", "--cap-drop=ALL", "--security-opt=no-new-privileges:true", "--pids-limit=512",
		"--label quadit.managed=true", "--label quadit.dir=deadbeef01234567",
		work + ":/work:ro", home + ":/home/quadit", objs + ":" + objs + ":ro", "-w /work/apps/web",
		"--env-file ",
	}
	if runtime.GOOS != "windows" {
		wantFlags = append(wantFlags, "--user ")
	}
	for _, want := range wantFlags {
		if !strings.Contains(joinedArgs, want) {
			cleanup()
			t.Fatalf("missing %q in docker args: %s", want, joinedArgs)
		}
	}
	// Host Docker CLI environment must be preserved on cmd.Env (not overwritten with container env).
	if !slices.Contains(cmd.Env, "DOCKER_HOST=unix:///run/user/1000/docker.sock") || !slices.Contains(cmd.Env, "HOME=/Users/operator") {
		cleanup()
		t.Fatalf("host Docker CLI env not preserved: %v", cmd.Env)
	}
	if slices.ContainsFunc(cmd.Env, func(e string) bool { return strings.Contains(e, secret) }) {
		cleanup()
		t.Fatalf("container secret leaked onto host Docker cmd.Env: %v", cmd.Env)
	}
	// Read the --env-file and check remapping + mode 0600 + cleanup removal.
	idx := slices.Index(cmd.Args, "--env-file")
	if idx < 0 || idx+1 >= len(cmd.Args) {
		cleanup()
		t.Fatalf("missing --env-file argument: %v", cmd.Args)
	}
	envPath := cmd.Args[idx+1]
	if runtime.GOOS != "windows" {
		st, err := os.Stat(envPath)
		if err != nil {
			cleanup()
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			cleanup()
			t.Fatalf("env file perm = %o, want 0600", st.Mode().Perm())
		}
	}
	rawEnv, err := os.ReadFile(envPath)
	if err != nil {
		cleanup()
		t.Fatal(err)
	}
	envLines := strings.Split(strings.TrimSpace(string(rawEnv)), "\n")
	if slices.ContainsFunc(envLines, func(e string) bool {
		return strings.HasPrefix(e, "PATH=") || strings.HasPrefix(e, "QUADIT_MAIN_CHECKOUT=")
	}) {
		cleanup()
		t.Fatalf("host PATH or QUADIT_MAIN_CHECKOUT leaked into container env-file: %v", envLines)
	}
	if !slices.Contains(envLines, "HOME=/home/quadit") || !slices.Contains(envLines, "QUADIT_URL=http://host.docker.internal:4780") || !slices.Contains(envLines, "ANTHROPIC_API_KEY="+secret) {
		cleanup()
		t.Fatalf("unexpected container env-file lines: %v", envLines)
	}
	cleanup()
	if _, err := os.Stat(envPath); !os.IsNotExist(err) {
		t.Fatalf("expected cleanup to delete env file %s, err=%v", envPath, err)
	}
}

func TestPhase5DContainerSharedCloneObserveTreeAtEndHostMergeAndAutoRemoval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := gitRepo(t, map[string]string{"README.md": "hello\n"})
	git(t, repo, "branch", "-M", "main")
	git(t, repo, "config", "user.name", "Test")
	git(t, repo, "config", "user.email", "test@example.com")
	baseOID := gitHead(t, repo)

	dataDir := t.TempDir()
	workRoot := filepath.Join(dataDir, "work")
	removedRoot := filepath.Join(dataDir, "removed")
	if err := os.MkdirAll(workRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(removedRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	workID, err := system.FolderIdentity(workRoot)
	if err != nil {
		t.Fatal(err)
	}
	removedID, err := system.FolderIdentity(removedRoot)
	if err != nil {
		t.Fatal(err)
	}
	folderID, err := system.FolderIdentity(repo)
	if err != nil {
		t.Fatal(err)
	}
	commonDir := filepath.Join(repo, ".git")
	commonID, err := system.FolderIdentity(commonDir)
	if err != nil {
		t.Fatal(err)
	}

	treeID := id.New()
	branch := "quadit/SVA-1-123456789abc"
	cloneDir := filepath.Join(workRoot, treeID)

	// Pre-create a same-named branch in the host repo to prove container merge
	// uses a temp ref and NEVER overwrites host refs/heads/<branch>.
	git(t, repo, "branch", branch, baseOID)

	// 1. Create a --shared clone (not a git worktree) and verify host .git/worktrees is untouched.
	git(t, repo, "clone", "--shared", "--no-checkout", "--no-recurse-submodules", "--", repo, cloneDir)
	git(t, cloneDir, "checkout", "-q", "-b", branch, baseOID)
	git(t, cloneDir, "remote", "remove", "origin")
	if _, err := os.Stat(filepath.Join(commonDir, "worktrees")); !os.IsNotExist(err) {
		t.Fatalf("expected no host .git/worktrees for container --shared clone, err=%v", err)
	}

	// Simulate an agent commit inside the container clone.
	if err := os.WriteFile(filepath.Join(cloneDir, "feature.txt"), []byte("container work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, cloneDir, "add", "feature.txt")
	git(t, cloneDir, "commit", "-m", "Container feature")
	headOID := gitHead(t, cloneDir)

	gitExe := findGitForTest(t)
	gitRun := place.Ungrouped(place.GitRun{Exe: gitExe})

	// 2. TreeAtEnd with Standalone=true reports the clone's commit head, ahead count, and clean status!
	endTree, err := place.TreeAtEnd(ctx, place.InventoryInput{
		Git:        gitRun,
		Tree:       cloneDir,
		Branch:     branch,
		Env:        place.GitEnv(os.Environ()),
		Standalone: true,
		BaseOID:    baseOID,
	}, "main")
	if err != nil {
		t.Fatalf("TreeAtEnd standalone error: %v", err)
	}
	if endTree.Head != headOID || endTree.Ahead != 1 || endTree.Behind != 0 || endTree.Dirty != 0 || endTree.Merged {
		t.Fatalf("TreeAtEnd standalone = %+v, want Head=%s Ahead=1 Behind=0 Dirty=0 Merged=false", endTree, headOID)
	}

	// 3. ObserveWorktree with Isolation="container" reports the clone as made (all present).
	in := place.InspectInput{
		Git:        gitRun,
		ID:         treeID,
		WorkDir:    workRoot,
		WorkID:     workID,
		RemovedDir: removedRoot,
		RemovedID:  removedID,
		Common:     commonDir,
		CommonID:   commonID,
		Branch:     branch,
		Isolation:  "container",
		Env:        place.GitEnv(os.Environ()),
	}
	facts := place.ObserveWorktree(ctx, in)
	if facts.Folder != place.Present || facts.Registration != place.Present || facts.Branch != place.Present || facts.HeadOnBranch != place.Present || facts.BranchOID != headOID {
		t.Fatalf("ObserveWorktree container facts = %+v", facts)
	}

	// 4. Host-side ops.Merge fetches via a temp ref (leaving host refs/heads/<branch> untouched)
	//    and merges into main!
	eng := &seamtest.Engine{}
	opID := id.New()
	m := &ops.Merge{
		Engine:     eng,
		Fence:      seam.Fence(1),
		Op:         opID,
		Git:        gitRun,
		Env:        os.Environ(),
		HooksEnv:   place.ScriptEnv(os.Environ(), nil, ""),
		Mask:       func(s string) string { return s },
		Dir:        repo,
		FolderID:   folderID,
		CommonID:   commonID,
		Base:       "main",
		Key:        "SVA-1",
		Branch:     branch,
		Head:       headOID,
		BaseCommit: baseOID,
		Tree:       cloneDir,
		Isolation:  "container",
		Push:       false,
		Started:    time.Now(),
		Now:        time.Now,
	}
	out, err := m.Run(ctx)
	if err != nil || out.State != seam.OpDone || out.Outcome != seam.MergedNotPushed {
		t.Fatalf("host-side container merge = (%+v, %v), want done merged_not_pushed", out, err)
	}
	mergedContent, err := os.ReadFile(filepath.Join(repo, "feature.txt"))
	if err != nil || strings.TrimSpace(string(mergedContent)) != "container work" {
		t.Fatalf("merged feature.txt = %q, err=%v", string(mergedContent), err)
	}
	// Host branch refs/heads/<branch> must still point at baseOID (not overwritten by container fetch).
	hostBranchOID, err := exec.Command("git", "-C", repo, "rev-parse", "refs/heads/"+branch).Output()
	if err != nil || strings.TrimSpace(string(hostBranchOID)) != baseOID {
		t.Fatalf("host branch %s was overwritten: got %q, want %q (err=%v)", branch, strings.TrimSpace(string(hostBranchOID)), baseOID, err)
	}
	// Temp ref refs/quadit/merge/<opID> must have been cleaned up.
	if err := exec.Command("git", "-C", repo, "rev-parse", "--verify", "-q", "refs/quadit/merge/"+opID).Run(); err == nil {
		t.Fatalf("expected temporary merge ref refs/quadit/merge/%s to be deleted", opID)
	}
	// Delete the unrelated test branch in host so auto-removal tests a clean merged container clone alone.
	git(t, repo, "branch", "-D", branch)

	// 5. Removal of a clean, merged container --shared clone succeeds automatically WITHOUT confirmation!
	rm := &ops.Removal{
		Engine: eng,
		Fence:  seam.Fence(1),
		Op:     id.New(),
		In:     in,
		Made:   true,
	}
	rmOut, err := rm.Run(ctx)
	if err != nil || rmOut.State != seam.OpDone || rmOut.Outcome != seam.Removed {
		t.Fatalf("clean merged container clone should auto-remove without confirmation, got (%+v, %v)", rmOut, err)
	}
	if _, err := os.Stat(cloneDir); !os.IsNotExist(err) {
		t.Fatalf("expected cloneDir deleted after removal, err=%v", err)
	}
}

func gitHead(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func findGitForTest(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestTreeAtEndCountsTheBranchsLines: what it adds and removes since it
// left its base; not known when a file of it is binary, or told to be.
func TestTreeAtEndCountsTheBranchsLines(t *testing.T) {
	t.Parallel()
	repo := gitRepo(t, map[string]string{"a.txt": "one\ntwo\n"})
	git(t, repo, "branch", "-M", "main")
	base := gitHead(t, repo)
	git(t, repo, "checkout", "-q", "-b", "work")
	lines := func(files map[string]string) *int {
		t.Helper()
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		git(t, repo, "add", ".")
		git(t, repo, "commit", "-m", "work")
		end, err := place.TreeAtEnd(context.Background(), place.InventoryInput{Git: place.Ungrouped(place.GitRun{Exe: findGitForTest(t)}),
			Tree: repo, Branch: "work", Env: place.GitEnv(os.Environ()), Standalone: true, BaseOID: base}, "main")
		if err != nil {
			t.Fatal(err)
		}
		return end.Lines
	}
	if n := lines(map[string]string{"a.txt": "one\n2\n", "b.txt": "three\n"}); n == nil || *n != 3 {
		t.Fatalf("lines %v, want 3", n)
	}
	if n := lines(map[string]string{".gitattributes": "b.txt -diff\n"}); n != nil {
		t.Fatalf("lines %d, with a file git does not compare", *n)
	}
}
