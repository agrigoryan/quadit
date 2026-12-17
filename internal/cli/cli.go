// Package cli is the command-line tool: one binary for people and agents.
// Its output is short on purpose; --json gives the full data.
//
// How the package is laid out:
//
//	cli.go        Run, and how a command reads and writes through the API
//	commands.go   the table of commands: each name, what it needs, what runs
//	args.go       switches, field=value arguments and their values
//	help.go       the help texts
//	client.go     the API client: requests, changes, uploads
//	login.go      saving the server's address and a token; logout; use
//	connections.go, login_choice.go   the workspaces a tool works in, the
//	              folders tied to one, and which a command works as
//	cmd_*.go      what the commands do, by the groups the help gives them:
//	              read (orient, find), follow, task, comments, decision,
//	              files, do, docs, secrets
//	folders.go    the rules a folder tied to a workspace passes
//	files_*.go    what the command needs of each system's file system
//	link.go, render.go, import.go   the larger commands, one each
//	masker.go     blanking secrets out of what a command prints
//	runner.go     quadit runner: this computer set up to run agents, and serving it
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/plainjson"
)

// personsOwn are the commands that change the person's own logins or
// this computer's setup: never run inside a run (QUADIT_RUN), before any
// file is read or written.
var personsOwn = []string{"login", "logout", "use", "runner"}

// insideRun reports whether this quadit works for a run (core.InsideRun).
func insideRun() bool { return core.InsideRun() }

// Run runs a client command and returns the process exit code. It is the
// client's main: the context its requests run under starts here.
func Run(args []string, stdout, stderr io.Writer) int {
	ctx := context.Background()
	sw, rest := takeSwitches(args)
	if len(rest) == 0 || rest[0] == "help" || rest[0] == "-h" || rest[0] == "--help" {
		fmt.Fprint(stdout, helpFor(rest))
		return 0
	}
	cmd, rest := rest[0], rest[1:]
	if cmd == "runner" && len(rest) > 0 && rest[0] == "merge" {
		// The one runner command made for inside a run: a chat's (C8c).
		return runnerMerge(ctx, rest[1:], stdout, stderr)
	}
	if (slices.Contains(personsOwn, cmd) || cmd == "skill" && len(rest) > 0) && insideRun() {
		fmt.Fprintln(stderr, core.NotInRun(cmd))
		return 2
	}
	switch cmd {
	case "login":
		return login(ctx, rest, os.Stdin, stdout, stderr)
	case "logout":
		return logout(ctx, rest, namedWorkspace(sw), sw.dry, stdout, stderr)
	case "use":
		return use(ctx, rest, sw, stdout, stderr)
	case "skill":
		return skill(rest, stdout, stderr)
	case "runner":
		return runnerCmd(ctx, rest, sw, os.Stdin, stdout, stderr)
	}
	c, chosen, err := openLogin(ctx, namedWorkspace(sw))
	if err != nil {
		var several errSeveral
		if errors.As(err, &several) && (cmd == "me" || cmd == "whoami") {
			fmt.Fprintln(stdout, several.Error()) // asked who it is, a tool of several workspaces lists them
			return 0
		}
		fmt.Fprintln(stderr, err)
		return 2
	}
	c.ChangeID, c.For = sw.changeID, sw.actFor
	r := &runner{ctx: ctx, c: c, chosen: chosen, out: stdout, json: sw.json, dry: sw.dry}
	if err := r.run(cmd, rest); err != nil {
		fmt.Fprintln(stderr, err)
		var ae *APIError
		if errors.As(err, &ae) && ae.Status == 429 {
			return 75 // try again later
		}
		return 1
	}
	return 0
}

// runner is one run of a command: the server it talks to, where it prints,
// and the switches it was given. Being one run, it holds the run's context.
type runner struct {
	ctx context.Context
	c   *Client
	// chosen is how the login was chosen, for the command that says so.
	chosen chosenLogin
	out    io.Writer
	json   bool
	dry    bool
}

// run finds a command by its name and runs it on what was typed after it.
func (r *runner) run(name string, rest []string) error {
	cmd, ok := findCommand(name)
	if !ok {
		return fmt.Errorf("unknown command %q; run: quadit help", name)
	}
	if r.dry && cmd.noDryRun {
		return fmt.Errorf("quadit %s has no dry run: it cannot check without doing", name)
	}
	in := readInput(name, rest)
	if len(in.pos) < cmd.args {
		return errors.New("usage: quadit " + cmd.usage)
	}
	return cmd.run(r, in)
}

// printRead prints a read in text form, or as JSON when asked.
func (r *runner) printRead(path string, q url.Values) error {
	if r.json {
		raw, err := r.c.JSON(r.ctx, path, q)
		if err != nil {
			return err
		}
		var buf bytes.Buffer
		if json.Indent(&buf, raw, "", "  ") == nil {
			raw = buf.Bytes()
		}
		fmt.Fprintln(r.out, strings.TrimSpace(string(raw)))
		return nil
	}
	text, err := r.c.Text(r.ctx, path, q)
	fmt.Fprint(r.out, text)
	return err
}

// change applies a change and prints one line about it.
func (r *runner) change(typ string, args map[string]any, approval string) error {
	_, err := r.changed(typ, args, approval)
	return err
}

// changed is change, giving back the server's answer for a command that
// says more about it.
func (r *runner) changed(typ string, args map[string]any, approval string) (*Result, error) {
	res, err := r.c.Change(r.ctx, typ, args, ChangeOptions{Approval: approval, DryRun: r.dry})
	if err != nil {
		return nil, err
	}
	if r.json {
		raw := plainjson.Marshal(res)
		fmt.Fprintln(r.out, string(raw))
		return res, nil
	}
	line := "ok " + typ
	if r.dry {
		line = "would be accepted: " + typ
	}
	if res.Key != "" {
		line += " " + res.Key
	}
	if res.Ref != "" && res.Ref != res.Key {
		line += " id=" + res.Ref
	}
	fmt.Fprintf(r.out, "%s seq=%d\n", line, res.Seq)
	for _, warning := range res.Warnings {
		fmt.Fprintf(r.out, "warning: %s\n", warning)
	}
	return res, nil
}

// send sends a JSON body to a path that is not a change (a cursor, a note
// to memory, a request with a secret) and returns the answer. In a dry run
// it asks the server for one (dry_run=1): every path it is used for either
// honors that, or belongs to a command that refuses --dry-run (see
// command.noDryRun).
func (r *runner) send(method, path string, q url.Values, body any, accept string) ([]byte, error) {
	if r.dry {
		q = maps.Clone(q)
		if q == nil {
			q = url.Values{}
		}
		q.Set("dry_run", "1")
	}
	raw := plainjson.Marshal(body)
	return r.c.workspaceRequest(r.ctx, apiRequest{method: method, path: path, query: q, body: bytes.NewReader(raw), contentType: "application/json", accept: accept})
}
