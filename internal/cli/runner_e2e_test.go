//go:build unix

package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/testdb"
)

// lockedBuffer is a buffer written by serve while the test reads it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// End to end, with the real server in process: a person's login in a
// fresh settings folder, quadit runner add, then quadit runner serve; the
// computer is listed with its folder and its programs. (The runs
// themselves, end to end, are internal/runner's e2e tests.)
func TestE2EAComputerAddedFromAFreshSettingsFolderIsListedWithItsFoldersAndPrograms(t *testing.T) {
	q := startRealQuaditOf(t, testdb.SQLite(t), "Games", "games")
	token := q.token(q.owner, "me")
	q.change(token, "project.create", map[string]any{"key": "SVA", "name": "Saves"})
	root := t.TempDir()
	home, folder, bin := filepath.Join(root, "home"), filepath.Join(root, "home", "sva"), filepath.Join(root, "bin")
	for _, dir := range []string{folder, bin} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// The programs, as far as they are probed: their version, signed in to
	// a subscription, as each says it.
	programs := map[string]string{}
	for name, said := range map[string][2]string{"claude": {"2.1.331 (Claude Code)", `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty"}`},
		"codex": {"codex-cli 0.170.0", "Logged in using ChatGPT"}} {
		path := filepath.Join(bin, name)
		script := "#!/bin/sh\ncase \"$1 $2\" in\n\"--version \") echo '" + said[0] + "' ;;\n\"auth status\"|\"login status\") echo '" + said[1] + "' ;;\n*) exit 9 ;;\nesac\n"
		if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		programs[name] = path
	}
	savedPrograms, savedRules := programPaths, runnerFolderRules
	programPaths = programs
	runnerFolderRules = func() (folderRules, error) { return folderRules{home: home}, nil } // the test's folders are in the system's temporary folder
	t.Cleanup(func() { programPaths, runnerFolderRules = savedPrograms, savedRules })
	t.Setenv("QUADIT_CONFIG", filepath.Join(root, "settings", "config.json"))

	var out bytes.Buffer
	if code := Run([]string{"login", q.url, token}, &out, &out); code != 0 {
		t.Fatalf("login (%d): %s", code, out.String())
	}
	if code := Run([]string{"runner", "add", "SVA", folder}, &out, &out); code != 0 {
		t.Fatalf("runner add (%d): %s", code, out.String())
	}
	ctx, stop := context.WithCancel(context.Background())
	served, code := make(chan struct{}), 0
	var said lockedBuffer
	go func() {
		defer close(served)
		code = runnerCmd(ctx, []string{"serve", "--name", "Fresh Mac"}, switches{}, nil, &said, &said)
	}()
	t.Cleanup(func() {
		stop()
		<-served
	})

	type listed struct {
		Runners []struct {
			Name    string
			Online  bool
			Folders []struct {
				ProjectKey string `json:"project_key"`
			}
			Programs []struct {
				Program  string
				SignedIn bool `json:"signed_in"`
			}
		}
	}
	var l listed
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		l = listed{}
		q.call(nil, token, "GET", q.w+"/runners", nil, 200, &l)
		if len(l.Runners) == 1 && l.Runners[0].Online && l.Runners[0].Name == "Fresh Mac" && len(l.Runners[0].Programs) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the computer listed: %+v\n%s%s", l, out.String(), said.String())
		}
	}
	r := l.Runners[0]
	if len(r.Folders) != 1 || r.Folders[0].ProjectKey != "SVA" || !r.Programs[0].SignedIn || !r.Programs[1].SignedIn ||
		r.Programs[0].Program == r.Programs[1].Program {
		t.Fatalf("the computer listed: %+v", r)
	}
	out.Reset()
	if code := Run([]string{"runner", "status"}, &out, &out); code != 0 || strings.Count(out.String(), "signed in, with a subscription") != 2 {
		t.Fatalf("status (%d): %s", code, out.String())
	}
	stop()
	if <-served; code != 0 {
		t.Fatalf("serve ended %d: %s", code, said.String())
	}
}

// A computer set up by join, with no login anywhere: quadit runner add
// sets its folder with the computer's own token, and the server lists it.
func TestE2EAddAfterJoinNeedsNoLogin(t *testing.T) {
	q := startRealQuaditOf(t, testdb.SQLite(t), "Games", "games")
	token := q.token(q.owner, "me")
	q.change(token, "project.create", map[string]any{"key": "SVA", "name": "Saves"})
	root := t.TempDir()
	home, folder := filepath.Join(root, "home"), filepath.Join(root, "home", "sva")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	savedPrograms, savedRules := programPaths, runnerFolderRules
	programPaths = map[string]string{"claude": filepath.Join(root, "none"), "codex": filepath.Join(root, "none")}
	runnerFolderRules = func() (folderRules, error) { return folderRules{home: home}, nil } // the test's folders are in the system's temporary folder
	t.Cleanup(func() { programPaths, runnerFolderRules = savedPrograms, savedRules })
	config := filepath.Join(root, "settings", "config.json")
	t.Setenv("QUADIT_CONFIG", config)

	var made struct {
		Runner struct{ ID string }
		Token  string
	}
	q.call(nil, token, "POST", q.w+"/runners", map[string]any{"name": "Desk"}, 201, &made)
	var out bytes.Buffer
	given := strings.NewReader(`{"computer":"` + made.Runner.ID + `","name":"Desk","token":"` + made.Token + `"}`)
	if code := runnerCmd(context.Background(), []string{"join", q.url, "--workspace", "games"}, switches{}, given, &out, &out); code != 0 {
		t.Fatalf("join (%d): %s", code, out.String())
	}
	if code := Run([]string{"runner", "add", "SVA", folder}, &out, &out); code != 0 {
		t.Fatalf("runner add after join (%d): %s", code, out.String())
	}
	if _, err := os.Stat(config); !os.IsNotExist(err) {
		t.Fatalf("a login was written: %v", err)
	}
	var l struct {
		Runners []struct {
			ID      string
			Folders []struct {
				ProjectKey string `json:"project_key"`
				Label      string
			}
		}
	}
	q.call(nil, token, "GET", q.w+"/runners", nil, 200, &l)
	if len(l.Runners) != 1 || l.Runners[0].ID != made.Runner.ID || len(l.Runners[0].Folders) != 1 || l.Runners[0].Folders[0].ProjectKey != "SVA" || l.Runners[0].Folders[0].Label != "~/sva" {
		t.Fatalf("the computer listed: %+v\n%s", l, out.String())
	}
}
