// Schedules: what Quadit posts in the chats the caller reads, and when.

package server

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// scheduleView is one schedule as GET /schedules lists it: the key of its
// chat, whose messages they are and who made it, what it posts, and when,
// as kept and in words.
type scheduleView struct {
	ID        string      `json:"id"`
	Chat      string      `json:"chat"`
	Person    string      `json:"person"`
	CreatedBy string      `json:"created_by"`
	Body      string      `json:"body"`
	Timing    core.Timing `json:"timing"`
	Times     string      `json:"times"`
	Program   string      `json:"program,omitempty"`
	Model     string      `json:"model,omitempty"`
	Effort    string      `json:"effort,omitempty"`
	NextAt    int64       `json:"next_at,omitempty"`
	PausedAt  int64       `json:"paused_at,omitempty"`
	PausedFor string      `json:"paused_for,omitempty"`
	PostedAt  int64       `json:"posted_at,omitempty"`
	SkippedAt int64       `json:"skipped_at,omitempty"`
}

// handleListSchedules lists the schedules of the chats the caller reads,
// the next due first and the paused ones last.
func (s *Server) handleListSchedules(x *c) error {
	ctx := x.ctx()
	where := []store.Cond{store.Live}
	if ref := x.r.URL.Query().Get("chat"); ref != "" {
		ch, err := x.chatByRef(ctx, ref)
		if err != nil {
			return err
		}
		where = append(where, store.Eq("chat_id", ch.ID))
	}
	var rows []core.Schedule
	if err := x.db.List(ctx, &rows, store.Q{Where: where, Order: "created_at,id"}); err != nil {
		return err
	}
	slices.SortStableFunc(rows, func(a, b core.Schedule) int {
		return cmp.Or(cmp.Compare(min(a.PausedAt, 1), min(b.PausedAt, 1)), cmp.Compare(a.NextAt, b.NextAt))
	})
	views, err := x.scheduleViews(ctx, rows)
	if err != nil {
		return err
	}
	if x.wantText() {
		return x.text(lines(views, scheduleLine, "no schedules"))
	}
	return x.ok(map[string]any{"schedules": views})
}

// scheduleViews names the schedules of rows whose chat the viewer reads.
func (who *viewer) scheduleViews(ctx context.Context, rows []core.Schedule) ([]scheduleView, error) {
	rows, chats := who.readableSchedules(ctx, rows)
	names, err := who.names(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]scheduleView, len(rows))
	for i, r := range rows {
		ch := chats[r.ChatID]
		views[i] = scheduleView{ID: r.ID, Chat: ch.Key(), Person: names.handle(r.PersonID), CreatedBy: names.handle(r.CreatedBy), Body: r.Body,
			Timing: r.Timing, Times: r.Timing.String(), Program: r.Program, Model: r.Model, Effort: r.Effort, NextAt: r.NextAt, PausedAt: r.PausedAt, PausedFor: r.PausedFor, PostedAt: r.PostedAt, SkippedAt: r.SkippedAt}
	}
	return views, nil
}

// readableSchedules keeps the schedules of the chats the viewer reads, and
// gives those chats.
func (who *viewer) readableSchedules(ctx context.Context, rows []core.Schedule) ([]core.Schedule, map[core.ChatID]core.Chat) {
	ids := make([]core.ChatID, len(rows))
	for i, r := range rows {
		ids[i] = r.ChatID
	}
	read := map[core.ChatID]core.Chat{}
	chats, err := store.ListIn[core.Chat](ctx, who.db, "id", ids)
	if err != nil {
		return nil, read
	}
	for _, ch := range chats {
		if who.seesChat(ch) {
			read[ch.ID] = ch
		}
	}
	return keep(rows, func(r core.Schedule) bool { _, ok := read[r.ChatID]; return ok }), read
}

// scheduleLine is a schedule on a line of a list, what it posts below it.
func scheduleLine(v scheduleView) string {
	line := v.ID + "  " + v.Chat + "  for " + v.Person + "  " + v.Times
	switch {
	case v.PausedFor == core.ScheduleFailed:
		line += "  [paused: its runs kept failing]"
	case v.PausedAt != 0:
		line += "  [paused]"
	default:
		zone, err := time.LoadLocation(cmp.Or(v.Timing.Zone, "UTC"))
		if err != nil {
			zone = time.UTC
		}
		line += "  next " + time.UnixMilli(v.NextAt).In(zone).Format("Mon 2006-01-02 15:04 MST")
	}
	if with := chosenText(core.ModelChoice{Program: v.Program, Model: v.Model, Effort: v.Effort}); with != "" {
		line += "  with " + with
	}
	return line + "\n    " + oneLine(v.Body, 200)
}
