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
// EnvName compares them): the terminal it may color, the providers Claude
// Code signs in through as well as its own ANTHROPIC_ ones (Vertex), and
// Codex's logging (`codex exec` says errors only unless told).
var programNames = []string{"TERM", "NO_COLOR",
	"GOOGLE_APPLICATION_CREDENTIALS", "GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_LOCATION", "CLOUD_ML_REGION",
	"RUST_LOG"}

// programFamilies are the variables a program gets by the start of their
// name: its sign-in, provider and network settings, which come through the
// environment (ANTHROPIC_BASE_URL, a provider's key, CODEX_HOME). Never a
// setup script's or a hook's.
var programFamilies = []string{"ANTHROPIC_", "CLAUDE_", "AWS_", "AZURE_", "VERTEX_REGION_", "CODEX_", "OPENAI_"}

// claudeKept are the CLAUDE_CODE_ variables a run keeps: the person's
// choice of provider and its sign-in, and their own token of a plan. The
// others are of the Claude Code session the runner may have been started
// from (CLAUDE_CODE_ENTRYPOINT, CLAUDE_CODE_SSE_PORT, …): a run is a
// session of its own, never a child of that one.
var claudeKept = []string{"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
	"CLAUDE_CODE_SKIP_BEDROCK_AUTH", "CLAUDE_CODE_SKIP_VERTEX_AUTH", "CLAUDE_CODE_SKIP_FOUNDRY_AUTH", "CLAUDE_CODE_OAUTH_TOKEN"}

// envKept is whether a program gets the variable name (EnvName) of the
// runner's environment: one of claudeKept, what a setup script gets
// (place.ScriptKept, pass included), or one of programNames or
// programFamilies but another Claude Code session's.
func envKept(name string, pass []string) bool {
	switch {
	case slices.Contains(claudeKept, name):
		return true
	case name == "CLAUDECODE", strings.HasPrefix(name, "CLAUDE_CODE_"):
		return false
	}
	return place.ScriptKept(name, pass) || slices.Contains(programNames, name) ||
		slices.ContainsFunc(programFamilies, func(f string) bool { return strings.HasPrefix(name, f) })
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

// homeSet are the variables ProgramHome sets from the run's home.
var homeSet = []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME"}

// ProgramHome is a program's env with its home (WithHome) and the
// programs' own folders under it: CLAUDE_CONFIG_DIR and CODEX_HOME set
// from home, whatever the base had (§10: never passed through), so the
// session a run looks for is where its program keeps it.
func ProgramHome(env []string, home string) []string {
	if home == "" {
		return env
	}
	out := slices.DeleteFunc(WithHome(env, home), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(homeSet, system.EnvName(name))
	})
	return append(out, "CLAUDE_CONFIG_DIR="+ClaudeHome(home), "CODEX_HOME="+CodexHome(home))
}

// FamilyValues are the values env gives a program by its families
// (programFamilies, and the Google sign-in's names), the homes set by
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
		if slices.ContainsFunc(programFamilies, func(f string) bool { return strings.HasPrefix(upper, f) }) ||
			strings.HasPrefix(upper, "GOOGLE_") || upper == "CLOUD_ML_REGION" {
			out = append(out, value)
		}
	}
	return out
}
