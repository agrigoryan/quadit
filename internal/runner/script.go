// A script run in a folder to its end: a worktree's .quadit/setup, or what
// measures an improvement.

package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

// scriptRun is a script to run: for whom, where and for how long.
type scriptRun struct {
	file   string // here, whether or not it runs in a container
	dir    string // the folder it works in
	env    []string
	within time.Duration
	owner  string // its group's
	// inherit are the lock files it and all it starts keep held, locks what
	// each lock it runs under is, and folders those it is given.
	inherit []*os.File
	locks   []system.HeldLock
	folders []system.GroupFolder
	// container is what it runs in, nil for this computer itself.
	container *scriptContainer
	// started hears of its group once it is written down; force, when it
	// closes, has its launch no longer waited for. Either may be nil.
	started func(system.GroupRecord)
	force   <-chan struct{}
}

// scriptContainer is the container a script runs in: dir is its work folder.
type scriptContainer struct {
	name, image string
	program     string // the script's file as the container has it
	home        string // the folder here that is its home
	objects     string // the repository's objects a shared clone in dir reads, "" for none
}

// errScriptCut is a script ended by a stop, or the runner stopping: not a
// failure of its own.
var errScriptCut = errors.New("it was cut short")

// The bounds of a script's last lines told.
const (
	scriptLines     = 20
	scriptLinesMost = 2000
)

// runScript runs s through the groups, as a program: held until its group is
// written down. It runs at most s.within, until ctx ends, and what it started
// and left running is stopped with it and proven gone. One that failed gives
// its last lines, masked; the error's words are not.
func (r *Runner) runScript(ctx context.Context, s scriptRun) (lines string, err error) {
	cmd, cleanup, err := r.scriptCommand(ctx, s)
	if err != nil {
		return "", fmt.Errorf("it could not be started: %w", err)
	}
	defer cleanup()
	container := ""
	if s.container != nil {
		container = s.container.name
	}
	out := &place.TailBuffer{Most: 16 << 10}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 2 * time.Second // what it left holding its output holds nothing up
	child, err := r.groups.Start(cmd, system.GroupSpec{Kind: system.GroupSetup, Owner: s.owner, Container: container, Inherit: s.inherit, Locks: s.locks, Folders: s.folders})
	if err != nil {
		return "", fmt.Errorf("it could not be started: %w", err)
	}
	if s.started != nil {
		s.started(child.Record)
	}
	group := child.Group
	defer group.Release()
	abandon := func() {
		group.Release()
		group.Signal(system.SigKill)
		_ = cmd.Wait()
	}
	if ctx.Err() != nil {
		abandon()
		return "", errScriptCut
	}
	if err := child.Run(); err != nil {
		abandon()
		return "", fmt.Errorf("it could not be let go: %w", err)
	}
	if group.LaunchSaid(system.LaunchWithin, s.force) == system.LaunchFolderMoved {
		_ = cmd.Wait()
		return "", errors.New("its folder was moved or replaced as it started")
	}
	exited := group.LeaderEnded()
	timer := time.NewTimer(s.within)
	defer timer.Stop()
	var why error
	select {
	case <-exited:
	case <-timer.C:
		why = fmt.Errorf("it took longer than %s", s.within)
	case <-ctx.Done():
		why = errScriptCut
	}
	if (system.ChanOpen(exited) || group.Alive()) && !r.t.ladders.Ladder(group, r.t.ladders.Infra, exited) {
		// Something of it may still run: its owner's end quarantines it.
		go func() { _ = cmd.Wait() }()
		return r.lastLines(out), errors.New("what it started could not be stopped")
	}
	_ = cmd.Wait()
	// What comes next in its place starts only once what it started is
	// proven gone (both proofs): a helper that left its group and holds its
	// hold file ends its owner's work, quarantined at its end.
	if err := r.provenGone(child.Record); err != nil {
		return r.lastLines(out), fmt.Errorf("what it started is not proven gone: %w", err)
	}
	switch {
	case why != nil:
		return r.lastLines(out), why
	case cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 0:
		return r.lastLines(out), fmt.Errorf("it ended with %s", cmd.ProcessState)
	}
	return "", nil
}

// scriptCommand is the command that runs s, and what lets go of what it was
// made with.
func (r *Runner) scriptCommand(ctx context.Context, s scriptRun) (*exec.Cmd, func(), error) {
	if s.container == nil {
		cmd, err := place.SetupCommand(ctx, r.tools, s.file)
		if err != nil {
			return nil, nil, err
		}
		cmd.Dir, cmd.Env = s.dir, s.env
		return cmd, func() {}, nil
	}
	cmd, cleanup, err := system.ContainerCommand(ctx, system.ContainerSpec{
		Docker:      r.tools.Docker,
		HostEnv:     r.env,
		EnvDir:      r.path(dirLocks),
		DirTag:      r.dirTag(),
		Name:        s.container.name,
		Image:       s.container.image,
		WorkHost:    s.dir,
		HomeHost:    s.container.home,
		ObjectsHost: s.container.objects,
		Env:         s.env,
		Program:     s.container.program,
	})
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	cmd.Dir = s.dir
	return cmd, func() {
		cleanup()
		_ = system.StopContainer(r.tools.Docker, r.env, s.container.name)
	}, nil
}

// provenGone is nil once a group is proven gone, waiting goneWithin at most
// for what still holds its hold file to let go.
func (r *Runner) provenGone(rec system.GroupRecord) error {
	deadline := time.Now().Add(r.t.goneWithin)
	for {
		err := r.groupGone(rec)
		if err == nil || !time.Now().Before(deadline) {
			return err
		}
		time.Sleep(r.t.ladders.Poll)
	}
}

// lastLines are the last lines a script printed: masked first, then cut, so
// no secret is cut in two; a first line cut by the tail kept is dropped.
func (r *Runner) lastLines(out *place.TailBuffer) string {
	text, cut := out.Tail()
	if cut {
		_, text, _ = strings.Cut(text, "\n")
	}
	text = r.d.Masker.Text(text)
	lines := strings.Split(strings.TrimRight(strings.ToValidUTF8(text, "�"), "\n"), "\n")
	text = strings.Join(lines[max(0, len(lines)-scriptLines):], "\n")
	if len(text) > scriptLinesMost {
		text = "…" + strings.ToValidUTF8(text[len(text)-scriptLinesMost:], "")
	}
	return strings.TrimSpace(text)
}
