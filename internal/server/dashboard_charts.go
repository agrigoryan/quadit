// Progress over time: a cycle's chart (/cycles/ID/chart) and an epic's
// (/epics/REF/chart), each its tasks' scope against started and done, day
// by day.

package server

import (
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// handleShowCycleChart returns a cycle's progress chart (chartDays) from its first
// day to its last.
func (s *Server) handleShowCycleChart(x *c) error {
	var cycle core.Cycle
	if err := x.db.Get(x.ctx(), &cycle, store.Eq("id", x.r.PathValue("id")), store.Live); err != nil {
		return err
	}
	if !x.canProject(cycle.ProjectID) {
		return errNotFound("cycle")
	}
	tasks, err := x.db.Tasks(x.ctx(), store.TaskFilter{CycleIDs: []string{cycle.ID}, Archived: true, Limit: maxTasksByID})
	if err != nil {
		return err
	}
	start, err := time.Parse(time.DateOnly, cycle.StartsOn)
	if err != nil {
		return err
	}
	end, err := time.Parse(time.DateOnly, cycle.EndsOn)
	if err != nil {
		return err
	}
	return x.chart("cycle", cycle, tasks, start, end)
}

// handleShowEpicChart returns an epic's progress chart (chartDays) from its start
// date, or the day it was made, to today or its target date, whichever
// is later.
func (s *Server) handleShowEpicChart(x *c) error {
	epic, err := x.epicByRef(x.ctx(), x.r.PathValue("ref"), x.r.URL.Query().Get("project"))
	if err != nil {
		return err
	}
	tasks, err := x.db.Tasks(x.ctx(), store.TaskFilter{EpicIDs: []string{epic.ID}, Archived: true, Limit: maxTasksByID})
	if err != nil {
		return err
	}
	start := time.UnixMilli(epic.CreatedAt).UTC().Truncate(24 * time.Hour)
	if epic.StartOn != "" {
		if start, err = time.Parse(time.DateOnly, epic.StartOn); err != nil {
			return err
		}
	}
	end := time.Now().UTC().Truncate(24 * time.Hour)
	if epic.TargetOn != "" {
		target, err := time.Parse(time.DateOnly, epic.TargetOn)
		if err != nil {
			return err
		}
		end = later(end, target)
	}
	return x.chart("epic", epic, tasks, start, later(start, end))
}

// later is the later of two times.
func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// chart answers a progress chart of tasks from the day start to end:
// {<what>: row, days, total, done}, total and done as they stand now,
// canceled tasks left out.
func (x *c) chart(what string, row any, tasks []core.Task, start, end time.Time) error {
	names, err := x.names(x.ctx())
	if err != nil {
		return err
	}
	total, done := 0, 0
	for _, t := range tasks {
		switch names.statuses[t.StatusID].Category {
		case core.CatCanceled:
			continue
		case core.CatDone:
			done++
		}
		total++
	}
	return x.ok(map[string]any{what: row, "days": chartDays(tasks, names, start, end, time.Now().UTC()), "total": total, "done": done})
}

// chartDay is one day of a progress chart.
type chartDay struct {
	Date string `json:"date"`
	// Scope is the tasks there by the day's end; -1 for a day still to
	// come, which has nothing to plot yet.
	Scope   int `json:"scope"`
	Started int `json:"started"` // of them, started or done by then
	Done    int `json:"done"`    // of them, done by then
	// The same in points (core's Points: a project that does not estimate
	// counts a task as 1).
	Points        int `json:"points"`
	PointsStarted int `json:"points_started"`
	PointsDone    int `json:"points_done"`
}

// chartDays is tasks' progress day by day, from start to end (both
// included), as of now. A task is in scope from the day it was made until
// it is canceled.
func chartDays(tasks []core.Task, names *nameLookup, start, end, now time.Time) []chartDay {
	var days []chartDay
	for date := start; !date.After(end); date = date.AddDate(0, 0, 1) {
		eod := date.AddDate(0, 0, 1).UnixMilli()
		row := chartDay{Date: date.Format(time.DateOnly)}
		if date.After(now) {
			days = append(days, chartDay{Date: row.Date, Scope: -1})
			continue
		}
		for _, t := range tasks {
			if t.CreatedAt >= eod || names.statuses[t.StatusID].Category == core.CatCanceled && t.CanceledAt < eod {
				continue
			}
			points := names.projects[t.ProjectID].Settings.Points(t)
			row.Scope++
			row.Points += points
			done := t.CompletedAt != 0 && t.CompletedAt < eod
			if done || t.StartedAt != 0 && t.StartedAt < eod {
				row.Started++
				row.PointsStarted += points
			}
			if done {
				row.Done++
				row.PointsDone += points
			}
		}
		days = append(days, row)
	}
	return days
}
