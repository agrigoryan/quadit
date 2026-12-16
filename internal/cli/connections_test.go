package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/testdb"
)

// chatWorkspace is one workspace of the two-workspace test: a real server
// with SVA-12 assigned to @claude, the owner's token, the agent's, and the
// folder whose chat works in it.
type chatWorkspace struct {
	q            *realQuadit
	owner, agent string
	id, slug     string
	folder       string
}

// newChatWorkspace starts a server whose workspace is name (slug slug),
// with projects SVA's first twelve tasks, the last assigned to @claude.
func newChatWorkspace(t *testing.T, name, slug, folder string) *chatWorkspace {
	t.Helper()
	q := startRealQuaditOf(t, testdb.SQLite(t), name, slug)
	w := &chatWorkspace{q: q, owner: q.token(q.owner, "me"), slug: slug, folder: folder}
	q.change(w.owner, "project.create", map[string]any{"key": "SVA", "name": "Samurai vs Aliens"})
	q.change(w.owner, "agent.create", map[string]any{"program": "claude", "name": "claude", "handle": "claude"})
	w.agent = q.token(q.owner, "@claude")
	for n := 1; n <= 12; n++ {
		args := map[string]any{"project": "SVA", "title": fmt.Sprintf("Task %d", n)}
		if n == 12 {
			args["assignee"] = "@claude"
		}
		q.change(w.owner, "task.create", args)
	}
	var me struct{ Workspace workspaceRef }
	q.call(nil, w.agent, "GET", q.w+"/me", nil, 200, &me)
	w.id = me.Workspace.ID
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	return w
}

// task is SVA-12 as JSON, comments and all.
func (w *chatWorkspace) task() string {
	var raw json.RawMessage
	w.q.call(nil, w.owner, "GET", w.q.w+"/tasks/SVA-12", nil, 200, &raw)
	return string(raw)
}

// quaditIn runs the quadit command (this test binary, playing it) in
// folder, as a chat's shell would: logins from config alone, none of the
// test's own QUADIT_ variables.
func quaditIn(t *testing.T, config, folder, stdin string, args ...string) (int, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, append([]string{testCommandMark}, args...)...)
	cmd.Dir = folder
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), "QUADIT_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "QUADIT_CONFIG="+config, "GORACE=atexit_sleep_ms=0")
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	code := 0
	if err != nil {
		code = cmd.ProcessState.ExitCode()
	}
	return code, out.String()
}

// TestOneToolWorksInTwoWorkspacesByItsFolders is the case the design is
// for: one tool, Claude Code, connected to two workspaces on two servers,
// both of which have SVA-12, with a folder tied to each. A command in a
// folder acts in its folder's workspace alone; in a folder tied to none
// it acts nowhere. Taking one workspace away leaves the other working,
// and a command in the folder of the one taken away stops instead of
// acting elsewhere.
func TestOneToolWorksInTwoWorkspacesByItsFolders(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(root, "quadit", "claude.json")
	games := newChatWorkspace(t, "Games", "games", filepath.Join(root, "devel", "game"))
	acmeW := newChatWorkspace(t, "Acme", "acme", filepath.Join(root, "devel", "site"))
	both := []*chatWorkspace{games, acmeW}

	// A login in each, the second beside the first; tie each folder.
	for _, w := range both {
		if code, said := quaditIn(t, config, root, w.agent, "login", w.q.url, "-"); code != 0 {
			t.Fatalf("login to %s: %s", w.slug, said)
		}
	}
	t.Setenv("QUADIT_CONFIG", config)
	for _, w := range both {
		var out bytes.Buffer
		if code := useWith(context.Background(), folderRules{home: root}, []string{w.slug, "project=SVA", "folder=" + w.folder}, switches{}, &out, &out); code != 0 {
			t.Fatalf("use %s: %s", w.slug, out.String())
		}
	}
	if code, said := quaditIn(t, config, root, "", "comment", "SVA-12", "from nowhere"); code != 2 || !strings.Contains(said, "This folder is tied to no Quadit workspace, and this tool works in 2:") {
		t.Fatalf("a command in an untied folder: %d %s", code, said)
	}

	// Each folder's comment lands on its own workspace's SVA-12.
	for i, w := range both {
		if code, said := quaditIn(t, config, w.folder, "", "comment", "SVA-12", "Said in "+w.slug); code != 0 {
			t.Fatalf("the comment in %s: %s", w.slug, said)
		}
		if task := w.task(); !strings.Contains(task, "Said in "+w.slug) || strings.Contains(task, "Said in "+both[1-i].slug) {
			t.Fatalf("%s's SVA-12 has the comments: %s", w.slug, task)
		}
	}

	// Acme is taken away; the game folder goes on, and the site folder stops.
	if code, said := quaditIn(t, config, root, "", "logout", "--workspace=acme"); code != 0 {
		t.Fatalf("logout: %s", said)
	}
	if code, said := quaditIn(t, config, acmeW.folder, "", "comment", "SVA-12", "After the logout"); code != 2 || !strings.Contains(said, "this folder is tied to Acme, where this tool is not connected") {
		t.Fatalf("a command in Acme's folder after logout: %d %s", code, said)
	}
	if code, said := quaditIn(t, config, games.folder, "", "comment", "SVA-12", "Still here"); code != 0 {
		t.Fatalf("a command in the game folder after Acme was taken away: %s", said)
	}
	if !strings.Contains(games.task(), "Still here") || strings.Contains(acmeW.task(), "After the logout") {
		t.Fatal("after the logout a comment did not land on the game's SVA-12 alone")
	}
}
