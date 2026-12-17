// One attempt of a run: the program started in the folder, in a process
// group of its own (a job object on Windows), with its environment and
// the prompt on its standard input; its standard output read as the
// protocol and both its outputs logged; watched for silence; and stopped,
// with everything it started, by the ladder each end calls for.

package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// launchFolderMoved is what a launcher says back when the folder it is in
// is not the one it was given: it starts nothing then.
const launchFolderMoved = "folder"

// launchStalled is a launcher that said nothing within launchWithin: it
// may have started the program, or may yet, so the attempt goes on as if
// it did (its watchdog and its stop see to it); launchWithin bounds the
// wait.
const (
	launchStalled = "stalled"
	launchWithin  = 30 * time.Second
)

// errFolderMoved is a program not started: its folder is no longer the one
// added.
var errFolderMoved = errors.New("the folder is no longer the one added")

// attemptEnd is what ended an attempt besides its program ending itself.
type attemptEnd int

const (
	endedItself      attemptEnd = iota
	endedByStop                 // a member asked the run to stop
	endedIdle                   // the program printed nothing for too long
	endedInfra                  // the runner is stopping
	endedLost                   // the run is no longer this computer's
	endedNotStarted             // the program never ran: its start could not be written down first
	endedLapsed                 // the claim lapsed before the server had the accept
	endedUnrenewed              // the server took no renewal for too long
	endedTooLate                // not started within the accept's time of the claim
	endedFolderMoved            // not started: the folder is no longer the one added
)

// attempt starts the program once and waits for its end. It gives the
// outcome its reader read, and what ended it when the program did not
// end by itself; an error with endedNotStarted.
func (r *run) attempt(ctx context.Context, spec runSpec, prompt string, n int) (outcome, attemptEnd, error) {
	s := r.s
	t := s.times
	args := r.prog.Command(spec)
	r.log.Line("attempt", fmt.Sprintf("%d: %s %s", n, r.path, strings.Join(args, " ")))

	// The program is stopped by its group, never by a context.
	cmd, err := programCommand(context.WithoutCancel(ctx), r.path, args)
	if err == nil {
		err = canStartIn(r.path, r.folder.Path)
	}
	if err != nil {
		r.log.Line("attempt", "not started: "+err.Error())
		return outcome{Kind: outcomeFailed, Detail: err.Error()}, endedItself, nil
	}
	pipes, err := newProgramPipes()
	if err != nil {
		return outcome{Kind: outcomeFailed, Detail: err.Error()}, endedItself, nil
	}
	defer pipes.close()
	cmd.Dir = r.folder.Path
	cmd.Env = append(programEnv(s.env, s.cfg.Quadit, &runVars{URL: r.setup.Server, Workspace: r.setup.Workspace.ID, Token: r.c.Token, Run: r.c.Run.ID}), r.prog.Env()...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = pipes.inRead, pipes.outWrite, pipes.errWrite

	// The start is written down before it happens; a start that cannot be
	// written down does not happen.
	if err := r.saveRecord(func(rec *runRecord) { rec.Attempt, rec.PID, rec.Started = n, 0, "" }); err != nil {
		return outcome{Kind: outcomeFailed, Detail: err.Error()}, endedNotStarted, fmt.Errorf("the run's record: %w", err)
	}
	// The last look before the start: nothing slow lies between it and the
	// start.
	if end := r.endNow(ctx); end != endedItself {
		return outcome{Kind: outcomeFailed}, end, nil
	}
	// The program is started held: its group is written down before it
	// runs, and one that cannot be written down never runs.
	group, err := startHeld(cmd, r.lock, r.folder.Identity)
	pipes.started()
	if errors.Is(err, errFolderMoved) {
		return outcome{Kind: outcomeFailed, Detail: err.Error()}, endedFolderMoved, nil
	}
	if err != nil {
		r.log.Line("attempt", "not started: "+err.Error())
		return outcome{Kind: outcomeFailed, Detail: err.Error()}, endedItself, nil
	}
	defer group.release()
	// Held, it ran nothing: let go of without running (its gate closed
	// first, so a launcher that was not signaled ends by itself), and
	// reaped.
	abandon := func() {
		group.release()
		group.signal(sigKill)
		_ = cmd.Wait()
	}
	err = r.saveRecord(func(rec *runRecord) { rec.PID, rec.Started = group.id(), group.started() })
	if err != nil {
		abandon()
		return outcome{Kind: outcomeFailed, Detail: err.Error()}, endedNotStarted, fmt.Errorf("the program could not be written down: %w", err)
	}
	// A stop, the claim lost or the runner stopping, while the record
	// was written: the program is not let go.
	if end := r.endNow(ctx); end != endedItself {
		abandon()
		return outcome{Kind: outcomeFailed}, end, nil
	}
	if err := group.run(); err != nil {
		abandon()
		return outcome{Kind: outcomeFailed, Detail: err.Error()}, endedNotStarted, fmt.Errorf("the program could not be let go: %w", err)
	}
	switch group.launchSaid(launchWithin, r.forceAsked) { // a force stop waits on nothing
	case launchFolderMoved:
		_ = cmd.Wait() // the launcher ended, nothing started
		return outcome{Kind: outcomeFailed, Detail: errFolderMoved.Error()}, endedFolderMoved, nil
	case launchStalled:
		r.log.Line("attempt", fmt.Sprintf("%d: the launcher did not say within %s whether it started the program: taken as started", n, launchWithin))
	}
	stage := StageStarting
	if spec.Resume != "" {
		stage = StageResuming
	}
	r.transcript.setStage(stage)
	go pipes.give(prompt, t.promptWrite)
	awake := keepAwake(ctx, group.id())

	reader := r.prog.Reader(spec)
	var lastOutput atomic.Int64
	lastOutput.Store(int64(s.clock.Awake()))
	var stderr tail
	// The protocol's lines are read off the pipe by one goroutine and acted
	// on by another, in order: what a line leads to holds the reading back
	// only once maxQueued bytes wait, so everything the program wrote
	// before it ended is read before the pipe is let go.
	lines := newLineQueue()
	acted := make(chan struct{})
	// abandoned is the attempt having let go of what acts on its lines:
	// what that still reads after changes nothing of the run.
	var abandoned atomic.Bool
	go func() {
		defer close(acted)
		for {
			line, ok := lines.next()
			if !ok || abandoned.Load() {
				return
			}
			if line.discarded {
				// A record that could not be read may have been a tool's:
				// the attempt is not safe to repeat.
				r.log.Line("out", "(a line too long to read, passed over)")
				reader.Lost()
				r.sawEvents([]programEvent{unreadableLine{}})
				continue
			}
			// The token goes before anything reads the line: what it leads
			// to (an item, a tool's name, the reply) is cut only after.
			r.log.Line("out", r.loggable(r.prog.Logged(line.text)))
			r.sawEvents(reader.Line(line.text))
		}
	}()
	var readers sync.WaitGroup
	readers.Go(func() {
		defer lines.end()
		eachLine(pipes.outRead, func(line []byte, discarded bool) {
			lastOutput.Store(int64(s.clock.Awake()))
			lines.add(outputLine{text: line, discarded: discarded})
		})
	})
	readers.Go(func() {
		eachLine(pipes.errRead, func(line []byte, _ bool) {
			lastOutput.Store(int64(s.clock.Awake()))
			masked := r.loggable(line)
			r.log.Line("err", masked)
			stderr.add([]byte(masked))
		})
	})
	// The leader is reaped only once its group is stopped (cmd.Wait below):
	// until then its pid, and the group's, are its own.
	exited := group.leaderEnded()

	how := endedItself
	finished := true // nothing of the group is left once it is stopped
	tick := time.NewTicker(t.watchdogTick)
	defer tick.Stop()
	// What ended the program is decided when it exits: a stop asked by
	// then makes the run stopped; one asked later changes nothing. The
	// slower ladder gives way to a force stop, and to the runner's own
	// stop (ctx); the runner's own ladder gives way to a force stop. A
	// force stop asked with the run lost (the server ended a run it
	// forced) is the ladder all the same, and wins over any other.
	cuts := []ladderCut{{r.forceAsked, t.ladders.force}, {ctx.Done(), t.ladders.infra}}
	infraCut := ladderCut{r.forceAsked, t.ladders.force}
	infra := func() bool {
		if closed(r.forceAsked) {
			return t.ladders.ladder(group, t.ladders.force, exited)
		}
		return t.ladders.ladder(group, t.ladders.infra, exited, infraCut)
	}
watch:
	for {
		if closed(r.forceAsked) { // first, whatever else is ready
			how = endedByStop
			finished = t.ladders.ladder(group, t.ladders.force, exited)
		} else {
			select {
			case <-exited:
				if r.stopped() {
					how = endedByStop
				}
				break watch
			case <-r.forceAsked:
				continue
			case <-r.stopAsked:
				how = endedByStop
				finished = t.ladders.ladder(group, t.ladders.stop, exited, cuts...)
			case <-r.lost:
				how = endedLost
				finished = infra()
			case <-ctx.Done():
				how = endedInfra
				finished = infra()
			case <-tick.C:
				if end := r.leaseEnd(ctx); end != endedItself {
					how = end
					finished = infra()
				} else if s.clock.Awake()-time.Duration(lastOutput.Load()) >= t.idle {
					how = endedIdle
					finished = t.ladders.ladder(group, t.ladders.stop, exited, cuts...)
					if r.stopped() || closed(r.forceAsked) {
						how = endedByStop // a member's stop won while it went
					}
				}
			}
		}
		if how != endedItself {
			if !finished {
				break // a group that could not be stopped: its leader is not waited for
			}
			<-exited
			break
		}
	}

	// Its output is drained, for a while at most, and no longer than the
	// runner's own stop allows: what it started may still hold the pipes.
	// Then what is left of its group is stopped.
	drained := make(chan struct{})
	go func() {
		readers.Wait()
		close(drained)
	}()
	drainFor := time.NewTimer(t.drain)
	defer drainFor.Stop()
	// Output not drained by then is closed by force below: what was still
	// on its way is not known, so neither is what the program did.
	cut := false // output was left unread: what it said is not all known
	select {
	case <-drained:
	case <-drainFor.C:
		cut = true
	case <-ctx.Done():
		cut = true
	case <-r.forceAsked: // what holds the pipes is ended now
		select {
		case <-drained:
		default:
			cut = true
		}
	}
	if chanOpen(exited) || group.alive() {
		finished = infra() && finished
	}
	pipes.closeReads()
	// The readers and what acts on their lines are waited for a while:
	// then the queue is let go of (its lines lost), and waited for once
	// more; what still does not end (a stalled disk) is left behind.
	joined := make(chan struct{})
	go func() {
		<-drained
		<-acted
		close(joined)
	}()
	stuckReading := false
	if !within(joined, t.drain) {
		lines.abandon()
		stuckReading = !within(joined, t.drain)
	}
	cut = cut || lines.lost()
	if stuckReading {
		abandoned.Store(true)
	}
	if cut || stuckReading {
		// What it wrote and was not read may have been a tool's call: its
		// work is not known, so the attempt is never made again.
		r.sawEvents([]programEvent{unreadableLine{}})
		r.log.Line("attempt", fmt.Sprintf("%d: its output was not all read: what it did is not known, so it is not started again", n))
	}
	awake()
	if !finished {
		// Something of the program may still run: the folder stays closed
		// while this runner runs, and the leader is not waited for.
		r.stuck, r.stuckPID, r.stuckStart = true, group.id(), group.started()
		r.log.Line("attempt", fmt.Sprintf("%d: the program's group could not be stopped", n))
		s.say(r.c.Task.Key, "run %s: something of %s may still run in %s; that folder stays closed until it ended, or quadit runner clear %s",
			r.c.Run.ID, r.prog.Title(), r.folder.Label, r.c.Run.ID)
	} else {
		_ = cmd.Wait() // its group is stopped: the leader is reaped, its status read below
	}

	exit := -1
	if cmd.ProcessState != nil {
		exit = cmd.ProcessState.ExitCode()
	}
	if !finished {
		go func() { _ = cmd.Wait() }() // the leader reaped once it ended: the group's members keep its id
	}
	var out outcome
	if stuckReading {
		// Its lines are still being acted on: the reader is not asked.
		out = outcome{Kind: outcomeFailed, Detail: "its output could not all be read: what acts on it did not end"}
	} else {
		out = reader.End(exit, stderr.bytes())
		out.Final, out.Detail = r.masked(out.Final), r.masked(out.Detail)
	}
	if cut && out.Kind == outcomeOK {
		// What it wrote after was not read: a failure may be in it.
		out.Kind, out.Detail = outcomeFailed, "its output was not all read before it was let go of"
	}
	if err := pipes.promptGiven(); err != nil {
		r.log.Line("attempt", err.Error())
		if out.Kind == outcomeOK {
			// It says it did well what it was not all told: not so.
			out.Kind, out.Detail = outcomeFailed, err.Error()
		}
	}
	r.log.Line("attempt", fmt.Sprintf("%d ended: exit %d, %s", n, exit, out.Detail))
	return out, how, nil
}

// within reports whether done closes within d.
func within(done <-chan struct{}, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

// programPipes are a program's standard input, output and error: pipes of
// the runner's own, so nothing waits on a goroutine of os/exec's. The
// prompt is written by give and its pipe closed once written, or when the
// attempt ends, whichever comes first: a program that never reads it, or
// something it started that holds it, holds nothing up.
type programPipes struct {
	inRead, inWrite   *os.File
	outRead, outWrite *os.File
	errRead, errWrite *os.File
	closeIn           sync.Once
	given             chan error // what give made of the prompt: nil once all of it was written
}

func newProgramPipes() (*programPipes, error) {
	p := &programPipes{given: make(chan error, 1)}
	var err error
	if p.inRead, p.inWrite, err = os.Pipe(); err != nil {
		return nil, err
	}
	if p.outRead, p.outWrite, err = os.Pipe(); err != nil {
		p.close()
		return nil, err
	}
	if p.errRead, p.errWrite, err = os.Pipe(); err != nil {
		p.close()
		return nil, err
	}
	return p, nil
}

// started lets go of the ends the program holds now.
func (p *programPipes) started() {
	closeFiles(p.inRead, p.outWrite, p.errWrite)
}

// give writes the prompt to the program's standard input within within,
// and closes it; it says on given whether all of it went. A program that
// ended, the attempt's end or the time cuts it short: where a pipe takes no
// deadline, the time closes it.
func (p *programPipes) give(prompt string, within time.Duration) {
	var cut *time.Timer
	if p.inWrite.SetWriteDeadline(time.Now().Add(within)) != nil {
		cut = time.AfterFunc(within, func() { p.closeIn.Do(func() { p.inWrite.Close() }) })
	}
	n, err := p.inWrite.WriteString(prompt)
	if cut != nil {
		cut.Stop()
	}
	p.closeIn.Do(func() { p.inWrite.Close() })
	if err == nil && n < len(prompt) {
		err = io.ErrShortWrite
	}
	if err != nil {
		err = fmt.Errorf("the prompt was not all given to the program (%d of %d bytes): %w", n, len(prompt), err)
	}
	p.given <- err
}

// promptGiven is what became of the prompt, once the attempt ended: its
// pipe is closed, which cuts a write still going; one that a system does
// not cut so is not waited for long.
func (p *programPipes) promptGiven() error {
	p.closeIn.Do(func() { p.inWrite.Close() })
	select {
	case err := <-p.given:
		return err
	case <-time.After(time.Second):
		return errors.New("the prompt was not all given to the program: still being written when it ended")
	}
}

// closeReads lets go of the program's output, read or not.
func (p *programPipes) closeReads() { closeFiles(p.outRead, p.errRead) }

func (p *programPipes) close() {
	p.closeIn.Do(func() { closeFiles(p.inWrite) })
	closeFiles(p.inRead, p.outRead, p.outWrite, p.errRead, p.errWrite)
}

// closeFiles closes each file that is there; one closed already is not an
// error.
func closeFiles(files ...*os.File) {
	for _, f := range files {
		if f != nil {
			_ = f.Close()
		}
	}
}
