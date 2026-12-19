// One attempt of a claim: the program started held through the groups,
// in a group of its own (a job object on Windows) recorded with its locks
// and folders; let go only once Launched committed, the stopped set read
// before and after it; with its environment and the prompt on its
// standard input; its standard output read as the protocol and both its
// outputs logged; watched for silence; and stopped, with everything it
// started, by the ladder each end calls for.

package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// attemptEnd is what ended an attempt besides its program ending itself.
type attemptEnd int

const (
	endedItself         attemptEnd = iota
	endedByStop                    // a member asked the run to stop, or the engine said it must end
	endedIdle                      // the program printed nothing for too long
	endedInfra                     // the runner is stopping
	endedLost                      // the hold is lost: nothing more is written
	endedSuperseded                // Accept answered ErrSuperseded: the engine ended the run
	endedNotStarted                // the program never ran: its group could not be started or written down
	endedRefused                   // the engine refused Launched
	endedSourceNotReady            // not started: a source is not the grant's
	endedLeft                      // its group could not be stopped: quarantined at the claim's end
)

// attempt starts the program once and waits for its end. It gives the
// outcome its reader read, and what ended it when the program did not
// end by itself; an error with endedNotStarted, endedRefused and
// endedSourceNotReady.
// containerWorkRoot returns the host mount root (/work) and clean relative subfolder
// inside it for a containerized run.
func (c *claim) containerWorkRoot() (workHost, workSub string) {
	if c.place.tree != nil {
		workHost = c.place.tree.path
	} else if c.place.main != nil {
		workHost = c.place.main.Path
	} else {
		workHost = c.place.folder
	}
	if rel, err := filepath.Rel(workHost, c.place.folder); err == nil && rel != "." && filepath.IsLocal(rel) {
		workSub = filepath.ToSlash(rel)
	}
	return workHost, workSub
}

func (c *claim) attempt(ctx context.Context, spec agent.RunSpec, prompt string, n int) (agent.Outcome, attemptEnd, error) {
	r := c.r
	t := r.t
	// Route eligible host-mode runs on WarmPrograms (Claude Code) through the
	// warm session pool when enabled. When disabled, evict any stale idle warm
	// process for this session/folder first.
	if c.g.WarmSession && c.g.Container == nil {
		if wp, ok := c.prog.(agent.WarmProgram); ok && (spec.Resume != "" || spec.Session != "") {
			return c.attemptWarm(ctx, wp, spec, prompt, n)
		}
	} else {
		if spec.Resume != "" {
			r.warm.evictSession(spec.Resume)
		}
		if c.place != nil {
			var treeID, srcID, threadID string
			if c.place.tree != nil {
				treeID = c.place.tree.id
			}
			if c.place.main != nil {
				srcID = c.place.main.ID
			}
			if c.place.chat {
				threadID = c.g.Chat.ID
			}
			r.warm.evictPlace(treeID, srcID, threadID, c.place.folder)
		}
	}
	args := c.prog.Command(spec)

	// The program is stopped by its group, never by a context.
	var cmd *exec.Cmd
	var err error
	containerName := ""
	envCleanup := func() {}
	if c.g.Container != nil {
		containerName = fmt.Sprintf("quadit-run-%s-%d", c.ref.ClaimID, n)
		workHost, workSub := c.containerWorkRoot()
		objectsHost := ""
		if c.place.tree != nil && c.place.main != nil && c.place.main.Common != "" {
			objectsHost = filepath.Join(c.place.main.Common, "objects")
		}
		c.log.Line("attempt", fmt.Sprintf("%d: container %s (%s) %s %s", n, containerName, c.g.Container.Image, c.prog.Name(), c.masked(strings.Join(args, " "))))
		cmd, envCleanup, err = system.ContainerCommand(context.WithoutCancel(ctx), system.ContainerSpec{
			Docker:       r.tools.Docker,
			HostEnv:      r.env,
			EnvDir:       r.path(dirLocks),
			DirTag:       r.dirTag(),
			Name:         containerName,
			Image:        c.g.Container.Image,
			WorkHost:     workHost,
			WorkSub:      workSub,
			WorkReadOnly: c.place.inMain,
			HomeHost:     c.home,
			ObjectsHost:  objectsHost,
			Env:          c.programEnv(),
			Program:      c.prog.Name(),
			Args:         args,
		})
		if err == nil {
			cmd.Dir = workHost
		}
	} else {
		c.log.Line("attempt", fmt.Sprintf("%d: %s %s", n, c.path, c.masked(strings.Join(args, " "))))
		cmd, err = system.ProgramCommand(context.WithoutCancel(ctx), c.path, args)
		if err == nil {
			err = system.CanStartIn(c.path, c.place.folder)
		}
		if err == nil {
			cmd.Dir = c.place.folder
			cmd.Env = c.programEnv() // its family values were masked as the claim began (live)
		}
	}
	defer envCleanup()
	if err != nil {
		c.log.Line("attempt", "not started: "+err.Error())
		return agent.Outcome{Kind: agent.OutcomeFailed, Detail: err.Error()}, endedItself, nil
	}
	if containerName != "" {
		defer func() { _ = system.StopContainer(r.tools.Docker, r.env, containerName) }()
	}
	pipes, err := newProgramPipes()
	if err != nil {
		return agent.Outcome{Kind: agent.OutcomeFailed, Detail: err.Error()}, endedItself, nil
	}
	defer pipes.close()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = pipes.inRead, pipes.outWrite, pipes.errWrite

	// The last looks before the start: nothing slow lies between them and
	// the start.
	if end := c.endNow(); end != endedItself {
		return agent.Outcome{Kind: agent.OutcomeFailed}, end, nil
	}
	if err := c.launchCheck(); err != nil {
		return agent.Outcome{Kind: agent.OutcomeFailed, Detail: err.Error()}, endedSourceNotReady, err
	}
	// The program is started held: its group is written down, with every
	// lock it inherits and folder it is given, before it runs; one that
	// cannot be written down never runs.
	child, err := r.groups.Start(cmd, system.GroupSpec{Kind: system.GroupProgram, Owner: c.owner(), Container: containerName, Inherit: c.place.files(), Locks: c.held(), Folders: c.place.folders()})
	pipes.started()
	if errors.Is(err, system.ErrFolderMoved) {
		return agent.Outcome{Kind: agent.OutcomeFailed, Detail: err.Error()}, endedSourceNotReady, err
	}
	if err != nil {
		c.log.Line("attempt", "not started: "+err.Error())
		return agent.Outcome{Kind: agent.OutcomeFailed, Detail: err.Error()}, endedNotStarted, err
	}
	c.addGroup(child.Record)
	group := child.Group
	defer group.Release()
	// Held, it ran nothing: let go of without running (its gate closed
	// first, so a launcher that was not signaled ends by itself).
	abandon := func() {
		group.Release()
		group.Signal(system.SigKill)
		_ = cmd.Wait()
	}
	// The gate (§3): the stopped set read, Launched committed, the
	// stopped set read again; only then is the program let go.
	if end := c.endNow(); end != endedItself {
		abandon()
		return agent.Outcome{Kind: agent.OutcomeFailed}, end, nil
	}
	if !c.launched {
		if err := r.retry(c.until(ctx), "launched", func() error { return r.eng.Launched(c.ref) }); err != nil {
			abandon()
			if end := c.endNow(); end != endedItself {
				return agent.Outcome{Kind: agent.OutcomeFailed}, end, nil
			}
			return agent.Outcome{Kind: agent.OutcomeFailed, Detail: err.Error()}, endedRefused, err
		}
		c.launched = true
	}
	if end := c.endNow(); end != endedItself {
		abandon()
		return agent.Outcome{Kind: agent.OutcomeFailed}, end, nil
	}
	if err := child.Run(); err != nil {
		abandon()
		return agent.Outcome{Kind: agent.OutcomeFailed, Detail: err.Error()}, endedNotStarted, fmt.Errorf("the program could not be let go: %w", err)
	}
	c.attemptN = n
	r.log.Info("a run's program started", c.logAttrs()...)
	switch group.LaunchSaid(system.LaunchWithin, c.forceAsked) { // a force stop waits on nothing
	case system.LaunchFolderMoved:
		_ = cmd.Wait() // the launcher ended, nothing started
		return agent.Outcome{Kind: agent.OutcomeFailed, Detail: system.ErrFolderMoved.Error()}, endedSourceNotReady, system.ErrFolderMoved
	case system.LaunchStalled:
		c.log.Line("attempt", fmt.Sprintf("%d: the launcher did not say within %s whether it started the program: taken as started", n, system.LaunchWithin))
	}
	stage := wire.StageStarting
	if spec.Resume != "" {
		stage = wire.StageResuming
	}
	c.transcript.setStage(stage)
	c.goSafe("the prompt's writer", func() { pipes.give(prompt, t.promptWrite) })
	caffeinate := r.tools.Caffeinate
	if r.t.asleep {
		caffeinate = ""
	}
	awake := system.KeepAwake(ctx, system.Awake{Groups: r.groups, Caffeinate: caffeinate, Dir: r.path(dirProbe), Owner: c.owner()}, group.ID())

	reader := c.prog.Reader(spec)
	var lastOutput atomic.Int64
	lastOutput.Store(int64(r.d.Clock.Awake()))
	var stderr agent.Tail
	// The protocol's lines are read off the pipe by one goroutine and acted
	// on by another, in order: what a line leads to holds the reading back
	// only once maxQueued bytes wait, so everything the program wrote
	// before it ended is read before the pipe is let go.
	lines := agent.NewLineQueue()
	acted := make(chan struct{})
	// abandoned is the attempt having let go of what acts on its lines:
	// what that still reads after changes nothing of the run.
	var abandoned atomic.Bool
	c.goSafe("the program's lines", func() {
		defer close(acted)
		for {
			line, ok := lines.Next()
			if !ok || abandoned.Load() {
				return
			}
			if line.Discarded {
				// A record that could not be read may have been a tool's:
				// the attempt is not safe to repeat.
				c.log.Line("out", "(a line too long to read, passed over)")
				reader.Lost()
				c.sawEvents([]agent.Event{agent.UnreadableLine{}})
				continue
			}
			// The token goes before anything reads the line: what it leads
			// to (an item, a tool's name, the reply) is cut only after.
			c.log.Line("out", c.loggable(c.prog.Logged(line.Text)))
			c.transcript.waitRoom() // past the cap, the program's output waits
			c.sawEvents(reader.Line(line.Text))
		}
	})
	var readers sync.WaitGroup
	readers.Add(2)
	c.goSafe("the program's output", func() {
		defer readers.Done()
		defer lines.End()
		agent.EachLine(pipes.outRead, func(line []byte, discarded bool) {
			lastOutput.Store(int64(r.d.Clock.Awake()))
			lines.Add(agent.OutputLine{Text: line, Discarded: discarded})
		})
	})
	c.goSafe("the program's errors", func() {
		defer readers.Done()
		agent.EachLine(pipes.errRead, func(line []byte, _ bool) {
			lastOutput.Store(int64(r.d.Clock.Awake()))
			masked := c.loggable(line)
			c.log.Line("err", masked)
			stderr.Add([]byte(masked))
		})
	})
	// The leader is reaped only once its group is stopped (cmd.Wait below):
	// until then its pid, and the group's, are its own.
	exited := group.LeaderEnded()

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
	cuts := []system.LadderCut{{When: c.forceAsked, Steps: t.ladders.Force}, {When: r.lost, Steps: t.ladders.Infra}}
	infraCut := system.LadderCut{When: c.forceAsked, Steps: t.ladders.Force}
	infra := func() bool {
		if isClosed(c.forceAsked) {
			return t.ladders.Ladder(group, t.ladders.Force, exited)
		}
		return t.ladders.Ladder(group, t.ladders.Infra, exited, infraCut)
	}
watch:
	for {
		if isClosed(c.forceAsked) { // first, whatever else is ready
			how = endedByStop
			finished = t.ladders.Ladder(group, t.ladders.Force, exited)
		} else {
			select {
			case <-exited:
				if c.stopped() {
					how = endedByStop
				}
				break watch
			case <-c.forceAsked:
				continue
			case <-c.stopAsked:
				how = endedByStop
				finished = t.ladders.Ladder(group, t.ladders.Stop, exited, cuts...)
			case <-r.lost:
				how = endedLost
				finished = infra()
			case <-c.superseded:
				how = endedSuperseded
				finished = infra()
			case <-ctx.Done():
				// The runner stopping: the programs' own ladder (§4.3).
				how = endedInfra
				finished = t.ladders.Ladder(group, t.ladders.Stop, exited, cuts...)
			case <-tick.C:
				if r.d.Clock.Awake()-time.Duration(lastOutput.Load()) >= t.idle {
					how = endedIdle
					finished = t.ladders.Ladder(group, t.ladders.Stop, exited, cuts...)
					if c.stopped() || isClosed(c.forceAsked) {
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
	case <-c.forceAsked: // what holds the pipes is ended now
		select {
		case <-drained:
		default:
			cut = true
		}
	}
	if system.ChanOpen(exited) || group.Alive() {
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
		lines.Abandon()
		stuckReading = !within(joined, t.drain)
	}
	cut = cut || lines.Lost()
	if stuckReading {
		abandoned.Store(true)
	}
	if cut || stuckReading {
		// What it wrote and was not read may have been a tool's call: its
		// work is not known, so the attempt is never made again.
		c.sawEvents([]agent.Event{agent.UnreadableLine{}})
		c.log.Line("attempt", fmt.Sprintf("%d: its output was not all read: what it did is not known, so it is not started again", n))
	}
	awake()
	if !finished {
		// Something of the program may still run: the claim's end
		// quarantines its group, and the leader is not waited for.
		c.log.Line("attempt", fmt.Sprintf("%d: the program's group could not be stopped", n))
		if how != endedLost && how != endedSuperseded {
			how = endedLeft
		}
	} else {
		_ = cmd.Wait() // its group is stopped: the leader is reaped, its status read below
		// Its group empty is not enough: what it started may have left
		// the group and still hold its hold file. Nothing more starts in
		// its place (no other attempt) until both proofs hold.
		if !c.provenGone(child.Record) && how != endedLost && how != endedSuperseded {
			c.log.Line("attempt", fmt.Sprintf("%d: what the program started is not proven gone", n))
			how = endedLeft
		}
	}

	exit := -1
	if cmd.ProcessState != nil {
		exit = cmd.ProcessState.ExitCode()
	}
	if !finished {
		go func() { _ = cmd.Wait() }() // the leader reaped once it ended: the group's members keep its id
	}
	var out agent.Outcome
	if stuckReading {
		// Its lines are still being acted on: the reader is not asked.
		out = agent.Outcome{Kind: agent.OutcomeFailed, Detail: "its output could not all be read: what acts on it did not end"}
	} else {
		out = reader.End(exit, stderr.Bytes())
		out.Final, out.Detail = c.masked(out.Final), c.masked(out.Detail)
	}
	if cut && out.Kind == agent.OutcomeOK {
		// What it wrote after was not read: a failure may be in it.
		out.Kind, out.Detail = agent.OutcomeFailed, "its output was not all read before it was let go of"
	}
	if err := pipes.promptGiven(); err != nil {
		c.log.Line("attempt", err.Error())
		if out.Kind == agent.OutcomeOK {
			// It says it did well what it was not all told: not so.
			out.Kind, out.Detail = agent.OutcomeFailed, err.Error()
		}
	}
	c.log.Line("attempt", fmt.Sprintf("%d ended: exit %d, %s", n, exit, out.Detail))
	return out, how, nil
}

// endNow is what ends an attempt about to start, if anything has: the
// hold lost, Accept superseded, the stopped set, the runner stopping.
func (c *claim) endNow() attemptEnd {
	switch {
	case c.r.holdLost():
		return endedLost
	case isClosed(c.superseded):
		return endedSuperseded
	case c.stopped():
		return endedByStop
	case c.ctx.Err() != nil:
		return endedInfra
	}
	return endedItself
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
