// Which login a command works as. A program a run started works with the
// login its environment gives (QUADIT_URL, QUADIT_TOKEN, QUADIT_WORKSPACE).
// Otherwise a person may log in to several workspaces, one login file each
// (connections.go); a command takes the one it is told (--workspace=),
// else the one its folder is tied to, else the only one. Among several it
// never picks one by itself: it refuses, and lists them.

package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/agrigoryan/quadit/internal/id"
)

// namedWorkspace is the workspace a command was told: --workspace=, else
// QUADIT_WORKSPACE, else the workspace inside QUADIT_RUN_FILE (warm runs).
func namedWorkspace(sw switches) string {
	if w := cmp.Or(sw.workspace, os.Getenv("QUADIT_WORKSPACE")); w != "" {
		return w
	}
	if rf, ok := readRunFile(); ok {
		return rf.Workspace
	}
	return ""
}

// chosenLogin is what the choice was made from, for a command that says
// so (quadit me): the tool's connections and the folder's tie, when it
// counted.
type chosenLogin struct {
	conns []connection
	tie   *folderTie
}

// openLogin is the client of the login a command works as, in the
// workspace named (by id, slug or name; "" for none: namedWorkspace).
//
// QUADIT_URL and QUADIT_TOKEN, both set, come first: that is how a run's
// program calls quadit, with its run token. No login file nor the index is
// read or written then. QUADIT_WORKSPACE, the run's workspace id, is taken
// as the login's workspace as it is; another workspace named (by
// --workspace=) is checked against the login's own GET /me, and refused
// when it is not the login's.
//
// Without them, the login files decide:
//
//  1. a workspace named, matched against the tool's connections;
//  2. else the tie of the folder the command runs in (its real path, or
//     the nearest folder above it with one);
//  3. else the tool's only connection, or its one login file when it has
//     none, as before there were connections;
//  4. several connections and nothing else: errSeveral, nothing is sent.
//
// Inside a run (QUADIT_RUN) only the environment counts: without both
// variables the command fails, and no saved login is read.
//
// A login whose workspace the index does not know (the file of a tool
// with no connections) is asked for it with its own GET /me.
func openLogin(ctx context.Context, named string) (*Client, chosenLogin, error) {
	env := envClient()
	if env == nil && insideRun() {
		return nil, chosenLogin{}, errRunLogin()
	}
	if env != nil {
		ws := os.Getenv("QUADIT_WORKSPACE")
		if ws == "" {
			if rf, ok := readRunFile(); ok {
				ws = rf.Workspace
			}
		}
		if err := envWorkspace(ctx, env, named, ws); err != nil {
			return nil, chosenLogin{}, err
		}
		return env, chosenLogin{}, nil
	}
	base, err := configPath()
	if err != nil {
		return nil, chosenLogin{}, err
	}
	dir := filepath.Dir(base)
	idx, err := readIndex(dir)
	if err != nil {
		return nil, chosenLogin{}, err
	}
	chosen := chosenLogin{conns: idx.of(idx.toolOf(base))}
	if named == "" && len(idx.Folders) > 0 {
		here, err := os.Getwd()
		if err == nil {
			here, err = realFolder(here)
		}
		if err != nil {
			return nil, chosen, fmt.Errorf("cannot tell which folder this command runs in (%w), and folders are tied to Quadit workspaces: nothing was sent", err)
		}
		if tie, ok := idx.tieAt(here); ok {
			chosen.tie = &tie
		}
	}

	// What the command wants, if anything, and how to say it.
	var wanted func(workspaceRef) bool
	var wantedName string
	switch {
	case named != "":
		wanted, wantedName = func(w workspaceRef) bool { return w.named(named) }, named
	case chosen.tie != nil:
		tied := chosen.tie.WorkspaceID
		wanted, wantedName = func(w workspaceRef) bool { return w.ID == tied }, idx.workspaceName(tied)
	}
	if wanted == nil {
		switch {
		case len(chosen.conns) > 1:
			return nil, chosen, errSeveral{conns: chosen.conns, byFolder: true}
		case len(chosen.conns) == 1:
			c, err := connectionClient(chosen.conns[0])
			return c, chosen, err
		}
		c, err := fileClient(base)
		return c, chosen, err
	}

	var matches []connection
	for _, c := range chosen.conns {
		if wanted(c.ref()) {
			matches = append(matches, c)
		}
	}
	switch {
	case len(matches) > 1:
		return nil, chosen, fmt.Errorf("%q names %d workspaces this tool works in; name one by its id:\n%s", named, len(matches), connectionLines(matches, true))
	case len(matches) == 1:
		c, err := connectionClient(matches[0])
		return c, chosen, err
	}

	// None of the tool's connections. The one file of a tool that has no
	// connections may still be in it.
	if len(chosen.conns) > 0 {
		return nil, chosen, notConnectedThere(wantedName, named == "", chosen.conns)
	}
	c, err := fileClient(base)
	if err != nil {
		return nil, chosen, err
	}
	w, err := c.workspace(ctx)
	if err == nil && w.ID == "" {
		err = errNoWorkspaceID
	}
	if err != nil {
		return nil, chosen, fmt.Errorf("cannot check which workspace this login is in: %w", err)
	}
	switch {
	case wanted(w):
		return c, chosen, nil
	case named == "":
		return nil, chosen, fmt.Errorf("this folder is tied to %s, and this tool works in %s only: log in to %s (quadit login URL TOKEN), or, when the person names %s for this command, add --workspace=%s",
			wantedName, w.Name, wantedName, w.Name, w.Slug)
	}
	return nil, chosen, fmt.Errorf("this tool works in %s only, not in %q", w.Name, named)
}

// envWorkspace settles the workspace of the environment's login: the one
// QUADIT_WORKSPACE says by its id, unless the command names another, which
// the login's GET /me must then be in.
func envWorkspace(ctx context.Context, env *Client, named, fromEnv string) error {
	if named == "" || named == fromEnv {
		if id.Valid(fromEnv) {
			env.ws.ID = fromEnv
		}
		return nil
	}
	w, err := env.workspace(ctx)
	if err == nil && w.ID == "" {
		err = errNoWorkspaceID
	}
	if err != nil {
		return fmt.Errorf("cannot check which workspace the login of QUADIT_URL and QUADIT_TOKEN is in: %w", err)
	}
	if !w.named(named) {
		return fmt.Errorf("QUADIT_URL and QUADIT_TOKEN are set for a login in %s, not in %s: unset them here", w.Name, named)
	}
	return nil
}

// errSeveral refuses a command that names no workspace, in a folder tied
// to none, from a tool connected to several: which one would be a guess.
// Its words list them and how to say which.
type errSeveral struct {
	conns    []connection
	byFolder bool // whether a folder's tie would have settled it
}

func (e errSeveral) Error() string {
	head := fmt.Sprintf("This tool works in %d Quadit workspaces:", len(e.conns))
	if e.byFolder {
		head = fmt.Sprintf("This folder is tied to no Quadit workspace, and this tool works in %d:", len(e.conns))
	}
	which := connectionRef(e.conns[0], e.conns)
	tail := "Say which: --workspace=" + which
	if e.byFolder {
		tail += ", or tie this folder: quadit use " + which + " [project=KEY]"
	}
	return head + "\n" + connectionLines(e.conns, false) + "\n" + tail
}

// notConnectedThere refuses a command whose workspace (named, or the
// folder's when tied) is none of the tool's connections.
func notConnectedThere(workspace string, tied bool, conns []connection) error {
	if tied {
		return fmt.Errorf("this folder is tied to %s, where this tool is not connected: log in there (quadit login URL TOKEN), or, when the person names another workspace for this command, add --workspace=NAME. It works in:\n%s",
			workspace, connectionLines(conns, false))
	}
	return fmt.Errorf("this tool is not connected to a workspace named %q; it works in:\n%s", workspace, connectionLines(conns, false))
}

// connectionLines are connections one a line: what names it for
// --workspace=, its agent, its workspace and its server.
func connectionLines(conns []connection, byID bool) string {
	refs := make([]string, len(conns))
	width := 0
	for i, c := range conns {
		refs[i] = connectionRef(c, conns)
		if byID {
			refs[i] = c.WorkspaceID
		}
		width = max(width, len(refs[i]))
	}
	lines := make([]string, len(conns))
	for i, c := range conns {
		lines[i] = fmt.Sprintf("  %-*s  %s in %s (%s)", width, refs[i], c.Agent, c.WorkspaceName, serverHost(c.Server))
	}
	return strings.Join(lines, "\n")
}

// connectionRef is what names a connection's workspace among conns: its
// slug, or its id when another of them has the same slug.
func connectionRef(c connection, conns []connection) string {
	for _, o := range conns {
		if o.WorkspaceID != c.WorkspaceID && strings.EqualFold(o.Workspace, c.Workspace) {
			return c.WorkspaceID
		}
	}
	return c.Workspace
}

// serverHost is a server's address as a person reads it: its host and
// port, without the scheme.
func serverHost(server string) string {
	if u, err := url.Parse(server); err == nil && u.Host != "" {
		return u.Host
	}
	return server
}

// runFileCreds is the JSON payload written by the runner to QUADIT_RUN_FILE
// for the active turn of a warm session (and wiped while idle).
type runFileCreds struct {
	URL       string `json:"url"`
	Token     string `json:"token"`
	Run       string `json:"run"`
	Workspace string `json:"workspace"`
}

func readRunFile() (runFileCreds, bool) {
	path := os.Getenv("QUADIT_RUN_FILE")
	if path == "" {
		return runFileCreds{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return runFileCreds{}, false
	}
	var rf runFileCreds
	if json.Unmarshal(raw, &rf) != nil {
		return runFileCreds{}, false
	}
	return rf, true
}

// envClient is the client of QUADIT_RUN_FILE (for warm sessions) or
// QUADIT_URL and QUADIT_TOKEN when both are set, else nil: the two are never
// mixed with a saved login file. When QUADIT_RUN_FILE is set, it is
// authoritative and fails closed (nil) if missing, empty, or lacking a token.
func envClient() *Client {
	if os.Getenv("QUADIT_RUN_FILE") != "" {
		rf, ok := readRunFile()
		u := cmp.Or(rf.URL, os.Getenv("QUADIT_URL"))
		if !ok || u == "" || rf.Token == "" {
			return nil
		}
		return &Client{URL: strings.TrimRight(u, "/"), Token: rf.Token, HTTP: newAPIClient()}
	}
	u, token := os.Getenv("QUADIT_URL"), os.Getenv("QUADIT_TOKEN")
	if u == "" || token == "" {
		return nil
	}
	return &Client{URL: strings.TrimRight(u, "/"), Token: token, HTTP: newAPIClient()}
}

// errRunLogin is a command inside a run without the run's login in its
// environment.
func errRunLogin() error {
	if os.Getenv("QUADIT_RUN_FILE") != "" {
		return errors.New("inside a warm run (QUADIT_RUN_FILE) quadit takes its login from the active run file only, and no active run token is present: no saved login is read, nothing was sent")
	}
	var missing []string
	for _, v := range []string{"QUADIT_URL", "QUADIT_TOKEN"} {
		if os.Getenv(v) == "" {
			missing = append(missing, v)
		}
	}
	return fmt.Errorf("inside a run (QUADIT_RUN) quadit takes its login from QUADIT_URL and QUADIT_TOKEN only, and %s is not set: no saved login is read, nothing was sent", strings.Join(missing, " and "))
}

// errNotConnected is a command with no login at all.
var errNotConnected = errors.New("not connected: set QUADIT_URL and QUADIT_TOKEN, or run: quadit login <url> <token>")

// fileClient is the client of the login file at path. No file is not
// being connected.
func fileClient(path string) (*Client, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errNotConnected
	}
	if err != nil {
		return nil, err
	}
	sc, err := readLogin(raw, path)
	if err != nil {
		return nil, err
	}
	return &Client{URL: strings.TrimRight(sc.URL, "/"), Token: sc.Token, HTTP: newAPIClient(), login: path}, nil
}

// connectionClient is the client of a connection's login file, its
// workspace known from the index.
func connectionClient(conn connection) (*Client, error) {
	c, err := fileClient(conn.Login)
	if errors.Is(err, errNotConnected) {
		return nil, fmt.Errorf("the login file of %s is gone (%s): log in there again, or run: quadit logout --workspace=%s", conn.WorkspaceName, conn.Login, conn.WorkspaceID)
	}
	if err != nil {
		return nil, err
	}
	c.ws = conn.ref()
	return c, nil
}

// whoAmI is what GET /me says of a login: who, in which workspace, and
// the projects it may work in.
type whoAmI struct {
	Handle    string       `json:"handle"`
	Kind      string       `json:"kind"`
	UserID    string       `json:"user_id"`
	ReadOnly  bool         `json:"read_only"`
	Seq       int64        `json:"seq"`
	Workspace workspaceRef `json:"workspace"`
	Projects  []string     `json:"projects"`
}

// errNoWorkspaceID refuses what needs to know a login's workspace when its
// server does not say (one older than 0.7 names no workspace id in GET
// /me). A tool with one login needs none of it.
var errNoWorkspaceID = errors.New("the server does not say which workspace this login is in: it is older than this quadit, update it")

// me asks the login who it is. A workspace id not of its form is taken as
// none (an older server's). When the index named the login's workspace and
// the server names another, the login file holds another login than the
// index says, and it is refused.
func (c *Client) me(ctx context.Context) (whoAmI, error) {
	raw, err := c.JSON(ctx, "/me", url.Values{})
	if err != nil {
		return whoAmI{}, err
	}
	var me whoAmI
	if err := json.Unmarshal(raw, &me); err != nil {
		return whoAmI{}, err
	}
	if !id.Valid(me.Workspace.ID) {
		me.Workspace.ID = ""
	}
	switch {
	case c.ws.ID != "" && me.Workspace.ID != "" && me.Workspace.ID != c.ws.ID:
		return whoAmI{}, fmt.Errorf("%s holds a login in %s, not in %s as this tool's connections say: log in to %s again", c.login, me.Workspace.Name, c.ws.Name, c.ws.Name)
	case me.Workspace.ID != "":
		c.ws = me.Workspace
	}
	return me, nil
}

// workspace is the workspace the client's login is in: as the index has
// it, else as its GET /me says, asked once. Its ID is "" when the server
// does not say.
func (c *Client) workspace(ctx context.Context) (workspaceRef, error) {
	if c.ws.ID != "" {
		return c.ws, nil
	}
	me, err := c.me(ctx)
	if err != nil {
		return workspaceRef{}, err
	}
	return me.Workspace, nil
}
