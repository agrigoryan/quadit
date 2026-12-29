// The environments of what the runner starts (B7): each built by its own
// constructor from its own allowlist of the runner's environment, never as
// the runner's less what is named. Git's (GitEnv) is the least: where
// things are, who runs it, the network. Setup scripts' and the person's
// hooks' (ScriptEnv) add what a person's commands build and run with. A
// program's (agent.ProgramEnv) adds its provider's and sign-in's, and the
// run's own. Nothing else of the runner's environment reaches any of them:
// a token of another service, a key for something the run has no business
// with.

package place

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/runner/system"
)

// gitNames are the variables git gets of the runner's environment, by name
// (as EnvName compares them): who runs it and where things are (git's
// configuration file under XDG_CONFIG_HOME), the keyring a credential
// helper keeps its secrets in (Linux) and the ssh agent a fetch or push
// goes through, what Windows' programs cannot start without, and the
// network: proxies and the certificates trusted.
var gitNames = []string{
	"PATH", "HOME", "USER", "LOGNAME", "TMPDIR", "TMP", "TEMP", "LANG", "XDG_CONFIG_HOME", "XDG_RUNTIME_DIR",
	"DBUS_SESSION_BUS_ADDRESS", "SSH_AUTH_SOCK", "__CF_USER_TEXT_ENCODING",
	"SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "COMSPEC", "PATHEXT", "USERPROFILE", "USERNAME", "USERDOMAIN", "COMPUTERNAME",
	"APPDATA", "LOCALAPPDATA", "PROGRAMDATA", "PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMW6432", "COMMONPROGRAMFILES",
	"COMMONPROGRAMFILES(X86)", "COMMONPROGRAMW6432", "ALLUSERSPROFILE", "PUBLIC", "HOMEDRIVE", "HOMEPATH", "PSMODULEPATH",
	"NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE", "PROCESSOR_IDENTIFIER", "OS", "DRIVERDATA",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "no_proxy", "all_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "CURL_CA_BUNDLE",
}

// gitFamilies are the variables git gets by the start of their name: the
// locale (its messages are pinned to C after) and git's own settings, but
// those that point it elsewhere (GitRepoVar, gitElsewhere).
var gitFamilies = []string{"LC_", "GIT_"}

// scriptNames are the variables setup scripts and the person's hooks get
// beyond git's: the shell, the time zone and language, the rest of where
// things are, the certificates a script's node or python trusts, and the
// toolchains a person's commands build with.
var scriptNames = []string{
	"SHELL", "TZ", "LANGUAGE", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_CONFIG_DIRS", "XDG_DATA_DIRS",
	"NODE_EXTRA_CA_CERTS", "REQUESTS_CA_BUNDLE",
	"GOPATH", "GOROOT", "GOBIN", "GOPROXY", "GOPRIVATE", "GONOPROXY", "GONOSUMDB", "GOFLAGS", "GOTOOLCHAIN", "GOCACHE", "GOMODCACHE", "GOENV",
	"NVM_DIR", "NVM_BIN", "NVM_INC", "NODE_OPTIONS", "BUN_INSTALL", "DENO_INSTALL", "PYENV_ROOT", "VIRTUAL_ENV", "CONDA_PREFIX",
	"CONDA_DEFAULT_ENV", "CONDA_EXE", "RBENV_ROOT", "GEM_PATH", "ASDF_DIR", "ASDF_DATA_DIR", "SDKMAN_DIR", "ANDROID_SDK_ROOT",
	"HOMEBREW_PREFIX", "HOMEBREW_CELLAR", "HOMEBREW_REPOSITORY", "MANPATH", "INFOPATH", "PKG_CONFIG_PATH", "CPATH", "LIBRARY_PATH", "LD_LIBRARY_PATH",
}

// scriptHomes says a variable whose name ends so is a script's: where a
// toolchain lives (JAVA_HOME, CARGO_HOME, PNPM_HOME…).
const scriptHomes = "_HOME"

// envNever are what none of them gets, whatever is named: another Claude
// Code session's (a run is a session of its own, never a child of one),
// any Quadit login's or setting, Electron's, and what points git at
// another repository.
func envNever(name string) bool {
	return name == "CLAUDECODE" || strings.HasPrefix(name, "CLAUDE_CODE_") || strings.HasPrefix(name, "QUADIT_") ||
		strings.HasPrefix(name, "ELECTRON_") || GitRepoVar(name)
}

// providerFamilies are a provider's key and sign-in (§10): a program's
// alone. They never reach git, a setup script or a hook, whatever the
// pass list names.
var providerFamilies = []string{"AGY_", "ANTHROPIC_", "ANTIGRAVITY_", "CLAUDE_", "CODEX_", "GEMINI_", "OPENAI_"}

// cloudFamilies and cloudNames are a cloud's sign-in, Bedrock's and
// Vertex's (§10, Q7): a program gets them only when the pass list names
// them, and git, a setup script or a hook never.
var (
	cloudFamilies = []string{"AWS_", "AZURE_", "GOOGLE_", "VERTEX_REGION_"}
	cloudNames    = []string{"CLOUD_ML_REGION"}
)

// ProviderVar is whether the name (EnvName) is of a provider's families.
func ProviderVar(name string) bool {
	return slices.ContainsFunc(providerFamilies, func(f string) bool { return strings.HasPrefix(name, f) })
}

// CloudVar is whether the name (EnvName) is a cloud's sign-in.
func CloudVar(name string) bool {
	return slices.Contains(cloudNames, name) || slices.ContainsFunc(cloudFamilies, func(f string) bool { return strings.HasPrefix(name, f) })
}

// credential is a provider's or a cloud's: never git's, a script's or a
// hook's.
func credential(name string) bool { return ProviderVar(name) || CloudVar(name) }

// PassNamed is whether pass names the variable name (EnvName): a name, or
// NAME* for those starting so.
func PassNamed(name string, pass []string) bool {
	return slices.ContainsFunc(pass, func(p string) bool { return passes(system.EnvName(p), name) })
}

// gitKept is whether git gets the variable name (EnvName).
func gitKept(name string) bool {
	return !envNever(name) && !credential(name) && (slices.Contains(gitNames, name) || slices.ContainsFunc(gitFamilies, func(f string) bool { return strings.HasPrefix(name, f) }))
}

// ScriptKept is whether setup scripts and the person's hooks get the
// variable name (EnvName): git's, scriptNames, a toolchain's home, or
// named in pass (a name, or NAME* for those starting so).
func ScriptKept(name string, pass []string) bool {
	switch {
	case envNever(name), credential(name): // before any rule or the pass list (§10)
		return false
	case gitKept(name), slices.Contains(scriptNames, name), strings.HasSuffix(name, scriptHomes):
		return true
	}
	return PassNamed(name, pass)
}

// passes is whether the name is the one named, or, named with a * at its
// end, starts with what is before it.
func passes(named, name string) bool {
	if prefix, ok := strings.CutSuffix(named, "*"); ok {
		return prefix != "" && strings.HasPrefix(name, prefix)
	}
	return named == name
}

// GitAllowed is git's environment of base: what gitKept keeps. GitEnv
// pins what the runner's git must do after it.
func GitAllowed(base []string) []string { return KeepEnv(base, gitKept, "") }

// ScriptEnv is the environment of a setup script, and of the person's
// hooks a git of theirs runs: of base, what ScriptKept keeps, and the
// folder of this quadit binary first in PATH. Never an account's secret;
// the caller adds the run's own variables, when there is a run.
func ScriptEnv(base, pass []string, quadit string) []string {
	return KeepEnv(base, func(name string) bool { return ScriptKept(name, pass) }, quadit)
}

// KeepEnv is what of base kept keeps (by EnvName), each as it is, with the
// folder of the quadit binary first in PATH (none: PATH as it is), and a
// PATH of that folder alone when base has none.
func KeepEnv(base []string, kept func(name string) bool, quadit string) []string {
	env := make([]string, 0, len(base)+1)
	pathSet := false
	for _, kv := range base {
		name, value, _ := strings.Cut(kv, "=")
		upper := system.EnvName(name)
		switch {
		case !kept(upper):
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
	return env
}
