package cli

import (
	"bytes"
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestTheListCommandsShowNoChat: a chat is in no list the command line
// prints, by its key or by the words said in it; only the
// feed, the inbox and the decisions may name it, and its own page.
func TestTheListCommandsShowNoChat(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(root, "quadit", "claude.json")
	w := newChatWorkspace(t, "Games", "games", filepath.Join(root, "devel", "game"))
	if code, said := quaditIn(t, config, root, w.owner, "login", w.q.url, "-"); code != 0 {
		t.Fatalf("login: %s", said)
	}
	t.Setenv("QUADIT_CONFIG", config)
	var out bytes.Buffer
	if code := useWith(context.Background(), folderRules{home: root}, []string{w.slug, "project=SVA", "folder=" + w.folder}, switches{}, &out, &out); code != 0 {
		t.Fatalf("use: %s", out.String())
	}
	key := "C-3" // SVA's: C-1 is the person's own, C-2 the first project's
	w.q.change(w.owner, "chat.set_agent", map[string]any{"id": key, "agent": "@claude"})
	w.q.change(w.owner, "message.create", map[string]any{"chat": key, "body": "The zqwords of the plan, about SVA-12"})
	named := regexp.MustCompile(`\b` + regexp.QuoteMeta(key) + `\b|(?i)zqwords`)
	mayName := map[string]bool{"inbox": true, "decisions": true, "events": true}
	for _, args := range [][]string{{"me"}, {"dashboard"}, {"agents"}, {"tasks"}, {"tasks", "--json"}, {"ls", "status=Todo"}, {"layout", "SVA"},
		{"search", "zqwords"}, {"show", "SVA-12"}, {"context", "SVA-12"}, {"decisions"}, {"inbox"}, {"events"}} {
		code, said := quaditIn(t, config, w.folder, "", args...)
		if code != 0 {
			t.Fatalf("quadit %s: %d %s", strings.Join(args, " "), code, said)
		}
		if named.MatchString(said) && !mayName[args[0]] {
			t.Errorf("quadit %s names the chat %s: %s", strings.Join(args, " "), key, named.FindString(said))
		}
	}
	// Its own page says it is a chat, with no status, and whose it is.
	_, said := quaditIn(t, config, w.folder, "", "show", key)
	if !strings.Contains(said, "chat of project SVA") || strings.Contains(said, "status:") {
		t.Fatalf("quadit show %s: %s", key, said)
	}
}
