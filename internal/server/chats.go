// Chats: a project's conversation with its agent, and each person's own
// with theirs about the whole workspace, in a table of its own (core.Chat).
// A chat is never shown as a task, and what names tasks leaves out what is
// said in one.

package server

import (
	"cmp"
	"context"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/md"
	"github.com/agrigoryan/quadit/internal/store"
)

// chatView is one chat as GET /chats lists it: its id, key and title,
// whose it is (its project's key, or its person's handle) and whether it
// is that owner's main one, the agent that answers there ("" while nobody
// chose one), its last activity, what its agent's run is doing (working,
// queued, or nothing) and its last message.
type chatView struct {
	ID          string        `json:"id"`
	Key         string        `json:"key"`
	Number      int64         `json:"number"`
	ThreadID    core.ThreadID `json:"thread_id"`
	Title       string        `json:"title"`
	Project     string        `json:"project,omitempty"`
	Person      string        `json:"person,omitempty"`
	Main        bool          `json:"main"`
	Agent       string        `json:"agent,omitempty"`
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
// first: their own, and those of the projects they read.
func (s *Server) handleListChats(x *c) error {
	ctx := x.ctx()
	ofProjects := store.NotNull("project_id")
	if x.projects != nil {
		ofProjects = store.In("project_id", x.projects)
	}
	var chats []core.Chat
	if err := x.db.List(ctx, &chats, store.Q{Where: []store.Cond{store.Either(ofProjects, store.Eq("person_id", x.member.UserID))},
		Order: "-activity_seq,id", Limit: min(x.intParam("limit", defaultChatPage), maxChatPage), Offset: x.intParam("offset", 0)}); err != nil {
		return err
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
		out[i] = chatView{ID: string(ch.ID), Key: ch.Key(), Number: ch.Number, ThreadID: ch.ThreadID, Title: ch.Title(), Project: names.projects[ch.ProjectID].Key,
			Person: names.handle(ch.PersonID), Main: ch.Main, Agent: names.handle(ch.AgentID), ActivitySeq: ch.ActivitySeq, Run: runOf[ch.ThreadID]}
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
	line := v.Key + "  " + v.about() + "  " + v.answers()
	if v.Run != "" {
		line += "  [" + v.Run + "]"
	}
	if v.Last != nil {
		line += "\n    " + v.Last.Author + ": " + v.Last.Text
	}
	return line
}

// about is whose chat it is, in words.
func (v chatView) about() string {
	if v.Project != "" {
		return "agent chat of project " + v.Project
	}
	return "workspace agent chat of " + v.Person
}

// answers is who answers in the chat, in words.
func (v chatView) answers() string {
	if v.Agent == "" {
		return "no agent chosen"
	}
	return v.Agent + " answers"
}
