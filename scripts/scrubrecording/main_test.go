package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestALineIsScrubbedByWhatItsFieldsHold(t *testing.T) {
	s, err := newScrubber("/work/game")
	if err != nil {
		t.Fatal(err)
	}
	line := `{"type":"assistant","session_id":"01a27d9b-95d0-7363-9089-b2170aa722a4","uuid":"5c0a2f1e-0000-4000-8000-123456789abc",` +
		`"message":{"content":[{"type":"tool_use","id":"toolu_01AbCdEfGhIjKlMnOp","name":"Write","input":{"file_path":"/work/game/notes.txt","content":"Hi Ann, 42"}}]},` +
		`"wire_tool_inputs":{"toolu_01AbCdEfGhIjKlMnOp":{}},"usage":{"input_tokens":1234},"tool_use_result":{"filePath":"/work/game/a.go","stdout":"ok 7"},"rate_limit_info":{"status":"allowed","resetsAt":1790000000},` +
		`"plugins":[{"path":"/opt/p"}],"tools":["Bash"],"tasks":[{"start_time":1797404066549,"created_at":"2026-12-16T10:00:00Z"}]}`
	got, keep, err := s.line([]byte(line))
	if err != nil || !keep {
		t.Fatalf("not kept: %v", err)
	}
	for _, want := range []string{
		`"session_id":"11111111-1111-1111-1111-111111111111"`,
		`"uuid":"00000000-0000-0000-0000-000000000000"`,
		`"id":"toolu_000000000000000001"`,
		`"toolu_000000000000000001":{}`,
		`"file_path":"{folder}/notes.txt"`,
		`"content":"xx xxx, 00"`,
		`"name":"Write"`,
		`"usage":{"input_tokens":1234}`,
		`"tool_use_result":{"filePath":"{folder}/a.go","stdout":"xx 0"}`,
		`"rate_limit_info":{"status":"allowed"}`,
		`"tools":[]`,
		`"start_time":0`,
		`"created_at":"0000-00-00x00:00:00x"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	if strings.Contains(got, "plugins") {
		t.Errorf("the plugins kept: %s", got)
	}
	if _, keep, _ := s.line([]byte(`{"type":"system","subtype":"hook_started","hook_name":"x"}`)); keep {
		t.Error("a hook's line kept")
	}
}

func TestAFixtureThatStillSaysWhoseItWasIsRefused(t *testing.T) {
	for _, text := range []string{"/Users/someone/x", "/home/someone", `C:\\Users\\someone`, "a@b.org", "01a27d9b-95d0-7363-9089-b2170aa722a4",
		"Someones-MacBook-Pro.local", "DESKTOP-4F2K9QA", "at 2026-12-16T10:00:00Z",
		`{"exit":1,"stderr":"auth failed for sk-ant-api03-abcdefghijklmnopqrstuv"}`, `{"stderr":"ghp_\u0061bcdefghijklmnopqrstuvwxyz0123"}`} {
		if Unfit(text) == "" {
			t.Errorf("%q passed", text)
		}
	}
	if bad := Unfit(`{"session":"11111111-1111-1111-1111-111111111111","folder":"{folder}"}`); bad != "" {
		t.Errorf("a scrubbed line refused: %s", bad)
	}
}

// With the recording's times, the header keeps each kept line's: a line
// left out (a hook's) takes its time along. A stream_event's message id
// and a task's id are ids as any other.
func TestAFixtureKeepsItsLinesTimes(t *testing.T) {
	dir := t.TempDir()
	times := filepath.Join(dir, "times.tsv")
	if err := os.WriteFile(times, []byte("ms\ttype\n5\tsystem\n9\tsystem\n12\tstream_event\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := os.CreateTemp(dir, "in")
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close() // before the folder is removed: Windows removes no open file
	_, _ = in.WriteString(`{"type":"system","subtype":"init","session_id":"01a27d9b-95d0-7363-9089-b2170aa722a4"}` + "\n" +
		`{"type":"system","subtype":"hook_started"}` + "\n" +
		`{"type":"stream_event","api_message_id":"msg_01AbCdEfGhIjKlMn","event":{"type":"message_start"}}` + "\n")
	_, _ = in.Seek(0, 0)
	stdin := os.Stdin
	os.Stdin = in
	defer func() { os.Stdin = stdin }()
	out := filepath.Join(dir, "fixture.jsonl")
	if err := run("/work/game", "Claude Code 2.1.348 on 2026-12-16", 0, "", times, "", out); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(out)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], `"ms":[5,12]`) || !strings.Contains(lines[2], `"api_message_id":"msg_0000000000000001"`) {
		t.Fatalf("the fixture:\n%s", raw)
	}
}

// An id given as a number and the same as a text keep matching; a task's
// change of status keeps its words.
func TestIdsMatchAsNumbersAndTexts(t *testing.T) {
	s, err := newScrubber("/work/game")
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := s.line([]byte(`{"type":"user","task_id":12345678,"tool_use_result":{"task":{"id":"3"},"taskId":3,"statusChange":{"from":"pending","to":"completed"}},"agent_id":"12345678","time_origin_ms":1797498244065.18}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"task_id":90000001`, `"agent_id":"90000001"`, `"id":"3"`, `"taskId":3`, `"statusChange":{"from":"pending","to":"completed"}`, `"time_origin_ms":0`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
}

// What was said to a program keeps the id its lines tell again, and its
// place among them; a field's name that holds the person's stays as it is.
func TestWhatWasSaidIsMatchedByTheLines(t *testing.T) {
	dir := t.TempDir()
	says := filepath.Join(dir, "says.json")
	const said = "01a27d9b-95d0-7363-9089-b2170aa722a4"
	if err := os.WriteFile(says, []byte(`[{"after":1,"id":"`+said+`","text":"Ann, stop"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := os.Create(filepath.Join(dir, "in"))
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	_, _ = in.WriteString(`{"id":2,"result":{"config":{"model":"x"},"layers":[]}}` + "\n" +
		`{"method":"item/started","params":{"item":{"type":"userMessage","clientId":"` + said + `"},"emittedAtMs":1797404066549}}` + "\n" +
		`{"type":"user","uuid":"` + said + `"}` + "\n" +
		`{"method":"turn/completed","params":{"turn":{"status":"failed","error":{"message":"no such model","codexErrorInfo":"modelNotFound","additionalDetails":"Ann"}}}}` + "\n" +
		`{"item":{"changes":[{"diff":"@@ -1,2 +1,2 @@\n-one\n+two\n"}]}}` + "\n")
	_, _ = in.Seek(0, 0)
	stdin := os.Stdin
	os.Stdin = in
	defer func() { os.Stdin = stdin }()
	out := filepath.Join(dir, "fixture.jsonl")
	if err := run("/work/game", "Codex 0.177.1 on 2026-12-29", 0, "", "", says, out); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(out)
	for _, want := range []string{
		`"says":[{"after":1,"id":"11111111-1111-1111-1111-111111111111","text":"xxx, xxxx"}]`, `{"id":2,"result":{}}`,
		`"params":{"emittedAtMs":0,"item":{"clientId":"11111111-1111-1111-1111-111111111111"`, `"uuid":"11111111-1111-1111-1111-111111111111"`,
		`"error":{"codexErrorInfo":"modelNotFound","message":"no such model"}`, `"diff":"@@ -1,2 +1,2 @@\n-xxx\n+xxx\n"`,
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("no %s in\n%s", want, raw)
		}
	}
}
