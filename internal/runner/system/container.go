package system

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// ContainerSpec describes one hardened OCI/Docker container execution for an
// agent run or worktree setup script.
type ContainerSpec struct {
	Docker      string   // full path to docker/podman-compatible CLI
	Name        string   // unique container name for clean stop/rm
	Image       string   // OCI image reference
	WorkHost    string   // host directory mounted at /work
	WorkSub     string   // optional clean relative subfolder inside /work
	HomeHost    string   // isolated account home mounted at /home/quadit
	ObjectsHost string   // optional host git objects dir mounted read-only at the same path for --shared clones
	Env         []string // KEY=VALUE environment pairs forwarded via -e KEY (values stay out of argv)
	Program     string   // executable inside container (e.g. "claude", "codex", "/work/.quadit/setup")
	Args        []string // arguments passed to Program
}

const (
	ContainerWorkDir = "/work"
	ContainerHomeDir = "/home/quadit"
)

// ContainerURL rewrites a loopback Quadit server URL so a process inside a
// container can reach the host server via host.docker.internal.
func ContainerURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	host := strings.ToLower(u.Hostname())
	if host == "127.0.0.1" || host == "localhost" || host == "::1" {
		if port := u.Port(); port != "" {
			u.Host = net.JoinHostPort("host.docker.internal", port)
		} else {
			u.Host = "host.docker.internal"
		}
		return u.String()
	}
	return raw
}

// ContainerWorkPath returns the working directory path inside the container
// (/work, or /work/<sub...>).
func ContainerWorkPath(sub string) string {
	sub = strings.Trim(strings.ReplaceAll(strings.TrimSpace(sub), "\\", "/"), "/")
	if sub == "" || sub == "." {
		return ContainerWorkDir
	}
	clean := path.Clean(sub)
	if clean == "." || strings.HasPrefix(clean, "..") || strings.HasPrefix(clean, "/") {
		return ContainerWorkDir
	}
	return ContainerWorkDir + "/" + clean
}

// ContainerCommand builds an exec.Cmd that runs spec.Program inside a hardened
// Docker container. Secret values are passed only through cmd.Env with `-e KEY`
// flags so they never appear in the docker CLI argument list.
func ContainerCommand(ctx context.Context, spec ContainerSpec) (*exec.Cmd, error) {
	if spec.Docker == "" {
		return nil, errors.New("docker was not found on PATH on the agents host")
	}
	if spec.Image == "" {
		return nil, errors.New("container image is empty")
	}
	if spec.Name == "" {
		return nil, errors.New("container name is empty")
	}
	if spec.WorkHost == "" || !filepath.IsAbs(spec.WorkHost) {
		return nil, errors.New("container work directory must be an absolute path")
	}
	if spec.HomeHost == "" || !filepath.IsAbs(spec.HomeHost) {
		return nil, errors.New("container account home must be an absolute path")
	}

	workDir := ContainerWorkPath(spec.WorkSub)
	args := []string{
		"run",
		"--rm",
		"--init",
		"-i",
		"--name", spec.Name,
		"--label", "quadit.managed=true",
		"--cap-drop=ALL",
		"--security-opt=no-new-privileges:true",
		"--pids-limit=512",
		"--add-host=host.docker.internal:host-gateway",
		"-v", spec.WorkHost + ":" + ContainerWorkDir,
		"-v", spec.HomeHost + ":" + ContainerHomeDir,
		"-w", workDir,
	}
	if spec.ObjectsHost != "" && filepath.IsAbs(spec.ObjectsHost) {
		args = append(args, "-v", spec.ObjectsHost+":"+spec.ObjectsHost+":ro")
	}

	// Build the environment forwarded into the container. Host filesystem paths
	// (HOME, XDG_*, CLAUDE_CONFIG_DIR, CODEX_HOME, QUADIT_WORKTREE) are remapped
	// to container paths, and loopback QUADIT_URL is rewritten to host.docker.internal.
	envMap := map[string]string{}
	var envOrder []string
	put := func(k, v string) {
		if _, exists := envMap[k]; !exists {
			envOrder = append(envOrder, k)
		}
		envMap[k] = v
	}
	for _, kv := range spec.Env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			continue
		}
		// Never forward host PATH or host-only checkout paths into the container.
		switch k {
		case "PATH", "QUADIT_MAIN_CHECKOUT", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP", "TMPDIR":
			continue
		case "HOME":
			v = ContainerHomeDir
		case "XDG_CONFIG_HOME":
			v = ContainerHomeDir + "/.config"
		case "XDG_DATA_HOME":
			v = ContainerHomeDir + "/.local/share"
		case "XDG_CACHE_HOME":
			v = ContainerHomeDir + "/.cache"
		case "CLAUDE_CONFIG_DIR":
			v = ContainerHomeDir + "/.claude"
		case "CODEX_HOME":
			v = ContainerHomeDir + "/.codex"
		case "QUADIT_URL":
			v = ContainerURL(v)
		case "QUADIT_WORKTREE":
			v = ContainerWorkDir
		}
		put(k, v)
	}
	// Guarantee container HOME is set even if spec.Env omitted it.
	put("HOME", ContainerHomeDir)

	cmdEnv := make([]string, 0, len(envOrder))
	for _, k := range envOrder {
		args = append(args, "-e", k)
		cmdEnv = append(cmdEnv, k+"="+envMap[k])
	}
	args = append(args, spec.Image, spec.Program)
	args = append(args, spec.Args...)

	cmd, err := ProgramCommand(ctx, spec.Docker, args)
	if err != nil {
		return nil, err
	}
	cmd.Env = cmdEnv
	return cmd, nil
}

// StopContainer forcefully stops and removes a managed container on the daemon
// (best-effort, bounded timeout) so nothing outlives a stopped or killed run.
func StopContainer(dockerExe, name string) {
	if dockerExe == "" || name == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, dockerExe, "rm", "-f", name).Run()
}
