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
// pass list names it; its homes as the server has them.
func TestAProgramGetsACloudsSignInOnlyWhenPassed(t *testing.T) {
	t.Parallel()
	got := names(agent.ProgramEnv(agent.ClaudeCode{}, serverEnv, nil, "", nil))
	if !slices.Equal(got, []string{"PATH", "ANTHROPIC_API_KEY", "CLAUDE_CONFIG_DIR", "JAVA_HOME"}) {
		t.Fatalf("a program gets %v", got)
	}
	got = names(agent.ProgramEnv(agent.ClaudeCode{}, serverEnv, []string{"AWS_*", "GOOGLE_APPLICATION_CREDENTIALS", "CLOUD_ML_REGION"}, "", nil))
	want := []string{"PATH", "ANTHROPIC_API_KEY", "CLAUDE_CONFIG_DIR", "AWS_SECRET_ACCESS_KEY", "AWS_REGION", "GOOGLE_APPLICATION_CREDENTIALS", "CLOUD_ML_REGION", "JAVA_HOME"}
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

// The programs' own folders are never set by the runner: Claude Code keys
// its keychain entry by CLAUDE_CONFIG_DIR when it is set, even to its
// default folder, so one the runner set signed it out. Each program, its
// run and its probe, gets them as the server's environment has them
// (unset stays unset); a script never does; USER and LOGNAME reach the
// program (Claude Code's keychain asks for them too). The runner reads its
// session files where the program keeps them.
func TestTheProgramsHomesAreTheServersOwnUnsetOrSet(t *testing.T) {
	t.Parallel()
	base := []string{"PATH=/usr/bin:/bin", "HOME=/Users/ann", "USER=ann", "LOGNAME=ann"}
	for _, prog := range []agent.Program{agent.ClaudeCode{}, agent.Codex{}} {
		for _, set := range []bool{false, true} {
			env := slices.Clone(base)
			if set {
				env = append(env, "CLAUDE_CONFIG_DIR=/Users/ann/.claude", "CODEX_HOME=/Users/ann/.codex")
			}
			r := &Runner{env: env, d: Deps{Home: "/Users/ann"}}
			for what, got := range map[string][]string{
				"run":   append(agent.ProgramHome(agent.ProgramEnv(prog, env, nil, "", nil), "/Users/ann"), prog.Env()...),
				"probe": r.probeEnv(prog),
			} {
				for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
					own := prog.Keeps(name) // its own home alone
					want := ""
					if set && own {
						want = valueOf(env, name)
					}
					if have := valueOf(got, name); have != want || want == "" && slices.ContainsFunc(got, func(kv string) bool { return strings.HasPrefix(kv, name+"=") }) {
						t.Errorf("%s %s (set %v): %s=%q", prog.Name(), what, set, name, have)
					}
				}
				if valueOf(got, "USER") != "ann" || valueOf(got, "LOGNAME") != "ann" || valueOf(got, "HOME") != "/Users/ann" {
					t.Errorf("%s %s: %q", prog.Name(), what, got)
				}
			}
			if script := place.ScriptEnv(env, []string{"CLAUDE_*", "CODEX_*"}, ""); valueOf(script, "CLAUDE_CONFIG_DIR") != "" || valueOf(script, "CODEX_HOME") != "" {
				t.Errorf("a script gets a program's home: %q", script)
			}
		}
	}
	other := []string{"CLAUDE_CONFIG_DIR=/elsewhere/claude", "CODEX_HOME=/elsewhere/codex"}
	if agent.ClaudeHome(other, "/Users/ann") != "/elsewhere/claude" || agent.ClaudeHome(nil, "/Users/ann") != filepath.Join("/Users/ann", ".claude") ||
		agent.CodexHome(other, "/Users/ann") != "/elsewhere/codex" || agent.CodexHome(nil, "/Users/ann") != filepath.Join("/Users/ann", ".codex") {
		t.Fatal("the runner reads the programs' folders elsewhere than they keep them")
	}
}

// A started program sees the server's own CLAUDE_CONFIG_DIR, or none, and
// USER and LOGNAME.
func TestAStartedProgramSeesTheServersHomesAsTheyAre(t *testing.T) {
	t.Parallel()
	for _, set := range []bool{false, true} {
		w := newWorld(t, "claude", working)
		w.env = append(w.env, "USER=ann", "LOGNAME=ann")
		dir := filepath.Join(w.home, ".claude")
		if set {
			w.env = append(w.env, "CLAUDE_CONFIG_DIR="+dir)
		}
		w.request(w.grant("SVA-12"))
		w.serve()
		w.waitFor(t, "the start", func() bool { return len(w.starts()) > 0 })
		start := w.starts()[0]
		got, there := start.Env["CLAUDE_CONFIG_DIR"]
		if there != set || set && got != dir || start.Env["USER"] != "ann" || start.Env["LOGNAME"] != "ann" {
			t.Fatalf("set %v: %v", set, start.Env)
		}
	}
}

func valueOf(env []string, name string) string {
	v := ""
	for _, kv := range env {
		if n, value, ok := strings.Cut(kv, "="); ok && n == name {
			v = value
		}
	}
	return v
}

// A program gets its own provider's alone: another provider's key, or a
// name of a provider's family not on its keep list (another Claude Code
// session's CLAUDE_EFFORT, CLAUDE_PID, …, which the server inherits when
// started from one), reaches it only when the pass list names it.
func TestAProgramGetsItsOwnProvidersVariablesAlone(t *testing.T) {
	t.Parallel()
	server := []string{"PATH=/usr/bin", "ANTHROPIC_API_KEY=sk-ant", "ANTHROPIC_BASE_URL=https://gw", "OPENAI_API_KEY=sk-oai", "OPENAI_BASE_URL=https://px",
		"CLAUDE_CONFIG_DIR=/c", "CODEX_HOME=/x", "CODEX_API_KEY=ck", "CODEX_ACCESS_TOKEN=ct", "CODEX_SANDBOX=seatbelt",
		"CLAUDE_EFFORT=max", "CLAUDE_PID=42", "CLAUDE_AGENT_SDK_VERSION=1", "CLAUDE_AGENT_SDK_MCP_NO_PREFIX=1", "CLAUDE_PREVIEW_CLASSIFIER_FLOOR=1",
		"CLAUDE_CODE_USE_BEDROCK=1", "CLAUDE_CODE_ENTRYPOINT=cli", "CLAUDECODE=1", "USER=ann"}
	for _, c := range []struct {
		prog agent.Program
		pass []string
		want []string
	}{
		{agent.ClaudeCode{}, nil, []string{"PATH", "ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "CLAUDE_CONFIG_DIR", "CLAUDE_CODE_USE_BEDROCK", "USER"}},
		{agent.Codex{}, nil, []string{"PATH", "OPENAI_API_KEY", "OPENAI_BASE_URL", "CODEX_HOME", "CODEX_API_KEY", "CODEX_ACCESS_TOKEN", "USER"}},
		{agent.ClaudeCode{}, []string{"OPENAI_API_KEY", "CLAUDE_EFFORT"}, []string{"PATH", "ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "OPENAI_API_KEY",
			"CLAUDE_CONFIG_DIR", "CLAUDE_EFFORT", "CLAUDE_CODE_USE_BEDROCK", "USER"}},
		{agent.Codex{}, []string{"ANTHROPIC_*", "CODEX_SANDBOX"}, []string{"PATH", "ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "OPENAI_API_KEY", "OPENAI_BASE_URL",
			"CODEX_HOME", "CODEX_API_KEY", "CODEX_ACCESS_TOKEN", "CODEX_SANDBOX", "USER"}},
	} {
		if got := names(agent.ProgramEnv(c.prog, server, c.pass, "", nil)); !slices.Equal(got, c.want) {
			t.Errorf("%s passed %q gets %v", c.prog.Name(), c.pass, got)
		}
	}
	if got := (agent.ClaudeCode{}).Env(); !slices.Equal(got, []string{"CLAUDE_CODE_ENABLE_TODO_TOOLS=1"}) {
		t.Fatalf("Claude Code's own switch: %q", got)
	}
}
