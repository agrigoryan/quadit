// A folder kept closed because something of a run's program may still
// run in it: its ladder did not finish. The run ends (failed,
// interrupted), and a stuck record beside the folder's lock, outside the
// run's own files that clean-up removes, keeps the folder closed across
// restarts: until the processes of the group it names are gone (looked at
// when serve starts and before each run in that folder), or a person
// clears it (quadit runner clear RUN).

package runner

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// stuckRun is a folder's stuck record.
type stuckRun struct {
	Format  int    `json:"format"`
	Machine string `json:"machine"`
	Host    string `json:"host"`
	Folder  string `json:"folder"` // its identity
	Label   string `json:"label"`
	Run     string `json:"run"`
	Claim   string `json:"claim"`
	Task    string `json:"task"`
	PID     int    `json:"pid"`   // the group's id: its leader's pid
	Started string `json:"start"` // the leader's start
}

func stuckPath(dir, identity string) string { return folderState(dir, identity) + ".stuck" }

// writeStuck writes a folder's stuck record.
func writeStuck(dir string, st stuckRun) error {
	st.Format = recordFormat
	return writeJSONFile(stuckPath(dir, st.Folder), st)
}

// stuckRuns are the stuck records in dir; one that cannot be read keeps
// its folder closed all the same, by the name it has.
func stuckRuns(dir string) ([]stuckRun, error) {
	// Listed, never matched as a pattern: a folder whose name holds [ or *
	// is read as it is, and a folder that cannot be read says so.
	entries, err := os.ReadDir(filepath.Join(dir, "locks"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the locks folder cannot be read: %w", err)
	}
	out := make([]stuckRun, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".stuck") {
			continue
		}
		p := filepath.Join(dir, "locks", e.Name())
		var st stuckRun
		if err := readJSONFile(p, &st); err != nil {
			return out, fmt.Errorf("the stuck record %s cannot be read: %w", p, err)
		}
		out = append(out, st)
	}
	return out, nil
}

// stuckOver is the stuck record of a folder, if there is one: when it
// names processes surely gone, it is removed and none is given.
func stuckOver(dir, identity string) (stuckRun, bool, error) {
	var st stuckRun
	err := readJSONFile(stuckPath(dir, identity), &st)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return st, false, nil
	case err != nil:
		return st, true, err
	case st.Host != hostName():
		return st, false, nil // another host's, sharing the home: not this one's to keep or remove
	case !st.left():
		return st, false, os.Remove(stuckPath(dir, identity))
	}
	return st, true, nil
}

// left reports whether something of the group may still run: its leader
// still the process recorded, or, its leader gone in this boot, the group's
// id with members (leftMembers). Gone only when surely gone: the pid
// another's, or the leader gone in another boot.
func (st stuckRun) left() bool {
	g := leftGroup(st.PID, st.Started)
	defer g.release()
	switch g.check() {
	case processOurs, processUnknown:
		return true
	case processOthers:
		return false // the pid is another's: no group of that id was left
	}
	pids, err := leftMembers(st.PID, st.Started)
	return err != nil || len(pids) > 0
}

// words say what keeps the folder closed, and what to do.
func (st stuckRun) words() string {
	return fmt.Sprintf("%s stays closed: something of run %s (%s, pid %d) may still run in it; it opens once that ended, or after you looked: quadit runner clear %s",
		st.Label, st.Run, st.Task, st.PID, st.Run)
}

// otherHostWords say a folder kept closed by another host sharing the
// home.
func (st stuckRun) otherHostWords() string {
	return fmt.Sprintf("%s: kept closed by another computer sharing this folder (%s): left alone", st.Label, st.Host)
}

// StuckLeft says each folder kept closed on this host by something of a
// run's program that may still run: what forget, without --force, does
// not forget.
func StuckLeft(dir string) ([]string, error) {
	all, err := stuckRuns(dir)
	var out []string
	for _, st := range all {
		if st.Host == hostName() && st.left() {
			out = append(out, st.words())
		}
	}
	return out, err
}

// StuckFolders say each folder kept closed by something of a run's
// program that may still run (quadit runner status).
func StuckFolders(dir string) []string {
	all, err := stuckRuns(dir)
	out := make([]string, 0, len(all)+1)
	for _, st := range all {
		switch {
		case st.Host != hostName():
			out = append(out, st.otherHostWords())
		case st.left():
			out = append(out, st.words())
		}
	}
	if err != nil {
		out = append(out, err.Error())
	}
	return out
}

// clearStuck removes the stuck records naming run, and claim when given;
// it says whether there was any.
func clearStuck(dir, run, claim string) (bool, error) {
	all, err := stuckRuns(dir)
	if err != nil {
		return false, err
	}
	found := false
	for _, st := range all {
		if st.Run == run && (claim == "" || st.Claim == claim) && st.Host == hostName() {
			found = true
			if err := os.Remove(stuckPath(dir, st.Folder)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return found, err
			}
		}
	}
	return found, nil
}

// sayStuck says, as serve starts, each folder kept closed; a record of
// processes gone is removed.
func (s *serving) sayStuck() {
	all, err := stuckRuns(s.cfg.Dir)
	if err != nil {
		s.say("", "%v: its folder stays closed", err)
	}
	for _, st := range all {
		if st.Host != hostName() {
			s.say(st.Task, "a stuck record of run %s was written on another computer (%s): left alone", st.Run, st.Host)
			continue
		}
		if _, ok, err := stuckOver(s.cfg.Dir, st.Folder); ok || err != nil {
			s.say(st.Task, "the folder %s", strings.TrimSpace(st.words()))
		}
	}
}
