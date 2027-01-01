// Command recordrun records a real run of an agent program, for a test
// fixture: it starts the program as the runner does (its command, its
// environment's additions, its talk), says to it what -say asks, and writes
// what it printed, each line as it came. It sends REAL PROMPTS, on the plan
// of the person running it, so it is run by hand, in a folder made for it:
//
//	go run ./scripts/recordrun -program codex -folder DIR -keeps HOME -prompt "…" \
//	    [-resume SESSION] [-model M] [-say 'commandExecution=Also say hi'] -out run.jsonl
//	go run ./scripts/scrubrecording -folder DIR -from "Codex 0.177.1 on 2026-12-29" \
//	    -says run.jsonl.says -out internal/runner/testdata/programs/codex-recorded-X.jsonl < run.jsonl
//
// -keeps is the program's own folder for it, as Quadit gives it one, never
// the person's: Codex needs a sign-in there.
//
// -say WORD=TEXT says TEXT once a line holds WORD, each -say after the one
// before it; WORD "!" is the end of a turn, said as if it had not been seen
// to end. What was said, and after which line, goes in OUT.says.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/agent"
)

// said is a message said: its id and text, after how many lines.
type said struct {
	After int    `json:"after"`
	ID    string `json:"id"`
	Text  string `json:"text"`
}

// input is the program's standard input, its lines written at once.
type input struct{ w *os.File }

func (i input) WriteLine(line []byte) { _, _ = i.w.Write(append(line, '\n')) } // the program gone shows at its end
func (i input) Close()                { i.w.Close() }

func main() {
	program := flag.String("program", "", "claude, codex or agy")
	folder := flag.String("folder", "", "the folder it works in")
	keeps := flag.String("keeps", "", "the program's own folder for it")
	prompt := flag.String("prompt", "", "the prompt")
	resume := flag.String("resume", "", "the session to go on in")
	setup := flag.String("setup", core.SetupClean, "clean or personal")
	model := flag.String("model", "", "the model")
	out := flag.String("out", "", "the file its lines go to")
	var says []string
	flag.Func("say", "WORD=TEXT: say TEXT once a line holds WORD", func(s string) error { says = append(says, s); return nil })
	flag.Parse()
	p, ok := agent.Known(*program)
	if !ok || *folder == "" || (agent.OwnFolder(p, *setup) && *keeps == "") || *prompt == "" || *out == "" {
		flag.Usage()
		os.Exit(2)
	}
	if *keeps != "" { // the program reads it from the folder it works in
		at, err := filepath.Abs(*keeps)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		*keeps = at
	}
	spec := agent.RunSpec{Folder: *folder, Setup: *setup, Keeps: *keeps, Session: id.New(), Resume: *resume, Model: *model, Title: "Recording", Now: time.Now}
	if err := record(context.Background(), p, spec, *prompt, says, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func record(ctx context.Context, p agent.Program, spec agent.RunSpec, prompt string, says []string, out string) error {
	cmd := exec.CommandContext(ctx, p.Name(), p.Command(spec)...)
	cmd.Dir, cmd.Env, cmd.Stderr = spec.Folder, append(os.Environ(), p.Env(spec.Setup)...), os.Stderr
	if spec.Keeps != "" {
		if err := agent.Furnish(p, spec.Keeps); err != nil {
			return err
		}
		if name := p.Folder().Variable; name != "" && agent.OwnFolder(p, spec.Setup) {
			cmd.Env = append(cmd.Env, name+"="+spec.Keeps)
		}
	}
	inRead, inWrite, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd.Stdin = inRead
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	inRead.Close()
	talk := p.Talk(spec, input{inWrite})
	talk.Begin(agent.Message{ID: id.New(), Text: prompt})
	var lines []string
	done := []said{}
	scan := bufio.NewScanner(stdout)
	scan.Buffer(make([]byte, 0, 64<<10), 64<<20)
	for scan.Scan() {
		line := scan.Text()
		say := func() {
			_, text, _ := strings.Cut(says[0], "=")
			m := agent.Message{ID: id.New(), Text: text}
			if talk.Say(m) {
				done = append(done, said{After: len(lines), ID: m.ID, Text: text})
			} else {
				fmt.Fprintln(os.Stderr, "not said, its work was over: "+text)
			}
			says = says[1:]
		}
		if len(says) > 0 && strings.HasPrefix(says[0], "!=") && (strings.Contains(line, `"turn/completed"`) || strings.Contains(line, `"type":"result"`) || strings.Contains(line, `"stopReason"`)) {
			say() // before the talk reads that the turn ended
		}
		lines = append(lines, line)
		for _, ev := range talk.Line([]byte(line)) {
			switch ev.(type) {
			case agent.SessionSaid, agent.TurnTaken, agent.MessageTaken:
				fmt.Fprintf(os.Stderr, "%d %T %+v\n", len(lines), ev, ev)
			}
		}
		if len(says) > 0 && !strings.HasPrefix(says[0], "!=") {
			if word, _, _ := strings.Cut(says[0], "="); strings.Contains(line, word) {
				say()
			}
		}
	}
	_ = cmd.Wait() // its exit is said below
	end := talk.End(cmd.ProcessState.ExitCode(), nil)
	fmt.Fprintf(os.Stderr, "exit %d, %+v\n", cmd.ProcessState.ExitCode(), end)
	if err := os.WriteFile(out, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	raw, err := json.Marshal(done)
	if err != nil {
		return err
	}
	return os.WriteFile(out+".says", raw, 0o600)
}
