// quadit task merge KEY [--ask]: a running chat's held call (§6.4). The
// chat's program asks the holder, with its run's token, to merge a done
// task's branch into its base; the holder's dispatcher runs the
// operation, and this waits for its outcome: the operation's whole budget
// and 30 s more. A call that ends early leaves a started merge to run to
// its end (its outcome is on the task), and cancels one still queued.

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
const mergeUsage = "task merge KEY [--ask]"

// mergeAnswer is the holder's answer: the operation's outcome.
type mergeAnswer struct {
	Op      string   `json:"op"`
	State   string   `json:"state"`
	Outcome string   `json:"outcome"`
	Reason  string   `json:"reason"`
	Words   string   `json:"words"`
	Paths   []string `json:"paths"`
}

// task is quadit task SUBCOMMAND: merge alone.
func (r *runner) task(in input) error {
	if len(in.pos) == 0 || in.pos[0] != "merge" || len(in.f) > 0 {
		return errors.New("usage: quadit " + mergeUsage)
	}
	key, ask, ok := mergeArgs(in.pos[1:])
	if !ok {
		return errors.New("usage: quadit " + mergeUsage)
	}
	if !insideRun() {
		return errors.New("quadit task merge refused: it works only inside a chat's run, as Quadit starts it; nothing was changed")
	}
	intent := "merge"
	if ask {
		intent = "ask"
	}
	body, err := json.Marshal(map[string]string{"request_id": id.New(), "intent": intent})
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

// mergeArgs reads KEY [--ask].
func mergeArgs(args []string) (key string, ask, ok bool) {
	for _, a := range args {
		switch {
		case a == "--ask" && !ask:
			ask = true
		case len(a) > 0 && a[0] != '-' && key == "":
			key = a
		default:
			return "", false, false
		}
	}
	return key, ask, key != ""
}

// printMerge says the outcome: an error for a merge that failed, was not
// resolved or was canceled, so that the call exits 1.
func printMerge(out io.Writer, key string, a mergeAnswer) error {
	words := a.Words
	if len(a.Paths) > 0 {
		words += fmt.Sprintf(" (%d paths: %v)", len(a.Paths), a.Paths)
	}
	switch a.State {
	case "done":
		fmt.Fprintf(out, "%s: %s", key, a.Outcome)
		if words != "" {
			fmt.Fprintf(out, ": %s", words)
		}
		fmt.Fprintln(out)
		return nil
	case "failed":
		return fmt.Errorf("quadit task merge %s failed (%s): %s; nothing was merged", key, a.Reason, words)
	}
	return fmt.Errorf("quadit task merge %s ended %s (%s): %s; look at the task before asking again", key, a.State, a.Reason, words)
}
