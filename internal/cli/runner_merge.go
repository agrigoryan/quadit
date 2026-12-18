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
// the chats that handed it off (GET /tasks/{key}, with its details), and
// the chat's approvals (GET /chats/{key}); an approval is asked on the
// chat with decision.open.
type mergeReads struct{ c *Client }

// mergeDecisions are the decisions of a read, as the command reads them.
type mergeDecisions []struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Question  string `json:"question"`
	State     string `json:"state"`
	Outcome   string `json:"outcome"`
	DeletedAt int64  `json:"deleted_at"`
}

func (r mergeReads) read(ctx context.Context, path string, v any) error {
	raw, err := r.c.JSON(ctx, path, nil)
	if err == nil {
		err = json.Unmarshal(raw, v)
	}
	return err
}

func (r mergeReads) Task(ctx context.Context, key string) (agentrunner.MergeTaskRead, error) {
	var t struct {
		Task struct {
			ID        string   `json:"id"`
			Category  string   `json:"category"`
			FromChats []string `json:"from_chats"`
		} `json:"task"`
		FromChats []string `json:"from_chats"` // beside the task, as the threads note lists it
	}
	err := r.read(ctx, "/tasks/"+url.PathEscape(key), &t)
	return agentrunner.MergeTaskRead{ID: t.Task.ID, Category: t.Task.Category, FromChats: append(t.Task.FromChats, t.FromChats...)}, err
}

func (r mergeReads) OpenApproval(ctx context.Context, chat, decision, person, question string) error {
	_, err := r.c.Change(ctx, "decision.open", map[string]any{"id": decision, "chat": chat, "kind": "approval", "question": question, "ask": "@" + person}, ChangeOptions{})
	return err
}

func (r mergeReads) Decision(ctx context.Context, chat, decision string) (agentrunner.MergeDecision, error) {
	var c struct {
		Decisions mergeDecisions `json:"decisions"`
	}
	if err := r.read(ctx, "/chats/"+url.PathEscape(chat), &c); err != nil {
		return agentrunner.MergeDecision{}, err
	}
	for _, d := range c.Decisions {
		if d.ID != decision || d.DeletedAt != 0 {
			continue
		}
		out := agentrunner.MergeDecision{Kind: d.Kind, Question: d.Question, State: agentrunner.ApprovalDeclined}
		switch {
		case d.State == "open":
			out.State = agentrunner.ApprovalOpen
		case d.Outcome == "approved":
			out.State = agentrunner.ApprovalApproved
		}
		return out, nil
	}
	return agentrunner.MergeDecision{State: agentrunner.ApprovalGone}, nil
}
