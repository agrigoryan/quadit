package runner

import (
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// mergeWorld is a folder of worktree mode with its main checkout on main,
// its origin (with remote) a bare repository beside it, and a chat's run
// under way in the main checkout: this test's own process stands for its
// program. The server is faked: the tasks' states, the approvals.
type mergeWorld struct {
	t                 *testing.T
	dir, repo, origin string
	setup             Setup
	identity          string
	run               string
	reads             *fakeReads
	srv               *fakeServer
}

type fakeReads struct {
	mu       sync.Mutex
	category map[string]string
	from     map[string][]string // the chats that handed each task off; none: C-30
	ids      map[string]string   // each task's id; none: taskID(KEY)
	approval string              // the state of every approval asked
	asked    []string
	question map[string]string // each decision's question, by its id
}

func (f *fakeReads) Task(_ context.Context, key string) (MergeTaskRead, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	from, ok := f.from[key]
	if !ok {
		from = []string{"C-30"}
	}
	return MergeTaskRead{ID: cmp.Or(f.ids[key], taskID(key)), Category: f.category[key], FromChats: from}, nil
}

func (f *fakeReads) OpenApproval(_ context.Context, chat, decision, person, question string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, chat+" "+decision+" @"+person+" "+question)
	f.question[decision] = question
	return nil
}

func (f *fakeReads) Decision(_ context.Context, _, decision string) (MergeDecision, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	q, ok := f.question[decision]
	if !ok {
		return MergeDecision{State: ApprovalGone}, nil
	}
	return MergeDecision{Kind: "approval", Question: q, State: f.approval}, nil
}

func newMergeWorld(t *testing.T, remote bool) *mergeWorld {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	m := &mergeWorld{t: t, dir: filepath.Join(root, "runner"), repo: filepath.Join(root, "game"), reads: &fakeReads{category: map[string]string{}, from: map[string][]string{}, ids: map[string]string{}, question: map[string]string{}}, srv: newFakeServer()}
	if err := os.MkdirAll(m.repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, m.repo, "init", "-q")
	gitT(t, m.repo, "config", "user.name", "Person")
	gitT(t, m.repo, "config", "user.email", "person@example.invalid")
	write(t, filepath.Join(m.repo, "README.md"), "# game\n")
	gitT(t, m.repo, "add", "-A")
	gitT(t, m.repo, "commit", "-q", "-m", "start")
	if remote {
		m.origin = filepath.Join(root, "origin.git")
		gitT(t, root, "init", "-q", "--bare", m.origin)
		gitT(t, m.repo, "remote", "add", "origin", m.origin)
		gitT(t, m.repo, "push", "-q", "-u", "origin", "main")
		gitT(t, m.repo, "remote", "set-head", "origin", "main")
	}
	identity, err := system.FolderIdentity(m.repo)
	if err != nil {
		t.Fatal(err)
	}
	m.identity = identity
	m.setup = Setup{Server: "http://127.0.0.1:1", Workspace: wire.SetupWorkspace{ID: "w"}, Computer: "c", Token: "t", MachineID: NewMachineID(),
		Folders: []LocalFolder{{ProjectID: "p1", Project: "SVA", Path: m.repo, Label: "~/game", Identity: identity, Mode: wire.ModeWorktree, Repo: m.repo}}}
	m.writeSetup()
	m.run = m.chatRun(&runChat{ID: id.New(), Key: "C-30", Asker: "bea"})
	return m
}

func (m *mergeWorld) writeSetup() {
	m.t.Helper()
	if err := WriteSetup(m.dir, m.setup); err != nil {
		m.t.Fatal(err)
	}
}

func (m *mergeWorld) settings(merge, push string) {
	m.setup.Folders[0].Merge, m.setup.Folders[0].Push = merge, push
	m.writeSetup()
}

// chatRun writes down a run under way, its program this process: a chat's
// in the main checkout when chat is set.
func (m *mergeWorld) chatRun(chat *runChat) string {
	m.t.Helper()
	return m.runOf("C-30", chat)
}

// runOf writes down a run of task under way, its program this process.
func (m *mergeWorld) runOf(task string, chat *runChat) string {
	m.t.Helper()
	k, err := newRunKey(id.New(), id.New())
	if err != nil {
		m.t.Fatal(err)
	}
	start, err := system.ProcessStart(os.Getpid())
	if err != nil {
		m.t.Skipf("the start of a process cannot be read here: %v", err)
	}
	rec := runRecord{Format: recordFormat, Machine: m.setup.MachineID, Host: hostName(), Run: k.run, Claim: k.claim, Key: task,
		Folder: m.repo, FolderID: m.identity, PID: os.Getpid(), Started: start, Chat: chat}
	if err := system.WriteJSONFile(k.record(m.dir), rec); err != nil {
		m.t.Fatal(err)
	}
	return k.run
}

// task is a task's worktree cut from from (origin/main or main), with a
// commit of its own writing file (none when file is ""), its last run
// ended at its head.
func (m *mergeWorld) task(key, from, file string) place.WorktreeRecord {
	m.t.Helper()
	path := place.WorktreePath(m.dir, taskID(key))
	branch := "quadit/" + key + "-work"
	baseCommit := gitT(m.t, m.repo, "rev-parse", from)
	gitT(m.t, m.repo, "worktree", "add", "-q", "-b", branch, path, baseCommit)
	if file != "" {
		write(m.t, filepath.Join(path, file), key+"\n")
		gitT(m.t, path, "add", "-A")
		gitT(m.t, path, "commit", "-q", "-m", "the work of "+key)
	}
	baseRef := "refs/remotes/origin/main"
	if from == "main" || m.origin == "" {
		baseRef = "refs/heads/main"
	}
	w := place.WorktreeRecord{Format: place.WorktreeFormat, ID: filepath.Base(path), Machine: m.setup.MachineID, ProjectID: "p1", Project: "SVA", Task: taskID(key), Key: key, Branch: branch,
		Base: "main", BaseRef: baseRef, BaseCommit: baseCommit, Path: path, Repo: m.repo, Folder: m.identity, Label: "~/" + key, Head: gitT(m.t, path, "rev-parse", "HEAD")}
	if err := system.WriteJSONFile(place.RecordOf(path), w); err != nil {
		m.t.Fatal(err)
	}
	m.reads.category[key] = "done"
	return w
}

// personCommits is the person's own commit on main in the main checkout.
func (m *mergeWorld) personCommits(file, text, subject string) string {
	m.t.Helper()
	write(m.t, filepath.Join(m.repo, file), text)
	gitT(m.t, m.repo, "add", "-A")
	gitT(m.t, m.repo, "commit", "-q", "-m", subject)
	return gitT(m.t, m.repo, "rev-parse", "HEAD")
}

func (m *mergeWorld) merge(key string, ask bool) (MergeResult, error) {
	return m.mergeIn(m.run, key, ask)
}

func (m *mergeWorld) mergeIn(run, key string, ask bool) (MergeResult, error) {
	return MergeTask(context.Background(), MergeRequest{Dir: m.dir, Run: run, Key: key, Ask: ask, Env: m.env(), Reads: m.reads, Server: m.srv})
}

// env is the command's environment: no configuration of the person's
// (git's global files are found in HOME).
func (m *mergeWorld) env() []string {
	home := filepath.Join(filepath.Dir(m.repo), "home")
	return append(testGitEnv(), "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"))
}

func (m *mergeWorld) head(ref string) string {
	return gitT(m.t, m.repo, "rev-parse", ref)
}

func (m *mergeWorld) originMain() string {
	return gitT(m.t, m.origin, "rev-parse", "main")
}

// merged holds the result to merged and pushed as asked, its words having
// each of words.
func (m *mergeWorld) merged(res MergeResult, err error, pushed bool, words ...string) {
	m.t.Helper()
	if err != nil || !res.Merged || res.Pushed != pushed {
		m.t.Fatalf("merged %v, pushed %v (want %v): %q, %v", res.Merged, res.Pushed, pushed, res.Words, err)
	}
	for _, w := range words {
		if !strings.Contains(res.Words, w) {
			m.t.Fatalf("the words %q have no %q", res.Words, w)
		}
	}
}

// refusedWith holds a refusal with words, nothing changed: the checkout's
// head and its files, origin's main.
func (m *mergeWorld) refusedWith(res MergeResult, err error, before, words string) {
	m.t.Helper()
	if !errors.Is(err, ErrMergeRefused) || res.Merged || res.Asked {
		m.t.Fatalf("not refused: %+v, %v", res, err)
	}
	if !strings.Contains(err.Error(), words) {
		m.t.Fatalf("the refusal %q has no %q", err, words)
	}
	if now := m.head("HEAD"); now != before {
		m.t.Fatalf("the checkout moved: %s, was %s", now, before)
	}
}

// The plain case: a done task of this chat, cut from origin's main, is
// merged (a fast-forward), pushed, origin holding it; the server is told
// the folder's worktrees at once; the merge is written down until pushed.
func TestTheRunnerMergesADoneTaskAndPushesIt(t *testing.T) {
	t.Parallel()
	m := newMergeWorld(t, true)
	w := m.task("SVA-1", "origin/main", "a.txt")
	res, err := m.merge("SVA-1", false)
	m.merged(res, err, true, "merged SVA-1", "pushed "+short(w.Head)+" to origin's main: 1 commit ("+short(w.Head)+" the work of SVA-1)")
	if m.head("HEAD") != w.Head || m.originMain() != w.Head {
		t.Fatalf("a fast-forward: here %s, origin %s, the task %s", m.head("HEAD"), m.originMain(), w.Head)
	}
	m.srv.mu.Lock()
	sweeps := m.srv.sweeps
	m.srv.mu.Unlock()
	if len(sweeps) != 1 || len(sweeps[0].Held) != 1 || sweeps[0].Held[0].Key != "SVA-1" {
		t.Fatalf("the worktrees told: %+v", sweeps)
	}
	if left, _ := readList[mergeRecord](mergesFile(m.dir)); len(left) != 0 {
		t.Fatalf("merges pushed are not kept: %+v", left)
	}
	// Merged again: nothing to merge, nothing to push.
	res, err = m.merge("SVA-1", false)
	m.merged(res, err, false, "is in main already")
}

// The turn that carries an approval's answer, or one a person's message
// started, need not name the task: whether it is this chat's is the
// server's to say (from_chats), when the command runs.
func TestATaskTheClaimNeverNamedIsMergedOnTheServersWord(t *testing.T) {
	t.Parallel()
	m := newMergeWorld(t, true)
	var c wire.Claim
	c.Chat.ID, c.Chat.ThreadID, c.Chat.Key, c.AskedBy = id.New(), id.New(), "C-30", "@bea" // no work, no news: SVA-1 is not named
	run := m.chatRun(chatOf(c))
	w := m.task("SVA-1", "origin/main", "a.txt")
	m.reads.from["SVA-1"] = []string{"C-12", "C-30"}
	res, err := m.mergeIn(run, "SVA-1", false)
	m.merged(res, err, true)
	if m.originMain() != w.Head {
		t.Fatal("not pushed")
	}
}

// A true merge: the base moved on origin's side by a task merged before;
// the merge commit is the command's own, and pushed.
func TestTheRunnerMergesTwoTasksAndPushesTheirMerge(t *testing.T) {
	t.Parallel()
	m := newMergeWorld(t, true)
	m.task("SVA-1", "origin/main", "a.txt")
	two := m.task("SVA-2", "origin/main", "b.txt")
	res, err := m.merge("SVA-1", false)
	m.merged(res, err, true)
	res, err = m.merge("SVA-2", false)
	m.merged(res, err, true, "merged SVA-2")
	result := m.head("HEAD")
	if result == two.Head || m.originMain() != result || gitT(t, m.repo, "rev-list", "--count", "--merges", "-1", "HEAD") != "1" {
		t.Fatalf("a true merge pushed: here %s, origin %s", result, m.originMain())
	}
	if subject := gitT(t, m.repo, "log", "-1", "--format=%s"); subject != "Merge SVA-2 (quadit/SVA-2-work)" {
		t.Fatalf("the merge's subject: %q", subject)
	}
}

// Two tasks in a row, the first not pushed (the folder pushed never
// then), the second cut from the local base holding the first's merge:
// once the folder pushes, the push holds both tasks' commits and the
// command's merges alone, and goes.
func TestTheSecondTaskCutFromTheLocalBaseIsPushedWithTheFirst(t *testing.T) {
	t.Parallel()
	m := newMergeWorld(t, true)
	m.settings("", wire.PushNever)
	m.task("SVA-1", "origin/main", "a.txt")
	m.personCommits("x.txt", "x\n", "not pushed either") // so the first is a true merge
	gitT(t, m.repo, "push", "-q", "origin", "main")
	res, err := m.merge("SVA-1", false)
	m.merged(res, err, false, "this folder never pushes")
	m.settings("", "")
	m.task("SVA-2", "main", "b.txt")
	res, err = m.merge("SVA-2", false)
	m.merged(res, err, true)
	if m.originMain() != m.head("HEAD") {
		t.Fatal("not pushed")
	}
}

// The person's own commit on the base before the merge: merged, not
// pushed, that commit named.
func TestThePersonsOwnCommitOnTheBaseIsNeverPushed(t *testing.T) {
	t.Parallel()
	m := newMergeWorld(t, true)
	m.task("SVA-1", "origin/main", "a.txt")
	mine := m.personCommits("mine.txt", "mine\n", "my own change")
	was := m.originMain()
	res, err := m.merge("SVA-1", false)
	m.merged(res, err, false, "not pushed", short(mine)+" my own change", "the person pushes")
	if m.originMain() != was {
		t.Fatal("origin moved")
	}
	if left, _ := readList[mergeRecord](mergesFile(m.dir)); len(left) != 1 || left[0].Task != "SVA-1" || left[0].Result != m.head("HEAD") {
		t.Fatalf("the merge written down: %+v", left)
	}
}

// A1: the person's commit carried inside the task's branch (cut from the
// local base holding it) is not the task's: not pushed.
func TestThePersonsCommitCarriedInATasksBranchIsNotPushed(t *testing.T) {
	t.Parallel()
	m := newMergeWorld(t, true)
	mine := m.personCommits("mine.txt", "mine\n", "my own change")
	m.task("SVA-1", "main", "a.txt")
	res, err := m.merge("SVA-1", false)
	m.merged(res, err, false, short(mine)+" my own change")
	if m.originMain() == m.head("HEAD") {
		t.Fatal("pushed")
	}
}

// What the command refuses, saying why, with nothing changed.
func TestTheRunnerRefusesAMergeItsRulesDoNotAllow(t *testing.T) {
	t.Parallel()
	t.Run("the branch moved after its run ended", func(t *testing.T) {
		t.Parallel()
		m := newMergeWorld(t, true)
		w := m.task("SVA-1", "origin/main", "a.txt")
		write(t, filepath.Join(w.Path, "late.txt"), "late\n")
		gitT(t, w.Path, "add", "-A")
		gitT(t, w.Path, "commit", "-q", "-m", "after the run")
		before := m.head("HEAD")
		res, err := m.merge("SVA-1", false)
		m.refusedWith(res, err, before, "moved since the last run of SVA-1 ended")
	})
	t.Run("a task of another chat", func(t *testing.T) {
		t.Parallel()
		m := newMergeWorld(t, true)
		m.task("SVA-1", "origin/main", "a.txt")
		m.reads.from["SVA-1"] = []string{"C-31"}
		res, err := m.merge("SVA-1", false)
		m.refusedWith(res, err, m.head("HEAD"), "is not a task this chat (C-30) handed off (C-31 did)")
	})
	t.Run("no chat named by the server", func(t *testing.T) {
		t.Parallel()
		m := newMergeWorld(t, true)
		m.task("SVA-1", "origin/main", "a.txt")
		m.reads.from["SVA-1"] = nil
		res, err := m.merge("SVA-1", false)
		m.refusedWith(res, err, m.head("HEAD"), "the server names no chat that handed off SVA-1")
	})
	for _, category := range []string{"started", "canceled"} {
		t.Run("a task "+category, func(t *testing.T) {
			t.Parallel()
			m := newMergeWorld(t, true)
			m.task("SVA-1", "origin/main", "a.txt")
			m.reads.category["SVA-1"] = category
			res, err := m.merge("SVA-1", false)
			m.refusedWith(res, err, m.head("HEAD"), "is not done (its status is "+category+")")
		})
	}
	t.Run("a dirty checkout", func(t *testing.T) {
		t.Parallel()
		m := newMergeWorld(t, true)
		m.task("SVA-1", "origin/main", "a.txt")
		write(t, filepath.Join(m.repo, "README.md"), "# changed\n")
		res, err := m.merge("SVA-1", false)
		m.refusedWith(res, err, m.head("HEAD"), "has changes to tracked files")
		if got, _ := os.ReadFile(filepath.Join(m.repo, "README.md")); string(got) != "# changed\n" {
			t.Fatalf("the person's change: %q", got)
		}
	})
	t.Run("another branch checked out", func(t *testing.T) {
		t.Parallel()
		m := newMergeWorld(t, true)
		m.task("SVA-1", "origin/main", "a.txt")
		gitT(t, m.repo, "switch", "-q", "-c", "mine")
		res, err := m.merge("SVA-1", false)
		m.refusedWith(res, err, m.head("HEAD"), "is on mine, not on main")
	})
	t.Run("outside a chat's run", func(t *testing.T) {
		t.Parallel()
		m := newMergeWorld(t, true)
		m.task("SVA-1", "origin/main", "a.txt")
		before := m.head("HEAD")
		res, err := m.mergeIn("", "SVA-1", false)
		m.refusedWith(res, err, before, "only inside a chat's run")
		res, err = m.mergeIn(id.New(), "SVA-1", false)
		m.refusedWith(res, err, before, "is not a run of this computer under way")
		res, err = m.mergeIn(m.chatRun(nil), "SVA-1", false)
		m.refusedWith(res, err, before, "is not a chat's run in the main checkout")
	})
	t.Run("a run that ended", func(t *testing.T) {
		t.Parallel()
		m := newMergeWorld(t, true)
		m.task("SVA-1", "origin/main", "a.txt")
		keys, _ := openRuns(m.dir)
		write(t, keys[0].end(m.dir), "{}")
		res, err := m.merge("SVA-1", false)
		m.refusedWith(res, err, m.head("HEAD"), "has ended")
	})
	t.Run("a merge --ask of a folder that does not ask", func(t *testing.T) {
		t.Parallel()
		m := newMergeWorld(t, true)
		m.task("SVA-1", "origin/main", "a.txt")
		res, err := m.merge("SVA-1", true)
		m.refusedWith(res, err, m.head("HEAD"), "merges without asking")
	})
}

// A conflict is aborted and said, the checkout as it was.
func TestAMergeThatConflictsIsAbortedAndTheCheckoutLeftAsItWas(t *testing.T) {
	t.Parallel()
	m := newMergeWorld(t, true)
	m.task("SVA-1", "origin/main", "README.md")
	before := m.personCommits("README.md", "# mine\n", "my readme")
	res, err := m.merge("SVA-1", false)
	m.refusedWith(res, err, before, "did not merge into main")
	if !strings.Contains(err.Error(), "the merge was aborted and the checkout is as it was") {
		t.Fatalf("the words: %v", err)
	}
	if st := gitT(t, m.repo, "status", "--porcelain"); st != "" {
		t.Fatalf("the checkout after: %q", st)
	}
}

// Origin set to push elsewhere, or to two places: merged, not pushed,
// said.
func TestAMergeIsNotPushedWhereOriginMayPushElsewhere(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]func(m *mergeWorld){
		"a push refspec": func(m *mergeWorld) {
			gitT(t, m.repo, "config", "remote.origin.push", "refs/heads/main:refs/heads/other")
		},
		"a second push URL": func(m *mergeWorld) {
			gitT(t, m.repo, "remote", "set-url", "--add", "--push", "origin", m.origin)
			gitT(t, m.repo, "remote", "set-url", "--add", "--push", "origin", m.origin+"-other")
		},
		"main following another branch": func(m *mergeWorld) { gitT(t, m.repo, "config", "branch.main.merge", "refs/heads/release") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newMergeWorld(t, true)
			m.task("SVA-1", "origin/main", "a.txt")
			set(m)
			was := m.originMain()
			res, err := m.merge("SVA-1", false)
			m.merged(res, err, false, "not pushed", "(the person pushes)")
			if m.originMain() != was {
				t.Fatal("origin moved")
			}
		})
	}
}

// Origin moved on: git refuses the push, which is said, and nothing else
// is done (never forced).
func TestAPushGitRefusesIsSaidAndLeft(t *testing.T) {
	t.Parallel()
	m := newMergeWorld(t, true)
	m.task("SVA-1", "origin/main", "a.txt")
	other := filepath.Join(t.TempDir(), "other")
	gitT(t, filepath.Dir(other), "clone", "-q", m.origin, other)
	write(t, filepath.Join(other, "o.txt"), "o\n")
	gitT(t, other, "add", "-A")
	gitT(t, other, "commit", "-q", "-m", "someone else's")
	gitT(t, other, "push", "-q", "origin", "main")
	theirs := m.originMain()
	res, err := m.merge("SVA-1", false)
	m.merged(res, err, false, "the push was refused", "nothing else was done")
	if m.originMain() != theirs {
		t.Fatal("origin's main was overwritten")
	}
}

// merge: ask: refused without the approval; --ask asks it with fixed
// words; merged once approved; refused when the head moved since.
func TestAFolderThatAsksMergesOnlyOnThePersonsApproval(t *testing.T) {
	t.Parallel()
	m := newMergeWorld(t, true)
	m.settings(wire.MergeAsk, "")
	w := m.task("SVA-1", "origin/main", "a.txt")
	before := m.head("HEAD")
	res, err := m.merge("SVA-1", false)
	m.refusedWith(res, err, before, "ask first with quadit runner merge SVA-1 --ask")
	res, err = m.merge("SVA-1", true)
	if err != nil || !res.Asked || res.Merged || len(m.reads.asked) != 1 {
		t.Fatalf("asked: %+v, %v, %q", res, err, m.reads.asked)
	}
	if want := "Merge SVA-1 (branch quadit/SVA-1-work at " + short(w.Head) + ") into main and push to origin?"; !strings.HasSuffix(m.reads.asked[0], " @bea "+want) || !strings.HasPrefix(m.reads.asked[0], "C-30 ") {
		t.Fatalf("the approval asked: %q", m.reads.asked[0])
	}
	for _, state := range []string{ApprovalOpen, ApprovalDeclined} {
		m.reads.approval = state
		res, err = m.merge("SVA-1", false)
		m.refusedWith(res, err, before, "SVA-1")
	}
	// A later run ended at another head: the approval was not for it.
	write(t, filepath.Join(w.Path, "more.txt"), "more\n")
	gitT(t, w.Path, "add", "-A")
	gitT(t, w.Path, "commit", "-q", "-m", "a later run")
	if err := recordHead(w.Path, gitT(t, w.Path, "rev-parse", "HEAD")); err != nil {
		t.Fatal(err)
	}
	m.reads.approval = ApprovalApproved
	res, err = m.merge("SVA-1", false)
	m.refusedWith(res, err, before, "moved since its merge was asked")
	if _, err := m.merge("SVA-1", true); err != nil {
		t.Fatal(err)
	}
	res, err = m.merge("SVA-1", false)
	m.merged(res, err, true)
	if left, _ := readList[mergeAsk](mergeAsksFile(m.dir)); len(left) != 0 {
		t.Fatalf("the ask is dropped once merged: %+v", left)
	}
	// Asked without the push, then the folder pushes: merged on that
	// approval, never pushed (T3); merged again, the approval is spent
	// (P10).
	m.settings(wire.MergeAsk, wire.PushNever)
	m.task("SVA-2", "origin/main", "b.txt")
	if _, err := m.merge("SVA-2", true); err != nil || strings.Contains(m.reads.asked[len(m.reads.asked)-1], "push") {
		t.Fatalf("asked without the push: %v, %q", err, m.reads.asked)
	}
	m.settings(wire.MergeAsk, "")
	was := m.originMain()
	res, err = m.merge("SVA-2", false)
	m.merged(res, err, false, "not pushed: the approval did not say the base is pushed")
	res, err = m.merge("SVA-2", false)
	m.merged(res, err, false, "is in main already", "the approval was spent")
	if m.originMain() != was {
		t.Fatal("pushed without an approval of the push")
	}
}

// A1, A2: an approval is of the command's words, and of the chat it was
// asked on.
func TestAnApprovalIsOfItsWordsAndItsChat(t *testing.T) {
	t.Parallel()
	m := newMergeWorld(t, true)
	m.settings(wire.MergeAsk, "")
	m.task("SVA-1", "origin/main", "a.txt")
	m.reads.approval = ApprovalApproved
	if _, err := m.merge("SVA-1", true); err != nil {
		t.Fatal(err)
	}
	asks, _ := readList[mergeAsk](mergeAsksFile(m.dir))
	m.reads.question[asks[0].Decision] = "Shall we have lunch?"
	before := m.head("HEAD")
	res, err := m.merge("SVA-1", false)
	m.refusedWith(res, err, before, "no longer has the command's words")
	other := m.chatRun(&runChat{ID: id.New(), Key: "C-31", Asker: "bea"})
	m.reads.from["SVA-1"] = []string{"C-30", "C-31"}
	m.reads.question[asks[0].Decision] = asks[0].Question
	res, err = m.mergeIn(other, "SVA-1", false)
	m.refusedWith(res, err, before, "was asked on another chat (C-30)")
	res, err = m.merge("SVA-1", false)
	m.merged(res, err, true)
}

// P1, P3: what the merge made is checked. The person's merge options
// cannot make it another kind of merge; a commit made in the middle of it
// (here by the person's own post-merge hook) is neither the task's head
// nor the command's merge: nothing is written down or pushed, nothing
// undone.
func TestWhatAMergeMadeIsChecked(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script, executable as macOS and Linux run it")
	}
	m := newMergeWorld(t, true)
	w := m.task("SVA-1", "origin/main", "a.txt")
	m.personCommits("x.txt", "x\n", "pushed by the person")
	gitT(t, m.repo, "push", "-q", "origin", "main")
	before := m.head("HEAD")
	gitT(t, m.repo, "config", "branch.main.mergeOptions", "--no-commit --squash")
	res, err := m.merge("SVA-1", false)
	m.merged(res, err, true)
	if parents := gitT(t, m.repo, "rev-parse", "HEAD^@"); parents != before+"\n"+w.Head || m.originMain() != m.head("HEAD") {
		t.Fatalf("the merge made %q", parents)
	}

	m = newMergeWorld(t, true)
	m.task("SVA-1", "origin/main", "a.txt")
	hook(t, m.repo, "post-merge", "echo p > p.txt && git add p.txt && git -c user.name=p -c user.email=p@example.invalid commit -q -m \"the person's, meanwhile\"")
	was := m.originMain()
	res, err = m.merge("SVA-1", false)
	if err == nil || errors.Is(err, ErrMergeRefused) || res.Merged || !strings.Contains(err.Error(), "did not end as asked") || !strings.Contains(err.Error(), "nothing is written down or pushed") {
		t.Fatalf("a merge that made another commit: %+v, %v", res, err)
	}
	if left, _ := readList[mergeRecord](mergesFile(m.dir)); len(left) != 0 || m.originMain() != was {
		t.Fatalf("written down %+v, or pushed", left)
	}
	if subject := gitT(t, m.repo, "log", "-1", "--format=%s"); subject != "the person's, meanwhile" {
		t.Fatalf("undone: %q", subject)
	}
}

// C4: the person's hooks run for the merge's push, as for their own: one
// that refuses it is a refused push, said and left; merged again with
// merge: auto, the push is tried again (P10).
func TestThePersonsPrePushHookRunsAndMayRefuse(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script, executable as macOS and Linux run it")
	}
	m := newMergeWorld(t, true)
	marker := filepath.Join(t.TempDir(), "pushed")
	hook(t, m.repo, "pre-push", "touch "+marker)
	m.task("SVA-1", "origin/main", "a.txt")
	res, err := m.merge("SVA-1", false)
	m.merged(res, err, true)
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the pre-push hook did not run: %v", err)
	}

	m = newMergeWorld(t, true)
	hook(t, m.repo, "pre-push", "echo 'checks failed' >&2; exit 1")
	w := m.task("SVA-1", "origin/main", "a.txt")
	was := m.originMain()
	res, err = m.merge("SVA-1", false)
	m.merged(res, err, false, "the push was refused", "nothing else was done")
	if m.originMain() != was || m.head("HEAD") != w.Head {
		t.Fatal("origin moved, or the merge went")
	}
	hook(t, m.repo, "pre-push", "exit 0")
	res, err = m.merge("SVA-1", false)
	m.merged(res, err, true, "is in main already", "pushed")
	if m.originMain() != w.Head {
		t.Fatal("not pushed on the retry")
	}
}

// hook is the person's own hook name in the repository at repo.
func hook(t *testing.T, repo, name, script string) {
	t.Helper()
	path := filepath.Join(repo, ".git", "hooks", name)
	write(t, path, "#!/bin/sh\n"+script+"\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

// P4, P2, P6: a commit is a task's only when its merge added it to the
// base; a merge no longer in the base's history vouches for nothing.
func TestACommitIsATasksOnlyWhenItsMergeAddedIt(t *testing.T) {
	t.Parallel()
	t.Run("the base merged into the task's branch", func(t *testing.T) {
		t.Parallel()
		m := newMergeWorld(t, true)
		mine := m.personCommits("mine.txt", "mine\n", "my own change")
		w := m.task("SVA-1", "origin/main", "a.txt")
		gitT(t, w.Path, "merge", "-q", "--no-edit", "main")
		if err := recordHead(w.Path, gitT(t, w.Path, "rev-parse", "HEAD")); err != nil {
			t.Fatal(err)
		}
		was := m.originMain()
		res, err := m.merge("SVA-1", false)
		m.merged(res, err, false, "not pushed", short(mine)+" my own change")
		if m.originMain() != was {
			t.Fatal("pushed")
		}
	})
	t.Run("a task with no commit cut from the person's", func(t *testing.T) {
		t.Parallel()
		m := newMergeWorld(t, true)
		mine := m.personCommits("mine.txt", "mine\n", "my own change")
		m.task("SVA-1", "main", "")
		gitT(t, m.repo, "reset", "-q", "--hard", "origin/main")
		was := m.originMain()
		res, err := m.merge("SVA-1", false)
		m.merged(res, err, false, "not pushed", short(mine)+" my own change")
		if m.originMain() != was {
			t.Fatal("pushed")
		}
	})
	t.Run("a merge gone from the base", func(t *testing.T) {
		t.Parallel()
		m := newMergeWorld(t, true)
		m.settings("", wire.PushNever)
		one := m.task("SVA-1", "origin/main", "a.txt")
		m.personCommits("x.txt", "x\n", "pushed by the person")
		gitT(t, m.repo, "push", "-q", "origin", "main")
		res, err := m.merge("SVA-1", false)
		m.merged(res, err, false)
		gitT(t, m.repo, "reset", "-q", "--hard", "origin/main")                                        // the command's merge gone
		gitT(t, m.repo, "merge", "-q", "--no-ff", "--no-edit", "-m", "the person's merge", one.Branch) // the work, merged by hand
		m.settings("", "")
		m.task("SVA-2", "origin/main", "b.txt")
		was := m.originMain()
		res, err = m.merge("SVA-2", false)
		m.merged(res, err, false, "not pushed", short(one.Head)+" the work of SVA-1")
		if m.originMain() != was {
			t.Fatal("pushed")
		}
	})
}

// A5, A7, A4, T4: refused while a run of the task works, while git is in
// the middle of something in the checkout, when the server's task is not
// the worktree's, and when the merges written down cannot be read.
func TestAMergeIsRefusedWhileTheTaskOrTheCheckoutIsBusy(t *testing.T) {
	t.Parallel()
	t.Run("a run of the task working", func(t *testing.T) {
		t.Parallel()
		m := newMergeWorld(t, true)
		m.task("SVA-1", "origin/main", "a.txt")
		run := m.runOf("SVA-1", nil)
		res, err := m.merge("SVA-1", false)
		m.refusedWith(res, err, m.head("HEAD"), "SVA-1 has a run working now (run "+run+")")
	})
	t.Run("a bisect under way", func(t *testing.T) {
		t.Parallel()
		m := newMergeWorld(t, true)
		m.task("SVA-1", "origin/main", "a.txt")
		gitT(t, m.repo, "bisect", "start")
		res, err := m.merge("SVA-1", false)
		m.refusedWith(res, err, m.head("HEAD"), "a bisect is in progress")
	})
	t.Run("another task of that key on the server", func(t *testing.T) {
		t.Parallel()
		m := newMergeWorld(t, true)
		m.task("SVA-1", "origin/main", "a.txt")
		m.reads.ids["SVA-1"] = "t-another"
		res, err := m.merge("SVA-1", false)
		m.refusedWith(res, err, m.head("HEAD"), "is not the task its worktree here was made for")
	})
	t.Run("the merges written down unreadable", func(t *testing.T) {
		t.Parallel()
		m := newMergeWorld(t, true)
		m.task("SVA-1", "origin/main", "a.txt")
		write(t, mergesFile(m.dir), "{")
		res, err := m.merge("SVA-1", false)
		m.refusedWith(res, err, m.head("HEAD"), "merges.json cannot be read")
		if got, _ := os.ReadFile(mergesFile(m.dir)); string(got) != "{" {
			t.Fatalf("written over: %q", got)
		}
	})
}

// push: never, and no remote: merged, not pushed, said.
func TestAMergeIsNotPushedWhenTheFolderNeverPushesOrHasNoRemote(t *testing.T) {
	t.Parallel()
	m := newMergeWorld(t, true)
	m.settings("", wire.PushNever)
	m.task("SVA-1", "origin/main", "a.txt")
	was := m.originMain()
	res, err := m.merge("SVA-1", false)
	m.merged(res, err, false, "not pushed: this folder never pushes")
	if m.originMain() != was {
		t.Fatal("pushed")
	}
	local := newMergeWorld(t, false)
	w := local.task("SVA-1", "main", "a.txt")
	res, err = local.merge("SVA-1", false)
	local.merged(res, err, false, "not pushed: the repository has no remote origin")
	if local.head("HEAD") != w.Head {
		t.Fatal("not merged")
	}
}

// E1: a branch kept until pushed is deleted only while it stands at the
// commit it was kept at: one moved since, here onto a commit origin
// holds, stays, and is let go of.
func TestAKeptBranchThatMovedIsNotDeleted(t *testing.T) {
	t.Parallel()
	m := newMergeWorld(t, true)
	w := m.task("SVA-1", "main", "a.txt")
	k := keptBranch{Machine: m.setup.MachineID, Repo: m.repo, Branch: w.Branch, Base: "main", Head: w.Head}
	if err := changeBranchesKept(context.Background(), m.dir, func(have []keptBranch) []keptBranch { return append(have, k) }); err != nil {
		t.Fatal(err)
	}
	gitT(t, m.repo, "worktree", "remove", "--force", w.Path)
	if err := os.Remove(place.RecordOf(w.Path)); err != nil {
		t.Fatal(err)
	}
	gitT(t, m.repo, "branch", "-f", w.Branch, "origin/main") // moved by hand, onto what origin holds
	s := &serving{cfg: Config{Dir: m.dir, Server: m.srv}, times: defaultTimings(), srv: m.srv, env: testGitEnv(), setup: m.setup, machine: m.setup.MachineID}
	s.dropBranchesKept(context.Background())
	if !gitTOK(m.repo, "rev-parse", "--verify", "-q", "refs/heads/"+w.Branch) {
		t.Fatal("a branch that moved was deleted")
	}
	if left := s.branchesKept(); len(left) != 0 {
		t.Fatalf("a branch that moved is let go of: %+v", left)
	}
}

func gitTOK(dir string, args ...string) bool {
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = dir, testGitEnv()
	return cmd.Run() == nil
}
