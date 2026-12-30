// Package realseam_test runs the agents through the real seam: the real
// runner, the real engine and real git in a temporary repository with a
// bare origin, only the agent program a stand-in (fakeagent) that commits
// as an agent does. Each step's evidence the engine asks for is the one the
// runner sends.
package realseam_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner"
	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/masker"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestMain makes the test binary the stand-in program when started as one,
// and runs the tests with nothing of the shell that runs them acting.
func TestMain(m *testing.M) {
	system.Launch()
	if fakeagent.Main(system.ProcessStart) {
		return
	}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "QUADIT_") && !strings.HasPrefix(name, "QUADIT_TEST_") || strings.HasPrefix(name, "FAKEAGENT") ||
			name == "CLAUDE_CONFIG_DIR" || name == "CODEX_HOME" || strings.HasPrefix(name, "ANTHROPIC_") || strings.HasPrefix(name, "OPENAI_") {
			if err := os.Unsetenv(name); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
	}
	if err := fakeagent.Mark(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

type M = map[string]any

// plainFolderLocks says the runner starts the removal of a plain folder
// (its admin folder gone): it does not yet, asking for its locks in the
// admin folder that is gone, so the operation stays queued.
const plainFolderLocks = true

// gitEnv is git's environment for the test and the runner: no person's
// configuration, a name to commit as.
func gitEnv() []string {
	return append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=Alpha", "GIT_AUTHOR_EMAIL=alpha@example.com",
		"GIT_COMMITTER_NAME=Alpha", "GIT_COMMITTER_EMAIL=alpha@example.com")
}

type world struct {
	t       *testing.T
	ctx     context.Context
	e       *engine.Engine
	st      store.Store
	ws      core.Workspace
	owner   core.User
	root    string
	repo    string // the project's checkout
	origin  string // its bare origin
	dir     string // <data>/agents
	scripts string
	barrier string
	logs    *syncBuffer
}

type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func (w *world) git(dir string, args ...string) string {
	w.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = gitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		w.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (w *world) do(typ string, args any) *engine.Result {
	w.t.Helper()
	raw, _ := json.Marshal(args)
	res, err := w.e.Apply(w.ctx, w.ws.ID, engine.Actor{UserID: w.owner.ID, InstallAdmin: true}, engine.Change{ID: id.New(), Type: typ, Args: raw})
	if err != nil {
		w.t.Fatalf("%s: %v", typ, err)
	}
	return res
}

// waitFor waits up to a minute for ok, failing with what the runner said.
func (w *world) waitFor(what string, ok func() bool) {
	w.t.Helper()
	for deadline := time.Now().Add(time.Minute); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			w.t.Fatalf("waited in vain for %s; %s", what, w.state())
		}
	}
}

// state is the runs, trees and operations, for a failure's message.
func (w *world) state() string {
	var b strings.Builder
	var runs []core.Run
	if err := w.db().List(w.ctx, &runs, store.Q{}); err != nil {
		fmt.Fprintf(&b, "\nruns: %v", err)
	}
	for _, r := range runs {
		fmt.Fprintf(&b, "\nrun %s %s/%s stop=%d", r.ID, r.State, r.Reason, r.StopRequestedAt)
	}
	logs, _ := filepath.Glob(filepath.Join(w.dir, "logs", "*"))
	for _, l := range logs {
		raw, _ := os.ReadFile(l)
		fmt.Fprintf(&b, "\n%s:\n%s", filepath.Base(l), raw)
	}
	var trees []core.Worktree
	_ = w.db().List(w.ctx, &trees, store.Q{Order: "created_at"})
	for _, t := range trees {
		fmt.Fprintf(&b, "\ntree %s %s disk=%s end=%s head=%s", t.ID, t.Branch, t.Disk, t.EndState, t.RunHead)
	}
	var ops []core.Operation
	_ = w.db().List(w.ctx, &ops, store.Q{Order: "created_at"})
	for _, o := range ops {
		b.WriteString("\nop " + w.ended(o))
	}
	return b.String()
}

func (w *world) db() store.DB { return w.st.In(w.ws.ID) }

func (w *world) tree(key string) core.Worktree {
	w.t.Helper()
	var task core.Task
	if err := w.db().Get(w.ctx, &task, store.Eq("key", key)); err != nil {
		w.t.Fatal(err)
	}
	var trees []core.Worktree
	if err := w.db().List(w.ctx, &trees, store.Q{Where: []store.Cond{store.Eq("task_id", task.ID)}, Order: "-generation", Limit: 1}); err != nil {
		w.t.Fatal(err)
	}
	if len(trees) == 0 {
		return core.Worktree{}
	}
	return trees[0]
}

func (w *world) ops(kind, origin string) []core.Operation {
	w.t.Helper()
	var ops []core.Operation
	if err := w.db().List(w.ctx, &ops, store.Q{Where: []store.Cond{store.Eq("kind", kind), store.Eq("origin", origin)}, Order: "created_at, id"}); err != nil {
		w.t.Fatal(err)
	}
	return ops
}

// ended says an operation's end, with its steps, for a failure's message.
func (w *world) ended(op core.Operation) string {
	var steps []core.OperationStep
	_ = w.db().List(w.ctx, &steps, store.Q{Where: []store.Cond{store.Eq("operation_id", op.ID)}, Order: "n"})
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s %s/%s %q result %s", op.Kind, op.Origin, op.State, op.Outcome, op.Diagnostics, op.Result)
	for _, s := range steps {
		fmt.Fprintf(&b, "\n  %d %s %s", s.N, s.Step, s.Data)
	}
	return b.String()
}

// gone checks that a tree is gone from disk: its folder, its admin
// folder in the checkout's repository and its branch.
func (w *world) gone(tree core.Worktree) {
	w.t.Helper()
	if _, err := os.Stat(filepath.Join(w.dir, "work", tree.ID)); !os.IsNotExist(err) {
		w.t.Errorf("the folder of %s is left: %v", tree.Branch, err)
	}
	admins, _ := os.ReadDir(filepath.Join(w.repo, ".git", "worktrees"))
	for _, a := range admins {
		w.t.Errorf("an admin folder is left: %s", a.Name())
	}
	if b := w.git(w.repo, "branch", "--list", tree.Branch); b != "" {
		w.t.Errorf("the branch %s is left: %q", tree.Branch, b)
	}
}

// commitAndEnd is a run's script: it commits a file in its folder, waits
// for the test's barrier, and ends done.
func commitAndEnd(file, barrier string) []fakeagent.Step {
	zero := 0
	return []fakeagent.Step{
		{Out: `{"type":"system","subtype":"init","cwd":".","session_id":"{session}","tools":["Bash"],"model":"claude-x","permissionMode":"bypassPermissions"}`},
		{Out: `{"type":"assistant","message":{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"I'll draw it."}]},"parent_tool_use_id":null,"session_id":"{session}"}`},
		{Touch: file},
		{Git: []string{"add", file}},
		{Git: []string{"commit", "-m", "Draw " + file}},
		{WaitFor: barrier},
		{Out: `{"type":"result","subtype":"success","is_error":false,"duration_ms":10,"num_turns":1,"result":"Drawn.","session_id":"{session}","permission_denials":[]}`},
		{Exit: &zero},
	}
}

func newWorld(t *testing.T, st store.Store, scripts ...[]fakeagent.Step) *world {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git: ", err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	e := engine.New(st, nil)
	ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Owner", OwnerEmail: "owner@example.com", OwnerHandle: "owner",
		WorkspaceSlug: "games", WorkspaceName: "Games"})
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, ctx: ctx, e: e, st: st, ws: ws, owner: owner, root: root, repo: filepath.Join(root, "sva"), origin: filepath.Join(root, "origin.git"),
		dir: filepath.Join(root, "data", "agents"), scripts: filepath.Join(root, "scripts.json"), barrier: filepath.Join(root, "barrier"), logs: &syncBuffer{}}
	raw, _ := json.Marshal(scripts)
	if err := os.WriteFile(w.scripts, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	// The project's checkout, its main pushed to a bare origin.
	w.git(root, "init", "--bare", "-b", "main", w.origin)
	w.git(root, "init", "-b", "main", w.repo)
	if err := os.WriteFile(filepath.Join(w.repo, "README.md"), []byte("# game\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.git(w.repo, "add", "README.md")
	w.git(w.repo, "commit", "-m", "The game")
	w.git(w.repo, "remote", "add", "origin", w.origin)
	w.git(w.repo, "push", "-u", "origin", "main")

	w.do("agent.create", M{"program": "claude", "name": "Alpha", "handle": "alpha"})
	w.do("project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	testdb.Agents(t, st, ws.ID) // the agents on

	h, err := e.TakeHold(ctx, engine.HoldOptions{Host: id.New()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	eng := e.Runner(ctx, h)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := append(gitEnv(), "FAKEAGENT=claude", "FAKEAGENT_SCRIPTS="+w.scripts, "FAKEAGENT_RECORD="+filepath.Join(root, "record.jsonl"))
	r, err := runner.New(runner.Deps{Engine: eng, Fence: seam.Fence(h.Fence()), Dir: w.dir, Env: system.EnvironmentOf(env), Home: filepath.Join(root, "home"),
		PassEnv: []string{"FAKEAGENT*", "GIT_AUTHOR_*", "GIT_COMMITTER_*", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM"}, Programs: map[string]string{"claude": exe},
		Quadit: filepath.Join(root, "bin", "quadit"), RunURL: "http://127.0.0.1:1", Machine: "Test Mac", Masker: masker.New(),
		Logger: slog.New(slog.NewTextHandler(w.logs, nil)), Parallel: func() int {
			n, err := engine.InstallParallel(ctx, st.In(""))
			if err != nil {
				t.Error(err)
			}
			return n
		}})
	if err != nil {
		t.Fatal(err)
	}
	eng.Wake = r.Wake
	done := make(chan error, 1)
	runCtx, stop := context.WithCancel(ctx)
	go func() { done <- r.Run(runCtx) }()
	t.Cleanup(func() {
		stop()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Error("the runner did not stop")
		}
		if t.Failed() {
			t.Log("the runner logged:\n" + w.logs.String())
		}
	})

	// The project's source: the checkout, in worktrees, merged by itself
	// and pushed.
	w.do("project.source.set", M{"project": "SVA", "path": w.repo, "mode": core.FolderWorktree, "base": "main", "merge": core.MergeAuto, "push": core.PushAfterMerge})
	w.waitFor("the source ready", func() bool {
		var src core.ProjectSource
		there, err := store.Find(ctx, w.db(), &src, store.Null("retired_at"))
		return err == nil && there && src.State == core.SourceReady && src.CheckedBinding == h.Binding()
	})
	return w
}

// TestTheAgentsWorkMergeAndCleanUpThroughTheRealSeam: a task's run commits
// in its worktree and ends done, its task done; Quadit merges and pushes
// it by itself, and the system's clean-up then removes the tree, its admin
// folder and its branch. Trees whose work is not merged are removed by a
// person, in each mode the runner may find one: refused for risk at
// first, done once confirmed.
func TestTheAgentsWorkMergeAndCleanUpThroughTheRealSeam(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		root := t.TempDir()
		var barriers []string
		scripts := [][]fakeagent.Step{commitAndEnd("boss.txt", filepath.Join(root, "boss"))}
		barriers = append(barriers, filepath.Join(root, "boss"))
		for n := range 4 {
			barriers = append(barriers, filepath.Join(root, fmt.Sprint("ship", n)))
			scripts = append(scripts, commitAndEnd(fmt.Sprintf("ship%d.txt", n), barriers[n+1]))
		}
		first := barriers[0]
		w := newWorld(t, st, scripts...)

		// The first task: run, done, merged by itself, cleaned up.
		key := w.do("task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		w.waitFor("the first run's commit", func() bool {
			tree := w.tree(key)
			return tree.ID != "" && tree.Disk == core.DiskMade && strings.Contains(w.git(filepath.Join(w.dir, "work", tree.ID), "log", "--oneline"), "Draw boss.txt")
		})
		w.do("task.update", M{"id": key, "status": "Done"})
		if err := os.WriteFile(first, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		w.waitFor("the merge by itself to end", func() bool {
			ops := w.ops(core.OpMerge, core.OpBySystem)
			return len(ops) == 1 && engine.OperationEnded(ops[0])
		})
		merge := w.ops(core.OpMerge, core.OpBySystem)[0]
		if merge.State != core.OpDone || merge.Outcome != seam.MergedPushed {
			t.Fatalf("the merge by itself: %s", w.ended(merge))
		}
		if got := w.git(w.origin, "log", "--oneline", "main"); !strings.Contains(got, "Draw boss.txt") {
			t.Fatalf("origin's main after the merge: %s", got)
		}
		merged := w.tree(key)
		w.waitFor("the clean-up to end", func() bool {
			ops := w.ops(core.OpRemove, core.OpBySystem)
			return len(ops) == 1 && engine.OperationEnded(ops[0])
		})
		if cleanup := w.ops(core.OpRemove, core.OpBySystem)[0]; cleanup.State != core.OpDone {
			t.Fatalf("the clean-up: %s", w.ended(cleanup))
		}
		w.gone(merged)

		// Trees whose work is not merged, removed by a person: refused for
		// risk at first, done once confirmed. Each as the runner finds it:
		// the whole tree; its admin folder alone (its folder gone); its branch
		// alone; its folder alone (its admin folder gone).
		admins := func() []string {
			found, _ := filepath.Glob(filepath.Join(w.repo, ".git", "worktrees", "*"))
			return found
		}
		for n, c := range []struct {
			mode    string
			prepare func(tree core.Worktree)
		}{
			{"tree", func(core.Worktree) {}},
			{"admin_dir", func(tree core.Worktree) {
				if err := os.RemoveAll(filepath.Join(w.dir, "work", tree.ID)); err != nil {
					t.Fatal(err)
				}
			}},
			{"branch", func(tree core.Worktree) {
				if err := os.RemoveAll(filepath.Join(w.dir, "work", tree.ID)); err != nil {
					t.Fatal(err)
				}
				w.git(w.repo, "worktree", "prune")
			}},
			{"folder", func(core.Worktree) {
				for _, a := range admins() {
					if err := os.RemoveAll(a); err != nil {
						t.Fatal(err)
					}
				}
			}},
		} {
			if c.mode == "folder" && !plainFolderLocks {
				t.Log("folder: left out until the runner takes a plain folder's locks without its admin folder (runOp: quadit-checkout.lock in a missing .git/worktrees/ID)")
				continue
			}
			file := fmt.Sprintf("ship%d.txt", n)
			key := w.do("task.create", M{"project": "SVA", "title": "Draw ship " + c.mode, "assignee": "@alpha"}).Key
			w.waitFor(c.mode+": the run's commit", func() bool {
				tree := w.tree(key)
				return tree.ID != "" && tree.Disk == core.DiskMade && strings.Contains(w.git(filepath.Join(w.dir, "work", tree.ID), "log", "--oneline"), "Draw "+file)
			})
			if err := os.WriteFile(barriers[n+1], nil, 0o600); err != nil {
				t.Fatal(err)
			}
			w.waitFor(c.mode+": the run to end and its claim to be reaped", func() bool {
				var runs []core.Run
				_ = w.db().List(w.ctx, &runs, store.Q{})
				for _, r := range runs {
					if slices.Contains(core.OpenRunStates, r.State) || r.ClaimID != "" && r.ReapedAt == 0 {
						return false
					}
				}
				return len(runs) == n+2
			})
			live := w.tree(key)
			c.prepare(live)
			remove := func(confirms string) core.Operation {
				t.Helper()
				ref := w.do("worktree.remove", M{"worktree": live.ID, "request_id": id.New(), "confirms": confirms}).Ref
				var op core.Operation
				w.waitFor(c.mode+": the removal to end", func() bool {
					return w.db().Get(w.ctx, &op, store.Eq("id", ref)) == nil && engine.OperationEnded(op)
				})
				return op
			}
			asked := remove("")
			var found struct {
				Inventory string `json:"inventory"`
			}
			_ = json.Unmarshal(asked.Result, &found)
			if asked.State != core.OpFailed || asked.Outcome != seam.ReasonNeedsConfirmation || found.Inventory == "" {
				t.Fatalf("%s: the removal of work not merged: %s", c.mode, w.ended(asked))
			}
			var inspected []core.OperationStep
			_ = w.db().List(w.ctx, &inspected, store.Where(store.Eq("operation_id", asked.ID), store.Eq("step", "inspected")))
			var facts seam.StepFacts
			if len(inspected) == 1 {
				_ = json.Unmarshal(inspected[0].Data, &facts)
			}
			if facts.Inventory == nil || facts.Inventory.Mode != c.mode {
				t.Fatalf("%s: found as another mode: %s", c.mode, w.ended(asked))
			}
			// What it puts at risk, as a person reads it: the run's commit.
			f, _, err := w.e.OperationFacts(w.ctx, w.ws.ID, asked.ID)
			if err != nil {
				t.Fatal(err)
			}
			var read struct {
				AtRisk *struct{ Commits int } `json:"at_risk"`
			}
			if err := json.Unmarshal(engine.ViewOperation(f, engine.OperationSight{}).Result, &read); err != nil || read.AtRisk == nil || read.AtRisk.Commits != 1 {
				t.Fatalf("%s: at risk: %s", c.mode, engine.ViewOperation(f, engine.OperationSight{}).Result)
			}
			// Its inventory's id is one UUID wherever a reader sees it: the
			// result, the inventory and the step that found it.
			v := engine.ViewOperation(f, engine.OperationSight{Diagnostics: true, Host: true, Admin: true})
			var step seam.StepFacts
			if len(v.Steps) > 0 {
				_ = json.Unmarshal(v.Steps[0].Data, &step)
			}
			if !id.Valid(found.Inventory) || v.Inventory == nil || v.Inventory.ID != found.Inventory || step.Inventory == nil || step.Inventory.ID != found.Inventory {
				t.Fatalf("%s: the inventory's id: result %s, inventory %+v, step %+v", c.mode, found.Inventory, v.Inventory, step.Inventory)
			}
			if confirmed := remove(found.Inventory); confirmed.State != core.OpDone {
				t.Fatalf("%s: the confirmed removal: %s", c.mode, w.ended(confirmed))
			}
			w.gone(live)
		}
	})
}

// TestAsManyRunsAsTheDefaultSaysWorkAtOnce: one agent given more tasks than
// an install that chose no limit takes at once works on that many side by
// side, each in its own worktree; the rest wait and start as places come
// free.
func TestAsManyRunsAsTheDefaultSaysWorkAtOnce(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		const more = 2
		barrier := filepath.Join(t.TempDir(), "go")
		var scripts [][]fakeagent.Step
		for n := range core.AgentsParallelDefault + more {
			scripts = append(scripts, commitAndEnd(fmt.Sprintf("part%d.txt", n), barrier))
		}
		w := newWorld(t, st, scripts...)
		var keys []string
		for n := range scripts {
			keys = append(keys, w.do("task.create", M{"project": "SVA", "title": fmt.Sprintf("Part %d", n), "assignee": "@alpha"}).Key)
		}
		inState := func(state string) int {
			n, err := w.db().Count(w.ctx, "runs", store.Eq("state", state))
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		w.waitFor("the default number of runs at work", func() bool { return inState(core.RunRunning) == core.AgentsParallelDefault })
		if n := inState(core.RunRequested); n != more {
			t.Fatalf("%d runs wait, want %d; %s", n, more, w.state())
		}
		if err := os.WriteFile(barrier, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		w.waitFor("every run done", func() bool { return inState(core.RunDone) == len(keys) })
		trees := map[string]bool{}
		for _, key := range keys {
			tree := w.tree(key)
			trees[tree.ID] = true
			if n := w.git(filepath.Join(w.dir, "work", tree.ID), "rev-list", "--count", "main..HEAD"); n != "1" {
				t.Errorf("%s has %s commits of its own in its worktree, want 1", key, n)
			}
		}
		if len(trees) != len(keys) {
			t.Errorf("%d worktrees for %d tasks", len(trees), len(keys))
		}
	})
}
