package runner

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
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

// The folder a program keeps its settings and sign-in in: Claude Code's as
// the server's environment has it (unset stays unset: it keys its keychain
// by it); Codex's always the one Quadit gives it, whatever the server's is
// and whatever the pass list names, for its runs, its probe and where its
// sessions are read alike. A script gets neither; USER and LOGNAME reach
// the program (Claude Code's keychain asks for them too).
func TestEachProgramKeepsItsOwnFolder(t *testing.T) {
	t.Parallel()
	base := []string{"PATH=/usr/bin:/bin", "HOME=/Users/ann", "USER=ann", "LOGNAME=ann"}
	const session = "0199aaaa-0000-7000-8000-000000000001"
	for _, prog := range everyProgram() {
		for _, set := range []bool{false, true} {
			env := slices.Clone(base)
			if set {
				env = append(env, "CLAUDE_CONFIG_DIR=/elsewhere/claude", "CODEX_HOME=/Users/ann/.codex")
			}
			r := &Runner{env: env, d: Deps{Home: "/Users/ann", Dir: t.TempDir(), PassEnv: []string{"CODEX_HOME"}}}
			c := &claim{r: r, g: &seam.Grant{}, prog: prog, home: "/Users/ann", place: &claimPlace{}}
			want := map[string]string{"CLAUDE_CONFIG_DIR": "", "CODEX_HOME": ""}
			if set {
				want["CODEX_HOME"] = "/Users/ann/.codex" // passed, by name
			}
			switch {
			case prog.Name() == "codex":
				want["CODEX_HOME"] = filepath.Join(r.d.Dir, dirHomes, "codex")
			case prog.Name() == "claude" && set:
				want["CLAUDE_CONFIG_DIR"] = "/elsewhere/claude"
			}
			for what, got := range map[string][]string{"run": c.programEnv(), "probe": r.probeEnv(core.SetupClean)(prog)} {
				for name, dir := range want {
					if have := valueOf(got, name); have != dir || dir == "" && slices.ContainsFunc(got, func(kv string) bool { return strings.HasPrefix(kv, name+"=") }) {
						t.Errorf("%s %s (set %v): %s=%q, want %q", prog.Name(), what, set, name, have, dir)
					}
				}
				if valueOf(got, "USER") != "ann" || valueOf(got, "LOGNAME") != "ann" || valueOf(got, "HOME") != "/Users/ann" {
					t.Errorf("%s %s: %q", prog.Name(), what, got)
				}
			}
			if script := place.ScriptEnv(env, []string{"CLAUDE_*", "CODEX_*"}, ""); valueOf(script, "CLAUDE_CONFIG_DIR") != "" || valueOf(script, "CODEX_HOME") != "" {
				t.Errorf("a script gets a program's home: %q", script)
			}
			if prog.Name() == "codex" {
				kept := filepath.Join(r.d.Dir, dirHomes, "codex", "sessions", "2026", "12", "29", "rollout-x-"+session+".jsonl")
				if err := errors.Join(os.MkdirAll(filepath.Dir(kept), 0o700), os.WriteFile(kept, nil, 0o600)); err != nil {
					t.Fatal(err)
				}
				if got, ok := c.sessionFile(session); !ok || got != kept {
					t.Errorf("Codex's session is looked for at %q", got)
				}
			}
		}
	}
}

// What a person is told to type signs the program in where its runs work.
func TestTheSignInCommandNamesTheFolderTheRunsUse(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		if got := agent.SignInCommand(agent.Codex{}, `C:\Program Files\codex.exe`, []string{`CODEX_HOME=C:\d`}); got != `$env:CODEX_HOME='C:\d'; & 'C:\Program Files\codex.exe' login` {
			t.Fatal(got)
		}
		return
	}
	for _, c := range []struct {
		prog agent.Program
		path string
		env  []string
		want string
	}{
		{agent.Codex{}, "/opt/bin/codex", []string{"CODEX_HOME=/Users/ann/Library/Application Support/Quadit/homes/codex"},
			"CODEX_HOME='/Users/ann/Library/Application Support/Quadit/homes/codex' /opt/bin/codex login"},
		{agent.Codex{}, "/opt/ann's/codex", []string{"CODEX_HOME=/data/codex"}, `CODEX_HOME=/data/codex '/opt/ann'\''s/codex' login`},
		{agent.ClaudeCode{}, "/opt/bin/claude", nil, "/opt/bin/claude auth login"},
		{agent.ClaudeCode{}, "/opt/bin/claude", []string{"CLAUDE_CONFIG_DIR=/c"}, "CLAUDE_CONFIG_DIR=/c /opt/bin/claude auth login"},
	} {
		if got := agent.SignInCommand(c.prog, c.path, c.env); got != c.want {
			t.Errorf("%s: %s", c.prog.Name(), got)
		}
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
	if got := (agent.ClaudeCode{}).Env(core.SetupPersonal); !slices.Equal(got, []string{"CLAUDE_CODE_ENABLE_TODO_TOOLS=1"}) {
		t.Fatalf("Claude Code's own switches in the personal setup: %q", got)
	}
	if got := (agent.ClaudeCode{}).Env(core.SetupClean); !slices.Equal(got, []string{"CLAUDE_CODE_ENABLE_TODO_TOOLS=1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1", "ENABLE_CLAUDEAI_MCP_SERVERS=false"}) {
		t.Fatalf("Claude Code's own switches: %q", got)
	}
}
