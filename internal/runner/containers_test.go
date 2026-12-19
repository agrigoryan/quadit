package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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

func TestPhase5CContainerCommandHardeningAndURLRewrite(t *testing.T) {
	t.Parallel()
	if got := system.ContainerURL("http://127.0.0.1:4780"); got != "http://host.docker.internal:4780" {
		t.Fatalf("ContainerURL loopback = %q", got)
	}
	if got := system.ContainerURL("https://quadit.example.com"); got != "https://quadit.example.com" {
		t.Fatalf("ContainerURL external = %q", got)
	}

	work := t.TempDir()
	home := t.TempDir()
	objs := t.TempDir()
	secret := "sk-ant-super-secret-container-999"
	cmd, err := system.ContainerCommand(context.Background(), system.ContainerSpec{
		Docker:      "/usr/local/bin/docker",
		Name:        "quadit-run-abc-1",
		Image:       "ghcr.io/acme/agent:v1",
		WorkHost:    work,
		WorkSub:     "apps/web",
		HomeHost:    home,
		ObjectsHost: objs,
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
		t.Fatalf("secret leaked into docker argv: %s", joinedArgs)
	}
	// Hardening flags and mounts MUST be present.
	for _, want := range []string{
		"--rm", "--init", "--cap-drop=ALL", "--security-opt=no-new-privileges:true", "--pids-limit=512",
		work + ":/work", home + ":/home/quadit", objs + ":" + objs + ":ro", "-w /work/apps/web",
		"-e ANTHROPIC_API_KEY", "-e QUADIT_TOKEN",
	} {
		if !strings.Contains(joinedArgs, want) {
			t.Fatalf("missing %q in docker args: %s", want, joinedArgs)
		}
	}
	// Host PATH and QUADIT_MAIN_CHECKOUT must be stripped; HOME and QUADIT_URL remapped.
	if slices.ContainsFunc(cmd.Env, func(e string) bool { return strings.HasPrefix(e, "PATH=") || strings.HasPrefix(e, "QUADIT_MAIN_CHECKOUT=") }) {
		t.Fatalf("host PATH or QUADIT_MAIN_CHECKOUT leaked into container env: %v", cmd.Env)
	}
	if !slices.Contains(cmd.Env, "HOME=/home/quadit") || !slices.Contains(cmd.Env, "QUADIT_URL=http://host.docker.internal:4780") || !slices.Contains(cmd.Env, "ANTHROPIC_API_KEY="+secret) {
		t.Fatalf("unexpected container cmd.Env: %v", cmd.Env)
	}
}

func TestPhase5DContainerSharedCloneObserveHostMergeAndRemoval(t *testing.T) {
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

	// 2. ObserveWorktree with Isolation="container" reports the clone as made (all present).
	gitExe := findGitForTest(t)
	gitRun := place.Ungrouped(place.GitRun{Exe: gitExe})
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

	// 3. Host-side ops.Merge with Isolation="container" fetches from cloneDir on the host and merges into main!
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
	if err != nil || string(mergedContent) != "container work\n" {
		t.Fatalf("merged feature.txt = %q, err=%v", string(mergedContent), err)
	}

	// 4. Removal of the container --shared clone removes both cloneDir and the fetched host branch!
	rm := &ops.Removal{
		Engine: eng,
		Fence:  seam.Fence(1),
		Op:     id.New(),
		In:     in,
		Made:   true,
	}
	rmOut, err := rm.Run(ctx)
	if err != nil || rmOut.State != seam.OpDone || rmOut.Outcome != seam.Removed {
		// Plain folder removal asks for confirmation when folder is non-empty; confirm with its inventory.
		if rmOut.Reason != seam.ReasonNeedsConfirmation {
			t.Fatalf("container removal first pass = (%+v, %v)", rmOut, err)
		}
		var inv *seam.InventoryRecord
		for _, c := range eng.Of("Step") {
			if c.To == seam.StepInspected && c.Facts.Inventory != nil {
				inv = c.Facts.Inventory
			}
		}
		if inv == nil {
			t.Fatal("expected inventory record on needs_confirmation")
		}
		rm2 := &ops.Removal{
			Engine:   eng,
			Fence:    seam.Fence(1),
			Op:       id.New(),
			In:       in,
			Made:     true,
			Confirms: inv,
		}
		rmOut, err = rm2.Run(ctx)
		if err != nil || rmOut.State != seam.OpDone || rmOut.Outcome != seam.Removed {
			t.Fatalf("container removal confirmed = (%+v, %v), want done removed", rmOut, err)
		}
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
