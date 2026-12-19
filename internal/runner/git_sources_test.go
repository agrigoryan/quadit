package runner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/seam/seamtest"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

func TestPhase5CCloneGitSourceAndInspect(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	w.serve()
	w.waitFor(t, "runner started", func() bool { return len(w.eng.Of("Pending")) > 0 })

	askReq := func(kind string, args any) seam.Answer {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		q := seam.Request{ID: id.New(), Kind: kind, Args: raw, AskedBy: "admin"}
		w.mu.Lock()
		w.requests = append(w.requests, q)
		w.mu.Unlock()
		if r := w.runner(); r != nil {
			r.Wake()
		}
		w.waitFor(t, kind+" answered", func() bool { return len(w.eng.Answers(q.ID)) > 0 })
		return w.eng.Answers(q.ID)[0]
	}

	// Create a local source repo with a subfolder and a bare origin repo.
	origin := filepath.Join(t.TempDir(), "origin.git")
	git(t, filepath.Dir(origin), "init", "--bare", origin)
	seed := gitRepo(t, map[string]string{
		"README.md":        "# monorepo\n",
		"apps/api/main.go": "package main\n",
	})
	git(t, seed, "branch", "-M", "main")
	git(t, seed, "remote", "add", "origin", origin)
	git(t, seed, "push", "-u", "origin", "main")

	// 1. Set up a git source request targeting the bare origin with subfolder apps/api.
	newSourceID := id.New()
	ans := askReq(seam.RequestSourceSet, seam.SourceArgs{
		Kind:        "git",
		NewSourceID: newSourceID,
		URL:         "file://" + filepath.ToSlash(origin),
		Subfolder:   "apps/api",
		Mode:        wire.ModeWorktree,
		Base:        "main",
	})
	if ans.State != seam.AnswerDone {
		t.Fatalf("expected clone done, got state=%s reason=%s body=%s", ans.State, ans.Reason, string(ans.Body))
	}
	var facts seam.SourceFacts
	if err := json.Unmarshal(ans.Body, &facts); err != nil {
		t.Fatal(err)
	}
	if facts.State != sourceReady {
		t.Fatalf("expected ready source facts, got %+v", facts)
	}
	wantDir, err := filepath.EvalSymlinks(filepath.Join(w.runner().path(dirClones), newSourceID))
	if err != nil {
		t.Fatal(err)
	}
	if facts.Toplevel != filepath.Clean(wantDir) {
		t.Fatalf("expected toplevel %q, got %q", wantDir, facts.Toplevel)
	}

	// 2. Source check through the runner loop on the managed git clone must report ready (not inside_data).
	w.eng.SourceFor = func(srcID string) seam.SourceRef {
		return seam.SourceRef{Source: srcID, Kind: "git", Path: facts.Toplevel, Mode: wire.ModeWorktree, Base: "main"}
	}
	w.mu.Lock()
	w.sources = []string{newSourceID}
	w.mu.Unlock()
	w.runner().Wake()
	w.waitFor(t, "managed git source checked", func() bool {
		for _, c := range w.eng.Of("SourceChecked") {
			if c.Err == nil && c.Source.State == sourceReady {
				return true
			}
		}
		return false
	})

	// 3. Missing subfolder must refuse and clean up the partial clone directory.
	badID := id.New()
	badAns := askReq(seam.RequestSourceSet, seam.SourceArgs{
		Kind:        "git",
		NewSourceID: badID,
		URL:         "file://" + filepath.ToSlash(origin),
		Subfolder:   "apps/does-not-exist",
		Mode:        wire.ModeWorktree,
		Base:        "main",
	})
	if badAns.State != seam.AnswerRefused {
		t.Fatalf("expected missing subfolder refused, got %+v", badAns)
	}
	if _, err := os.Stat(filepath.Join(w.runner().path(dirClones), badID)); !os.IsNotExist(err) {
		t.Fatalf("expected failed clone dir removed, stat err=%v", err)
	}
	_ = seamtest.Call{}
}

func TestPhase5CGitAuthTokenPassedViaHeaderOnlyOnNetwork(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	r, err := New(w.deps())
	if err != nil {
		t.Fatal(err)
	}
	gitExe, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		mu.Lock()
		if gotAuth == "" {
			gotAuth = req.Header.Get("Authorization")
		}
		mu.Unlock()
		rw.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	token := "ghp_runner_test_token_123456"
	dir := t.TempDir()
	g := place.Ungrouped(place.GitRun{Exe: gitExe}).In(dir, r.env)
	g.Network = true
	g.AuthToken = token
	g.Within = 10 * time.Second
	out, err := g.Run(context.Background(), "ls-remote", srv.URL+"/repo.git")

	mu.Lock()
	authHdr := gotAuth
	mu.Unlock()
	wantHdr := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
	if authHdr != wantHdr {
		t.Fatalf("Authorization header = %q, want %q (git out=%q err=%v)", authHdr, wantHdr, string(out), err)
	}

	// Registering the token masks both the raw token and its Base64 header encoding.
	if err := r.registerGitToken(token); err != nil {
		t.Fatal(err)
	}
	masked := r.d.Masker.Text("raw=" + token + " hdr=" + wantHdr)
	if strings.Contains(masked, token) || strings.Contains(masked, strings.TrimPrefix(wantHdr, "Basic ")) {
		t.Fatalf("token leaked through masker: %q", masked)
	}
}

func TestPhase5CSubfolderSymlinkEscapeRejectedAndAttachedResolved(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outside := t.TempDir()
	inside := filepath.Join(root, "apps", "web")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	resolved, err := place.ResolveSubfolder(root, "apps/web")
	if err != nil {
		t.Fatalf("valid subfolder failed: %v", err)
	}
	canonInside, _ := filepath.EvalSymlinks(inside)
	if resolved != filepath.Clean(canonInside) {
		t.Fatalf("resolved = %q, want %q", resolved, canonInside)
	}

	// Intermediate symlink pointing outside root must be rejected.
	escapeLink := filepath.Join(root, "apps", "escape")
	if err := os.Symlink(outside, escapeLink); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(outside, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := place.ResolveSubfolder(root, "apps/escape/sub"); err == nil {
		t.Fatal("expected symlink-escaping subfolder to be rejected")
	}

	// Attached project sources with a configured subfolder resolve to that subfolder.
	attached := attachedFolders([]seam.GrantSource{{
		ID:        id.New(),
		Project:   "SVA",
		Path:      root,
		Mode:      wire.ModeWorktree,
		Subfolder: "apps/web",
	}}, "")
	if len(attached) != 1 || attached[0].Path != filepath.Clean(canonInside) {
		t.Fatalf("attachedFolders = %+v, want path %q", attached, canonInside)
	}
}
