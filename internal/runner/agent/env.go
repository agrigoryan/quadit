// The environment a program the runner starts is given (B7): what a setup
// script is given (place.ScriptEnv) and what is named here, of the
// runner's own, and the run's own after it. Anything else in the runner's
// environment (a token of another service, a key for something the run
// has no business with) never reaches a run.

package agent

import (
	"runtime"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

// programNames are the variables a program gets of the runner's
// environment beyond a setup script's (place.ScriptKept), by name (as
// EnvName compares them): the terminal it may color, and Codex's logging
// (`codex exec` says errors only unless told). Its provider's come by
// place.ProviderVar; a cloud's (Bedrock, Vertex) only when the pass list
// names them (place.CloudVar).
var programNames = []string{"TERM", "NO_COLOR", "RUST_LOG", "USER", "LOGNAME"}

// claudeKept are the CLAUDE_CODE_ variables a run keeps: the person's
// choice of provider and its sign-in, and their own token of a plan. The
// others are of the Claude Code session the runner may have been started
// from (CLAUDE_CODE_ENTRYPOINT, CLAUDE_CODE_SSE_PORT, …): a run is a
// session of its own, never a child of that one.
var claudeKept = []string{"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
	"CLAUDE_CODE_SKIP_BEDROCK_AUTH", "CLAUDE_CODE_SKIP_VERTEX_AUTH", "CLAUDE_CODE_SKIP_FOUNDRY_AUTH", "CLAUDE_CODE_OAUTH_TOKEN"}

// envKept is whether a program gets the variable name (EnvName) of the
// runner's environment: its homes (homeSet) exactly as the server has
// them, whatever the pass list says (§10: Claude Code keys its keychain
// entry by CLAUDE_CONFIG_DIR when it is set, even to its default folder,
// so one set by the runner signs it out); one of
// claudeKept; a provider's but another Claude Code session's; a cloud's
// only when pass names it; else what a setup script gets (place.ScriptKept,
// pass included) or one of programNames.
func envKept(name string, pass []string) bool {
	switch {
	case slices.Contains(homeSet, name):
		return true
	case slices.Contains(claudeKept, name):
		return true
	case name == "CLAUDECODE", strings.HasPrefix(name, "CLAUDE_CODE_"):
		return false
	case place.ProviderVar(name):
		return true
	case place.CloudVar(name):
		return place.PassNamed(name, pass)
	}
	return place.ScriptKept(name, pass) || slices.Contains(programNames, name)
}

// ProgramEnv is the environment of a program the runner starts: of the
// runner's own (base), what envKept keeps; then the run's own (vars); and
// the folder of this quadit binary first in PATH, so that the quadit a
// program's shell runs is this one.
func ProgramEnv(base, pass []string, quadit string, vars *RunVars) []string {
	env := place.KeepEnv(base, func(name string) bool { return envKept(name, pass) }, quadit)
	return append(env, vars.Env()...)
}

// homeVars are the variables that name a program's home: HOME, and on
// Windows USERPROFILE, which its programs read instead.
func homeVars() []string {
	if runtime.GOOS == "windows" {
		return []string{"USERPROFILE", "HOME"}
	}
	return []string{"HOME"}
}

// WithHome is env with the program's home set to home ("": env as it
// is): each of homeVars it has replaced, and the first of them added
// when it is not there (Windows gets no HOME it did not have: git there
// would read it).
func WithHome(env []string, home string) []string {
	if home == "" {
		return env
	}
	vars := homeVars()
	out := make([]string, 0, len(env)+1)
	set := false
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if upper := system.EnvName(name); slices.Contains(vars, upper) {
			kv, set = name+"="+home, set || upper == vars[0]
		}
		out = append(out, kv)
	}
	if !set {
		out = append(out, vars[0]+"="+home)
	}
	return out
}

// homeSet are the variables that name the programs' own folders: never
// set by the runner, given to a program and its probe as the server's
// environment has them (unset stays unset), never to a script, a hook or
// git (they are a provider's, place.ProviderVar).
var homeSet = []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME"}

// ProgramHome is a program's env with its home (WithHome). The programs'
// own folders are not set (homeSet): a program finds them as it would
// in the person's shell, and the runner reads them the same way
// (ClaudeHome, CodexHome).
func ProgramHome(env []string, home string) []string { return WithHome(env, home) }

// envValue is the value of name in env (EnvName compares), "" when unset.
func envValue(env []string, name string) string {
	value := ""
	for _, kv := range env {
		if n, v, ok := strings.Cut(kv, "="); ok && system.EnvName(n) == name {
			value = v // the last wins, as a program's lookup takes it
		}
	}
	return value
}

// FamilyValues are the values env gives a program of a provider's or a
// cloud's (place.ProviderVar, place.CloudVar), the homes set by
// ProgramHome left out: what the one masker is given of a program's
// environment (§2.2), whatever a name seems to say.
func FamilyValues(env []string) []string {
	var out []string
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		upper := system.EnvName(name)
		if value == "" || slices.Contains(homeSet, upper) {
			continue
		}
		if place.ProviderVar(upper) || place.CloudVar(upper) {
			out = append(out, value)
		}
	}
	return out
}
