package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/ops"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

func runMeasure(ctx context.Context, o *opRun, git place.GitRun) (seam.Outcome, error) {
	r, q := o.r, o.q
	tree := r.path(dirWork, q.Tree)
	if q.Measure == nil || q.Source.Common == "" || !dirThere(tree) {
		return unreadable("the measurement names no version, or its worktree is not there"), nil
	}
	m := &ops.Measuring{Engine: r.eng, Fence: r.d.Fence, Op: q.ID, Asked: *q.Measure, Bench: &bench{o: o, versions: map[string]*version{}},
		Git: git, Env: place.GitEnv(r.env), Tree: tree, Branch: q.Branch,
		Base: q.Source.Base, Apart: q.Isolation == core.IsolationContainer, BaseOID: q.BaseOID}
	return m.Run(ctx)
}

// bench is where an operation measures versions: a folder apart for each,
// made and prepared as a task's worktree is.
type bench struct {
	o        *opRun
	versions map[string]*version // by commit
	runs     int                 // how many scripts ran: names their containers
}

// version is one version at the bench.
type version struct {
	dir string
	err error // why it could not be prepared
}

// Where the measuring script and the number it gives are, in a version's
// folder: a container sees that folder alone.
const (
	measureDir    = ".quadit"
	measureScript = measureDir + "/quadit-measure"
	measuredFile  = measureDir + "/quadit-measured"
)

// Measure implements ops.Bench.
func (b *bench) Measure(ctx context.Context, commit string) (float64, int64, error) {
	v := b.versions[commit]
	if v == nil {
		v = b.prepare(ctx, commit)
		b.versions[commit] = v
	}
	if v.err != nil {
		return 0, 0, v.err
	}
	root, err := os.OpenRoot(v.dir)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = root.Close() }()
	// Written anew each time: what runs is what a person approved, and a
	// number left there is not this one's.
	if err := b.writeScript(root); err != nil {
		return 0, 0, &ops.BrokenError{Words: "its .quadit folder cannot be written to: " + wire.OneLine(err.Error(), 200)}
	}
	began := time.Now()
	lines, err := b.script(ctx, v.dir, measureScript, time.Duration(b.o.q.Measure.WithinMS)*time.Millisecond)
	took := time.Since(began).Milliseconds()
	if err != nil {
		return 0, 0, b.broken("Measuring failed", lines, err)
	}
	value, err := readMeasured(root)
	if err != nil {
		return 0, 0, &ops.BrokenError{Words: err.Error()}
	}
	return value, took, nil
}

// prepare makes the folder of the version at commit and sets it up.
func (b *bench) prepare(ctx context.Context, commit string) *version {
	o, r := b.o, b.o.r
	v := &version{dir: o.ownFolder(strconv.Itoa(len(b.versions)))}
	// A container's worktree is a clone, which alone has its commits.
	repository := o.q.Source.Path
	if o.q.Isolation == "container" {
		repository = r.path(dirWork, o.q.Tree)
	}
	if v.err = o.inRepository(ctx, func(git place.GitRun) error {
		return place.MakeApartAt(ctx, git.In(repository, place.GitEnv(r.env)), v.dir, commit)
	}); v.err != nil {
		return v
	}
	git := r.gitRun(o.owner(), o.held)
	if v.err = b.fix(ctx, git.In(v.dir, place.GitEnv(r.env))); v.err != nil {
		return v
	}
	if _, v.err = place.CopyIncluded(ctx, git.In(o.q.Source.Path, place.GitEnv(r.env)), o.q.Source.Path, v.dir, place.MaxIncludeFiles); v.err != nil {
		return v
	}
	setup, err := setupProgram(v.dir)
	if err != nil {
		v.err = &ops.BrokenError{Words: "The project's .quadit/setup cannot be run: " + wire.OneLine(err.Error(), 200)}
		return v
	}
	if setup == "" {
		return v
	}
	if lines, err := b.script(ctx, v.dir, ".quadit/setup", r.t.setupWithin); err != nil {
		v.err = b.broken("The project's .quadit/setup failed", lines, err)
	}
	return v
}

// fix gives a version the files that came with how it is measured, such as
// its test data, as they were approved: a try that changed them changes no
// number with that.
func (b *bench) fix(ctx context.Context, g place.GitCall) error {
	start := b.o.q.Measure.Start
	if start == "" || b.o.q.BaseOID == "" {
		return nil
	}
	out, err := g.Run(ctx, "diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", "--diff-filter=A", b.o.q.BaseOID, start, "--")
	if err != nil {
		return err
	}
	files := strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 })
	for some := range slices.Chunk(files, 200) {
		if _, err := g.Run(ctx, append([]string{"--literal-pathspecs", "checkout", "--quiet", start, "--"}, some...)...); err != nil {
			return err
		}
	}
	return nil
}

// broken is the error of a script that failed: the version's, in words with
// the script's last lines, unless it was only cut short.
func (b *bench) broken(what, lines string, err error) error {
	if errors.Is(err, errScriptCut) {
		return err
	}
	words := what + ": " + err.Error()
	if lines != "" {
		words += "\n" + lines
	}
	return &ops.BrokenError{Words: words}
}

// script runs the file rel of the version in dir there, with the operation's
// locks, which it and all it starts inherit.
func (b *bench) script(ctx context.Context, dir, rel string, within time.Duration) (string, error) {
	o, r := b.o, b.o.r
	b.runs++
	seen, home := dir, r.d.Home // the folder as the script sees it
	var in *scriptContainer
	if c := o.q.Measure.Container; c != nil {
		seen, home = system.ContainerWorkDir, o.ownFolder("home")
		if err := os.MkdirAll(home, 0o700); err != nil {
			return "", err
		}
		in = &scriptContainer{name: fmt.Sprintf("quadit-measure-%s-%d", o.q.ID, b.runs), image: c.Image,
			program: path.Join(seen, rel), home: home, objects: filepath.Join(o.q.Source.Common, "objects")}
	}
	s := scriptRun{file: filepath.Join(dir, filepath.FromSlash(rel)), dir: dir, within: within, owner: o.owner(), container: in,
		env: append(append(agent.WithHome(place.ScriptEnv(r.env, r.d.PassEnv, r.d.Quadit), home),
			treeVars(o.q.Measure.Key, dir, o.q.Source.Path, o.q.Slot)...), "QUADIT_MEASURED="+joinSeen(seen, measuredFile, in != nil)),
		locks: o.held, folders: []system.GroupFolder{{Path: dir, Place: system.Place{Source: o.q.Source.ID, Tree: o.q.Tree}}}}
	for _, h := range o.holds {
		for _, l := range o.held {
			s.inherit = append(s.inherit, h.Files(l.Path)...)
		}
	}
	return r.runScript(ctx, s)
}

// joinSeen is rel in dir, as the container's system or this one's names it.
func joinSeen(dir, rel string, container bool) string {
	if container {
		return path.Join(dir, rel)
	}
	return filepath.Join(dir, filepath.FromSlash(rel))
}

// writeScript writes the measuring script into the version's folder, and
// takes away a number left there. Nothing is followed out of the folder.
func (b *bench) writeScript(root *os.Root) error {
	if st, err := root.Lstat(measureDir); err == nil && !st.IsDir() {
		return errors.New("it is not a folder")
	}
	if err := root.MkdirAll(measureDir, 0o755); err != nil {
		return err
	}
	for _, name := range []string{measureScript, measuredFile} {
		if err := root.RemoveAll(name); err != nil {
			return err
		}
	}
	f, err := root.OpenFile(measureScript, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	_, err = f.WriteString(b.o.q.Measure.Script)
	return errors.Join(err, f.Close())
}

// readMeasured is the number the script wrote: the only thing in its file.
func readMeasured(root *os.Root) (float64, error) {
	const most = 256
	st, err := root.Lstat(measuredFile)
	if err != nil || !st.Mode().IsRegular() {
		return 0, errors.New("The measuring script ended without writing a number to $QUADIT_MEASURED") //nolint:staticcheck // words for a person
	}
	f, err := root.Open(measuredFile)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, most))
	if err != nil {
		return 0, err
	}
	text := strings.TrimSpace(string(raw))
	v, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("The measuring script wrote %q, which is not a number", wire.OneLine(text, 80)) //nolint:staticcheck // words for a person
	}
	return v, nil
}
