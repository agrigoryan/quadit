// The stand-in's half of each program's protocol: what it is given on its
// standard input, and the answers a program gives by itself.

package fakeagent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"time"
)

// newThread is the thread a fresh Codex session says it is.
const newThread = "5f0c6a2e-1b7d-4c3e-9a8f-2d4b6e8c0a11"

// hearing is the longest a step waits for what its program is to be given.
const hearing = time.Minute

// talk is the program as it is spoken to. A goroutine of its own reads the
// input and answers what the protocol asks, as the script plays.
type talk struct {
	which string
	// heard are the texts given, in order: the prompt, then each message;
	// closed once the input is.
	heard chan given
	// session is Claude Code's as its arguments name it; another's is said
	// in the talk, before the prompt.
	session string
	turns   int // Codex's turns begun
	// asked is the id of the last prompt Antigravity was asked for.
	asked atomic.Value
}

// given is a text the program was given, under the id it came with; Turn is
// Codex's turn that has it.
type given struct{ id, text, turn string }

// listen starts to read in.
func listen(which string, args []string, in io.Reader) *talk {
	t := &talk{which: which, heard: make(chan given, 64)}
	for i := range args {
		if which == "claude" && (args[i] == "--session-id" || args[i] == "--resume") && i+1 < len(args) {
			t.session = args[i+1]
		}
	}
	go func() {
		defer close(t.heard)
		lines := bufio.NewReader(in)
		for {
			line, err := lines.ReadBytes('\n')
			if err != nil {
				return // a line cut short is none
			}
			switch which {
			case "claude":
				t.claude(line)
			case "codex":
				t.codex(line)
			case "agy":
				t.agy(line)
			}
		}
	}()
	return t
}

// claude reads a line of `claude -p --input-format stream-json`. A message
// whose id the session has is passed over, as the program does.
func (t *talk) claude(line []byte) {
	var l struct {
		Type    string `json:"type"`
		UUID    string `json:"uuid"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &l) != nil || l.Type != "user" {
		return
	}
	g := given{id: l.UUID, text: l.Message.Content}
	if t.knows(g.id) {
		t.took(g) // says so, and does nothing with it
		return
	}
	t.heard <- g
}

// knows is whether Claude Code's session already has a message of id, from
// this start or an earlier one: each is kept beside the scripts, as the
// program keeps its session's.
func (t *talk) knows(id string) bool {
	scripts := os.Getenv("FAKEAGENT_SCRIPTS")
	if scripts == "" {
		return false
	}
	f, err := os.OpenFile(scripts+".session-"+t.session+"-has-"+id, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return os.IsExist(err)
	}
	f.Close()
	return false
}

// codex reads a line of `codex app-server`, and answers it.
func (t *talk) codex(line []byte) {
	var l struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			ThreadID string `json:"threadId"`
			ClientID string `json:"clientUserMessageId"`
			Input    []struct {
				Text string `json:"text"`
			} `json:"input"`
		} `json:"params"`
	}
	if json.Unmarshal(line, &l) != nil || len(l.ID) == 0 {
		return
	}
	turn := map[string]any{"id": fmt.Sprintf("turn-%d", t.turns), "status": "inProgress"}
	var result any = map[string]any{}
	hears := false
	switch l.Method {
	case "skills/list":
		result = map[string]any{"data": []any{}}
	case "thread/start", "thread/resume":
		t.session = newThread
		if l.Params.ThreadID != "" {
			t.session = l.Params.ThreadID
		}
		model, told := os.LookupEnv("FAKEAGENT_MODEL")
		if !told {
			model = "gpt-x"
		}
		result = map[string]any{"thread": map[string]any{"id": t.session}, "model": model}
	case "turn/start":
		t.turns++
		turn["id"], hears = fmt.Sprintf("turn-%d", t.turns), true
		result = map[string]any{"turn": turn}
	case "turn/steer":
		hears = true
		result = map[string]any{"turnId": turn["id"]}
	}
	say(map[string]any{"id": l.ID, "result": result})
	if l.Method == "turn/start" {
		say(map[string]any{"method": "turn/started", "params": map[string]any{"threadId": t.session, "turn": turn}})
	}
	if hears && len(l.Params.Input) > 0 {
		t.heard <- given{id: l.Params.ClientID, text: l.Params.Input[0].Text, turn: turn["id"].(string)}
	}
}

// agy reads a line of `agy acp`, and answers it: a prompt asked for ends
// the turn of the one before, and its own answer is the script's to say
// ({prompt}).
func (t *talk) agy(line []byte) {
	var l struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			SessionID string `json:"sessionId"`
			Prompt    []struct {
				Text string `json:"text"`
			} `json:"prompt"`
		} `json:"params"`
	}
	if json.Unmarshal(line, &l) != nil || len(l.ID) == 0 {
		return
	}
	result := map[string]any{}
	switch l.Method {
	case "session/new", "session/resume":
		if t.session = l.Params.SessionID; t.session == "" {
			t.session = newThread
			result["sessionId"] = t.session
		}
	case "session/prompt":
		if before := t.prompt(); before != "" {
			say(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(before), "result": map[string]any{"stopReason": "end_turn"}})
		}
		t.asked.Store(string(l.ID))
		if len(l.Params.Prompt) > 0 {
			t.heard <- given{id: string(l.ID), text: l.Params.Prompt[0].Text}
		}
		return
	}
	say(map[string]any{"jsonrpc": "2.0", "id": l.ID, "result": result})
}

// prompt is the id of the last prompt Antigravity was asked for.
func (t *talk) prompt() string {
	id, _ := t.asked.Load().(string)
	return id
}

// next waits for the next text given; false once the input is closed.
func (t *talk) next() (given, bool) {
	select {
	case g, ok := <-t.heard:
		return g, ok
	case <-time.After(hearing):
		fail("nothing more was given within a minute")
		return given{}, false
	}
}

// took says, as the program does, that it took g.
func (t *talk) took(g given) {
	if t.which == "claude" {
		say(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": g.text}, "uuid": g.id, "session_id": t.session, "isReplay": true})
		return
	}
	if t.which == "agy" {
		// The call that went on ended, and the next one thinks.
		update := func(u map[string]any) {
			say(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": t.session, "update": u}})
		}
		update(map[string]any{"sessionUpdate": "usage_update", "used": 1, "size": 1000, "_meta": map[string]any{"antigravity": map[string]any{"turnUsage": map[string]any{"inputTokens": 1}}}})
		update(map[string]any{"sessionUpdate": "agent_thought_chunk", "messageId": "step-" + g.id, "content": map[string]any{"type": "text", "text": "x"}})
		return
	}
	item := map[string]any{"type": "userMessage", "id": "user-" + g.id, "clientId": g.id}
	say(map[string]any{"method": "item/started", "params": map[string]any{"threadId": t.session, "turnId": g.turn, "item": item}})
}

// say prints a line of the protocol, whole: the script prints others
// meanwhile.
func say(v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		fail(err.Error())
	}
	_, _ = os.Stdout.Write(append(raw, '\n')) // a reader gone shows in the test
}

// fail ends the program loudly: the test it was for tests nothing past it.
func fail(why string) {
	fmt.Fprintln(os.Stderr, "fakeagent: "+why)
	os.Exit(98)
}
