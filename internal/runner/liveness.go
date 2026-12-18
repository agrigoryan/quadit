// Whether a runner serves this computer, told without taking anything: a
// runner holding the serve lock writes down its own process (its pid and
// the kernel's start of it, as a program's is recorded), and removes the
// record when it stops. quadit runner status reads the record and asks
// the kernel whether that very process still runs: it takes no lock and
// creates no file, so a status polled while serve starts never stands in
// its way, and a runner killed hard (its record left) is not said to
// serve.

package runner

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/system"
)

// servingFile is the record of the runner serving, beside serve.lock.
const servingFile = "serving.json"

// servingRecord is that record.
type servingRecord struct {
	Format int    `json:"format"`
	Host   string `json:"host"`  // hostName: a record of another host sharing the home cannot be looked at here
	PID    int    `json:"pid"`   // the runner's own process
	Start  string `json:"start"` // its start, as the kernel keeps it (ProcessStart)
	Since  string `json:"since"` // when it began to serve (RFC 3339)
}

// writeServing writes down this process as the runner serving dir; it is
// called with the serve lock held.
func writeServing(dir string, now time.Time) error {
	start, err := system.ProcessStart(os.Getpid())
	if err != nil {
		return err
	}
	return system.WriteJSONFile(filepath.Join(dir, servingFile), servingRecord{Format: recordFormat, Host: hostName(), PID: os.Getpid(), Start: start,
		Since: now.UTC().Format(time.RFC3339)})
}

// dropServing removes the record, before the serve lock is let go.
func dropServing(dir string) {
	_ = os.Remove(filepath.Join(dir, servingFile)) // none: nothing to remove; another error: the record names a process that ends with us
}

// ServingNow says whether a runner serves the computer whose runner's
// folder is dir: its record names a process that still runs, the very one
// (or one that cannot be told apart, or of another host sharing the home,
// which cannot be looked at). It takes nothing and creates nothing.
func ServingNow(dir string) (bool, error) {
	var rec servingRecord
	err := system.ReadJSONFile(filepath.Join(dir, servingFile), &rec)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	case rec.Host != hostName():
		return true, nil
	}
	switch system.CheckProcess(rec.PID, rec.Start) {
	case system.ProcessAbsent, system.ProcessOthers:
		return false, nil // a runner that stopped without removing it: killed, or its system restarted
	}
	return true, nil
}
