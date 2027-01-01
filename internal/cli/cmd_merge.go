// quadit task merge KEY [--ask | --without-review]: a held call (§6.4) that merges a done
// task's branch into its base. A chat's program calls it with its run's
// token, and --ask asks a person's approval first; a person calls it with
// their own login and merges (C19ah), never asks. The holder's dispatcher
// runs the operation, and this waits for its outcome: the operation's
// whole budget and 30 s more. A call that ends early leaves a started
// merge to run to its end (its outcome is on the task), and cancels one
// still queued.

package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
)

// mergeWait is how long a held merge call waits: the merge's total
// budget (30 min) and 30 s more (Q9).
const mergeWait = 30*time.Minute + 30*time.Second

// mergeTries is how many times the call is sent: a call cut off on the
// way is sent again under the same request id, which joins the same wait.
const mergeTries = 3

// mergeUsage is what quadit task merge takes.
const mergeUsage = "task merge KEY [--ask | --without-review]"

// reviewUsage is what quadit review takes.
const reviewUsage = `review pass "WHAT YOU CHECKED" [note=TEXT ...] | review fix "WHAT IS WRONG::HOW IT SHOWS" ... [note=TEXT ...]`

// review gives the verdict of the review this run carries out, with what
// was checked, or each problem that must be fixed and how it shows.
func (r *runner) review(in input) error {
	verdict := in.pos[0]
	a := map[string]any{"verdict": verdict}
	for k, notes := range in.f {
		if k != "note" {
			return errors.New("usage: quadit " + reviewUsage)
		}
		a["notes"] = notes
	}
	said := in.pos[1:]
	if len(said) == 1 && said[0] == "-" {
		text, err := readStdin()
		if err != nil {
			return err
		}
		said = []string{text}
	}
	switch verdict {
	case "pass":
		a["body"] = strings.Join(said, " ")
	case "fix":
		problems := make([]map[string]string, len(said))
		for i, p := range said {
			what, shown, _ := strings.Cut(p, "::")
			problems[i] = map[string]string{"what": what, "shown": shown}
		}
		a["problems"] = problems
	default:
		return errors.New("usage: quadit " + reviewUsage)
	}
	return r.change("review.finish", a, in.approval)
}

// mergeAnswer is the server's answer: the operation, as the pages read
// it. A task merged already has none: operation is null, outcome is
// already_in and words say so.
type mergeAnswer struct {
	Operation *mergeOperation `json:"operation"`
	Outcome   string          `json:"outcome"` // already_in alone
	Words     string          `json:"words"`   // already_in's alone
}

// alreadyIn is the outcome of a task merged already, with no operation.
const alreadyIn = "already_in"

// mergeOperation is the operation: its state, its outcome (a done one's,
// or a failed or canceled one's reason), its public result, and the
// runner's words of it (diagnostics, to the chat that asked it).
type mergeOperation struct {
	ID          string       `json:"id"`
	State       string       `json:"state"`
	Outcome     string       `json:"outcome"`
	Result      *mergeResult `json:"result"`
	Diagnostics string       `json:"diagnostics"`
}

// mergeResult is what the call says of the operation's public result.
type mergeResult struct {
	Merged string   `json:"merged"`
	Why    string   `json:"why"`
	Reason string   `json:"reason"`
	Paths  []string `json:"paths"`
}

// task is quadit task SUBCOMMAND: merge alone.
func (r *runner) task(in input) error {
	if len(in.pos) == 0 || in.pos[0] != "merge" || len(in.f) > 0 {
		return errors.New("usage: quadit " + mergeUsage)
	}
	key, ask, unreviewed, ok := mergeArgs(in.pos[1:])
	if !ok {
		return errors.New("usage: quadit " + mergeUsage)
	}
	if ask && !insideRun() {
		return errors.New("quadit task merge --ask refused: an agent asks a person's approval with it; a person merges with quadit task merge KEY; nothing was sent")
	}
	if unreviewed && insideRun() {
		return errors.New("quadit task merge --without-review refused: only a person merges a change without the review it is set to have; nothing was sent")
	}
	intent := "merge"
	if ask {
		intent = "ask"
	}
	body, err := json.Marshal(map[string]any{"request_id": id.New(), "intent": intent, "without_review": unreviewed})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.ctx, mergeWait)
	defer cancel()
	var raw []byte
	for try := 1; ; try++ {
		raw, err = r.c.workspaceRequest(ctx, apiRequest{method: http.MethodPost, path: "/tasks/" + url.PathEscape(key) + "/merge",
			body: bytes.NewReader(body), contentType: "application/json", accept: "application/json", streamed: true})
		var refused *APIError
		if err == nil || errors.As(err, &refused) || try == mergeTries || ctx.Err() != nil {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("quadit task merge: %w", err)
	}
	var a mergeAnswer
	if err := json.Unmarshal(raw, &a); err != nil {
		return fmt.Errorf("quadit task merge: the answer cannot be read: %w", err)
	}
	return printMerge(r.out, key, a)
}

// mergeArgs reads KEY [--ask | --without-review].
func mergeArgs(args []string) (key string, ask, unreviewed, ok bool) {
	for _, a := range args {
		switch {
		case a == "--ask" && !ask:
			ask = true
		case a == "--without-review" && !unreviewed:
			unreviewed = true
		case len(a) > 0 && a[0] != '-' && key == "":
			key = a
		default:
			return "", false, false, false
		}
	}
	return key, ask, unreviewed, key != "" && (!ask || !unreviewed)
}

// printMerge says the outcome: an error for a merge that failed, was not
// resolved or was canceled, so that the call exits 1.
func printMerge(out io.Writer, key string, a mergeAnswer) error {
	op := a.Operation
	if op == nil {
		if a.Outcome != alreadyIn {
			return fmt.Errorf("quadit task merge %s: the answer names no operation; look at the task before asking again", key)
		}
		op = &mergeOperation{State: "done", Outcome: a.Outcome, Diagnostics: a.Words}
	}
	res := mergeResult{}
	if op.Result != nil {
		res = *op.Result
	}
	reason := cmp.Or(res.Reason, op.Outcome, res.Why)
	words := cmp.Or(op.Diagnostics, res.Why)
	if words == reason && op.State != "done" {
		words = ""
	}
	var more []string
	if res.Merged != "" {
		more = append(more, "merged as "+short(res.Merged))
	}
	if len(res.Paths) > 0 {
		more = append(more, fmt.Sprintf("%d paths: %v", len(res.Paths), res.Paths))
	}
	switch {
	case len(more) > 0 && words == "":
		words = strings.Join(more, "; ")
	case len(more) > 0:
		words += " (" + strings.Join(more, "; ") + ")"
	}
	switch op.State {
	case "done":
		fmt.Fprintf(out, "%s: %s", key, op.Outcome)
		if words != "" {
			fmt.Fprintf(out, ": %s", words)
		}
		fmt.Fprintln(out)
		return nil
	case "failed":
		if reason == "conflict" && os.Getenv("QUADIT_RUN") != "" {
			words += "; the task is open again and its conflict goes to the agent that made the change: comment nothing there, you hear of it once it is done, and merge it then"
		}
		return fmt.Errorf("quadit task merge %s failed (%s): %s; nothing was merged", key, reason, cmp.Or(words, reason))
	}
	return fmt.Errorf("quadit task merge %s ended %s (%s): %s; look at the task before asking again", key, op.State, reason, cmp.Or(words, reason))
}

// short is a commit's id cut to twelve.
func short(oid string) string { return oid[:min(len(oid), 12)] }
