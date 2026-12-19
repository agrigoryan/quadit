// The secret commands: request and run, which use a secret without
// printing it.

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
)

// request has the server make an HTTP request with a secret written into
// it, and prints the answer.
func (r *runner) request(in input) error {
	req := map[string]any{"url": in.pos[1], "method": firstValue(in.f["method"]), "approval": firstValue(in.f["approval"])}
	headers := map[string]string{}
	for _, h := range in.f["header"] {
		k, v, ok := strings.Cut(h, ":")
		if !ok {
			return fmt.Errorf("header=%q: write header=Name:value", h)
		}
		headers[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	req["headers"] = headers
	if b := firstValue(in.f["body"]); b == "-" {
		raw, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		req["body"] = string(raw)
	} else {
		req["body"] = b
	}
	format, accept := "text", "text/plain"
	if r.json {
		format, accept = "json", "application/json"
	}
	out, err := r.send("POST", "/secrets/"+url.PathEscape(in.pos[0])+"/request", url.Values{"format": {format}}, req, accept)
	if err != nil {
		return err
	}
	fmt.Fprint(r.out, string(out))
	return nil
}

// secretEnv asks the server for the secrets a companion may put in a
// command's environment.
func (r *runner) secretEnv(names []string) (map[string]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	out, err := r.send("POST", "/secrets/env", nil, map[string]any{"names": names}, "application/json")
	if err != nil {
		return nil, err
	}
	var res struct {
		Env map[string]string `json:"env"`
	}
	return res.Env, json.Unmarshal(out, &res)
}

// secretCommand makes a command whose environment is base, then whatever
// more adds to it, then the secrets, each under its name; and the masker
// its output goes through. The caller gives the command its input, runs it
// and flushes the masker.
func (r *runner) secretCommand(ctx context.Context, command, base []string, env map[string]string, more ...string) (*exec.Cmd, *masker) {
	out := newMasker(r.out, env)
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	cmd.Env = append(slices.Clip(base), more...)
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stdout, cmd.Stderr = out, out
	return cmd, out
}

// runWithSecrets runs a command with secrets in its environment and blanks
// their values out of what it prints.
func (r *runner) runWithSecrets(in input) error {
	var names, command []string
	args := in.rest
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--secret" && i+1 < len(args):
			names = append(names, args[i+1])
			i++
		case args[i] == "--":
			command = args[i+1:]
			i = len(args)
		default:
			command = args[i:]
			i = len(args)
		}
	}
	if len(command) == 0 || len(names) == 0 {
		return errors.New("usage: quadit run --secret NAME [--secret NAME ...] -- COMMAND [ARG ...]")
	}
	env, err := r.secretEnv(names)
	if err != nil {
		return err
	}
	cmd, out := r.secretCommand(r.ctx, command, childEnv(os.Environ(), r.c, r.c.ws.ID), env)
	cmd.Stdin = os.Stdin
	err = cmd.Run()
	if flushErr := out.Flush(); err == nil {
		err = flushErr
	}
	return err
}

// childEnv is the environment of the command run with secrets: this one's,
// its Quadit login made the command's, whatever the command inherited. A
// login from a file is passed by QUADIT_CONFIG, and QUADIT_URL and
// QUADIT_TOKEN are dropped; one from those two keeps them.
// QUADIT_WORKSPACE names the workspace, by its id (when known): a quadit
// command the command runs works where this one does, in whatever folder
// it runs.
func childEnv(base []string, c *Client, workspace string) []string {
	env := make([]string, 0, len(base)+2)
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		if runtime.GOOS == "windows" {
			name = strings.ToUpper(name) // on Windows Quadit_Url is QUADIT_URL
		}
		switch name {
		case "QUADIT_WORKSPACE":
			continue
		case "QUADIT_CONFIG", "QUADIT_URL", "QUADIT_TOKEN", "QUADIT_RUN_FILE":
			if c.login != "" {
				continue
			}
		}
		env = append(env, kv)
	}
	if c.login != "" {
		env = append(env, "QUADIT_CONFIG="+c.login)
	}
	if workspace != "" {
		env = append(env, "QUADIT_WORKSPACE="+workspace)
	}
	return env
}
