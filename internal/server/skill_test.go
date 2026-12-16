package server_test

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/integrations"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// skillBlock gives the lines of the first code block under a heading of
// the skill, comments left out.
func skillBlock(t *testing.T, heading string) []string {
	t.Helper()
	_, section, ok := strings.Cut(integrations.Skill, "\n"+heading+"\n")
	if !ok {
		t.Fatalf("the skill has no %q", heading)
	}
	_, block, _ := strings.Cut(section, "```bash\n")
	block, _, _ = strings.Cut(block, "```")
	return strings.Split(strings.TrimSpace(block), "\n")
}

// shellWords splits a command line as a shell does with plain quoting:
// words apart at spaces, '…' and "…" kept whole, # outside quotes starting
// a comment.
func shellWords(line string) []string {
	var words []string
	var word strings.Builder
	inWord := false
	var quote rune
	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == '#' && !inWord:
			return words
		case r == ' ':
			if inWord {
				words, inWord = append(words, word.String()), false
				word.Reset()
			}
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	if inWord {
		words = append(words, word.String())
	}
	return words
}

// TestTheSkillsEpicAndProjectExamplesWork: every line of the skill's
// "Epics, projects and emoji" block runs as written, by an agent with the
// admin role, and does what it says.
func TestTheSkillsEpicAndProjectExamplesWork(t *testing.T) {
	// Not in parallel: the command line it runs reads the process's environment (t.Setenv).
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "epic.create", M{"project": "SVA", "name": "Boss fight"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Mia", "handle": "mia"})
		page, _ := s.change(t, s.owner, "", "doc.create", M{"title": "Spec"})["ref"].(string)
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Coder", "handle": "coder", "role": "admin", "scope": M{"needs_approval": []string{}}})
		var made struct{ Token string }
		s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "@coder"}, 201, &made)
		agent := made.Token
		var picture bytes.Buffer
		if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
			t.Fatal(err)
		}
		logo := filepath.Join(t.TempDir(), "logo.png")
		if err := os.WriteFile(logo, picture.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}

		for _, line := range skillBlock(t, "## Epics, projects and emoji") {
			words := shellWords(line)
			if len(words) == 0 || words[0] != "quadit" {
				t.Fatalf("not a quadit command: %s", line)
			}
			for i, word := range words {
				word = strings.ReplaceAll(word, "PAGE_ID", page)
				if word == "logo.png" {
					word = logo
				}
				words[i] = word
			}
			if out, code := s.quadit(t, agent, words[1:]...); code != 0 {
				t.Errorf("%s\n  %d %s", line, code, out)
			}
		}

		var raw struct {
			Epic struct {
				Priority    int
				Color, Icon string
				StartOn     string `json:"start_on"`
				TargetOn    string `json:"target_on"`
			}
		}
		s.call(t, nil, agent, "GET", w+"/epics/Boss%20fight?raw=1", nil, 200, &raw)
		if e := raw.Epic; e.Priority != 2 || e.Color != "#e11d48" || !strings.HasPrefix(e.Icon, "emoji:") || e.StartOn != "2026-12-01" || e.TargetOn != "2026-12-20" {
			t.Errorf("the epic is %+v", e)
		}
		summary := s.call(t, nil, agent, "GET", w+"/epics/Boss%20fight", nil, 200, nil)
		for _, want := range []string{"Beta", "Playable, with sound", "example.com/spec", "Beta moves a week"} {
			if !strings.Contains(summary, want) {
				t.Errorf("the epic has no %q: %s", want, summary)
			}
		}
		// Two projects with an epic of one name: the skill reads each with project=KEY.
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		s.change(t, s.owner, "", "epic.create", M{"project": "OPS", "name": "Boss fight"})
		if out, code := s.quadit(t, agent, "epic", "Boss fight", "project=SVA"); code != 0 || !strings.Contains(out, "project SVA") {
			t.Errorf("quadit epic NAME project=KEY: %d %s", code, out)
		}
		var projects struct{ Projects []struct{ Key, Icon string } }
		s.call(t, nil, agent, "GET", w+"/list/projects", nil, 200, &projects)
		if len(projects.Projects) != 2 || !strings.HasPrefix(projects.Projects[0].Icon, "emoji:") {
			t.Errorf("the projects are %+v", projects.Projects)
		}
	})
}
