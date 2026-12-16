// What a person's commands see of the runs on this computer, and do to
// them: quadit runner status, clear and forget.

package runner

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// RunLook is a run's files as a person's command sees them.
type RunLook struct {
	Run   string
	Task  string
	Agent string // the agent's handle, when known
	Since string // when this computer claimed it (RFC 3339), when known
	Label string // its folder's, when known
	// Is is where the run is, in one stable word (RunWorking…); State
	// says it in words.
	Is string
	// State says where the run is: working (or left working by a runner
	// that stopped), ending (its end not delivered yet), closed (with
	// why), or another computer's.
	State string
	// Closed is a run left as it is until a person clears it: its folder
	// stays closed meanwhile.
	Closed bool
}

// Where a run whose files are here is (RunLook.Is).
const (
	RunWorking          = "working"           // its program works, or did when a runner stopped
	RunWaiting          = "waiting"           // for its folder, or did when a runner stopped
	RunEnding           = "ending"            // its end written, not delivered yet
	RunProgramEnded     = "program_ended"     // its program ended, its end not written: the next serve ends it
	RunClosed           = "closed"            // left as it is, its folder closed, until a person clears it
	RunUnreadable       = "unreadable"        // its record cannot be read
	RunAnotherComputers = "another_computers" // of another computer, or host, sharing this home: left alone
)

// LookAtRuns are the runs whose files are in the runner's folder dir, of
// the computer whose machine id is machine.
func LookAtRuns(dir, machine string) ([]RunLook, error) {
	keys, err := openRuns(dir)
	if err != nil {
		return nil, err
	}
	looks := make([]RunLook, 0, len(keys))
	for _, k := range keys {
		look := RunLook{Run: k.run}
		rec, recErr := readRecord(dir, k)
		look.Task, look.Agent, look.Since, look.Label = rec.Task, rec.Agent, rec.Claimed, cmp.Or(rec.Label, rec.Folder)
		var c closedRun
		closedErr := readJSONFile(k.closed(dir), &c)
		_, endErr := os.Stat(k.end(dir))
		switch {
		case !errors.Is(closedErr, fs.ErrNotExist):
			look.Closed, look.Is = true, RunClosed
			look.State = "closed: " + c.Reason
			if closedErr != nil {
				look.State = "closed: its closed file cannot be read"
			}
		case recErr == nil && (rec.Machine != machine || rec.Host != hostName()):
			look.Is, look.State = RunAnotherComputers, "another computer's: left alone"
		case endErr == nil:
			look.Is, look.State = RunEnding, "ending: its end is not delivered yet"
		case recErr != nil:
			look.Is, look.State = RunUnreadable, "its record cannot be read: "+recErr.Error()
		case rec.FolderID != "" && !rec.Holding && rec.PID != 0:
			look.Is, look.State = RunProgramEnded, "its program ended and let its folder go; its end is not written down"
		case rec.FolderID != "" && !rec.Holding:
			look.Is, look.State = RunWaiting, "waiting for its folder, or left waiting by a runner that stopped"
		default:
			look.Is, look.State = RunWorking, "working, or left working by a runner that stopped"
		}
		looks = append(looks, look)
	}
	return looks, nil
}

// BusyWords say why a busy folder (BusyFolders) is closed, after its
// label.
const BusyWords = "something from an earlier run still works in it; a run there waits until it ends"

// BusyFolders are the setup's folders whose lock is held while no run
// whose files are here holds it (one waiting for it does not): something from an earlier run still
// works there (the program and what it started inherit the lock).
func BusyFolders(dir string, s Setup) []LocalFolder {
	keys, _ := openRuns(dir) // an unreadable runs folder is said on its own
	working := map[string]bool{}
	for _, k := range keys {
		if rec, _ := readRecord(dir, k); rec.FolderID != "" && rec.Holding {
			working[rec.FolderID] = true
		}
	}
	var busy []LocalFolder
	for _, f := range s.Folders {
		if f.Identity == "" || working[f.Identity] {
			continue
		}
		lock, err := folderLock(dir, f.Identity)
		if err != nil {
			continue
		}
		if errors.Is(tryLock(lock), errLocked) {
			busy = append(busy, f)
		}
		lock.Close()
	}
	return busy
}

// ClearRun removes the files of run, which a person looked at, and opens
// a folder it kept closed: of its one claim here, or of the claim named
// when it has several (the others' files, a pending end among them, stay
// as they are). While a runner serves the computer, only a closed claim's
// files go. A claim whose program still runs, surely its own, is never
// cleared: stop it first.
func ClearRun(dir, run, claim string) error {
	keys, err := openRuns(dir)
	if err != nil {
		return err
	}
	var mine, all []runKey
	for _, k := range keys {
		if k.run == run {
			all = append(all, k)
			if claim == "" || k.claim == claim {
				mine = append(mine, k)
			}
		}
	}
	if claim == "" && len(all) > 1 {
		claims := make([]string, len(all))
		for i, k := range all {
			claims[i] = k.claim
		}
		return fmt.Errorf("run %s has %d claims here (%s): name the one to clear: quadit runner clear %s CLAIM", run, len(all), strings.Join(claims, ", "), run)
	}
	if len(mine) == 0 {
		// A folder the run kept closed, of the claim named if one is,
		// something of its program perhaps still running there, opens: the
		// person looked.
		stuck, err := clearStuck(dir, run, claim)
		if err != nil {
			return err
		}
		switch {
		case stuck:
			return nil
		case claim != "":
			return fmt.Errorf("run %s has no claim %s on this computer", run, claim)
		}
		return fmt.Errorf("no run %s has files on this computer", run)
	}
	held, err := takeServeLock(dir)
	serving := errors.Is(err, ErrAnotherServes)
	if err != nil && !serving {
		return err
	}
	if held != nil {
		defer held.Close()
	}
	for _, k := range mine {
		if anotherHosts(dir, k) {
			return fmt.Errorf("the files of run %s were written by another computer sharing this home folder: left alone; clear it there", run)
		}
		if _, err := os.Stat(k.closed(dir)); serving && err != nil {
			return fmt.Errorf("a runner serves this computer and run %s is not closed: it finishes the run itself", run)
		}
		var rec runRecord
		if readJSONFile(k.record(dir), &rec) == nil && checkProcess(rec.PID, rec.Started) == processOurs {
			return fmt.Errorf("the program of run %s still runs (pid %d): stop it, then clear the run", run, rec.PID)
		}
	}
	for _, k := range mine {
		// Its folder kept closed opens only once its files may go.
		if _, err := clearStuck(dir, run, k.claim); err != nil {
			return err
		}
		if err := dropRunFiles(dir, k); err != nil {
			return err
		}
	}
	return nil
}

// StopLeftPrograms stops the program of each run whose files are here and
// that still runs, surely its own, and what a stuck record names (quadit
// runner forget --force, which then forgets them unreported). It gives
// what it could not stop, or not tell, in words: a runs folder or a
// record that cannot be read among them.
func StopLeftPrograms(dir, machine string) []string {
	var left []string
	keys, err := openRuns(dir)
	if err != nil {
		left = append(left, err.Error())
	}
	for _, k := range keys {
		var rec runRecord
		if err := readJSONFile(k.record(dir), &rec); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				left = append(left, fmt.Sprintf("run %s: its record cannot be read (%v), so whether its program still runs cannot be told", k.run, err))
			}
			continue
		}
		if rec.Machine != machine || rec.Host != hostName() || (rec.PID == 0 && rec.Started == "") {
			continue
		}
		group := leftGroup(rec.PID, rec.Started)
		l := defaultLadders()
		switch group.check() {
		case processOurs:
			if !l.ladder(group, l.infra, nil, nil) {
				left = append(left, fmt.Sprintf("run %s: its program (pid %d) could not be stopped", k.run, rec.PID))
			}
		case processUnknown:
			left = append(left, fmt.Sprintf("run %s: whether its program (pid %d) still runs cannot be told", k.run, rec.PID))
		case processAbsent, processOthers:
		}
		group.release()
	}
	stuck, err := stuckRuns(dir)
	if err != nil {
		left = append(left, err.Error())
	}
	for _, st := range stuck {
		if st.Host != hostName() || !st.left() {
			continue
		}
		group := stuckGroup(st.PID, st.Started)
		l := defaultLadders()
		if !l.ladder(group, l.infra, nil, nil) {
			left = append(left, fmt.Sprintf("run %s: something of its program (group %d) could not be stopped", st.Run, st.PID))
		}
		group.release()
	}
	return left
}
