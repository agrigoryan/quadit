// The environment a program the runner starts is given (B7): what a setup
// script is given (place.ScriptEnv) and what is named here, of the
// runner's own, and the run's own after it. Anything else in the runner's
// environment (a token of another service, a key for something the run
// has no business with) never reaches a run.

package agent

import (
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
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

// envKept is whether prog gets the variable name (EnvName) of the
// runner's environment: its own provider's (prog.Keeps: its home exactly
// as the server has it, §10: Claude Code keys its keychain entry by
// CLAUDE_CONFIG_DIR when it is set, even to its default folder, so one
// set by the runner signs it out); another provider's, any other name of
// a provider's family (another Claude Code session's CLAUDE_EFFORT,
// CLAUDE_PID, …; CLAUDECODE) or a cloud's only when pass names it; else
// what a setup script gets (place.ScriptKept, pass included) or one of
// programNames.
func envKept(prog Program, name string, pass []string) bool {
	switch {
	case prog.Keeps(name):
		return true
	case name == "CLAUDECODE", place.ProviderVar(name), place.CloudVar(name):
		return place.PassNamed(name, pass)
	}
	return place.ScriptKept(name, pass) || slices.Contains(programNames, name)
}

// ProgramEnv is the environment of a program the runner starts: of the
// runner's own (base), what envKept keeps; then the run's own (vars); and
// the folder of this quadit binary first in PATH, so that the quadit a
// program's shell runs is this one.
func ProgramEnv(prog Program, base, pass []string, quadit string, vars *RunVars) []string {
	env := place.KeepEnv(base, func(name string) bool { return envKept(prog, name, pass) }, quadit)
	return append(env, vars.Env()...)
}

// APIKeyIn is the API key prog works with in env, "" for none.
func APIKeyIn(prog Program, env []string) string { return envValue(env, prog.KeyVar()) }

// xdgHomeVars are XDG base-directory variables that could otherwise point a
// program back at the host user's config/credentials.
var xdgHomeVars = []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME"}

// APIKeyEnv builds an isolated environment for a program running under an
// API-key account (E46): all host provider/cloud credentials and XDG home
// overrides are stripped, HOME (and USERPROFILE on Windows) and the program's
// own config dir (CLAUDE_CONFIG_DIR / CODEX_HOME) are pinned inside home
// (<data>/agents/homes/<account>), and ONLY this program's API key variable is
// injected. Never used for setup scripts, hooks, or git.
func APIKeyEnv(prog Program, base, pass []string, quadit string, vars *RunVars, home, apiKey string) []string {
	env := place.KeepEnv(base, func(name string) bool {
		if name == "CLAUDECODE" || place.ProviderVar(name) || place.CloudVar(name) || slices.Contains(xdgHomeVars, name) {
			return false
		}
		return place.ScriptKept(name, pass) || slices.Contains(programNames, name)
	}, quadit)
	env = append(env, vars.Env()...)
	env = WithHome(env, home)
	if home != "" {
		env = append(env,
			"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
			"XDG_DATA_HOME="+filepath.Join(home, ".local", "share"),
			"XDG_CACHE_HOME="+filepath.Join(home, ".cache"),
		)
		env = InFolder(prog, env, filepath.Join(home, prog.Folder().Name))
	}
	if apiKey != "" {
		env = append(env, prog.KeyVar()+"="+apiKey)
	}
	return append(env, prog.Env(core.SetupClean)...)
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

// homeSet are the variables that name the programs' own folders: given to
// a program and its probe alone, never to a script, a hook or git (they
// are a provider's, place.ProviderVar).
func homeSet() []string {
	var names []string
	for _, prog := range knownPrograms {
		if v := prog.Folder().Variable; v != "" {
			names = append(names, v)
		}
	}
	return names
}

// InFolder is env with prog's folder said to be dir, for a program that
// reads it there.
func InFolder(prog Program, env []string, dir string) []string {
	if v := prog.Folder().Variable; v != "" {
		return append(env, v+"="+dir)
	}
	return env
}

// FolderIn is where prog finds its folder by itself: as env names it, else
// under home.
func FolderIn(prog Program, env []string, home string) string {
	f := prog.Folder()
	if f.Variable != "" {
		if dir := envValue(env, f.Variable); dir != "" {
			return dir
		}
	}
	return filepath.Join(home, f.Name)
}

// SignInCommand is what a person types to sign the program at path in for
// the runs started with env: its own sign-in, in the folder the runs use.
func SignInCommand(prog Program, path string, env []string) string {
	words := []string{shellWord(path)}
	for _, arg := range prog.SignIn() {
		words = append(words, shellWord(arg))
	}
	command := strings.Join(words, " ")
	variable, dir := prog.Folder().Variable, ""
	if variable != "" {
		dir = envValue(env, variable)
	}
	if runtime.GOOS == "windows" { // PowerShell
		if strings.HasPrefix(command, "'") {
			command = "& " + command
		}
		if dir != "" {
			command = "$env:" + variable + "=" + quoted(dir) + "; " + command
		}
		return command
	}
	if dir != "" {
		command = variable + "=" + shellWord(dir) + " " + command
	}
	return command
}

// plainWord is a word every shell reads as it is.
var plainWord = regexp.MustCompile(`\A[A-Za-z0-9_./:\\-]+\z`)

// shellWord is s as a shell reads one word of it, quoted only when it must be.
func shellWord(s string) string {
	if plainWord.MatchString(s) && (runtime.GOOS == "windows" || !strings.Contains(s, `\`)) {
		return s
	}
	return quoted(s)
}

// quoted is s in single quotes, for a POSIX shell or PowerShell.
func quoted(s string) string {
	if runtime.GOOS == "windows" {
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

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
// cloud's (place.ProviderVar, place.CloudVar), the homes
// (homeSet) left out: what the one masker is given of a program's
// environment (§2.2), whatever a name seems to say.
func FamilyValues(env []string) []string {
	var out []string
	homes := homeSet()
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		upper := system.EnvName(name)
		if value == "" || slices.Contains(homes, upper) {
			continue
		}
		if place.ProviderVar(upper) || place.CloudVar(upper) {
			out = append(out, value)
		}
	}
	return out
}
