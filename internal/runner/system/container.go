package system

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ContainerSpec describes one hardened OCI/Docker container execution for an
// agent run or worktree setup script.
type ContainerSpec struct {
	Docker       string   // full path to docker/podman-compatible CLI
	HostEnv      []string // host environment for the docker client itself (PATH, HOME, DOCKER_HOST, DOCKER_CONTEXT, ...)
	EnvDir       string   // directory for temporary 0600 --env-file (empty: os.TempDir())
	DirTag       string   // short stable tag identifying this Quadit data dir for startup reaping
	Name         string   // unique container name for clean stop/rm
	Image        string   // OCI image reference
	WorkHost     string   // host directory mounted at /work
	WorkSub      string   // optional clean relative subfolder inside /work
	WorkReadOnly bool     // mount /work read-only (e.g. project chats viewing the main checkout)
	HomeHost     string   // isolated account home mounted at /home/quadit
	ObjectsHost  string   // optional host git objects dir mounted read-only at the same path for --shared clones
	Env          []string // KEY=VALUE pairs written to a 0600 --env-file for the container process
	Program      string   // executable inside container (e.g. "claude", "codex", "/work/.quadit/setup")
	Args         []string // arguments passed to Program
}

// Standard mount paths inside agent containers.
const (
	ContainerWorkDir = "/work"
	ContainerHomeDir = "/home/quadit"
)

// ContainerURL rewrites a loopback Quadit server URL so a process inside a
// container can reach the host server via host.docker.internal. If
// QUADIT_CONTAINER_URL is set in hostEnv, that explicit URL is used instead
// (useful on native Linux where a loopback listener is not reachable via the
// Docker bridge gateway without a container-facing bind address).
func ContainerURL(raw string, hostEnv ...[]string) string {
	for _, env := range hostEnv {
		for _, kv := range env {
			if k, v, ok := strings.Cut(kv, "="); ok && EnvName(k) == "QUADIT_CONTAINER_URL" && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
	}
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
// Docker container. Container environment variables (including API keys and
// run tokens) are written to a mode-0600 temporary --env-file so secrets never
// appear in argv and the host Docker CLI retains its own environment (PATH,
// HOME, DOCKER_HOST, DOCKER_CONTEXT, registry auth). Call the returned cleanup
// function once the command has finished or failed to start.
func ContainerCommand(ctx context.Context, spec ContainerSpec) (*exec.Cmd, func(), error) {
	noop := func() {}
	if spec.Docker == "" {
		return nil, noop, errors.New("docker was not found on PATH on the agents host")
	}
	if spec.Image == "" {
		return nil, noop, errors.New("container image is empty")
	}
	if spec.Name == "" {
		return nil, noop, errors.New("container name is empty")
	}
	if spec.WorkHost == "" || !filepath.IsAbs(spec.WorkHost) {
		return nil, noop, errors.New("container work directory must be an absolute path")
	}
	if spec.HomeHost == "" || !filepath.IsAbs(spec.HomeHost) {
		return nil, noop, errors.New("container account home must be an absolute path")
	}

	// Build the environment forwarded into the container. Host filesystem paths
	// (HOME, XDG_*, CLAUDE_CONFIG_DIR, CODEX_HOME, QUADIT_WORKTREE) are remapped
	// to container paths, and loopback QUADIT_URL is rewritten for container access.
	envMap := map[string]string{}
	var envOrder []string
	put := func(k, v string) {
		if strings.ContainsAny(k, "=\r\n") || strings.ContainsAny(v, "\r\n") {
			return
		}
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
			v = ContainerURL(v, spec.HostEnv)
		case "QUADIT_WORKTREE":
			v = ContainerWorkDir
		}
		put(k, v)
	}
	// Guarantee container HOME is set even if spec.Env omitted it.
	put("HOME", ContainerHomeDir)

	envDir := spec.EnvDir
	if envDir != "" {
		if err := os.MkdirAll(envDir, 0o700); err != nil {
			return nil, noop, fmt.Errorf("container env directory: %w", err)
		}
	}
	envFile, err := os.CreateTemp(envDir, "quadit-container-env-*")
	if err != nil {
		return nil, noop, fmt.Errorf("create container env file: %w", err)
	}
	envPath := envFile.Name()
	cleanup := func() { _ = os.Remove(envPath) }
	if runtime.GOOS != "windows" {
		if err := envFile.Chmod(0o600); err != nil {
			_ = envFile.Close()
			cleanup()
			return nil, noop, fmt.Errorf("chmod container env file: %w", err)
		}
	}
	var buf bytes.Buffer
	for _, k := range envOrder {
		buf.WriteString(k)
		buf.WriteByte('=')
		buf.WriteString(envMap[k])
		buf.WriteByte('\n')
	}
	if _, err := envFile.Write(buf.Bytes()); err != nil {
		_ = envFile.Close()
		cleanup()
		return nil, noop, fmt.Errorf("write container env file: %w", err)
	}
	if err := envFile.Close(); err != nil {
		cleanup()
		return nil, noop, fmt.Errorf("close container env file: %w", err)
	}

	workMount := spec.WorkHost + ":" + ContainerWorkDir
	if spec.WorkReadOnly {
		workMount += ":ro"
	}
	workDir := ContainerWorkPath(spec.WorkSub)
	args := []string{
		"run",
		"--rm",
		"--init",
		"-i",
		"--name", spec.Name,
		"--label", "quadit.managed=true",
	}
	if spec.DirTag != "" {
		args = append(args, "--label", "quadit.dir="+spec.DirTag)
	}
	if runtime.GOOS != "windows" {
		// Match host UID/GID so bind-mounted 0700 account homes and worktrees
		// remain writable on Linux even with --cap-drop=ALL.
		args = append(args, "--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()))
	}
	args = append(args,
		"--cap-drop=ALL",
		"--security-opt=no-new-privileges:true",
		"--pids-limit=512",
		"--add-host=host.docker.internal:host-gateway",
		"-v", workMount,
		"-v", spec.HomeHost+":"+ContainerHomeDir,
		"-w", workDir,
		"--env-file", envPath,
	)
	if spec.ObjectsHost != "" && filepath.IsAbs(spec.ObjectsHost) {
		args = append(args, "-v", spec.ObjectsHost+":"+spec.ObjectsHost+":ro")
	}
	args = append(args, spec.Image, spec.Program)
	args = append(args, spec.Args...)

	cmd, err := ProgramCommand(ctx, spec.Docker, args)
	if err != nil {
		cleanup()
		return nil, noop, err
	}
	if len(spec.HostEnv) > 0 {
		cmd.Env = append([]string(nil), spec.HostEnv...)
	}
	return cmd, cleanup, nil
}

// runDockerBounded runs a short-lived Docker CLI command (stop/inspect/ps)
// with a hard timeout, independent of any canceled request context so cleanup
// and recovery always finish.
func runDockerBounded(dockerExe string, hostEnv []string, within time.Duration, args ...string) ([]byte, error) {
	cmd := exec.Command(dockerExe, args...) //nolint:noctx // bounded by timer; cleanup must outlive canceled request ctx
	if len(hostEnv) > 0 {
		cmd.Env = append([]string(nil), hostEnv...)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	var waitErr error
	done := make(chan struct{})
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()
	timer := time.NewTimer(within)
	defer timer.Stop()
	select {
	case <-done:
		return out.Bytes(), waitErr
	case <-timer.C:
		_ = cmd.Process.Kill()
		<-done
		return out.Bytes(), fmt.Errorf("docker %s timed out after %s", args[0], within)
	}
}

// StopContainer forcefully stops and removes a managed container on the daemon.
// A container that is already gone returns nil.
func StopContainer(dockerExe string, hostEnv []string, name string) error {
	if dockerExe == "" || name == "" {
		return nil
	}
	out, err := runDockerBounded(dockerExe, hostEnv, 10*time.Second, "rm", "-f", name)
	if err != nil {
		lower := strings.ToLower(string(out))
		if strings.Contains(lower, "no such container") || strings.Contains(lower, "not found") {
			return nil
		}
		return fmt.Errorf("docker rm -f %s: %w (%s)", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// ContainerAlive reports whether the named container is still running on the
// daemon. If the container does not exist, it returns (false, nil). If Docker
// cannot be contacted, it returns (false, err) so callers retain/quarantine
// rather than assuming the workload ended.
func ContainerAlive(dockerExe string, hostEnv []string, name string) (bool, error) {
	if name == "" {
		return false, nil
	}
	if dockerExe == "" {
		return false, errors.New("docker CLI is unavailable to verify container termination")
	}
	out, err := runDockerBounded(dockerExe, hostEnv, 5*time.Second, "inspect", "-f", "{{.State.Running}}", name)
	if err != nil {
		lower := strings.ToLower(string(out))
		if strings.Contains(lower, "no such object") || strings.Contains(lower, "no such container") || strings.Contains(lower, "not found") {
			return false, nil
		}
		return false, fmt.Errorf("docker inspect %s: %w (%s)", name, err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)) == "true", nil
}

// ReapContainers forcefully removes any leftover containers labeled for this
// Quadit data directory during startup recovery.
func ReapContainers(dockerExe string, hostEnv []string, dirTag string) error {
	if dockerExe == "" || dirTag == "" {
		return nil
	}
	out, err := runDockerBounded(dockerExe, hostEnv, 10*time.Second, "ps", "-aq", "--filter", "label=quadit.managed=true", "--filter", "label=quadit.dir="+dirTag)
	if err != nil {
		return fmt.Errorf("docker ps for reap: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	var firstErr error
	for id := range strings.FieldsSeq(string(out)) {
		if err := StopContainer(dockerExe, hostEnv, id); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
