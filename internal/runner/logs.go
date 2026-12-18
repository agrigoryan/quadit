package runner

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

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
