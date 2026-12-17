// quadit runner merge KEY [--ask]: the one runner command that works inside
// a run, a chat's in the main checkout of a folder of worktrees (C8c). The
// runner's own package checks, merges and pushes; this reads the server
// with the run's own token.

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	agentrunner "github.com/agrigoryan/quadit/internal/runner"
)

// mergeArgs reads KEY [--ask].
func mergeArgs(args []string) (key string, ask, ok bool) {
	for _, a := range args {
		switch {
		case a == "--ask" && !ask:
			ask = true
		case !strings.HasPrefix(a, "-") && key == "":
			key = a
		default:
			return "", false, false
		}
	}
	return key, ask, key != ""
}

// runnerMerge is quadit runner merge: 0 when it merged (pushed or not) or
// asked, 1 when it refused or failed, 2 for words it does not take.
func runnerMerge(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	key, ask, ok := mergeArgs(args)
	if !ok {
		fmt.Fprintln(stderr, "usage: quadit runner merge KEY [--ask]")
		return 2
	}
	dir := os.Getenv("QUADIT_RUNNER_DIR")
	if !insideRun() || !filepath.IsAbs(dir) {
		fmt.Fprintln(stderr, "quadit runner merge refused: it works only inside a chat's run in the main checkout of a folder of worktrees, as Quadit starts it; nothing was changed")
		return 1
	}
	c, _, err := openLogin(ctx, "")
	if err != nil {
		fmt.Fprintf(stderr, "quadit runner merge refused: %v; nothing was changed\n", err)
		return 1
	}
	res, err := agentrunner.MergeTask(ctx, agentrunner.MergeRequest{Dir: dir, Run: os.Getenv("QUADIT_RUN"), Key: key, Ask: ask, Env: os.Environ(), Reads: mergeReads{c}})
	switch {
	case errors.Is(err, agentrunner.ErrMergeRefused):
		fmt.Fprintf(stderr, "%v; nothing was changed\n", err)
		return 1
	case err != nil:
		fmt.Fprintf(stderr, "quadit runner merge: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, res.Words)
	return 0
}

// mergeReads read the server with the run's token: a task's status and
// the chats that handed it off, and the chat's approvals (GET
// /tasks/{key}, with its details); an approval is asked with
// decision.open.
type mergeReads struct{ c *Client }

type taskRead struct {
	Task struct {
		Category  string   `json:"category"`
		FromChats []string `json:"from_chats"`
	} `json:"task"`
	Decisions []struct {
		ID      string `json:"id"`
		Kind    string `json:"kind"`
		State   string `json:"state"`
		Outcome string `json:"outcome"`
	} `json:"decisions"`
}

func (r mergeReads) read(ctx context.Context, key string) (taskRead, error) {
	var t taskRead
	raw, err := r.c.JSON(ctx, "/tasks/"+url.PathEscape(key), nil)
	if err == nil {
		err = json.Unmarshal(raw, &t)
	}
	return t, err
}

func (r mergeReads) Task(ctx context.Context, key string) (agentrunner.MergeTaskRead, error) {
	t, err := r.read(ctx, key)
	return agentrunner.MergeTaskRead{Category: t.Task.Category, FromChats: t.Task.FromChats}, err
}

func (r mergeReads) OpenApproval(ctx context.Context, chat, decision, person, question string) error {
	_, err := r.c.Change(ctx, "decision.open", map[string]any{"id": decision, "task": chat, "kind": "approval", "question": question, "ask": "@" + person}, ChangeOptions{})
	return err
}

func (r mergeReads) Approval(ctx context.Context, chat, decision string) (string, error) {
	t, err := r.read(ctx, chat)
	if err != nil {
		return "", err
	}
	for _, d := range t.Decisions {
		if d.ID != decision || d.Kind != "approval" {
			continue
		}
		switch {
		case d.State == "open":
			return agentrunner.ApprovalOpen, nil
		case d.Outcome == "approved":
			return agentrunner.ApprovalApproved, nil
		}
		return agentrunner.ApprovalDeclined, nil
	}
	return agentrunner.ApprovalGone, nil
}
