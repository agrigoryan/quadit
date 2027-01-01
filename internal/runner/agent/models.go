// Asking a program which models it offers and which reasoning levels each
// takes. The program is the only one that knows: the models depend on its
// version and on who is signed in. How it is asked is each program's own
// (Program.ListModels, Program.Models); what is common is here.

package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
)

// ReadModels asks prog, at path, which models it offers, for at most
// p.Within, and whether it is signed in as it says so: signed out, a
// program names fewer than its person has.
func ReadModels(ctx context.Context, prog Program, path string, p Prober) ([]core.Model, bool, error) {
	in, _, err := signedIn(ctx, prog, path, p)
	in = in && err == nil
	models, err := listModels(ctx, prog, path, p)
	return models, in, err
}

func listModels(ctx context.Context, prog Program, path string, p Prober) ([]core.Model, error) {
	keeps, err := os.MkdirTemp(p.Dir, "models-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(keeps) }() // made here, and only for this
	base := p.Env
	p.Env = func(prog Program) []string { return append(base(prog), prog.Env(core.SetupClean)...) } // in either setup: a question starts none of a person's own hooks or tools
	// Pipes of the system's, which the program holds itself: what it said
	// is read whole after it ended, and nothing here copies in between.
	inRead, inWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer inWrite.Close()
	defer inRead.Close()
	outRead, outWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer outRead.Close()
	defer outWrite.Close()
	var models []core.Model
	var asked error
	_, err = p.start(ctx, prog, path, prog.ListModels(keeps), streams{in: inRead, out: outWrite, err: io.Discard, started: func() {
		_ = inRead.Close()
		_ = outWrite.Close()
	}, talk: func() {
		models, asked = prog.Models(Asking{in: inWrite, out: bufio.NewReader(io.LimitReader(outRead, maxModelsOutput)), folder: p.Dir})
	}, hangUp: func() {
		// Its output ends with it, unless a process that left its group holds it.
		_ = outRead.SetReadDeadline(time.Now().Add(time.Second))
		_ = inWrite.SetWriteDeadline(time.Now().Add(time.Second))
	}})
	switch {
	case asked != nil:
		return nil, fmt.Errorf("%s did not say which models it offers: %w", prog.Title(), asked)
	case len(models) > 0:
		return models, nil // however it ended once it had answered
	case err != nil:
		return nil, fmt.Errorf("%s was not asked for its models: %w", prog.Title(), err)
	}
	return nil, fmt.Errorf("%s named no model", prog.Title())
}

// maxModelsOutput is the most read of what a program says when asked for
// its models.
const maxModelsOutput = 8 << 20

// Asking is a program started only to be asked something: questions on its
// input, answers on its output, each a line of JSON.
type Asking struct {
	in     io.Writer
	out    *bufio.Reader
	folder string // the empty one it works in
}

// tell writes v as a line.
func (a Asking) tell(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = a.in.Write(append(raw, '\n'))
	return err
}

// answer reads lines until one is the answer: take says whether it is, and
// reads it. A line of any other form is passed over.
func (a Asking) answer(take func(line []byte) (bool, error)) error {
	for {
		line, err := a.out.ReadBytes('\n')
		if len(line) > 0 {
			if done, err := take(line); done || err != nil {
				return err
			}
		}
		if err != nil {
			return fmt.Errorf("it ended before it answered: %w", err)
		}
	}
}

// call asks for method with params, as JSON-RPC, under id, and reads the
// result into result.
func (a Asking) call(id int, method string, params, result any) error {
	if err := a.tell(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return err
	}
	return a.answer(func(line []byte) (bool, error) {
		var l struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(line, &l) != nil || l.Method != "" || string(l.ID) != fmt.Sprint(id) {
			return false, nil //nolint:nilerr // a line of another form
		}
		if l.Error != nil {
			return true, errors.New(l.Error.Message)
		}
		return true, json.Unmarshal(l.Result, result)
	})
}
