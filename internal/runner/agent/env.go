// The environment a program the runner starts is given: only what is
// named here, of the runner's own, and the run's own after it. Anything
// else in the runner's environment (a token of another service, a key
// for something the run has no business with) never reaches a run.

package agent

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

// envNames are the variables a run gets of the runner's environment, by
// name (as EnvName compares them).
var envNames = []string{
	// The system: where things are, who runs them, in what language.
	"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "TMP", "TEMP", "TZ", "LANG", "LANGUAGE", "TERM", "NO_COLOR",
	"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR", "XDG_CONFIG_DIRS", "XDG_DATA_DIRS",
	// A keyring a program keeps its sign-in in (Linux), and the ssh agent
	// git pushes over.
	"DBUS_SESSION_BUS_ADDRESS", "SSH_AUTH_SOCK",
	// macOS: the text encoding its tools read.
	"__CF_USER_TEXT_ENCODING",
	// Windows: what its programs and shells cannot start without.
	"SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "COMSPEC", "PATHEXT", "USERPROFILE", "USERNAME", "USERDOMAIN", "COMPUTERNAME",
	"APPDATA", "LOCALAPPDATA", "PROGRAMDATA", "PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMW6432", "COMMONPROGRAMFILES",
	"COMMONPROGRAMFILES(X86)", "COMMONPROGRAMW6432", "ALLUSERSPROFILE", "PUBLIC", "HOMEDRIVE", "HOMEPATH", "PSMODULEPATH",
	"NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE", "PROCESSOR_IDENTIFIER", "OS", "DRIVERDATA",
	// The network: proxies and the certificates trusted.
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "no_proxy", "all_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS", "REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE",
	// Claude Code's providers (Bedrock, Vertex, Foundry) sign in through
	// these as well as their own ANTHROPIC_ ones.
	"GOOGLE_APPLICATION_CREDENTIALS", "GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_LOCATION", "CLOUD_ML_REGION",
	// Codex's logging (`codex exec` says errors only unless told).
	"RUST_LOG",
	// The toolchains an agent's commands build with: where each is.
	"GOPATH", "GOROOT", "GOBIN", "GOPROXY", "GOPRIVATE", "GONOPROXY", "GONOSUMDB", "GOFLAGS", "GOTOOLCHAIN", "GOCACHE", "GOMODCACHE", "GOENV",
	"NVM_DIR", "NVM_BIN", "NVM_INC", "NODE_OPTIONS", "BUN_INSTALL", "DENO_INSTALL", "PYENV_ROOT", "VIRTUAL_ENV", "CONDA_PREFIX",
	"CONDA_DEFAULT_ENV", "CONDA_EXE", "RBENV_ROOT", "GEM_PATH", "ASDF_DIR", "ASDF_DATA_DIR", "SDKMAN_DIR", "ANDROID_SDK_ROOT",
	"HOMEBREW_PREFIX", "HOMEBREW_CELLAR", "HOMEBREW_REPOSITORY", "MANPATH", "INFOPATH", "PKG_CONFIG_PATH", "CPATH", "LIBRARY_PATH", "LD_LIBRARY_PATH",
}

// envFamilies are the variables a run gets by the start of their name:
// the locale, git's own settings (but gitRepoVars), and the programs'
// sign-in, provider and network settings, which come through the
// environment (ANTHROPIC_BASE_URL, a provider's key, CODEX_HOME).
var envFamilies = []string{"LC_", "GIT_", "ANTHROPIC_", "CLAUDE_", "AWS_", "AZURE_", "VERTEX_REGION_", "CODEX_", "OPENAI_"}

// envHomes says a variable whose name ends so is kept: where a toolchain
// lives (JAVA_HOME, CARGO_HOME, PNPM_HOME…).
const envHomes = "_HOME"

// claudeKept are the CLAUDE_CODE_ variables a run keeps: the person's
// choice of provider and its sign-in, and their own token of a plan. The
// others are of the Claude Code session the runner may have been started
// from (CLAUDE_CODE_ENTRYPOINT, CLAUDE_CODE_SSE_PORT, …): a run is a
// session of its own, never a child of that one.
var claudeKept = []string{"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
	"CLAUDE_CODE_SKIP_BEDROCK_AUTH", "CLAUDE_CODE_SKIP_VERTEX_AUTH", "CLAUDE_CODE_SKIP_FOUNDRY_AUTH", "CLAUDE_CODE_OAUTH_TOKEN"}

// envKept is whether a run gets the variable name (EnvName) of the
// runner's environment: named in envNames or pass (a name, or NAME* for
// those starting so), or of envFamilies or
// envHomes, and none of another Claude Code session's (but claudeKept),
// of any Quadit login, of Electron, or that points git at another
// repository.
func envKept(name string, pass []string) bool {
	switch {
	case name == "CLAUDECODE", strings.HasPrefix(name, "CLAUDE_CODE_") && !slices.Contains(claudeKept, name), strings.HasPrefix(name, "QUADIT_"),
		strings.HasPrefix(name, "ELECTRON_"), place.GitRepoVar(name):
		return false
	case slices.Contains(envNames, name), slices.ContainsFunc(pass, func(p string) bool { return passes(system.EnvName(p), name) }):
		return true
	}
	return strings.HasSuffix(name, envHomes) || slices.ContainsFunc(envFamilies, func(f string) bool { return strings.HasPrefix(name, f) })
}

// passes is whether the name is the one named, or, named with a * at
// its end, starts with what is before it.
func passes(named, name string) bool {
	if prefix, ok := strings.CutSuffix(named, "*"); ok {
		return prefix != "" && strings.HasPrefix(name, prefix)
	}
	return named == name
}

// ProgramEnv is the environment of a program the runner starts: of the
// runner's own (base), what envKept keeps; then the run's own (vars); and
// the folder of this quadit binary first in PATH, so that the quadit a
// program's shell runs is this one.
func ProgramEnv(base, pass []string, quadit string, vars *RunVars) []string {
	env := make([]string, 0, len(base)+5)
	pathSet := false
	for _, kv := range base {
		name, value, _ := strings.Cut(kv, "=")
		upper := system.EnvName(name)
		switch {
		case !envKept(upper, pass):
			continue
		case upper == "PATH" && quadit != "" && !pathSet:
			pathSet = true
			kv = name + "=" + filepath.Dir(quadit) + string(os.PathListSeparator) + value
		}
		env = append(env, kv)
	}
	if !pathSet && quadit != "" {
		env = append(env, "PATH="+filepath.Dir(quadit))
	}
	if vars != nil {
		env = append(env, "QUADIT_URL="+vars.URL, "QUADIT_WORKSPACE="+vars.Workspace, "QUADIT_TOKEN="+vars.Token, "QUADIT_RUN="+vars.Run, "QUADIT_RUNNER_DIR="+vars.Dir)
	}
	return env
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
