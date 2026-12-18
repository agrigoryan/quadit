// Recovery: what an earlier runner left on disk, finished before this one
// claims anything. Every program left running is stopped first, and every
// end written down, before anything is sent; the sending goes on beside
// the new runs. Only a process that is still the very one a record names
// is ever signaled. A run that cannot be told about (its record or its
// end unreadable, its program neither gone nor surely its own, its end
// not written down) is left as it is: its files stay, its folder stays
// closed, other folders keep working, and serve and status say what and
// where until a person clears it (quadit runner clear RUN). A run of
// another computer (a runner folder shared or copied) is left alone and
// said.

package runner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// closedRun is a run whose folder stays closed, and why (the closed file).
type closedRun struct {
	Run    string `json:"run"`
	Key    string `json:"key,omitempty"`    // its task's key, or its chat's (C-N)
	Folder string `json:"folder,omitempty"` // the folder's identity; none: not known (its program, if any lives, holds its folder's lock all the same)
	Label  string `json:"label,omitempty"`
	Reason string `json:"reason"`
}

// leftRun is a run an earlier runner left working, its program stopped.
type leftRun struct {
	key runKey
	rec runRecord
}

// recoverLeft finishes the runs left on disk: their programs stopped and
// their ends written down, then their ends sent beside the runs to come.
// It returns once nothing left runs that is not closed, or ctx ended; a
// runs folder that cannot be read is an error: nothing is served then.
func (s *serving) recoverLeft(ctx context.Context) error {
	removeGoing(s.cfg.Dir)
	s.sayStuck()
	keys, err := openRuns(s.cfg.Dir)
	if err != nil {
		// Nothing of it is known: what an earlier run left there may still
		// work in a folder, so nothing is served until it can be read.
		return fmt.Errorf("THE RUNS IN %s CANNOT BE READ (%w): nothing is served until they can be; look at it, then start quadit runner serve again",
			runsDir(s.cfg.Dir), err)
	}
	var ends []runKey
	var working []leftRun
	for _, k := range keys {
		if c, ok := s.readClosed(k); ok {
			s.say(c.Key, "run %s left by an earlier start is closed (%s): its folder stays closed; once you looked: quadit runner clear %s", k.run, c.Reason, k.run)
			continue
		}
		rec, recErr := readRecord(s.cfg.Dir, k)
		_, endErr := os.Stat(k.end(s.cfg.Dir))
		switch {
		case endErr != nil && !errors.Is(endErr, fs.ErrNotExist):
			s.closeRun(k, rec, "its end cannot be looked at: "+endErr.Error())
			continue
		case recErr != nil:
			s.closeRun(k, rec, "its record cannot be read: "+recErr.Error())
			continue
		case rec.Format != recordFormat:
			s.closeRun(k, rec, fmt.Sprintf("its record is of another version of Quadit (format %d)", rec.Format))
			continue
		case rec.Machine == "" || rec.Run != k.run || rec.Claim != k.claim:
			s.closeRun(k, rec, "its record does not say whose run it is, or names another")
			continue
		case rec.Machine != s.machine || rec.Host != hostName():
			s.say(rec.Key, "run %s in %s was written on another computer (%s): left alone", k.run, k.dir(s.cfg.Dir), cmp.Or(rec.Host, "its name not said"))
			continue
		}
		// Its program, if it still runs, is stopped first, whether its end
		// was written or not.
		if !s.stopLeft(k, rec) {
			continue
		}
		if endErr == nil {
			ends = append(ends, k)
			continue
		}
		working = append(working, leftRun{k, rec})
	}
	for _, left := range working {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if s.endLeft(ctx, left) {
			ends = append(ends, left.key)
		}
	}
	for _, k := range ends {
		pending, err := s.readEnd(k)
		if err != nil {
			rec, _ := readRecord(s.cfg.Dir, k) // for its task and folder, when it says them
			if pending.Machine != "" && (pending.Machine != s.machine || pending.Host != hostName()) {
				s.say("", "run %s in %s was written on another computer: left alone", k.run, k.dir(s.cfg.Dir))
				continue
			}
			s.closeRun(k, rec, "its end cannot be read: "+err.Error())
			continue
		}
		s.say("", "run %s left by an earlier start: reporting it %s", k.run, endWords(pending.End))
	}
	return ctx.Err()
}

// stopLeft stops the program a run left running, when it is still the
// very process recorded. It says whether the run can be ended; when not,
// the run is closed.
func (s *serving) stopLeft(k runKey, rec runRecord) bool {
	if rec.PID == 0 && rec.Started == "" {
		return true // its program never started
	}
	group := system.LeftGroup(rec.PID, rec.Started)
	defer group.Release()
	switch group.Check() {
	case system.ProcessOthers:
		return true // the pid is another's: no group of that id was left
	case system.ProcessAbsent:
		// Its leader gone: what is left of its group in this boot cannot
		// be told to be its, so it is never signaled, and keeps the
		// folder closed until a person looked.
		pids, err := system.LeftMembers(rec.PID, rec.Started)
		switch {
		case err != nil:
			s.closeRun(k, rec, fmt.Sprintf("its program (pid %d) is gone, and whether something of its group still runs cannot be told (%v)", rec.PID, err))
			return false
		case len(pids) > 0:
			s.closeRun(k, rec, fmt.Sprintf("its program (pid %d) is gone, but processes of its group are left (pids %s): they cannot be told to be its, so they are not stopped; quadit runner clear %s once you looked",
				rec.PID, system.JoinPIDs(pids), k.run))
			return false
		}
		return true
	case system.ProcessOurs:
		s.say(rec.Key, "run %s: stopping its program (pid %d), left running by an earlier start", k.run, rec.PID)
		if s.times.ladders.Ladder(group, s.times.ladders.Infra, nil) {
			return true
		}
		s.closeRun(k, rec, fmt.Sprintf("its program (pid %d) could not be stopped", rec.PID))
	default:
		s.closeRun(k, rec, fmt.Sprintf("whether its program (pid %d) still runs cannot be told", rec.PID))
	}
	return false
}

// endLeft writes down the end of a run left working, its program gone: one
// short look at the server first, so a stop a member asked meanwhile ends
// it stopped, and a run the server no longer gives this computer is
// dropped. It says whether there is an end to send.
func (s *serving) endLeft(ctx context.Context, left leftRun) bool {
	k, rec := left.key, left.rec
	lookCtx, cancel := context.WithTimeout(ctx, s.times.probeWithin)
	w, err := s.srv.Watch(lookCtx, k.run, k.claim, 0)
	cancel()
	if errors.Is(err, wire.ErrNotYours) || (err == nil && w.Ended) {
		s.computerGone(err)
		if !plainlyGone(err) {
			s.keepAside(k, rec.Key, fmt.Sprintf("left by an earlier start, the server no longer knows it as this computer's (%v)", err))
			return false
		}
		s.say(rec.Key, "run %s left by an earlier start is no longer this computer's: dropped", k.run)
		s.dropRun(k)
		return false
	}
	pending := runEnd{Format: recordFormat, Machine: s.machine, Host: hostName(), Run: k.run, Claim: k.claim,
		End: wire.Ended{ID: id.New(), State: wire.StateFailed, Reason: wire.ReasonInterrupted, Final: "Quadit stopped on " + s.readSetup().Name + " while this run worked."}}
	if err == nil && w.Stop {
		pending.End = wire.Ended{ID: pending.End.ID, State: wire.StateStopped}
	}
	if rec.Accepted != nil && !rec.AcceptSent {
		pending.Accept = rec.Accepted
	}
	if rec.Accepted != nil && rec.Session != "" {
		pending.End.SessionState = wire.SessionOK
	}
	pending.End.Tree = s.leftTree(ctx, rec.Worktree)
	if err := system.WriteJSONFile(k.end(s.cfg.Dir), pending); err != nil {
		s.closeRun(k, rec, "its end could not be written down: "+err.Error())
		return false
	}
	return true
}

// leftTree is what the worktree of a run left holds, in worktree mode;
// nil in place, or when it cannot be read.
func (s *serving) leftTree(ctx context.Context, path string) *wire.Tree {
	if path == "" {
		return nil
	}
	w, err := place.ReadWorktree(path)
	if err != nil {
		return nil
	}
	t, _, err := place.ReadTree(ctx, place.GitCall{Dir: w.Path, Env: s.env}, w.Branch, w.BaseRef, true)
	if err != nil {
		return nil
	}
	if err := recordHead(w.Path, t.Head); err != nil {
		s.say(w.Key, "the head of its worktree could not be written down: %v", err)
	}
	return &t
}

// closeRun leaves a run as it is and keeps its folder closed, saying why
// and what to do; written down beside its files, so serve and status see
// it after a restart, and kept here when it cannot be.
func (s *serving) closeRun(k runKey, rec runRecord, reason string) {
	c := closedRun{Run: k.run, Key: rec.Key, Folder: rec.FolderID, Label: cmp.Or(rec.Label, rec.Folder), Reason: reason}
	s.localMu.Lock()
	if s.closedRuns == nil {
		s.closedRuns = map[runKey]closedRun{}
	}
	s.closedRuns[k] = c
	s.localMu.Unlock()
	if err := system.WriteJSONFile(k.closed(s.cfg.Dir), c); err != nil {
		// Kept closed in this runner only: the next start would not know.
		reason += "; and this could not be written down: " + err.Error()
		defer s.notKeptClosed(fmt.Errorf("run %s: %w", k.run, err))
	}
	where := "its folder is not known (one something of it still works in stays locked all the same)"
	if c.Label != "" {
		where = "the folder " + c.Label + " stays closed"
	}
	s.say(c.Key, "run %s cannot be finished: %s. Its files stay in %s and %s; once you looked: quadit runner clear %s",
		k.run, reason, k.dir(s.cfg.Dir), where, k.run)
}

// readClosed is a run's closed file, when it has one.
func (s *serving) readClosed(k runKey) (closedRun, bool) {
	var c closedRun
	err := system.ReadJSONFile(k.closed(s.cfg.Dir), &c)
	if errors.Is(err, fs.ErrNotExist) {
		return c, false
	}
	if err != nil {
		c.Reason = "its closed file cannot be read: " + err.Error()
	}
	if c.Run == "" {
		c.Run = k.run
	}
	return c, true
}

// closedOver is the closed run that keeps the folder of identity closed,
// if any: read from disk each time, so a run a person cleared opens its
// folder at once.
func (s *serving) closedOver(identity string) (closedRun, bool) {
	keys, _ := openRuns(s.cfg.Dir) // an unreadable runs folder was said at the start
	s.localMu.Lock()
	kept := maps.Clone(s.closedRuns)
	s.localMu.Unlock()
	for _, k := range keys {
		c, ok := kept[k]
		if !ok {
			if c, ok = s.readClosed(k); !ok {
				continue
			}
		}
		if c.Folder != "" && c.Folder == identity {
			return c, true
		}
	}
	return closedRun{}, false
}

// endWords say an end in a few words.
func endWords(e wire.Ended) string {
	if e.Reason != "" {
		return e.State + ", " + e.Reason
	}
	return e.State
}
