// Schedules: messages Quadit posts in a chat at set times.

package core

import (
	"fmt"
	"strings"
)

// Schedule is a message Quadit posts in a chat at set times, as the person
// it is for: the chat's agent answers it as it answers any message of
// theirs. It names no agent: whoever answers in the chat then does.
type Schedule struct {
	ID          string `json:"id" db:"id"`
	WorkspaceID string `json:"-" db:"workspace_id"`
	ChatID      ChatID `json:"chat_id" db:"chat_id"`
	// PersonID is who its messages are from and its runs are for; CreatedBy
	// who made it: that person, or an agent in a run for them.
	PersonID  string `json:"person_id" db:"person_id"`
	CreatedBy string `json:"created_by" db:"created_by"`
	Body      string `json:"body" db:"body"`
	Timing    Timing `json:"timing" db:"timing,json"`
	// Program, Model and Effort are what its messages are answered with, ""
	// each as the chat's other replies.
	Program string `json:"program,omitempty" db:"program"`
	Model   string `json:"model,omitempty" db:"model"`
	Effort  string `json:"effort,omitempty" db:"effort"`
	// NextAt is when it posts next, 0 while it is paused.
	NextAt   int64 `json:"next_at,omitempty" db:"next_at,null"`
	PausedAt int64 `json:"paused_at,omitempty" db:"paused_at,null"`
	// PausedFor is ScheduleFailed when it paused itself, "" when someone
	// paused it.
	PausedFor string `json:"paused_for,omitempty" db:"paused_for"`
	// PostedAt is when it last posted, SkippedAt the last time it was due
	// and did not, its message before still waiting or being answered.
	PostedAt  int64 `json:"posted_at,omitempty" db:"posted_at,null"`
	SkippedAt int64 `json:"skipped_at,omitempty" db:"skipped_at,null"`
	// Failures is how many of its runs failed in a row.
	Failures   int   `json:"failures,omitempty" db:"failures"`
	CreatedAt  int64 `json:"created_at" db:"created_at"`
	UpdatedSeq int64 `json:"updated_seq" db:"updated_seq"`
	DeletedAt  int64 `json:"deleted_at,omitempty" db:"deleted_at,null"`
}

// ScheduleFailed is why a schedule paused itself (Schedule.PausedFor):
// ScheduleFailuresMost of its runs in a row failed.
const (
	ScheduleFailed       = "failed"
	ScheduleFailuresMost = 3
)

// The kinds of Timing.
const (
	TimingOnce    = "once"
	TimingEvery   = "every"
	TimingDaily   = "daily"
	TimingMonthly = "monthly"
)

// TimingKinds lists the kinds of Timing.
var TimingKinds = []string{TimingOnce, TimingEvery, TimingDaily, TimingMonthly}

// Weekdays are the days a daily timing names, by time.Weekday.
var Weekdays = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// Timing is when a schedule posts. Each kind reads the fields named for it
// and no other.
type Timing struct {
	Kind string `json:"kind"`
	// Date is the day of a once, YYYY-MM-DD.
	Date string `json:"date,omitempty"`
	// Time is the time of day of a once, a daily or a monthly, HH:MM.
	Time string `json:"time,omitempty"`
	// Minutes is how long an every waits from one time to the next.
	Minutes int `json:"minutes,omitempty"`
	// Days are the Weekdays of a daily, none for every day.
	Days []string `json:"days,omitempty"`
	// Day is the day of the month of a monthly, 1 to 31: the month's last
	// day in a month that is shorter.
	Day int `json:"day,omitempty"`
	// Zone is the time zone Date and Time are in, by its IANA name.
	Zone string `json:"zone,omitempty"`
}

// String is the timing in words, for a line of text.
func (t Timing) String() string {
	at := t.Time + " (" + t.Zone + ")"
	switch t.Kind {
	case TimingOnce:
		return "once on " + t.Date + " at " + at
	case TimingEvery:
		if t.Minutes%60 == 0 {
			return fmt.Sprintf("every %d h", t.Minutes/60)
		}
		return fmt.Sprintf("every %d min", t.Minutes)
	case TimingMonthly:
		return fmt.Sprintf("monthly on day %d at %s", t.Day, at)
	}
	if len(t.Days) > 0 {
		return "every " + strings.Join(t.Days, ", ") + " at " + at
	}
	return "daily at " + at
}
