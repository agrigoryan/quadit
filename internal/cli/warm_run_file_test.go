package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
)

func TestWarmRunFileLoginAndFailClosed(t *testing.T) {
	dir := t.TempDir()
	// Create a saved personal login file so we can verify QUADIT_RUN_FILE NEVER falls back to it.
	savedLogin := filepath.Join(dir, "config.json")
	if err := os.WriteFile(savedLogin, []byte(`{"url":"http://127.0.0.1:9999","token":"saved_personal_token"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runFile := filepath.Join(dir, "warm-run.json")

	t.Setenv("QUADIT_CONFIG", savedLogin)
	t.Setenv("QUADIT_URL", "")
	t.Setenv("QUADIT_TOKEN", "")
	t.Setenv("QUADIT_RUN", "")
	t.Setenv("QUADIT_WORKSPACE", "")
	t.Setenv("QUADIT_RUN_FILE", runFile)

	// 1. InsideRun() is true whenever QUADIT_RUN_FILE is set (even if file is empty/missing).
	if !core.InsideRun() {
		t.Fatal("expected core.InsideRun() == true when QUADIT_RUN_FILE is set")
	}

	// 2. When QUADIT_RUN_FILE is missing, openLogin MUST fail closed (never read savedLogin).
	if c, _, err := openLogin(context.Background(), ""); err == nil || c != nil {
		t.Fatalf("expected fail-closed error when QUADIT_RUN_FILE is missing, got client=%+v err=%v", c, err)
	} else if !strings.Contains(err.Error(), "QUADIT_RUN_FILE") {
		t.Fatalf("unexpected error: %v", err)
	}

	// 3. When QUADIT_RUN_FILE is wiped ({}), openLogin MUST still fail closed.
	if err := os.WriteFile(runFile, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, _, err := openLogin(context.Background(), ""); err == nil || c != nil {
		t.Fatalf("expected fail-closed error when QUADIT_RUN_FILE is blanked, got client=%+v err=%v", c, err)
	}

	// 4. When QUADIT_RUN_FILE carries active turn credentials, openLogin returns them.
	raw, _ := json.Marshal(runFileCreds{
		URL:       "http://127.0.0.1:4780/",
		Token:     "qrun_active_turn_token",
		Run:       "01a27e00-0000-7000-8000-000000000001",
		Workspace: "01a27e00-0000-7000-8000-000000000099",
	})
	if err := os.WriteFile(runFile, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	c, _, err := openLogin(context.Background(), "")
	if err != nil {
		t.Fatalf("openLogin with active QUADIT_RUN_FILE failed: %v", err)
	}
	if c.URL != "http://127.0.0.1:4780" || c.Token != "qrun_active_turn_token" {
		t.Fatalf("openLogin client = (%q, %q), want (http://127.0.0.1:4780, qrun_active_turn_token)", c.URL, c.Token)
	}
	if got := namedWorkspace(switches{}); got != "01a27e00-0000-7000-8000-000000000099" {
		t.Fatalf("namedWorkspace = %q, want workspace from run file", got)
	}
}
