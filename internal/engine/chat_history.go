// What a chat's run is told of the conversation beside its items: what was
// said since its agent's session was last given anything, or, to a session
// that starts, the latest of all since the context was reset. The grant
// gives a cursor, and the runner reads the messages from it a page at a
// time.

package engine

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
	"github.com/agrigoryan/quadit/internal/store"
)

// historyAt is a cursor in a chat's messages: those from (seq, msgID) on, up
// to maxSeq, the feed's position at the grant. goesOn is a session that
// goes on: it knows what its own agent said, so that is left out.
type historyAt struct {
	maxSeq, seq int64
	msgID       string
	goesOn      bool
}

func (h historyAt) String() string {
	kind := "s" // a session that starts
	if h.goesOn {
		kind = "g"
	}
	return fmt.Sprintf("%d.%d.%s.%s", h.maxSeq, h.seq, h.msgID, kind)
}

func parseHistoryAt(cursor string) (historyAt, error) {
	bad := refused("bad_args", "not a history cursor")
	parts := strings.Split(cursor, ".")
	if len(parts) != 4 || !id.Valid(parts[2]) || parts[3] != "s" && parts[3] != "g" {
		return historyAt{}, bad
	}
	maxSeq, err1 := strconv.ParseInt(parts[0], 10, 64)
	seq, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil {
		return historyAt{}, bad
	}
	return historyAt{maxSeq: maxSeq, seq: seq, msgID: parts[2], goesOn: parts[3] == "g"}, nil
}

// said selects the messages of the conversation in chat a run of agent
// agentID may be told, questions and what is said on them aside.
func said(chat core.Chat, agentID string, goesOn bool) []store.Cond {
	conds := []store.Cond{store.Eq("thread_id", chat.ThreadID), store.Null("decision_id"), store.Live}
	if goesOn {
		conds = append(conds, store.Ne("author_id", agentID))
	}
	return conds
}

// historyFor is what run is told of chat: the latest claimHistoryMost of
// its messages said after seq after and since the context was reset, not
// handed as items; to a session that goes on, others' alone, and none it
// was given as it worked.
func (c *cx) historyFor(run core.Run, chat core.Chat, after int64, goesOn bool, handed []core.Notification) (seam.GrantHistory, error) {
	var none seam.GrantHistory
	conds := append(said(chat, run.AgentID, goesOn), store.Gt("created_seq", max(after, chat.ContextFromSeq)))
	told := handedMessages(handed)
	if goesOn {
		heard, err := heardAtWork(c.ctx, c.tx, run, after)
		if err != nil {
			return none, err
		}
		maps.Copy(told, heard)
	}
	var latest []core.Message
	if err := c.tx.List(c.ctx, &latest, store.Q{Where: conds, Order: "-created_seq,id", Limit: claimHistoryMost + len(told) + 1}); err != nil {
		return none, err
	}
	latest = slices.DeleteFunc(latest, func(m core.Message) bool { return told[m.ID] })
	if len(latest) == 0 {
		return none, nil
	}
	oldest := latest[min(len(latest), claimHistoryMost)-1]
	at := historyAt{maxSeq: c.tx.Seq(), seq: oldest.CreatedSeq, msgID: oldest.ID, goesOn: goesOn}
	return seam.GrantHistory{Cursor: at.String(), Older: len(latest) > claimHistoryMost}, nil
}

// handedMessages are the messages items are about.
func handedMessages(items []core.Notification) map[string]bool {
	out := map[string]bool{}
	for _, n := range items {
		if n.EntityType == "message" {
			out[n.EntityID] = true
		}
	}
	return out
}

// heardAtWork are the messages after seq after that runs of run's agent on
// its thread were given as they worked, and took (Taken): the session that
// goes on in run has them.
func heardAtWork(ctx context.Context, db store.DB, run core.Run, after int64) (map[string]bool, error) {
	var items []core.Notification
	err := db.List(ctx, &items, store.Where(store.Eq("thread_id", run.ThreadID), store.Eq("user_id", run.AgentID),
		store.NotNull("given_at"), store.NotNull("run_id"), store.Gt("seq", after)))
	return handedMessages(items), err
}

// historyRead is how many messages a History page reads at once.
const historyRead = 100

// History is a page of a chat's history as of its grant (4.6), oldest
// first, of at most maxBytes (one message at least).
func (r *Runner) History(ref seam.ClaimRef, cursor string, maxBytes int) (seam.HistoryPage, error) {
	page := seam.HistoryPage{Items: []wire.Item{}}
	if err := r.fenced(ref.Fence); err != nil {
		return page, err
	}
	at, err := parseHistoryAt(cursor)
	if err != nil {
		return page, err
	}
	run, there, err := r.runBy(store.Eq("id", ref.Run))
	switch {
	case err != nil:
		return page, err
	case !there || run.ClaimID != ref.ClaimID || run.Fence != int64(ref.Fence) || run.ReapedAt != 0:
		return page, claimLostRefused()
	}
	db := r.e.st.In(run.WorkspaceID)
	var chat core.Chat
	if there, err := store.Find(r.ctx, db, &chat, store.Eq("thread_id", run.ThreadID)); err != nil || !there {
		return page, err
	}
	var items []core.Notification
	if err := db.List(r.ctx, &items, store.Where(store.Eq("run_id", run.ID))); err != nil {
		return page, err
	}
	told := handedMessages(items)
	if at.goesOn {
		heard, err := heardAtWork(r.ctx, db, run, at.seq-1)
		if err != nil {
			return page, err
		}
		maps.Copy(told, heard)
	}
	var comments []core.Message
	if err := db.List(r.ctx, &comments, store.Q{Where: append(said(chat, run.AgentID, at.goesOn),
		store.Gte("created_seq", at.seq), store.Lte("created_seq", at.maxSeq)), Order: "created_seq,id", Limit: historyRead + 1}); err != nil {
		return page, err
	}
	comments = slices.DeleteFunc(comments, func(cm core.Message) bool { return cm.CreatedSeq == at.seq && cm.ID < at.msgID })
	more := len(comments) > historyRead
	var authors []string
	for _, cm := range comments {
		authors = append(authors, cm.AuthorID)
	}
	members, err := store.ListIn[core.Member](r.ctx, db, "user_id", authors)
	if err != nil {
		return page, err
	}
	handleOf := map[string]string{}
	for _, m := range members {
		handleOf[m.UserID] = "@" + m.Handle
	}
	size := 0
	for i, cm := range comments {
		if i == historyRead {
			break
		}
		if told[cm.ID] {
			continue
		}
		item := wire.Item{ID: cm.ID, Seq: cm.CreatedSeq, Type: noteTypeOf(cm), Author: handleOf[cm.AuthorID], Text: handedText(auth.BlankTokens(cm.Body), chat.Key()), Scheduled: cm.ScheduleID != ""}
		if size += len(item.Text) + len(item.Author) + 64; size > maxBytes && len(page.Items) > 0 {
			page.Next = historyAt{maxSeq: at.maxSeq, seq: cm.CreatedSeq, msgID: cm.ID, goesOn: at.goesOn}.String()
			return page, nil
		}
		page.Items = append(page.Items, item)
	}
	if more {
		next := comments[historyRead]
		page.Next = historyAt{maxSeq: at.maxSeq, seq: next.CreatedSeq, msgID: next.ID, goesOn: at.goesOn}.String()
	}
	return page, nil
}
