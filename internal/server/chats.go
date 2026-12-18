// Chats: an agent's conversation with its person about a project, which
// the store keeps as a task of kind chat (core.TaskChat). A chat is never
// shown as a task: the task lists leave it out (store.TaskFilter), and
// what else names tasks leaves out what is said in one.

package server

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// chatsAmong says which of the task ids are chats'.
func (who *viewer) chatsAmong(ctx context.Context, taskIDs []string) (map[string]bool, error) {
	ids := slices.Compact(slices.Sorted(slices.Values(keep(taskIDs, func(id string) bool { return id != "" }))))
	chats, err := store.ListIn[core.Task](ctx, who.db, "id", ids, store.Eq("kind", string(core.TaskChat)))
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, t := range chats {
		out[t.ID] = true
	}
	return out, nil
}

// chatView is one chat as GET /chats lists it: its id, key and title,
// its project's key, its agent and its person (handles), when it was
// archived, its last activity, what its agent's run is doing (working,
// queued, or nothing) and its last message.
type chatView struct {
	ID          string       `json:"id"`
	Key         string       `json:"key"`
	Title       string       `json:"title"`
	Project     string       `json:"project"`
	Agent       string       `json:"agent"`
	Person      string       `json:"person"`
	ArchivedAt  int64        `json:"archived_at,omitempty"`
	ActivitySeq int64        `json:"activity_seq"`
	Run         string       `json:"run,omitempty"`
	Last        *chatMessage `json:"last,omitempty"`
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
	f := x.readable(store.TaskFilter{Chats: true, Archived: truthyParam(v, "archived"), Sort: "-activity", NoDescription: true,
		InTrash: truthyParam(v, "trash"), Limit: min(x.intParam("limit", defaultChatPage), maxChatPage), Offset: x.intParam("offset", 0)})
	if truthyParam(v, "mine") {
		f.CreatedBy = x.member.UserID
	}
	chats, err := x.db.Tasks(ctx, f)
	if err != nil {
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
func (who *viewer) chatViews(ctx context.Context, chats []core.Task) ([]chatView, error) {
	names, err := who.names(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(chats))
	for i, t := range chats {
		ids[i] = t.ID
	}
	runs, err := store.ListIn[core.RunHead](ctx, who.db, "task_id", ids, store.In("state", core.OpenRunStates))
	if err != nil {
		return nil, err
	}
	runOf := map[string]string{}
	for _, r := range runs {
		if r.State == core.RunRequested {
			runOf[r.TaskID] = cmp.Or(runOf[r.TaskID], "queued")
		} else {
			runOf[r.TaskID] = "working"
		}
	}
	out := make([]chatView, len(chats))
	for i, t := range chats {
		out[i] = chatView{ID: t.ID, Key: t.Key, Title: t.Title, Project: names.projects[t.ProjectID].Key, Agent: names.handle(t.AssigneeID),
			Person: names.handle(t.CreatedBy), ArchivedAt: t.ArchivedAt, ActivitySeq: t.ActivitySeq, Run: runOf[t.ID]}
		var last []core.Message
		if err := who.db.List(ctx, &last, store.Q{Where: []store.Cond{store.Eq("task_id", t.ID), store.Eq("subject_type", "task"), store.Live},
			Order: "-created_seq,id", Limit: 1}); err != nil {
			return nil, err
		}
		if len(last) == 1 {
			out[i].Last = &chatMessage{Author: names.handle(last[0].AuthorID), Text: oneLine(last[0].Body, 200), Seq: last[0].CreatedSeq}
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
