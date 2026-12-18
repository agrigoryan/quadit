package runner

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/place"
)

// names are the variable names of env.
func names(env []string) []string {
	var out []string
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		out = append(out, name)
	}
	return out
}

var serverEnv = []string{"PATH=/usr/bin", "OPENAI_API_KEY=sk-a", "ANTHROPIC_API_KEY=sk-b", "CODEX_HOME=/elsewhere/codex",
	"CLAUDE_CONFIG_DIR=/elsewhere/claude", "AWS_SECRET_ACCESS_KEY=aws", "AWS_REGION=eu", "AZURE_CLIENT_SECRET=az",
	"GOOGLE_APPLICATION_CREDENTIALS=/g.json", "CLOUD_ML_REGION=us", "VERTEX_REGION_CLAUDE=us", "JAVA_HOME=/j"}

// R3 (§10): a provider's or a cloud's never reaches a setup script, a
// hook or git, whatever the pass list names; CODEX_HOME is none of a
// toolchain's homes.
func TestNoProviderOrCloudValueReachesAScriptWhateverIsPassed(t *testing.T) {
	t.Parallel()
	pass := []string{"OPENAI_*", "ANTHROPIC_API_KEY", "AWS_*", "AZURE_*", "GOOGLE_*", "CLOUD_ML_REGION", "VERTEX_REGION_*", "CODEX_HOME", "CLAUDE_*"}
	got := names(place.ScriptEnv(serverEnv, pass, ""))
	if !slices.Equal(got, []string{"PATH", "JAVA_HOME"}) {
		t.Fatalf("a script gets %v", got)
	}
	if got := names(place.GitAllowed(serverEnv)); !slices.Equal(got, []string{"PATH"}) {
		t.Fatalf("git gets %v", got)
	}
}

// R3 (§10, Q7): a program gets its provider's; a cloud's only when the
// pass list names it; its homes never from the server's.
func TestAProgramGetsACloudsSignInOnlyWhenPassed(t *testing.T) {
	t.Parallel()
	got := names(agent.ProgramEnv(serverEnv, nil, "", nil))
	if !slices.Equal(got, []string{"PATH", "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "JAVA_HOME"}) {
		t.Fatalf("a program gets %v", got)
	}
	got = names(agent.ProgramEnv(serverEnv, []string{"AWS_*", "GOOGLE_APPLICATION_CREDENTIALS", "CLOUD_ML_REGION"}, "", nil))
	want := []string{"PATH", "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "AWS_SECRET_ACCESS_KEY", "AWS_REGION", "GOOGLE_APPLICATION_CREDENTIALS", "CLOUD_ML_REGION", "JAVA_HOME"}
	if !slices.Equal(got, want) {
		t.Fatalf("a program passed a cloud's gets %v", got)
	}
}

// R3: a provider's value the program will get is masked before the
// claim's setup runs: what the setup says of it is masked too.
func TestAProvidersValueIsMaskedBeforeTheSetupRuns(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the setup is a shell script")
	}
	const secret = "sk-proj-the-servers-own-key-0123456789"
	w := newWorld(t, "claude", working)
	w.env = append(w.env, "OPENAI_API_KEY="+secret)
	g, repo := w.treeGrant("SVA-12")
	write(t, filepath.Join(repo, ".quadit", "setup"), "#!/bin/sh\necho 'the key is "+secret+"'\nexit 3\n")
	if err := os.Chmod(filepath.Join(repo, ".quadit", "setup"), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", ".quadit/setup")
	git(t, repo, "commit", "-q", "-m", "setup")
	g.Tree.BaseOID = gitOut(t, repo, "rev-parse", "HEAD")
	run := w.request(g)
	w.serve()
	end := w.waitEnd(t, run)
	if !strings.Contains(end.Final, "the key is") || strings.Contains(end.Final, secret) {
		t.Fatalf("the end says %q", end.Final)
	}
}

// A value the pass list lets through is masked when its name says it is a
// secret or it is an address with a credential in it; one shorter than
// the masker's least is not (it would shred the logs), nor one of a name
// that says nothing of a secret.
func TestPassedValuesThatLookSecretAreMaskedAndTheRestAreNot(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the setup is a shell script")
	}
	const (
		token   = "deploy-token-0123456789abcdef"
		address = "postgres://app:hunter2hunter2@db.internal/app"
		short   = "abc1234"
		plain   = "a-plain-value-of-some-length"
	)
	w := newWorld(t, "claude", working)
	w.pass = append(w.pass, "DEPLOY_TOKEN", "DATABASE_URL", "SHORT_Auth", "BUILD_FLAVOR")
	w.env = append(w.env, "DEPLOY_TOKEN="+token, "DATABASE_URL="+address, "SHORT_Auth="+short, "BUILD_FLAVOR="+plain)
	g, repo := w.treeGrant("SVA-12")
	write(t, filepath.Join(repo, ".quadit", "setup"), "#!/bin/sh\necho \"t=$DEPLOY_TOKEN a=$DATABASE_URL s=$SHORT_Auth p=$BUILD_FLAVOR\"\nexit 3\n")
	if err := os.Chmod(filepath.Join(repo, ".quadit", "setup"), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", ".quadit/setup")
	git(t, repo, "commit", "-q", "-m", "setup")
	g.Tree.BaseOID = gitOut(t, repo, "rev-parse", "HEAD")
	run := w.request(g)
	w.serve()
	end := w.waitEnd(t, run)
	if !strings.Contains(end.Final, "t=") || strings.Contains(end.Final, token) || strings.Contains(end.Final, "hunter2hunter2") {
		t.Fatalf("a secret passed is not masked: %q", end.Final)
	}
	if !strings.Contains(end.Final, "s="+short) || !strings.Contains(end.Final, "p="+plain) {
		t.Fatalf("a value that is no secret was masked: %q", end.Final)
	}
}
