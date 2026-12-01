// The dashboard's epics part: each epic's progress, and whether it is at risk.

package server

import (
	"sort"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
)

// epicProgress is one epic with how far along it is.
type epicProgress struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Project  string `json:"project"`
	State    string `json:"state"`
	Lead     string `json:"lead,omitempty"`
	TargetOn string `json:"target_on,omitempty"`
	Total    int    `json:"total"`
	Done     int    `json:"done"`
	Started  int    `json:"started"`
	// Points and PointsOK, its points and those done, are there (0
	// included) exactly when points are shown for it: when one of its tasks
	// is in a project that estimates.
	Points   *int `json:"points,omitempty"`
	PointsOK *int `json:"points_done,omitempty"`
	// AtRisk: the target date is close or past and work is left, or nothing
	// has moved in two weeks.
	AtRisk string `json:"at_risk,omitempty"`
	// AtRiskCode names the reason for programs: past_target, due_soon, stalled.
	AtRiskCode string `json:"at_risk_code,omitempty"`
}

// epicProgressOf is the epics a dashboard covers with their progress
// (progressOf), leaving out canceled epics.
func epicProgressOf(scope dashboardScope) []epicProgress {
	names := scope.names
	tasksOf := map[string][]core.Task{}
	for _, t := range scope.tasks {
		tasksOf[t.EpicID] = append(tasksOf[t.EpicID], t)
	}
	var epics []epicProgress
	for _, epic := range names.epics {
		if epic.DeletedAt != 0 || !scope.covers.canProject(epic.ProjectID) || epic.State == core.EpicCanceled {
			continue
		}
		epics = append(epics, progressOf(epic, tasksOf[epic.ID], names, scope.now))
	}
	sort.Slice(epics, func(i, j int) bool { return epicBefore(epics[i], epics[j]) })
	return epics
}

// progressOf is how far along an epic is, as of now, from its tasks: the
// tasks and points done and started, leaving out canceled tasks, and
// whether it is at risk. It has points (core's Points) when one of its
// tasks is in a project that estimates.
func progressOf(epic core.Epic, tasks []core.Task, names *nameLookup, now time.Time) epicProgress {
	progress := epicProgress{ID: epic.ID, Name: epic.Name, Project: names.projects[epic.ProjectID].Key, State: epic.State, Lead: names.handle(epic.LeadID), TargetOn: epic.TargetOn}
	var lastMove int64
	points, pointsDone, shown := 0, 0, false
	for _, t := range tasks {
		category := names.statuses[t.StatusID].Category
		if category == core.CatCanceled {
			continue
		}
		settings := names.projects[t.ProjectID].Settings
		shown = shown || settings.Estimating()
		points += settings.Points(t)
		progress.Total++
		switch category {
		case core.CatDone:
			progress.Done++
			pointsDone += settings.Points(t)
		case core.CatStarted:
			progress.Started++
		}
		lastMove = max(lastMove, t.UpdatedAt)
	}
	if shown {
		progress.Points, progress.PointsOK = &points, &pointsDone
	}
	markAtRisk(&progress, lastMove, now)
	return progress
}

// epicBefore orders epics: those with a target date first, the nearest
// first, then by name, and by id where even the names are the same, so the
// same dashboard lists them in the same order every time.
func epicBefore(a, b epicProgress) bool {
	if (a.TargetOn == "") != (b.TargetOn == "") {
		return a.TargetOn != ""
	}
	if a.TargetOn != b.TargetOn {
		return a.TargetOn < b.TargetOn
	}
	if a.Name != b.Name {
		return a.Name < b.Name
	}
	return a.ID < b.ID
}

// markAtRisk says on an epic why it is at risk, if it is, as of now.
// lastMove is when one of its tasks last changed.
func markAtRisk(progress *epicProgress, lastMove int64, now time.Time) {
	today := now.UTC().Format(time.DateOnly)
	soon := now.UTC().AddDate(0, 0, 7).Format(time.DateOnly)
	left := progress.Total - progress.Done
	switch {
	case progress.State == core.EpicDone || left == 0:
	case progress.TargetOn != "" && progress.TargetOn < today:
		progress.AtRisk, progress.AtRiskCode = "past its target date", "past_target"
	case progress.TargetOn != "" && progress.TargetOn <= soon && progress.Done*2 < progress.Total:
		progress.AtRisk, progress.AtRiskCode = "due within a week and less than half done", "due_soon"
	case progress.State == core.EpicActive && lastMove != 0 && now.UnixMilli()-lastMove > (14*24*time.Hour).Milliseconds():
		progress.AtRisk, progress.AtRiskCode = "nothing has moved in two weeks", "stalled"
	}
}
