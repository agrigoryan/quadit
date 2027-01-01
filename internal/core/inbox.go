// Following and the inbox: watchers and notifications.

package core

import "strings"

// Watcher is a member who follows a task or another subject and is told
// what happens to it.
type Watcher struct {
	WorkspaceID string `json:"-" db:"workspace_id"`
	UserID      string `json:"user_id" db:"user_id"`
	SubjectType string `json:"subject_type" db:"subject_type"`
	SubjectID   string `json:"subject_id" db:"subject_id"`
	CreatedAt   int64  `json:"created_at" db:"created_at"`
}

// Notification types: why an inbox item was made.
const (
	NoteAssigned  = "assigned"
	NoteMentioned = "mentioned"
	NoteWaitingOn = "waiting_on"
	NoteAsked     = "decision_asked"
	NotePicked    = "picked"
	NoteUnclear   = "unclear"
	NoteReplied   = "replied"
	NoteComment   = "comment"
	NoteResult    = "result"
	NoteStatus    = "status"
	// NoteNotNeeded tells the asker that someone else closed their question
	// as no longer needed (decision.close).
	NoteNotNeeded = "not_needed"
	// NoteEpicChanged tells an epic's watchers that its state, dates or lead
	// changed, or a milestone was added, removed or moved: the snippet says
	// what.
	NoteEpicChanged = "epic_changed"
	// NoteHandoff tells a chat's agent, on the chat, how a task the chat
	// handed off turned out (HandoffOutcome, on the chat's activity line).
	NoteHandoff = "handoff"
	// NoteSchedulePaused tells a schedule's person that it paused itself,
	// its runs failing (ScheduleFailed).
	NoteSchedulePaused = "schedule_paused"
	// NoteInterrupted tells the person a run was for that it was cut short
	// and waits for them: it does not go on by itself.
	NoteInterrupted = "interrupted"
	// NoteCircles tells the person a run was for that agents go in circles
	// there, so it did not start and waits for them.
	NoteCircles = "circles"
	// NoteQuiet tells the person a run is for that nothing has come of its
	// agent for long, though Quadit asked it to look (Run.QuietSince): it
	// may hang. It is taken back once the agent is heard from.
	NoteQuiet = "quiet"
	// NoteReview tells the agent that made a change what its review found
	// that must be fixed, or that it no longer merges: the words are the
	// message's.
	NoteReview = "review"
)

// NoteHeadlines are what a notification outside the app (a push, a mail's
// subject, the desktop app's) says an inbox item is, by its type: {who} is
// the actor's name and {title} the item's title. They are the only copy:
// cmd/webtypes writes them into the web app's dictionary
// (web/src/i18n/en/push.gen.ts), which words the desktop app's notifications
// with them, so a person is told the same thing however they are told.
var NoteHeadlines = map[string]string{
	NoteAssigned:    "{who} assigned you {title}",
	NoteMentioned:   "{who} mentioned you in {title}",
	NoteWaitingOn:   "{who} is waiting on you in {title}",
	NoteAsked:       "{who} asked you a question in {title}",
	NotePicked:      "{who} answered your question in {title}",
	NoteUnclear:     "{who} found your answer unclear in {title}",
	NoteReplied:     "{who} replied to you in {title}",
	NoteComment:     "{who} commented on {title}",
	NoteResult:      "{who} posted a result in {title}",
	NoteStatus:      "{who} changed the status of {title}",
	NoteNotNeeded:   "{who} closed your question in {title} as no longer needed",
	NoteEpicChanged: "{who} changed {title}",
	NoteHandoff:     "A task handed off by {title} moved on",

	NoteSchedulePaused: "A schedule in {title} paused: it keeps failing",
	NoteInterrupted:    "{who} was interrupted in {title}",
	NoteCircles:        "{who} stopped in {title}: agents are going in circles",
	NoteQuiet:          "{who} may be stuck in {title}",
	NoteReview:         "{who} reviewed {title}",
}

// NoteHeadline is the headline of an inbox item of the type noteType that
// who (the actor's name, "" when nobody is named) made about title. A type
// without a headline of its own reads as a comment.
func NoteHeadline(noteType, who, title string) string {
	headline, ok := NoteHeadlines[noteType]
	if !ok {
		headline = NoteHeadlines[NoteComment]
	}
	return strings.TrimSpace(strings.NewReplacer("{who}", who, "{title}", title).Replace(headline))
}

// Notification is one inbox item.
type Notification struct {
	ID          string `json:"id" db:"id"`
	WorkspaceID string `json:"-" db:"workspace_id"`
	UserID      string `json:"user_id" db:"user_id"`
	Seq         int64  `json:"seq" db:"seq"`
	Type        string `json:"type" db:"type"`
	ActorID     string `json:"actor_id" db:"actor_id"`
	// ThreadID is the thread it is about: a task's, a chat's, a page's or
	// an epic's; none for a message to a member about nothing in one.
	ThreadID   ThreadID `json:"thread_id,omitempty" db:"thread_id,null"`
	EntityType string   `json:"entity_type,omitempty" db:"entity_type"`
	EntityID   string   `json:"entity_id,omitempty" db:"entity_id,null"`
	Title      string   `json:"title,omitempty" db:"title"`
	Snippet    string   `json:"snippet,omitempty" db:"snippet"`
	CreatedAt  int64    `json:"created_at" db:"created_at"`
	ReadAt     int64    `json:"read_at,omitempty" db:"read_at,null"`
	ArchivedAt int64    `json:"archived_at,omitempty" db:"archived_at,null"`
	// Addressed is whether the change that made this item was for this member
	// itself (it was assigned, handed, mentioned, asked, answered, the comment
	// was on a task that is its own, or it asked in the thread), not heard only
	// because it follows the task. Items from before it was kept read false.
	Addressed bool `json:"addressed,omitempty" db:"addressed"`
	// AskedBy is set on an agent's item that asks it to work (the wake
	// rule, internal/engine/runs_wake.go): the person its words are for.
	// RunID is the run it ended up attached to: the one that carried it,
	// or one that says why nothing started. An item with AskedBy and no
	// RunID is pending: the next run for that person carries it.
	AskedBy string `json:"asked_by,omitempty" db:"asked_by,null"`
	RunID   string `json:"run_id,omitempty" db:"run_id,null"`
	// GivenAt is when it was last handed to a run under way (the agent hears
	// its person while it works). Pending still, it was given and its
	// program never said that it took it: the next run's prompt says so.
	GivenAt int64 `json:"-" db:"given_at,null"`
	// Root is, of an item an agent's work made, the root of that work's line
	// (Run.Root): the run it starts is of the line too.
	Root string `json:"-" db:"root,null"`
}
