package runner

import (
	"cmp"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/place"
)

// sessionMarks are the session files as the last run left them, by
// session: a file changed since, and lately, is being written by
// something else (a person going on with the session in a terminal).
// Kept in memory while the runner runs: the session row is where they
// belong (§2.3), which the seam does not carry yet.
type sessionMarks struct {
	mu    sync.Mutex
	marks map[string]place.FileMark
}

func newSessionMarks() *sessionMarks { return &sessionMarks{marks: map[string]place.FileMark{}} }

// maxMarks is how many sessions are marked at most: the oldest go.
const maxMarks = 200

// get is the mark of session, if any.
func (m *sessionMarks) get(session string) (place.FileMark, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mark, ok := m.marks[session]
	return mark, ok
}

// set marks the session's file as it is now; a file not there unmarks it.
func (m *sessionMarks) set(session, file string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if st, err := os.Stat(file); err == nil {
		m.marks[session] = place.FileMark{MTime: st.ModTime().UnixMilli(), Size: st.Size()}
	} else {
		delete(m.marks, session)
	}
	if len(m.marks) > maxMarks {
		keys := slices.SortedFunc(maps.Keys(m.marks), func(a, b string) int { return cmp.Compare(m.marks[a].MTime, m.marks[b].MTime) })
		for _, k := range keys[:len(m.marks)-maxMarks] {
			delete(m.marks, k)
		}
	}
}

// sessionPlans are the agents' to-do lists by session, as each session's
// last run left it: the program keeps its list in its session, so a
// resumed one goes on from it. The lists written last are kept, 200 at
// most and maxPlansBytes of their entries at most; in memory, as the
// marks are.
type sessionPlans struct {
	mu    sync.Mutex
	plans map[string]keptPlan
}

func newSessionPlans() *sessionPlans { return &sessionPlans{plans: map[string]keptPlan{}} }

// maxPlansBytes bounds the lists kept: one list at its bound is smaller.
const maxPlansBytes = 4 << 20

// keptPlan is a session's list, and when it was written.
type keptPlan struct {
	At    int64 // Unix milliseconds
	Tasks []agent.PlanTask
}

// get is the list session's last run left, at most MaxPlan entries.
func (p *sessionPlans) get(session string) []agent.PlanTask {
	p.mu.Lock()
	defer p.mu.Unlock()
	tasks := p.plans[session].Tasks
	return tasks[:min(len(tasks), agent.MaxPlan)]
}

// set keeps session's list as it is now.
func (p *sessionPlans) set(session string, tasks []agent.PlanTask, now time.Time) {
	if session == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.plans[session] = keptPlan{At: now.UnixMilli(), Tasks: slices.Clone(tasks[:min(len(tasks), agent.MaxPlan)])}
	size := 0
	for i, k := range slices.SortedFunc(maps.Keys(p.plans), func(a, b string) int { return cmp.Compare(p.plans[b].At, p.plans[a].At) }) {
		for _, task := range p.plans[k].Tasks {
			size += len(task.ID) + len(task.Subject) + len(task.Status) + 48
		}
		if k != session && (i >= 200 || size > maxPlansBytes) {
			delete(p.plans, k) // newest first: what is let go of is older
		}
	}
}

// keptLogs is how many runs' logs are kept.
const keptLogs = 20

// pruneLogs removes the logs of all but the last keptLogs runs in dir.
func pruneLogs(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type logFile struct {
		name string
		at   time.Time
	}
	var files []logFile
	for _, e := range entries {
		if info, err := e.Info(); err == nil && strings.HasSuffix(e.Name(), ".log") {
			files = append(files, logFile{e.Name(), info.ModTime()})
		}
	}
	slices.SortFunc(files, func(a, b logFile) int { return b.at.Compare(a.at) })
	for _, f := range files[min(len(files), keptLogs):] {
		_ = os.Remove(filepath.Join(dir, f.name)) // a log not removed is removed next time
	}
}
