// Package core holds the product's own terms: the things people and agents
// work with, as they are stored, sent in events and returned by the API.
//
// Ids are UUIDv7 strings; an empty string means "none". Times are Unix
// milliseconds; zero means "not set". Dates are "YYYY-MM-DD".
//
// The db tag names the column a field is stored in. ",null" stores the zero
// value as NULL; ",json" stores the field as JSON. A pointer is stored as
// NULL when nil: the way a column keeps its zero apart from none.
//
// "Page" is the word in prose, in the web app and in handler names; "Doc"
// is the word in types, tables and change names. They are the same thing.
//
// A state or a kind that code compares against has a named constant here,
// beside the type whose column holds it.
//
// How the package is laid out:
//
//	core.go     roles, users, members, tokens, projects, statuses, labels,
//	            tasks, relations, comments, decisions, events and cursors
//	tasks.go    what organizes tasks: epics, milestones, cycles, views, links
//	            to code, mentions, templates, preferences, old keys
//	estimates.go the scales a project estimates on, and a task's points
//	inbox.go    watchers and notifications
//	files.go    files and attachments
//	pages.go    pages (Doc), blocks, versions, databases, repository sources,
//	            presence
//	agents.go   webhooks, rules, jobs, agent sessions, resources,
//	            integrations, secrets
//	runners.go  the computers that run agents, their folders and accounts
//	signin.go   sessions, identities, passkeys, invites, one-time tokens,
//	            settings, the audit log, push, OAuth clients, backups
package core

import (
	"encoding/json"
	"slices"
	"strings"
)

// Role is what a member may do in a workspace. A role is a ceiling: an
// agent's scope can only narrow it.
type Role string

// The roles, from the most to the least.
const (
	RoleOwner  Role = "owner"  // people only
	RoleAdmin  Role = "admin"  // manages members, agents, projects, settings
	RoleMember Role = "member" // works on tasks, decisions and comments
)

// AtLeast reports whether r grants everything floor does.
func (r Role) AtLeast(floor Role) bool { return roleLevel[r] >= roleLevel[floor] && roleLevel[r] > 0 }

var roleLevel = map[Role]int{RoleMember: 1, RoleAdmin: 2, RoleOwner: 3}

// Kinds of user.
const (
	KindPerson = "person"
	KindAgent  = "agent"
)

// Status categories are fixed; names, colors and order belong to the team.
// A task waiting on someone is in a started status: who it waits on is its
// waiting_on, not a category.
const (
	CatBacklog   = "backlog"
	CatUnstarted = "unstarted"
	CatStarted   = "started"
	CatDone      = "done"
	CatCanceled  = "canceled"
)

// Categories lists the status categories in board order.
var Categories = []string{CatBacklog, CatUnstarted, CatStarted, CatDone, CatCanceled}

// ValidCategory reports whether c is one of the fixed status categories.
func ValidCategory(c string) bool { return slices.Contains(Categories, c) }

// OpenCategory reports whether a task in this category is still open.
func OpenCategory(c string) bool { return c != CatDone && c != CatCanceled }

// Workspace is one team's space: its members, projects, tasks and pages.
type Workspace struct {
	ID            string          `json:"id" db:"id"`
	Slug          string          `json:"slug" db:"slug"`
	Name          string          `json:"name" db:"name"`
	Icon          string          `json:"icon,omitempty" db:"icon"`
	Seq           int64           `json:"seq" db:"seq"`          // the last event's number
	DispatchedSeq int64           `json:"-" db:"dispatched_seq"` // the last event handed to webhooks and rules
	ChatCounter   int64           `json:"-" db:"chat_counter"`   // the last chat number given (C-<number>)
	Settings      json.RawMessage `json:"settings,omitempty" db:"settings,json"`
	CreatedAt     int64           `json:"created_at" db:"created_at"`
	UpdatedAt     int64           `json:"-" db:"updated_at"`
	DeletedAt     int64           `json:"-" db:"deleted_at,null"`
}

// How much of an agent's work a person's timeline shows (User.Transcript).
const (
	TranscriptAll      = "all"
	TranscriptQuiet    = "quiet"
	TranscriptMessages = "messages"
)

// User is a person or an agent.
type User struct {
	ID           string          `json:"id" db:"id"`
	Kind         string          `json:"kind" db:"kind"` // KindPerson or KindAgent
	Name         string          `json:"name" db:"name"`
	Email        string          `json:"email,omitempty" db:"email,null"`
	Avatar       string          `json:"avatar,omitempty" db:"avatar"`
	Description  string          `json:"description,omitempty" db:"description"`
	Timezone     string          `json:"timezone,omitempty" db:"timezone"`
	Theme        string          `json:"theme,omitempty" db:"theme"`
	Locale       string          `json:"locale,omitempty" db:"locale"`
	Transcript   string          `json:"transcript,omitempty" db:"transcript"` // a person's: how much of agents' work timelines show (Transcript*); "" is all
	PasswordHash string          `json:"-" db:"password_hash,null"`
	TOTPSecret   string          `json:"-" db:"totp_secret,null"`
	TOTPAt       int64           `json:"totp_at,omitempty" db:"totp_at,null"`
	IsAdmin      bool            `json:"is_admin,omitempty" db:"is_admin"` // runs the install
	Notify       json.RawMessage `json:"notify,omitempty" db:"notify,json"`
	WorkspaceID  string          `json:"workspace_id,omitempty" db:"workspace_id,null"` // agents: the workspace that owns it
	CreatedBy    string          `json:"created_by,omitempty" db:"created_by,null"`
	CreatedAt    int64           `json:"created_at" db:"created_at"`
	UpdatedAt    int64           `json:"-" db:"updated_at"`
	LastSeenAt   int64           `json:"last_seen_at,omitempty" db:"last_seen_at,null"`
	DisabledAt   int64           `json:"disabled_at,omitempty" db:"disabled_at,null"`
	DeletedAt    int64           `json:"-" db:"deleted_at,null"`
}

// Scope narrows what an agent may do below its role.
type Scope struct {
	// Projects lists the project ids it may work in; nil means all. It is
	// never empty but not nil (JSON leaves [] out): none is engine.NoProjects().
	Projects []string `json:"projects,omitempty"`
	ReadOnly bool     `json:"read_only,omitempty"`
	// NeedsApproval lists the change types it must get approved first.
	NeedsApproval []string `json:"needs_approval,omitempty"`
}

// Grants reports whether a member with this scope may give a member
// scope o: not if it only reads, nor if o reaches a project this one does
// not. No scope, or one that names no projects, reaches every project.
func (s *Scope) Grants(o *Scope) bool {
	switch {
	case s == nil:
		return true
	case s.ReadOnly:
		return false
	case len(s.Projects) == 0:
		return true
	case o == nil || len(o.Projects) == 0:
		return false
	}
	for _, p := range o.Projects {
		if !slices.Contains(s.Projects, p) {
			return false
		}
	}
	return true
}

// MayRead reports whether a member with this scope may read a project. No
// scope, or one that names no projects, lets in every project; what belongs
// to no project ("") is the workspace's, open to every member.
func (s *Scope) MayRead(projectID string) bool {
	return s == nil || len(s.Projects) == 0 || projectID == "" || slices.Contains(s.Projects, projectID)
}

// Member is a user's place in one workspace.
type Member struct {
	WorkspaceID string `json:"workspace_id" db:"workspace_id"`
	UserID      string `json:"user_id" db:"user_id"`
	Role        Role   `json:"role" db:"role"`
	Handle      string `json:"handle" db:"handle"`
	Kind        string `json:"kind" db:"kind"`
	Name        string `json:"name" db:"name"`
	Avatar      string `json:"avatar,omitempty" db:"avatar"`
	// Tint is the color the member's initials are drawn on, 1 to
	// MemberTints, chosen when the member is made and kept.
	Tint  int    `json:"tint,omitempty" db:"tint,null"`
	Title string `json:"title,omitempty" db:"title"`
	Scope *Scope `json:"scope,omitempty" db:"scope,json"`
	// HandoffLimit is how many times an agent may pass work on to another
	// agent in a week (Monday to Monday, UTC); 0 is no limit.
	HandoffLimit int `json:"handoff_limit,omitempty" db:"handoff_limit,null"`
	// What a computer starts for an agent: Program is one of Programs, ""
	// for an agent made before agents had one, which no run starts until an
	// admin chooses it. Model and Effort are passed to the program as they
	// are, "" leaving the program's own default. Instructions (Markdown)
	// are added to the prompt of a fresh session; they are for admins and
	// the computer alone, so never in the row as it is sent (JSON) nor in
	// an event: an admin reads them with GET /agents/{id}/settings.
	Program      string `json:"program,omitempty" db:"program"`
	AccountID    string `json:"account_id,omitempty" db:"account_id,null"`
	Model        string `json:"model,omitempty" db:"model"`
	Effort       string `json:"effort,omitempty" db:"effort"`
	Instructions string `json:"-" db:"instructions"`
	LastSeenAt   int64  `json:"last_seen_at,omitempty" db:"last_seen_at,null"`
	LastAction   string `json:"last_action,omitempty" db:"last_action"`
	CreatedAt    int64  `json:"created_at" db:"created_at"`
	UpdatedSeq   int64  `json:"updated_seq" db:"updated_seq"`
	SuspendedAt  int64  `json:"suspended_at,omitempty" db:"suspended_at,null"`
	RemovedAt    int64  `json:"removed_at,omitempty" db:"removed_at,null"`
	// Email is the person's address, filled in only for admins who list
	// members (an import matches people by it). It is not a column here.
	Email string `json:"email,omitempty"`
}

// API token kinds.
const (
	TokenAPI   = "token" // made by a member or an admin
	TokenOAuth = "oauth" // issued to an app through the server's own OAuth
)

// APIToken is a credential for the API, held by a member of one workspace.
type APIToken struct {
	ID          string `json:"id" db:"id"`
	WorkspaceID string `json:"workspace_id" db:"workspace_id"`
	UserID      string `json:"user_id" db:"user_id"`
	Name        string `json:"name" db:"name"`
	TokenHash   string `json:"-" db:"token_hash"`
	Prefix      string `json:"prefix" db:"prefix"`           // the start of the token, to tell it apart
	Scopes      string `json:"scopes,omitempty" db:"scopes"` // space-separated; empty: all the member may do
	Kind        string `json:"kind" db:"kind"`               // TokenAPI, TokenOAuth or TokenRun
	ClientID    string `json:"client_id,omitempty" db:"client_id"`
	// RunID is the run a TokenRun is for. Such a token's UserID is the
	// run's agent.
	RunID       string `json:"run_id,omitempty" db:"run_id,null"`
	RefreshHash string `json:"-" db:"refresh_hash,null"`
	CreatedBy   string `json:"created_by" db:"created_by"`
	CreatedAt   int64  `json:"created_at" db:"created_at"`
	// GrantedAt is, for an OAuth pair, when the person first let the client
	// in: each pair a refresh gives carries it on, and the grant ends a
	// while after it (oauth_server.go). 0 for an API token.
	GrantedAt  int64 `json:"-" db:"granted_at"`
	ExpiresAt  int64 `json:"expires_at,omitempty" db:"expires_at,null"`
	LastUsedAt int64 `json:"last_used_at,omitempty" db:"last_used_at,null"`
	RevokedAt  int64 `json:"revoked_at,omitempty" db:"revoked_at,null"`
}

// MemberTints is how many colors members' initials are drawn on; the web
// app has one tint for each.
const MemberTints = 8

// ProjectSettings are a project's switches. What they mean for estimates
// is read through the methods in estimates.go.
type ProjectSettings struct {
	Cycles     bool `json:"cycles,omitempty"`
	CycleDays  int  `json:"cycle_days,omitempty"`
	CycleStart int  `json:"cycle_start,omitempty"` // weekday the cycle starts on, 0 = Sunday
	// Estimates: the project estimates its tasks, on EstimateScale (one of
	// EstimateScales; "" is points). The three options after it are kept
	// while estimates are off, for when they are on again.
	Estimates     bool   `json:"estimates,omitempty"`
	EstimateScale string `json:"estimate_scale,omitempty"`
	// EstimateExtended adds the scale's two further values.
	EstimateExtended bool `json:"estimate_extended,omitempty"`
	// EstimateZero makes 0 an estimate of its own, apart from none.
	EstimateZero bool `json:"estimate_zero,omitempty"`
	// EstimateIgnoreUnestimated counts a task without an estimate as 0
	// points, not 1.
	EstimateIgnoreUnestimated bool `json:"estimate_ignore_unestimated,omitempty"`
	// Review is which changes another agent checks before they merge: one
	// of ReviewRules. ReviewSmall is how many added and removed lines a
	// small change has at most (0 is ReviewSmallDefault); Reviewer the agent
	// that checks (a user id; "" lets Quadit choose).
	Review      string `json:"review,omitempty"`
	ReviewSmall int    `json:"review_small,omitempty"`
	Reviewer    string `json:"reviewer,omitempty"`
	// Goals: agents agree with a person on what a larger piece of work must
	// deliver before they start on it.
	Goals bool `json:"goals,omitempty"`
}

// Project holds tasks under one key (SVA), with its own workflow.
type Project struct {
	ID          string           `json:"id" db:"id"`
	WorkspaceID string           `json:"workspace_id" db:"workspace_id"`
	Key         string           `json:"key" db:"key"`
	Name        string           `json:"name" db:"name"`
	Description string           `json:"description,omitempty" db:"description"`
	Icon        string           `json:"icon,omitempty" db:"icon"`
	Color       string           `json:"color,omitempty" db:"color"`
	LeadID      string           `json:"lead_id,omitempty" db:"lead_id,null"`
	Rank        string           `json:"rank,omitempty" db:"rank"`
	Settings    *ProjectSettings `json:"settings,omitempty" db:"settings,json"`
	// Samples are the ids of the sample tasks the project was made with
	// (samples.add), in order; empty for any other project. They are how
	// the samples are found again, whatever has been done to them since.
	Samples      []string `json:"samples,omitempty" db:"samples,json"`
	TaskCounter  int      `json:"-" db:"task_counter"`  // the last task number given
	CycleCounter int      `json:"-" db:"cycle_counter"` // the last cycle number given
	CreatedBy    string   `json:"created_by" db:"created_by"`
	CreatedAt    int64    `json:"created_at" db:"created_at"`
	UpdatedAt    int64    `json:"-" db:"updated_at"`
	CreatedSeq   int64    `json:"-" db:"created_seq"`
	UpdatedSeq   int64    `json:"updated_seq" db:"updated_seq"`
	ArchivedAt   int64    `json:"archived_at,omitempty" db:"archived_at,null"`
	DeletedAt    int64    `json:"deleted_at,omitempty" db:"deleted_at,null"`
}

// Status is one step of a project's workflow, in one of the fixed
// categories.
type Status struct {
	ID          string `json:"id" db:"id"`
	WorkspaceID string `json:"-" db:"workspace_id"`
	ProjectID   string `json:"project_id" db:"project_id"`
	Name        string `json:"name" db:"name"`
	Color       string `json:"color,omitempty" db:"color"`
	Category    string `json:"category" db:"category"`
	Rank        string `json:"rank" db:"rank"`
	IsDefault   bool   `json:"is_default,omitempty" db:"is_default"`
	CreatedAt   int64  `json:"-" db:"created_at"`
	UpdatedSeq  int64  `json:"updated_seq" db:"updated_seq"`
	DeletedAt   int64  `json:"deleted_at,omitempty" db:"deleted_at,null"`
}

// Label is a tag on tasks, of one project or of the whole workspace.
type Label struct {
	ID          string `json:"id" db:"id"`
	WorkspaceID string `json:"-" db:"workspace_id"`
	ProjectID   string `json:"project_id,omitempty" db:"project_id,null"`
	Name        string `json:"name" db:"name"`
	Color       string `json:"color,omitempty" db:"color"`
	Description string `json:"description,omitempty" db:"description"`
	CreatedAt   int64  `json:"-" db:"created_at"`
	UpdatedSeq  int64  `json:"updated_seq" db:"updated_seq"`
	DeletedAt   int64  `json:"deleted_at,omitempty" db:"deleted_at,null"`
}

// Task is one piece of work in a project.
type Task struct {
	ID            string   `json:"id" db:"id"`
	WorkspaceID   string   `json:"-" db:"workspace_id"`
	ThreadID      ThreadID `json:"thread_id" db:"thread_id"`
	ProjectID     string   `json:"project_id" db:"project_id"`
	Number        int      `json:"number" db:"number"`
	Key           string   `json:"key" db:"key"` // project key + number, e.g. SVA-12
	Title         string   `json:"title" db:"title"`
	Description   string   `json:"description,omitempty" db:"description"`
	StatusID      string   `json:"status_id" db:"status_id"`
	Priority      int      `json:"priority" db:"priority"` // 0 none, 1 urgent … 4 low
	AssigneeID    string   `json:"assignee_id,omitempty" db:"assignee_id,null"`
	WaitingOnID   string   `json:"waiting_on_id,omitempty" db:"waiting_on_id,null"`
	WaitingOnNote string   `json:"waiting_on_note,omitempty" db:"waiting_on_note"`
	// WaitingOutside: the next move is no member's but an outside event's,
	// which the note describes.
	WaitingOutside bool `json:"waiting_outside,omitempty" db:"waiting_outside"`
	// AskedBy is the person an agent works this task for: whoever gave it
	// to an agent. Agents work on the task with no more access than theirs.
	AskedBy string `json:"asked_by,omitempty" db:"asked_by,null"`
	// Review is whether this task's change is reviewed before it merges, as
	// said of it alone: ReviewYes, ReviewNo, or "" as the project is set.
	// ReviewBy is who said it (a person, or an agent that asked for one).
	Review   string `json:"review,omitempty" db:"review"`
	ReviewBy string `json:"review_by,omitempty" db:"review_by,null"`
	// Program, Model and Effort are what its assignee, an agent, works on it
	// with, chosen for this task alone: "" each as the agent is set (Works).
	// ModelBy is who chose any of them last.
	Program string `json:"program,omitempty" db:"program"`
	Model   string `json:"model,omitempty" db:"model"`
	Effort  string `json:"effort,omitempty" db:"effort"`
	ModelBy string `json:"model_by,omitempty" db:"model_by,null"`
	// MergeInto is the branch its work is merged into, "" for its project's.
	MergeInto   string `json:"merge_into,omitempty" db:"merge_into"`
	ParentID    string `json:"parent_id,omitempty" db:"parent_id,null"`
	EpicID      string `json:"epic_id,omitempty" db:"epic_id,null"`
	MilestoneID string `json:"milestone_id,omitempty" db:"milestone_id,null"`
	CycleID     string `json:"cycle_id,omitempty" db:"cycle_id,null"`
	// Promises are the promises of its epic's goal it is to keep, by number
	// (Promise.N), in order.
	Promises []int `json:"promises,omitempty" db:"promises,json"`
	// Estimate is in points; nil is none, which is not the same as 0.
	Estimate      *int     `json:"estimate,omitempty" db:"estimate"`
	LabelIDs      []string `json:"label_ids,omitempty" db:"label_ids,json"`
	LeaseHolderID string   `json:"lease_holder_id,omitempty" db:"lease_holder_id,null"` // who has taken it
	LeaseUntil    int64    `json:"lease_until,omitempty" db:"lease_until,null"`         // until when they hold it
	// HandoffLimit is how many times the task may be passed from agent to
	// agent in all; 0 is no limit.
	HandoffLimit int    `json:"handoff_limit,omitempty" db:"handoff_limit,null"`
	Rank         string `json:"rank" db:"rank"`
	DueOn        string `json:"due_on,omitempty" db:"due_on,null"`
	// Extras is what a task keeps that is not worth a column yet: never
	// filtered, joined, sorted or checked by the server's SQL.
	Extras      TaskExtras `json:"extras,omitzero" db:"extras,json"`
	CreatedBy   string     `json:"created_by" db:"created_by"`
	CreatedAt   int64      `json:"created_at" db:"created_at"`
	UpdatedAt   int64      `json:"updated_at" db:"updated_at"`
	StartedAt   int64      `json:"started_at,omitempty" db:"started_at,null"`
	CompletedAt int64      `json:"completed_at,omitempty" db:"completed_at,null"`
	CanceledAt  int64      `json:"canceled_at,omitempty" db:"canceled_at,null"`
	CreatedSeq  int64      `json:"created_seq" db:"created_seq"`
	UpdatedSeq  int64      `json:"updated_seq" db:"updated_seq"`
	ActivitySeq int64      `json:"activity_seq" db:"activity_seq"` // the last event on it or on what is in it
	ArchivedAt  int64      `json:"archived_at,omitempty" db:"archived_at,null"`
	DeletedAt   int64      `json:"deleted_at,omitempty" db:"deleted_at,null"`
	DeletedBy   string     `json:"deleted_by,omitempty" db:"deleted_by,null"`
}

// RunTasksMost is how many tasks one run may make, a chat's or a task's:
// the next is refused, and the agent asks its person before making more.
const RunTasksMost = 10

// How a task came to be handed off by a chat (Handoff.How).
const (
	HandoffCreated  = "created"
	HandoffAssigned = "assigned"
)

// Outcomes of a handed-off task the chat is told of (Handoff.Outcome),
// in words a prompt shows as they are ("_" read as a space).
const (
	OutcomeDone      = "done"
	OutcomeCancelled = "cancelled"         //nolint:misspell // the wire's word, agreed with the runner (contract C10)
	OutcomeWaiting   = "waiting_on_person" // waits on a person, or asked one a decision
	OutcomeFailed    = "failed_twice"      // two runs in a row ended failed
	OutcomeLeftOpen  = "left_open"         // a run ended done and left the task open, waiting on no person
)

// HandoffOutcome is what a chat is told of a task it handed off, facts
// only: the task's key and title, the outcome and who caused it (a user
// id; "" for the server), its assignee (a user id), its branch and what
// its worktree holds when it has one, the question for a decision asked
// of a person, the last run's reason for two runs failed; for a task left
// open, whether that run posted a result.
type HandoffOutcome struct {
	Task     string `json:"task"`
	Title    string `json:"title"`
	Outcome  string `json:"outcome"`
	By       string `json:"by,omitempty"`
	On       string `json:"on,omitempty"` // waiting_on_person: the person it waits on, or a decision was asked of
	Assignee string `json:"assignee,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Ahead    *int   `json:"ahead,omitempty"`
	Pushed   *bool  `json:"pushed,omitempty"`
	Merged   *bool  `json:"merged,omitempty"`
	Decision string `json:"decision,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Result   bool   `json:"result,omitempty"`
	Reviewer string `json:"reviewer,omitempty"` // done: the agent whose review of it passed
	Goal     string `json:"goal,omitempty"`     // the epic whose goal the task checked
}

// Handoff is a task handed off by a chat: made, or assigned to someone, by
// a run of the chat, or made by a run of a task the chat handed off (one
// level down: a grandchild is the chat's too). The chat is told how it
// turns out, once a condition while it stands: Told is the conditions
// told that still stand, each cleared by itself when it ends (a task
// reopened and closed again is told again); Outcome is the last one
// told, and ToldAt when.
type Handoff struct {
	ID          string   `json:"id" db:"id"`
	WorkspaceID string   `json:"-" db:"workspace_id"`
	ThreadID    ThreadID `json:"thread_id" db:"thread_id"` // the thread that handed it off: a chat's
	TaskID      string   `json:"task_id" db:"task_id"`
	RunID       string   `json:"run_id,omitempty" db:"run_id,null"`
	// AskedBy is the person the run that handed it off was for: the run its
	// outcome starts in the chat is for them too. "" when that is not known.
	AskedBy    string   `json:"asked_by,omitempty" db:"asked_by,null"`
	How        string   `json:"how" db:"how"`
	Outcome    string   `json:"outcome,omitempty" db:"outcome"`
	Told       []string `json:"told,omitempty" db:"told,json"`
	ToldAt     int64    `json:"told_at,omitempty" db:"told_at,null"`
	CreatedAt  int64    `json:"created_at" db:"created_at"`
	UpdatedSeq int64    `json:"updated_seq" db:"updated_seq"`
}

// Relation types. One row per pair; the reverse name is derived when read.
const (
	RelBlocks     = "blocks"
	RelRelates    = "relates"
	RelDuplicates = "duplicates"
)

// Relation ties two tasks: one blocks, relates to or duplicates the other.
// Given to someone who may read only one of the two, it has the other's id
// empty: the task is related to one they cannot see.
type Relation struct {
	ID            string `json:"id" db:"id"`
	WorkspaceID   string `json:"-" db:"workspace_id"`
	TaskID        string `json:"task_id" db:"task_id"`
	RelatedTaskID string `json:"related_task_id" db:"related_task_id"`
	Type          string `json:"type" db:"type"`
	CreatedBy     string `json:"created_by" db:"created_by"`
	CreatedAt     int64  `json:"created_at" db:"created_at"`
}

// Evidence is what a result says about how it was checked.
type Evidence struct {
	Checked     string `json:"checked,omitempty"`
	Measured    string `json:"measured,omitempty"`
	NotVerified string `json:"not_verified,omitempty"`
}

// Message kinds.
const (
	MessagePlain  = "plain"
	MessageResult = "result" // the report of what was done, with its evidence
)

// Message is a message in a thread: a comment on a task, an epic or a
// page, or a message of a chat. What it is on inside its thread is an
// anchor: a decision of the thread (DecisionID), an option of that
// decision (OptionID too), or a block of the page (BlockID, with the words
// it started on, Quote). A reply (ParentID) carries its root's anchor.
type Message struct {
	ID          string   `json:"id" db:"id"`
	WorkspaceID string   `json:"-" db:"workspace_id"`
	ThreadID    ThreadID `json:"thread_id" db:"thread_id"`
	ParentID    string   `json:"parent_id,omitempty" db:"parent_id,null"`
	DecisionID  string   `json:"decision_id,omitempty" db:"decision_id,null"`
	OptionID    string   `json:"option_id,omitempty" db:"option_id,null"`
	BlockID     string   `json:"block_id,omitempty" db:"block_id,null"`
	// Quote is the words of a page a thread was started on, which carry
	// its marker in the page's text (internal/md, comments.go). DetachedAt
	// is when an edit took those words out of the page: the thread then
	// stands for the page as a whole (no BlockID), and an edit that brings
	// the marker back (an undo) puts it on its words again.
	Quote      string        `json:"quote,omitempty" db:"quote,null"`
	DetachedAt int64         `json:"detached_at,omitempty" db:"detached_at,null"`
	ResolvedAt int64         `json:"resolved_at,omitempty" db:"resolved_at,null"`
	Kind       string        `json:"kind" db:"kind"` // MessagePlain or MessageResult
	Extras     MessageExtras `json:"extras,omitzero" db:"extras,json"`
	// RunID is the run whose reply this message is: its program's last
	// message, posted by the server when the run ended done.
	RunID string `json:"run_id,omitempty" db:"run_id,null"`
	// ScheduleID is the schedule that posted it, as its author.
	ScheduleID string `json:"schedule_id,omitempty" db:"schedule_id,null"`
	AuthorID   string `json:"author_id" db:"author_id"`
	Body       string `json:"body" db:"body"`
	CreatedAt  int64  `json:"created_at" db:"created_at"`
	EditedAt   int64  `json:"edited_at,omitempty" db:"edited_at,null"`
	CreatedSeq int64  `json:"created_seq" db:"created_seq"`
	UpdatedSeq int64  `json:"updated_seq" db:"updated_seq"`
	DeletedAt  int64  `json:"deleted_at,omitempty" db:"deleted_at,null"`
}

// Decision kinds, states and outcomes.
const (
	DecisionChoice   = "choice"
	DecisionApproval = "approval"
	// DecisionMerge is a merge decision: made by the server alone from a
	// run's checked --ask, answered approved or declined (merge_approvals).
	DecisionMerge = "merge"

	StateOpen     = "open"
	StatePicked   = "picked"
	StateSentBack = "sent_back"
	// StateNotNeeded is a question settled without an answer: closed by
	// someone (decision.close), by its task closing, or by its asker moving
	// on from an answer sent back to them. It waits on nobody.
	StateNotNeeded = "not_needed"

	OutcomeAsIs        = "as_is"
	OutcomeWithChanges = "with_changes"
	OutcomeNone        = "none"
	OutcomeApproved    = "approved"
	OutcomeDeclined    = "declined"
)

// MergeAsked is what a merge decision asks and how it was answered:
// the task, its branch at head into base, whether the merge would push;
// the link's answer (queued, declined, expired, tree_busy, changed_since,
// closed, tree_ended, gone), the approved merge's operation, and why it
// did not merge when it failed or was canceled.
type MergeAsked struct {
	TaskKey     string `json:"task_key"`
	Branch      string `json:"branch"`
	Head        string `json:"head"`
	Base        string `json:"base"`
	MayPush     bool   `json:"may_push"`
	Answer      string `json:"answer,omitempty"`
	Reason      string `json:"reason,omitempty"`
	OperationID string `json:"operation_id,omitempty"`
}

// Decision is a question in a task's or a chat's thread, its options and
// its answer.
type Decision struct {
	ID          string   `json:"id" db:"id"`
	WorkspaceID string   `json:"-" db:"workspace_id"`
	ThreadID    ThreadID `json:"thread_id" db:"thread_id"`
	Kind        string   `json:"kind" db:"kind"`
	Question    string   `json:"question" db:"question"`
	Details     string   `json:"details,omitempty" db:"details"`
	Action      string   `json:"action,omitempty" db:"action"`
	// ActionArgs are the arguments of the change an approval is for; the
	// approval covers that change and no other. ActionUsedAt is when it ran.
	ActionArgs          json.RawMessage `json:"action_args,omitempty" db:"action_args,json"`
	ActionUsedAt        int64           `json:"action_used_at,omitempty" db:"action_used_at,null"`
	State               string          `json:"state" db:"state"`
	AskedID             string          `json:"asked_id,omitempty" db:"asked_id,null"`
	UnclearNote         string          `json:"unclear_note,omitempty" db:"unclear_note"`
	RecommendedOptionID string          `json:"recommended_option_id,omitempty" db:"recommended_option_id,null"`
	Recommendation      string          `json:"recommendation,omitempty" db:"recommendation"`
	PickedOptionID      string          `json:"picked_option_id,omitempty" db:"picked_option_id,null"`
	Outcome             string          `json:"outcome,omitempty" db:"outcome,null"`
	OutcomeNote         string          `json:"outcome_note,omitempty" db:"outcome_note"`
	DecidedBy           string          `json:"decided_by,omitempty" db:"decided_by,null"`
	DecidedAt           int64           `json:"decided_at,omitempty" db:"decided_at,null"`
	// ApproverProjects are the projects the one who approved a change could
	// reach when they did, through their membership and the credential they
	// answered with; empty is every project. The change is held to them.
	// nil on an answered approval is one given before this was kept: how
	// far it reaches is unknown, so it is not used.
	ApproverProjects []string `json:"-" db:"approver_projects,json"`
	// Merge is a merge decision's tuple and answer, read from its link
	// (merge_approvals) and shown with it; never stored on the row.
	Merge      *MergeAsked `json:"merge,omitempty"`
	Rank       string      `json:"rank" db:"rank"`
	CreatedBy  string      `json:"created_by" db:"created_by"`
	CreatedAt  int64       `json:"created_at" db:"created_at"`
	UpdatedAt  int64       `json:"updated_at" db:"updated_at"`
	CreatedSeq int64       `json:"-" db:"created_seq"`
	UpdatedSeq int64       `json:"updated_seq" db:"updated_seq"`
	DeletedAt  int64       `json:"deleted_at,omitempty" db:"deleted_at,null"`
	Options    []Option    `json:"options,omitempty"`
}

// DigestMark starts what an approval keeps of a secret argument of the
// change it covers (a webhook's secret, a secret's value): a keyed digest
// of it, which tells the change sent later by its secret without the
// secret being kept. It is shown as Blanked.
const DigestMark = "digest:v1:"

// Blanked stands for a secret where it is shown.
const Blanked = "•••"

// SecretArgs are, by change type, the arguments that are secrets: an
// approval for such a change keeps a keyed digest of each (DigestMark), and
// shows each blanked. A name is matched in any case, as Go's JSON decoder
// matches it to the change's field.
var SecretArgs = map[string][]string{
	"secret.set":         {"value"},
	"webhook.create":     {"secret"},
	"webhook.update":     {"secret"},
	"integration.create": {"secret"},
	"integration.update": {"secret"},
}

// IsSecretArg reports whether name is a secret argument of action
// (SecretArgs).
func IsSecretArg(action, name string) bool {
	return slices.ContainsFunc(SecretArgs[action], func(s string) bool { return strings.EqualFold(name, s) })
}

// MarshalJSON writes a decision with the secret arguments of the change it
// approves blanked (ShownArgs).
func (d Decision) MarshalJSON() ([]byte, error) {
	type plain Decision
	shown := plain(d)
	shown.ActionArgs = ShownArgs(d.Action, d.ActionArgs)
	return json.Marshal(shown)
}

// KeptArgs is what an approval for a change of type action may keep of its
// arguments: a digest of each secret one (DigestMark), never the secret as
// sent. A secret one that is not a digest (kept before this version, and
// brought back by a restore) is blanked, and so are the arguments of an
// approval for another decision, which held that one's as sent.
func KeptArgs(action string, raw json.RawMessage) json.RawMessage {
	if strings.HasPrefix(action, "decision.") {
		return json.RawMessage(`"` + Blanked + `"`)
	}
	var args map[string]json.RawMessage
	if len(SecretArgs[action]) == 0 || json.Unmarshal(raw, &args) != nil {
		return raw
	}
	blanked := false
	for k, v := range args {
		var s string
		kept := string(v) == "null" || json.Unmarshal(v, &s) == nil && (s == "" || strings.HasPrefix(s, DigestMark))
		if IsSecretArg(action, k) && !kept {
			args[k], blanked = json.RawMessage(`"`+Blanked+`"`), true
		}
	}
	if !blanked {
		return raw
	}
	kept, err := json.Marshal(args)
	if err != nil {
		return nil
	}
	return kept
}

// ShownArgs is the arguments of a change of type action, kept by an
// approval, as they are shown: each secret one (IsSecretArg) that is not
// empty blanked, whatever it holds, a source's address as ShownRepo shows
// it, and nothing else, whatever it looks like.
func ShownArgs(action string, raw json.RawMessage) json.RawMessage {
	var args map[string]json.RawMessage
	isSource := action == "source.create" || action == "source.update"
	if len(SecretArgs[action]) == 0 && !isSource || json.Unmarshal(raw, &args) != nil {
		return raw
	}
	blanked := false
	for k, v := range args {
		if s := string(v); IsSecretArg(action, k) && s != "null" && s != `""` {
			args[k], blanked = json.RawMessage(`"`+Blanked+`"`), true
		}
		var repo string
		if isSource && strings.EqualFold(k, "repo") && json.Unmarshal(v, &repo) == nil && ShownRepo(repo) != repo {
			args[k], _ = json.Marshal(ShownRepo(repo))
			blanked = true
		}
	}
	if !blanked {
		return raw
	}
	shown, err := json.Marshal(args)
	if err != nil {
		return nil
	}
	return shown
}

// Option is one answer a decision offers.
type Option struct {
	ID          string `json:"id" db:"id"`
	WorkspaceID string `json:"-" db:"workspace_id"`
	DecisionID  string `json:"decision_id" db:"decision_id"`
	Label       string `json:"label" db:"label"`
	Description string `json:"description,omitempty" db:"description"`
	Rank        string `json:"rank" db:"rank"`
	CreatedAt   int64  `json:"-" db:"created_at"`
	DeletedAt   int64  `json:"-" db:"deleted_at,null"`
}

// Event is one accepted change, in order. Data carries the new values, so a
// reader can update its copy without asking again.
type Event struct {
	WorkspaceID string          `json:"-" db:"workspace_id"`
	Seq         int64           `json:"seq" db:"seq"`
	At          int64           `json:"at" db:"at"`
	ActorID     string          `json:"actor_id" db:"actor_id"`
	ChangeID    string          `json:"change_id" db:"change_id"`
	Type        string          `json:"type" db:"type"`
	EntityType  string          `json:"entity_type" db:"entity_type"`
	EntityID    string          `json:"entity_id" db:"entity_id"`
	ScopeType   string          `json:"scope_type" db:"scope_type"`
	ScopeID     string          `json:"scope_id" db:"scope_id"`
	ProjectID   string          `json:"project_id,omitempty" db:"project_id,null"`
	AudienceID  string          `json:"audience_id,omitempty" db:"audience_id,null"`
	Data        json.RawMessage `json:"data" db:"data,json"`
}

// EventData is an event's data: what the web app, agents and integrations
// read to follow a change. Most events carry a new Row, or the ID of the
// row and its Changes; the other fields are facts some events add. A field
// left at its zero value is not written, except where a pointer is set: the
// events that write those keys write them even when empty. The fields are
// in the order of their keys, which is the order they have always been
// written in.
type EventData struct {
	AgentID     string       `json:"agent_id,omitempty"`    // session.fresh: the agent whose conversation on the task starts a new session
	Attachments []Attachment `json:"attachments,omitempty"` // the files a new comment or decision came with
	// Blocks are the blocks a new page came with (set only when it has
	// some), or those an edit wrote (set always: null when none).
	Blocks  *[]Block               `json:"blocks,omitempty"`
	Changes map[string]FieldChange `json:"changes,omitempty"`
	// Deleted is a key with two meanings, so it has no one type: true on a
	// task.updated that put the task in the trash, and on doc.edited the
	// ids of the blocks taken out ([]string, null when none).
	Deleted       any      `json:"deleted,omitempty"`
	FromBackup    bool     `json:"from_backup,omitempty"`     // a restore from a backup brought it back
	FromProjectID string   `json:"from_project_id,omitempty"` // a moved task's project before
	Gone          bool     `json:"gone,omitempty"`            // the row was removed outright, or is no longer the reader's to see
	ID            string   `json:"id,omitempty"`
	IDs           []string `json:"ids,omitempty"` // the rows one change touched together
	// Key is the key of the task the event is in, or of a project deleted.
	// The events about a comment or a session write it also when there is
	// no task: as "".
	Key       *string `json:"key,omitempty"`
	LinkKind  string  `json:"kind,omitempty"`
	MovedFrom string  `json:"moved_from,omitempty"` // a moved task's key before
	Name      string  `json:"name,omitempty"`       // a deleted secret's name
	OtherID   string  `json:"other_id,omitempty"`   // on task.related: the id of the task at the other end, the relation's task_id
	OtherKey  string  `json:"other_key,omitempty"`  // the key of the task at the other end of a relation
	Previous  *Answer `json:"previous,omitempty"`   // a decision's answer before it was marked unclear
	// Quiet marks history brought in (an import), not done now: it notifies
	// nobody and sets off nothing. The engine sets it on every event of a
	// quiet change.
	Quiet      bool    `json:"quiet,omitempty"`
	Reason     string  `json:"reason,omitempty"` // why the engine changed a member
	LinkRef    *string `json:"ref,omitempty"`    // an updated link's ref, written even when it has none
	Relation   string  `json:"relation,omitempty"`
	Removed    *bool   `json:"removed,omitempty"`  // on task.related: the relation was taken away, not added
	Resource   string  `json:"resource,omitempty"` // the name of the resource a new hold is on
	ResourceID string  `json:"resource_id,omitempty"`
	Restored   bool    `json:"restored,omitempty"`
	RevertedTo string  `json:"reverted_to,omitempty"` // the version a page was put back to
	Rolled     *int    `json:"rolled,omitempty"`      // how many open tasks a closed cycle passed on
	RolledOver bool    `json:"rolled_over,omitempty"` // the task was passed on to the next cycle
	// Row is the whole row, for an event that makes or brings one back.
	// Written, it is the row itself; read with Payload, it is the JSON as
	// written (a json.RawMessage), for ReadRow.
	Row    any     `json:"row,omitempty"`
	Rule   string  `json:"rule,omitempty"` // the rule that caused the change; the engine sets it
	Slug   string  `json:"slug,omitempty"`
	TaskID *string `json:"task_id,omitempty"` // on claim.updated: the task the hold is for, or ""
	// ThreadID is, on an event that takes a task or a page out of the
	// reader's view (task.moved_out, doc.unshared, a purge's doc.deleted),
	// its thread: what the reader drops with it.
	ThreadID     ThreadID `json:"thread_id,omitempty"`
	RelationType string   `json:"type,omitempty"`
	// Undoes is the id of the earlier change this one takes back (the web
	// app's Cmd+Z): the pair left things as they were. The engine sets it
	// on every event of a change that names one.
	Undoes string `json:"undoes,omitempty"`
	// Outcome is, on a handoff.updated that told the chat, how the task
	// handed off turned out: the facts its agent is handed.
	Outcome *HandoffOutcome `json:"outcome,omitempty"`
	UserID  string          `json:"user_id,omitempty"`
	Why     string          `json:"why,omitempty"` // what happened to a hold: acquired, renewed, released, expired
}

// Answer is the answer a decision had.
type Answer struct {
	DecidedBy      string `json:"decided_by"`
	Outcome        string `json:"outcome"`
	OutcomeNote    string `json:"outcome_note"`
	PickedOptionID string `json:"picked_option_id"`
}

// Payload reads the event's data. A key that does not read as its field's
// type is left at the zero value and reported in the error, the rest is
// read; data that is not JSON reads as nothing.
func (ev Event) Payload() (EventData, error) {
	var row json.RawMessage
	// Decoding into an interface that holds a pointer fills what it points
	// to: the row stays as written, for ReadRow to decode into its type.
	d := EventData{Row: &row}
	err := json.Unmarshal(ev.Data, &d)
	d.Row = nil
	if len(row) > 0 {
		d.Row = row
	}
	return d, err
}

// ReadRow decodes the row of data read with Payload into dst, and reports
// whether there was one that reads as dst.
func (d EventData) ReadRow(dst any) bool {
	raw, ok := d.Row.(json.RawMessage)
	return ok && json.Unmarshal(raw, dst) == nil
}

// Sets reports whether the event gave a field a value: an update that
// changed it, or a new row that has it. A row leaves out its empty fields,
// so a new row "has" only the ones set.
func (d EventData) Sets(field string) bool {
	if _, ok := d.Changes[field]; ok {
		return true
	}
	var row map[string]json.RawMessage
	return d.ReadRow(&row) && len(row[field]) > 0 && string(row[field]) != "null"
}

// FieldChange is one field's old and new value inside an update event.
type FieldChange struct {
	From any `json:"from"`
	To   any `json:"to"`
}

// AppliedChange records that a change id was used, and what it produced.
type AppliedChange struct {
	WorkspaceID string `db:"workspace_id"`
	ID          string `db:"id"`
	ActorID     string `db:"actor_id"`
	Type        string `db:"type"`
	ArgsHash    string `db:"args_hash"`
	FirstSeq    int64  `db:"first_seq"`
	LastSeq     int64  `db:"last_seq"`
	CreatedAt   int64  `db:"created_at"`
	// Ref and Key are what the change made or touched: a retry of the same
	// change is told them again.
	Ref string `db:"ref"`
	Key string `db:"key"`
}

// Cursor is how far a member has handled the events, under a name of
// their choosing.
type Cursor struct {
	WorkspaceID string `db:"workspace_id"`
	UserID      string `db:"user_id"`
	Name        string `db:"name"`
	Seq         int64  `db:"seq"`
	UpdatedAt   int64  `db:"updated_at"`
}
