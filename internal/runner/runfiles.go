// A run's files. They belong to one claim of the run: runs/<run>_<claim>/,
// so a run claimed again (after its claim lapsed) has files of its own,
// and the clean-up of the old claim cannot touch the new one's. Both ids
// are checked to be ids wherever they come in and again before anything
// is removed: a name that is not one is never a path.
//
//	record.json  the run and its program (runRecord), written before the program starts
//	end.json     the run's end (runEnd), written before it is sent, kept until the server took it
//	folder       the run's folder's identity and path, a line each: known even when the record cannot be read
//	closed       why the run's folder stays closed: something about the run could not be told

package runner

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

// runKey names a run's files: the run and its claim.
type runKey struct{ run, claim string }

// newRunKey is the key of a run's claim; an error when either is not an
// id.
func newRunKey(run, claim string) (runKey, error) {
	if !id.Valid(run) || !id.Valid(claim) {
		return runKey{}, fmt.Errorf("the run %q or its claim %q is not an id", run, claim)
	}
	return runKey{run, claim}, nil
}

func (k runKey) name() string { return k.run + "_" + k.claim }

// parseRunKey reads a run folder's name.
func parseRunKey(name string) (runKey, bool) {
	run, claim, ok := strings.Cut(name, "_")
	if !ok {
		return runKey{}, false
	}
	k, err := newRunKey(run, claim)
	return k, err == nil
}

const (
	recordName = "record.json"
	endName    = "end.json"
	closedName = "closed"
	folderName = "folder"
	// goingPrefix marks a run folder being removed: renamed first, so a
	// clean-up cut short leaves either the whole run or none of it.
	goingPrefix = ".going-"
)

func runsDir(dir string) string { return filepath.Join(dir, "runs") }

func (k runKey) dir(dir string) string    { return filepath.Join(runsDir(dir), k.name()) }
func (k runKey) record(dir string) string { return filepath.Join(k.dir(dir), recordName) }
func (k runKey) end(dir string) string    { return filepath.Join(k.dir(dir), endName) }
func (k runKey) closed(dir string) string { return filepath.Join(k.dir(dir), closedName) }
func (k runKey) folder(dir string) string { return filepath.Join(k.dir(dir), folderName) }

// readRecord reads a run's record. One that cannot be read still gives
// its folder, from the folder file.
func readRecord(dir string, k runKey) (runRecord, error) {
	var rec runRecord
	err := system.ReadJSONFile(k.record(dir), &rec)
	if err != nil {
		rec = runRecord{}
		if raw, ferr := system.ReadFile(k.folder(dir)); ferr == nil {
			rec.FolderID, rec.Folder, _ = strings.Cut(string(raw), "\n")
		}
	}
	return rec, err
}

// openRuns are the run folders in the runner's folder: running now, or
// left for the next serve to finish. A runs folder that cannot be read is
// an error, never no runs; a name that is not a run's is passed over.
func openRuns(dir string) ([]runKey, error) {
	entries, err := os.ReadDir(runsDir(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the runs folder %s cannot be read: %w", runsDir(dir), err)
	}
	var out []runKey
	for _, e := range entries {
		if k, ok := parseRunKey(e.Name()); ok && e.IsDir() {
			out = append(out, k)
		}
	}
	return out, nil
}

// dropRunFiles removes a run's files: renamed away first, then removed.
func dropRunFiles(dir string, k runKey) error {
	if _, err := newRunKey(k.run, k.claim); err != nil {
		return err
	}
	going := filepath.Join(runsDir(dir), goingPrefix+k.name())
	if err := os.Rename(k.dir(dir), going); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return os.RemoveAll(going)
}

// removeGoing finishes the removals a runner that stopped cut short.
func removeGoing(dir string) {
	entries, _ := os.ReadDir(runsDir(dir)) // none: nothing to finish
	for _, e := range entries {
		if name, ok := strings.CutPrefix(e.Name(), goingPrefix); ok {
			if _, ok := parseRunKey(name); ok {
				_ = os.RemoveAll(filepath.Join(runsDir(dir), e.Name())) // not removed: removed next time
			}
		}
	}
}

// keptRefused is how many end reports the server refused are kept.
const keptRefused = 20

// keepRefused moves a run's files to refused/, where the last keptRefused
// stay for a person to look at.
func keepRefused(dir string, k runKey) error {
	if _, err := newRunKey(k.run, k.claim); err != nil {
		return err
	}
	refused := filepath.Join(dir, "refused")
	if err := os.MkdirAll(refused, 0o700); err != nil {
		return err
	}
	if err := os.Rename(k.dir(dir), filepath.Join(refused, k.name())); err != nil {
		return err
	}
	entries, err := os.ReadDir(refused)
	if err != nil {
		return nil //nolint:nilerr // kept; the older ones go next time
	}
	type kept struct {
		name string
		at   time.Time
	}
	var all []kept
	for _, e := range entries {
		if info, err := e.Info(); err == nil {
			if _, ok := parseRunKey(e.Name()); ok {
				all = append(all, kept{e.Name(), info.ModTime()})
			}
		}
	}
	slices.SortFunc(all, func(a, b kept) int { return b.at.Compare(a.at) })
	for _, old := range all[min(len(all), keptRefused):] {
		_ = os.RemoveAll(filepath.Join(refused, old.name)) // not removed: removed next time
	}
	return nil
}
