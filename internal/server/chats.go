// Chats: an agent's conversation with its person about a project, in a
// table of its own (core.Chat). A chat is never shown as a task, and what
// names tasks leaves out what is said in one.

package server

import (
	"cmp"
	"context"
	"fmt"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/md"
	"github.com/agrigoryan/quadit/internal/store"
)

// chatView is one chat as GET /chats lists it: its id, key and title,
// its project's key, its agent and its person (handles), when it was
// archived, its last activity, what its agent's run is doing (working,
// queued, or nothing) and its last message.
type chatView struct {
	ID          string        `json:"id"`
	Key         string        `json:"key"`
	Number      int64         `json:"number"`
	ThreadID    core.ThreadID `json:"thread_id"`
	Title       string        `json:"title"`
	Project     string        `json:"project"`
	Standing    bool          `json:"standing,omitempty"`
	Agent       string        `json:"agent"`
	Person      string        `json:"person"`
	ArchivedAt  int64         `json:"archived_at,omitempty"`
	ActivitySeq int64         `json:"activity_seq"`
	Run         string        `json:"run,omitempty"`
	Last        *chatMessage  `json:"last,omitempty"`
}

// chatMessage is a chat's last message: who wrote it, its first words,
// and its place in the feed.
type chatMessage struct {
	Author string `json:"author"`
	Text   string `json:"text"`
	Seq    int64  `json:"seq"`
}

// The chats a list gives unless limit= says otherwise, and the most.
const (
	defaultChatPage = 50
	maxChatPage     = 500
)

// handleListChats lists the chats the caller may read, the latest active
// first: mine=1 only the caller's own, archived=1 the archived ones too,
// trash=1 only those in the trash; limit and offset page it; raw=1 gives
// the rows as stored.
func (s *Server) handleListChats(x *c) error {
	ctx, v := x.ctx(), x.r.URL.Query()
	conds := []store.Cond{store.Live}
	if truthyParam(v, "trash") {
		conds = []store.Cond{store.NotNull("deleted_at")}
	} else if !truthyParam(v, "archived") {
		conds = append(conds, store.Null("archived_at"))
	}
	conds = append(conds, store.Either(store.NotNull("project_id"), store.Eq("created_by", x.member.UserID)))
	if x.projects != nil {
		conds = append(conds, store.Either(store.In("project_id", x.projects), store.Null("project_id")))
	}
	if truthyParam(v, "mine") {
		conds = append(conds, store.Eq("created_by", x.member.UserID))
	}
	var chats []core.Chat
	if err := x.db.List(ctx, &chats, store.Q{Where: conds, Order: "-activity_seq,id", Limit: min(x.intParam("limit", defaultChatPage), maxChatPage),
		Offset: x.intParam("offset", 0)}); err != nil {
		return err
	}
	// raw=1: the rows as stored, for the app's copy (the Trash page restores from them).
	if truthyParam(v, "raw") {
		return x.ok(map[string]any{"chats": chats})
	}
	views, err := x.chatViews(ctx, chats)
	if err != nil {
		return err
	}
	if x.wantText() {
		return x.text(lines(views, chatLine, "no chats"))
	}
	return x.ok(map[string]any{"chats": views})
}

// chatViews are chats as a list gives them.
func (who *viewer) chatViews(ctx context.Context, chats []core.Chat) ([]chatView, error) {
	names, err := who.names(ctx)
	if err != nil {
		return nil, err
	}
	threads := make([]core.ThreadID, len(chats))
	for i, ch := range chats {
		threads[i] = ch.ThreadID
	}
	runs, err := store.ListIn[core.RunHead](ctx, who.db, "thread_id", threads, store.In("state", core.OpenRunStates))
	if err != nil {
		return nil, err
	}
	runOf := map[core.ThreadID]string{}
	for _, r := range runs {
		if r.State == core.RunRequested {
			runOf[r.ThreadID] = cmp.Or(runOf[r.ThreadID], "queued")
		} else {
			runOf[r.ThreadID] = "working"
		}
	}
	out := make([]chatView, len(chats))
	for i, ch := range chats {
		out[i] = chatView{ID: string(ch.ID), Key: ch.Key(), Number: ch.Number, ThreadID: ch.ThreadID, Title: ch.Title, Project: names.projects[ch.ProjectID].Key, Standing: ch.Standing, Agent: names.handle(ch.AgentID),
			Person: names.handle(ch.CreatedBy), ArchivedAt: ch.ArchivedAt, ActivitySeq: ch.ActivitySeq, Run: runOf[ch.ThreadID]}
		var last []core.Message
		if err := who.db.List(ctx, &last, store.Q{Where: []store.Cond{store.Eq("thread_id", ch.ThreadID), store.Null("decision_id"), store.Live},
			Order: "-created_seq,id", Limit: 1}); err != nil {
			return nil, err
		}
		if len(last) == 1 {
			out[i].Last = &chatMessage{Author: names.handle(last[0].AuthorID), Text: oneLine(md.PlainText(last[0].Body), 200), Seq: last[0].CreatedSeq}
		}
	}
	return out, nil
}

// chatLine is a chat on one line of a list.
func chatLine(v chatView) string {
	line := fmt.Sprintf("%s  %s  %s with %s", v.Key, v.Title, v.Agent, v.Person)
	if v.Run != "" {
		line += "  [" + v.Run + "]"
	}
	if v.ArchivedAt != 0 {
		line += "  (archived)"
	}
	if v.Last != nil {
		line += "\n    " + v.Last.Author + ": " + v.Last.Text
	}
	return line
}
