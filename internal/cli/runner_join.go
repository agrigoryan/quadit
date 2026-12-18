// quadit runner join: this computer set up as a computer the server
// already made for it (the desktop app makes it with the person's
// sign-in in the page), from its id, name and token. No person's sign-in
// is needed here.

package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/agrigoryan/quadit/internal/auth"
	agentrunner "github.com/agrigoryan/quadit/internal/runner"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// joining is what join reads on standard input: one JSON object. The
// token never comes as an argument, which other processes may read.
type joining struct {
	Computer string `json:"computer"`
	Name     string `json:"name"`
	Token    string `json:"token"`
}

// maxJoining is the most of standard input join reads.
const maxJoining = 64 << 10

// joinArgs reads join's arguments: SERVER and --workspace SLUG, in any
// order; the slug may come as the --workspace=SLUG switch too.
func joinArgs(args []string, sw switches) (server, slug string, ok bool) {
	slug = sw.workspace
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--workspace" && i+1 < len(args) && slug == "":
			slug = args[i+1]
			i++
		case !strings.HasPrefix(args[i], "-") && server == "":
			server = args[i]
		default:
			return "", "", false
		}
	}
	// "-" is the token's own workspace elsewhere; join names the one it
	// means, which the server holds the token to.
	return server, slug, server != "" && slug != "" && slug != "-" && !strings.HasPrefix(slug, "-")
}

// readJoining reads the one JSON object of standard input, and refuses
// anything else: no field left out, none unknown, nothing after it.
func readJoining(in io.Reader) (joining, error) {
	var j joining
	if in == nil {
		return j, errors.New("quadit runner join reads the computer on standard input: {\"computer\": ID, \"name\": NAME, \"token\": TOKEN}")
	}
	// One byte more than the most read: what is longer is refused, never
	// cut where the limit falls.
	raw, err := io.ReadAll(io.LimitReader(in, maxJoining+1))
	if err == nil && len(raw) > maxJoining {
		return j, fmt.Errorf("standard input is longer than %d bytes: not the computer as one JSON object", maxJoining)
	}
	if err != nil {
		return j, fmt.Errorf("standard input cannot be read: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	err = dec.Decode(&j)
	if err == nil && dec.Decode(&struct{}{}) != io.EOF {
		err = errors.New("more than one JSON object")
	}
	switch {
	case err != nil:
		// The decoder's words name a field or a character, never a value.
		return j, fmt.Errorf("standard input is not the computer as one JSON object {\"computer\", \"name\", \"token\"}: %w", err)
	case j.Computer == "" || strings.TrimSpace(j.Name) == "" || j.Token == "":
		return j, errors.New(`standard input must give the computer's "computer" (its id), "name" and "token"`)
	case !auth.IsAPIToken(j.Token):
		return j, errors.New("the token on standard input is not a Quadit token")
	case auth.BlankTokens(j.Name) != j.Name || auth.BlankTokens(j.Computer) != j.Computer:
		// A token given in the wrong field would be shown to the
		// workspace as the computer's name.
		return j, errors.New(`the computer's "name" or "computer" on standard input holds a token: nothing was sent`)
	}
	j.Name = strings.TrimSpace(j.Name)
	return j, nil
}

// serverURL is the server's address as a setup keeps it: http or https
// (plain http as quadit login takes it, which checks no more), a real
// host and nothing else: no user, no path, no query (an empty one among
// them), no fragment.
func serverURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") {
		return "", fmt.Errorf("%s is not a server's address: give it as https://quadit.example", raw)
	}
	// One spelling for one server, as sameServer tells them: its host in
	// small letters, its port only when not the scheme's own.
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port := u.Port(); port != "" && port != effectivePort(&url.URL{Scheme: u.Scheme}) {
		host += ":" + port
	}
	return u.Scheme + "://" + host, nil
}

// sameServerURL says whether two addresses are of one server.
func sameServerURL(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	return errA == nil && errB == nil && sameServer(ua, ub)
}

// join sets this computer up as the computer given on standard input:
// registered with its token first, in the workspace named, so a token
// the server refuses, or one of another workspace, leaves nothing here;
// then its setup written. A setup of another server, workspace or
// computer is never replaced; the same computer again is set up again
// (its token renewed), its folders kept.
func (rc *runnerCommand) join(server, slug string) error {
	given, err := readJoining(rc.in)
	if err != nil {
		return err
	}
	base, err := serverURL(server)
	if err != nil {
		return err
	}
	held, err := agentrunner.HoldSetup(rc.dir)
	if err != nil {
		return err
	}
	defer held.Close()
	// Not under a runner serving this computer: it holds the setup, its
	// token and its machine, which join would change under it.
	serving, err := agentrunner.HoldServe(rc.dir)
	if err != nil {
		return err
	}
	defer serving.Close()
	s, err := rc.setup()
	same := err == nil
	switch {
	case same && (!sameServerURL(s.Server, base) || s.Workspace.Slug != slug || s.Computer != given.Computer):
		return fmt.Errorf("this computer is set up already as %s in %s on %s: nothing was changed; to set it up again, quadit runner forget first",
			s.Name, s.Workspace.Name, serverHost(s.Server))
	case err != nil && !errors.Is(err, errNotSetUp):
		return err
	}
	machine := s.MachineID
	if !same {
		// Written down before it is sent: a join whose answer is lost
		// joins again as the same machine.
		if machine, err = agentrunner.JoiningMachine(rc.dir, base, slug, given.Computer); err != nil {
			return err
		}
	}
	srv := wire.NewHTTPServerIn(base, slug, given.Token, &http.Client{CheckRedirect: onlyToTheSameServer})
	reg := wire.Registration{MachineID: machine, Computer: given.Computer, Name: given.Name, Version: Version, Programs: agentrunner.FindPrograms(rc.ctx, agentrunner.Config{Quadit: executable(), Programs: programPaths, PassEnv: passEnv()})}
	computer, err := srv.Register(rc.ctx, reg)
	var refused *wire.RefusedError
	switch {
	case err != nil && (errors.As(err, &refused) || errors.Is(err, wire.ErrNotYours)):
		// The server's words, a token it may have echoed blanked.
		return fmt.Errorf("%s did not take this computer in %s (%s): nothing was saved", serverHost(base), slug, auth.BlankTokens(err.Error()))
	case err != nil:
		// No answer read: the server may have taken it. The machine id is
		// kept, so the same join again finishes it.
		return fmt.Errorf("no answer from %s could be read (%s): it may have taken this computer, and nothing was saved here; the same join again finishes it",
			serverHost(base), auth.BlankTokens(err.Error()))
	case computer.ID != given.Computer:
		// The server refuses that before any write (the registration
		// names the computer): this is it, said again here.
		return fmt.Errorf("the token is of another computer than %s: nothing was saved; make the computer again", given.Computer)
	case computer.Workspace.Slug != slug:
		// The server refuses a token of another workspace under slug: this
		// is that, said again here.
		return fmt.Errorf("the computer is in %s, not %s: nothing was saved", auth.BlankTokens(computer.Workspace.Slug), slug)
	case same && computer.Workspace.ID != s.Workspace.ID:
		// A workspace made again under the same slug is another one.
		return fmt.Errorf("%s is another workspace than the one this computer was set up in: nothing was saved; quadit runner forget first", slug)
	}
	if !same {
		s = agentrunner.Setup{}
	}
	s.Server, s.Workspace, s.Computer, s.Name, s.MachineID, s.Token = base, computer.Workspace, computer.ID, computer.Name, machine, given.Token
	if err := agentrunner.WriteSetup(rc.dir, s); err != nil {
		return fmt.Errorf("this computer was registered in %s, but its setup could not be written (%w): remove the computer there, then make it again", s.Workspace.Name, err)
	}
	if err := agentrunner.JoinDone(rc.dir); err != nil {
		fmt.Fprintf(rc.out, "the machine id this join wrote down could not be removed (%v): it is harmless\n", err)
	}
	fmt.Fprintf(rc.out, "this computer is now %s in %s\n%s\n", auth.BlankTokens(s.Name), auth.BlankTokens(s.Workspace.Name), runnerLimits)
	return nil
}
