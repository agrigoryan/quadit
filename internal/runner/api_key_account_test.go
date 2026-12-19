package runner

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/masker"
)

// TestAPIKeyEnvIsolatesHomeAndStripsHostCredentials verifies E46: an API-key
// account never inherits host provider credentials or host config directories,
// pins HOME / XDG_* / CLAUDE_CONFIG_DIR / CODEX_HOME under its own account home,
// and injects only the program's API key variable.
func TestAPIKeyEnvIsolatesHomeAndStripsHostCredentials(t *testing.T) {
	t.Parallel()
	claude, _ := agent.Known("claude")
	codex, _ := agent.Known("codex")
	base := []string{
		"PATH=/usr/bin:/bin",
		"HOME=/Users/host-owner",
		"XDG_CONFIG_HOME=/Users/host-owner/.config",
		"ANTHROPIC_API_KEY=sk-ant-host-must-not-leak",
		"OPENAI_API_KEY=sk-openai-host-must-not-leak",
		"CLAUDE_CODE_OAUTH_TOKEN=oauth-host-must-not-leak",
		"CLAUDE_CONFIG_DIR=/Users/host-owner/.claude-custom",
		"CODEX_HOME=/Users/host-owner/.codex-custom",
	}
	home := filepath.Join(t.TempDir(), "homes", id.New())

	claudeEnv := agent.APIKeyEnv(claude, base, []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY"}, "/usr/local/bin/quadit", nil, home, "sk-ant-isolated-key-123456")
	assertEnvHas(t, claudeEnv, "ANTHROPIC_API_KEY", "sk-ant-isolated-key-123456")
	assertEnvHas(t, claudeEnv, "CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	assertEnvHas(t, claudeEnv, "XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	assertEnvAbsent(t, claudeEnv, "OPENAI_API_KEY")
	assertEnvAbsent(t, claudeEnv, "CLAUDE_CODE_OAUTH_TOKEN")
	assertEnvAbsent(t, claudeEnv, "CODEX_HOME")
	for _, kv := range claudeEnv {
		if strings.Contains(kv, "host-must-not-leak") || strings.Contains(kv, "/Users/host-owner") {
			t.Fatalf("claude APIKeyEnv leaked host value: %s", kv)
		}
	}

	codexEnv := agent.APIKeyEnv(codex, base, []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "CODEX_API_KEY"}, "/usr/local/bin/quadit", nil, home, "sk-openai-isolated-key-654321")
	assertEnvHas(t, codexEnv, "CODEX_API_KEY", "sk-openai-isolated-key-654321")
	assertEnvHas(t, codexEnv, "CODEX_HOME", filepath.Join(home, ".codex"))
	assertEnvAbsent(t, codexEnv, "ANTHROPIC_API_KEY")
	assertEnvAbsent(t, codexEnv, "OPENAI_API_KEY")
	assertEnvAbsent(t, codexEnv, "CLAUDE_CONFIG_DIR")
	for _, kv := range codexEnv {
		if strings.Contains(kv, "host-must-not-leak") || strings.Contains(kv, "/Users/host-owner") {
			t.Fatalf("codex APIKeyEnv leaked host value: %s", kv)
		}
	}
}

// TestAPIKeyClaimMasksKeyAndKeepsItOutOfScripts verifies that a claim with an
// API-key account creates <data>/agents/homes/<account>, passes the isolated
// HOME and API key to the program, keeps the key out of setup scripts, and
// registers the key with the masker.
func TestAPIKeyClaimMasksKeyAndKeepsItOutOfScripts(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	accID := id.New()
	secretKey := "sk-ant-claim-isolated-secret-987654"
	g := w.grant("GAM-1")
	g.Agent.AccountID = accID
	g.Agent.APIKey = secretKey
	g.Agent.Home = "" // runner must pick <data>/agents/homes/<accID>

	run := w.request(g)
	w.serve()
	w.waitEnd(t, run)

	wantHome := filepath.Join(w.dir, dirHomes, accID)
	for _, dir := range []string{wantHome, filepath.Join(wantHome, ".claude"), filepath.Join(wantHome, ".config")} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Fatalf("expected isolated dir %s to be created: %v", dir, err)
		}
	}
	starts := w.starts()
	if len(starts) == 0 {
		t.Fatal("expected fakeagent program to start")
	}
	env := starts[len(starts)-1].Env
	if env["ANTHROPIC_API_KEY"] != secretKey {
		t.Fatalf("program env ANTHROPIC_API_KEY = %q, want %q", env["ANTHROPIC_API_KEY"], secretKey)
	}
	if env["CLAUDE_CONFIG_DIR"] != filepath.Join(wantHome, ".claude") {
		t.Fatalf("program env CLAUDE_CONFIG_DIR = %q, want %q", env["CLAUDE_CONFIG_DIR"], filepath.Join(wantHome, ".claude"))
	}
	if masked := w.r.d.Masker.Text("leaked " + secretKey); strings.Contains(masked, secretKey) {
		t.Fatalf("masker did not redact API key: %q", masked)
	}

	// Verify scriptEnv for the same claim never receives the API key.
	claude, _ := agent.Known("claude")
	c := &claim{r: w.r, g: g, ref: g.Ref, prog: claude, home: wantHome}
	if slices.ContainsFunc(c.scriptEnv(), func(kv string) bool {
		return strings.Contains(kv, secretKey) || strings.HasPrefix(kv, "ANTHROPIC_API_KEY=")
	}) {
		t.Fatalf("scriptEnv leaked API key")
	}
	_ = masker.Secret
}

func assertEnvHas(t *testing.T, env []string, key, want string) {
	t.Helper()
	got := ""
	found := false
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			got, found = v, true
		}
	}
	if !found || got != want {
		t.Fatalf("env %s = %q (found=%v), want %q", key, got, found, want)
	}
}

func assertEnvAbsent(t *testing.T, env []string, key string) {
	t.Helper()
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok && k == key {
			t.Fatalf("env unexpectedly contains %s", kv)
		}
	}
}
