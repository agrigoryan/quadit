package runner

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// C18c, C18d: a chat of no project works in a folder of its own, made on
// its first run and kept for the next, plain; every project folder of the
// computer is open to Claude Code (--add-dir, sorted by key, also when
// resumed); the prompt names them, says other runs may work there, and
// that a task names its project; its record keeps the chat as one of no
// project; what it changed is told per project folder, its own folder's
// scratch files never.
func TestAChatOfNoProjectWorksInAFolderOfItsOwnWithEveryProjectFolderOpen(t *testing.T) {
	t.Parallel()
	w, repo := worktreeWorld(t, false)
	goOn := filepath.Join(t.TempDir(), "go-on")
	w.play(fresh(fakeagent.Step{Touch: filepath.Join(repo, "notes.txt")}, fakeagent.Step{Touch: "scratch.txt"}, fakeagent.Step{WaitFor: goOn}), fresh())
	c := w.anywhere("C-40")
	first := w.srv.request(c)
	w.serve()
	folder := chatFolderPath(w.dir, c.Chat.ThreadID)
	eventually(t, "the program started", func() bool { return len(w.starts()) == 1 })
	rec := liveRecordOf(t, w.dir, "C-40")
	if rec.Chat == nil || !rec.Chat.Anywhere || rec.Chat.Key != "C-40" || rec.Folder != folder || rec.FolderID != chatLockKey(folder) {
		t.Fatalf("the run's record: %+v (chat %+v)", rec, rec.Chat)
	}
	write(t, goOn, "")
	end := w.srv.waitEnd(t, first)
	if end.State != wire.StateDone || end.Tree != nil || len(end.Files) != 1 || end.Files[0] != (wire.FileChange{Project: "SVA", Path: "notes.txt", Added: 1}) {
		t.Fatalf("the end: %+v", end)
	}
	start := w.startOf(t, first)
	if start.Dir != folder {
		t.Fatalf("it worked in %s, not %s", start.Dir, folder)
	}
	if _, err := os.Stat(filepath.Join(folder, ".git")); !os.IsNotExist(err) {
		t.Fatalf("the chat's folder is a repository: %v", err)
	}
	dirs := []string{"--add-dir", w.folders["GAM"], "--add-dir", repo}
	if i := slices.Index(start.Argv, "--add-dir"); i < 0 || !slices.Equal(start.Argv[i:i+4], dirs) {
		t.Fatalf("the program's folders: %q", start.Argv)
	}
	if acc := w.srv.run(first).accepted; acc == nil || acc.Place != nil {
		t.Fatalf("the accept: %+v", acc)
	}
	p := start.Stdin
	for _, words := range []string{
		"for the chat C-40 with @bea, which is about no one project",
		"is this chat's own folder, for notes and scratch files",
		"- GAM: " + w.folders["GAM"] + " (worked in place)",
		"- SVA: " + repo + " (the main checkout of a folder of worktrees)",
		"Other runs may be working in those folders while you do: look at `git status`",
		"larger work is better handed off as a task",
		"`quadit new PROJECT \"TITLE\" assignee=@WHO",
		"`quadit runner merge KEY`",
		"work only in this chat's folder and the project folders named above",
	} {
		if !strings.Contains(p, words) {
			t.Fatalf("the prompt has no %q:\n%s", words, p)
		}
	}
	if strings.Contains(p, "project {project}") || strings.Contains(p, "about project") {
		t.Fatalf("the prompt names a project:\n%s", p)
	}

	// Its next run is in the very folder, what it left there kept.
	next := c
	next.Run.ID = id.New()
	second := w.srv.request(next)
	if end := w.srv.waitEnd(t, second); end.State != wire.StateDone || len(end.Files) != 0 {
		t.Fatalf("the second end: %+v", end)
	}
	if got := w.startOf(t, second); got.Dir != folder || !slices.Contains(got.Argv, "--add-dir") {
		t.Fatalf("the second start: %s %q", got.Dir, got.Argv)
	}
	if _, err := os.Stat(filepath.Join(folder, "scratch.txt")); err != nil {
		t.Fatalf("the chat's folder was not kept: %v", err)
	}
}

// C18d: a chat of no project takes no project folder's turn, beside a run
// in a folder worked in place, but two runs of the same chat never
// overlap, even when the server hands out both: the second waits for the
// chat's folder.
func TestAChatOfNoProjectTakesNoFoldersTurnButNeverOverlapsItself(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	w.srv.set(func(s *fakeServer) { s.anyFolder, s.computer.Parallel = true, 3 })
	goOn := filepath.Join(t.TempDir(), "go-on")
	w.play(fresh(fakeagent.Step{WaitFor: goOn}), fresh(fakeagent.Step{WaitFor: goOn}), fresh())
	c := w.anywhere("C-41")
	task, chat := w.srv.request(w.claim("SVA-1")), w.srv.request(c)
	again := c
	again.Run.ID = id.New()
	w.serve()
	eventually(t, "the task's program and the chat's started at once", func() bool { return len(w.starts()) == 2 })
	w.srv.request(again)
	eventually(t, "the chat's second run waiting for its folder", func() bool {
		return strings.Contains(w.out.String(), "run "+again.Run.ID+": waiting for the folder: run "+chat)
	})
	time.Sleep(200 * time.Millisecond)
	if n := len(w.starts()); n != 2 {
		t.Fatalf("%d programs started", n)
	}
	write(t, goOn, "")
	for _, run := range []string{task, chat, again.Run.ID} {
		if end := w.srv.waitEnd(t, run); end.State != wire.StateDone {
			t.Fatalf("the end of %s: %+v", run, end)
		}
	}
}

// C18c: with no project folder on the computer the chat still runs, in
// its own folder, nothing more open, and the prompt says so.
func TestAChatOfNoProjectOnAComputerWithNoFolder(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	setup, err := ReadSetup(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	setup.Folders = nil
	if err := WriteSetup(w.dir, setup); err != nil {
		t.Fatal(err)
	}
	w.play(fresh())
	run := w.srv.request(w.anywhere("C-42"))
	w.serve()
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone {
		t.Fatalf("the end: %+v", end)
	}
	start := w.startOf(t, run)
	if slices.Contains(start.Argv, "--add-dir") || !strings.Contains(start.Stdin, "Test Mac has no project folder: plan, and make tasks for the work.") {
		t.Fatalf("the start: %q\n%s", start.Argv, start.Stdin)
	}
}

// C18c, B4, Windows: the chat's folder is named by its thread's id alone
// (never the chat's own id, which may be given and used again), of a form
// every system takes as a folder's name; a claim whose thread id is not
// one is refused before any folder is made.
func TestTheChatsFolderIsNamedByItsThreadsID(t *testing.T) {
	t.Parallel()
	thread := id.New()
	if got := chatFolderPath("/r", thread); got != filepath.Join("/r", "chats", thread) {
		t.Fatalf("the chat's folder: %s", got)
	}
	for _, bad := range []wire.ClaimOwner{{ID: id.New(), ThreadID: "../../x", Key: "C-1"}, {ID: id.New(), ThreadID: thread, Key: "C-1/.."}, {ID: id.New(), Key: "C-1"}} {
		c := wire.Claim{Chat: bad}
		if c.CheckOwner() == "" {
			t.Errorf("%+v taken", bad)
		}
	}
}

// C18c: Claude Code is given each further folder, fresh and resumed;
// Codex, its sandbox off already, none (its exec resume takes none).
func TestTheProgramsAreGivenTheFoldersTheyNeed(t *testing.T) {
	t.Parallel()
	dirs := []string{"/p/gam", "/p/sva"}
	for _, resume := range []string{"", "s"} {
		args := agent.ClaudeCode{}.Command(agent.RunSpec{Session: "s", Resume: resume, Title: "C-1", Folder: "/c", Dirs: dirs})
		i := slices.Index(args, "--add-dir")
		if i < 0 || !slices.Equal(args[i:i+4], []string{"--add-dir", "/p/gam", "--add-dir", "/p/sva"}) || !slices.Contains(args, "bypassPermissions") {
			t.Fatalf("claude, resume %q: %q", resume, args)
		}
		if got := (agent.Codex{}).Command(agent.RunSpec{Session: "s", Resume: resume, Folder: "/c", Dirs: dirs}); slices.Contains(got, "--add-dir") || slices.Contains(got, "/p/gam") {
			t.Fatalf("codex, resume %q: %q", resume, got)
		}
	}
	if args := (agent.ClaudeCode{}).Command(agent.RunSpec{Session: "s", Title: "SVA-1", Folder: "/c"}); slices.Contains(args, "--add-dir") {
		t.Fatalf("a run of a project's folder is given no further folder: %q", args)
	}
}

// liveRecordOf is the record of the run of key under way.
func liveRecordOf(t *testing.T, dir, key string) runRecord {
	t.Helper()
	var found runRecord
	eventually(t, "the record of "+key, func() bool {
		keys, _ := openRuns(dir)
		for _, k := range keys {
			if rec, err := readRecord(dir, k); err == nil && rec.Key == key && rec.Folder != "" {
				found = rec
				return true
			}
		}
		return false
	})
	return found
}

// anywhereRun writes down a run of chat C-30 of no project under way, in
// its own folder, its program this process.
func (m *mergeWorld) anywhereRun() string {
	m.t.Helper()
	k, err := newRunKey(id.New(), id.New())
	if err != nil {
		m.t.Fatal(err)
	}
	start, err := system.ProcessStart(os.Getpid())
	if err != nil {
		m.t.Skipf("the start of a process cannot be read here: %v", err)
	}
	folder := chatFolderPath(m.dir, id.New())
	rec := runRecord{Format: recordFormat, Machine: m.setup.MachineID, Host: hostName(), Run: k.run, Claim: k.claim, Key: "C-30",
		Folder: folder, FolderID: chatLockKey(folder), PID: os.Getpid(), Started: start, Chat: &runChat{ID: id.New(), Key: "C-30", Asker: "bea", Anywhere: true}}
	if err := system.WriteJSONFile(k.record(m.dir), rec); err != nil {
		m.t.Fatal(err)
	}
	return k.run
}

// C18e: quadit runner merge in a chat of no project finds the folder of
// the task's project on this computer and merges there, with that
// folder's merge and push settings and its approval rule; a task of a
// project this computer has no folder for, or one worked in place, is
// refused with how to go on.
func TestAChatOfNoProjectMergesInTheFolderOfTheTasksProject(t *testing.T) {
	t.Parallel()
	m := newMergeWorld(t, true)
	m.run = m.anywhereRun()
	w := m.task("SVA-1", "origin/main", "a.txt")
	res, err := m.merge("SVA-1", false)
	m.merged(res, err, true, "merged SVA-1")
	if m.head("HEAD") != w.Head || m.originMain() != w.Head {
		t.Fatalf("merged and pushed: here %s, origin %s, the task %s", m.head("HEAD"), m.originMain(), w.Head)
	}

	// The folder's own rule: its merges are approved first.
	m.settings(wire.MergeAsk, wire.PushNever)
	w2 := m.task("SVA-2", "main", "b.txt")
	before := m.head("HEAD")
	res, err = m.merge("SVA-2", false)
	m.refusedWith(res, err, before, "ask first with quadit runner merge SVA-2 --ask")
	if res, err = m.merge("SVA-2", true); err != nil || !res.Asked || len(m.reads.asked) != 1 || !strings.HasPrefix(m.reads.asked[0], "C-30 ") {
		t.Fatalf("asked: %+v, %v, %q", res, err, m.reads.asked)
	}
	m.reads.approval = ApprovalApproved
	res, err = m.merge("SVA-2", false)
	m.merged(res, err, false, "merged SVA-2")
	if m.head("HEAD") != w2.Head && !gitTOK(m.repo, "merge-base", "--is-ancestor", w2.Head, "HEAD") {
		t.Fatalf("SVA-2 not merged: %s", m.head("HEAD"))
	}

	// No folder of the project here.
	before = m.head("HEAD")
	m.reads.category["GAM-3"] = "done"
	res, err = m.merge("GAM-3", false)
	m.refusedWith(res, err, before, "this computer has no folder for project GAM, so GAM-3 is not merged here: quadit runner add GAM FOLDER adds one")

	// A folder of the project worked in place.
	m.setup.Folders = append(m.setup.Folders, LocalFolder{ProjectID: "p2", Project: "GAM", Path: m.repo, Label: "~/gam", Identity: m.identity})
	m.writeSetup()
	res, err = m.merge("GAM-3", false)
	m.refusedWith(res, err, before, "the folder of GAM on this computer, ~/gam, is worked in place")
}
