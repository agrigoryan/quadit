package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// C7: a chat on a folder of worktree mode works in the main checkout
// itself (no worktree, no fetch, no setup), beside a task's run in its
// worktree, both at once; its accept says the place main, its end tells
// no tree, and the files it changed are those of the main checkout.
func TestAChatWorksInTheMainCheckoutBesideAWorktreeRun(t *testing.T) {
	t.Parallel()
	w, repo := worktreeWorld(t, false)
	both := filepath.Join(t.TempDir(), "both-started")
	touched := fakeagent.Step{Touch: "notes.txt"}
	w.play(fresh(fakeagent.Step{WaitFor: both}, touched), fresh(fakeagent.Step{WaitFor: both}, touched))
	task, chat := w.srv.request(w.claim("SVA-1")), w.srv.request(w.chat("C-30"))
	w.serve()
	eventually(t, "both programs started at once", func() bool { return len(w.starts()) == 2 })
	write(t, both, "")
	if end := w.srv.waitEnd(t, task); end.State != wire.StateDone || end.Tree == nil {
		t.Fatalf("the task's end: %+v", end)
	}
	end := w.srv.waitEnd(t, chat)
	if end.State != wire.StateDone || end.Tree != nil || len(end.Files) != 1 || end.Files[0].Path != "notes.txt" {
		t.Fatalf("the chat's end: %+v", end)
	}
	if got := w.startOf(t, task).Dir; got != w.worktree("SVA-1") {
		t.Fatalf("the task worked in %s", got)
	}
	if got := w.startOf(t, chat).Dir; got != repo {
		t.Fatalf("the chat worked in %s", got)
	}
	if mode := w.srv.run(chat).claim.Place.Mode; mode != wire.ModeMain {
		t.Fatalf("the chat's place %q", mode)
	}
	if acc := w.srv.run(chat).accepted; acc == nil || acc.Place == nil || *acc.Place != (wire.Place{Mode: wire.ModeMain}) {
		t.Fatalf("the chat's accept: %+v", acc)
	}
	if _, err := os.Stat(w.worktree("C-30")); !os.IsNotExist(err) || len(w.notices(chat)) != 0 {
		t.Fatalf("a worktree for the chat: %v, notices %q", err, w.notices(chat))
	}
	p := w.startOf(t, chat).Stdin
	for _, words := range []string{"for the chat C-30 with @bea about project SVA", "is in the main checkout of the repository, the person's own", "goes into main with `quadit runner merge KEY`",
		"SVA-1  @builder  working  quadit/SVA-1-a-task  \"A task\" (from this chat)", "How you plan:"} {
		if !strings.Contains(p, words) {
			t.Fatalf("the chat's prompt has no %q:\n%s", words, p)
		}
	}
}

// C8b, C8c: a folder's merge and push are told to the server with it,
// their defaults said when none was asked; a chat in its main checkout is
// told to merge through quadit runner merge, asked first when the folder
// says so, and its run's record keeps what the command checks against:
// the chat and its person.
func TestAChatMergesThroughTheRunnerAsItsFolderSays(t *testing.T) {
	t.Parallel()
	w, _ := worktreeWorld(t, true)
	barrier := filepath.Join(t.TempDir(), "go-on")
	w.play(fresh(fakeagent.Step{WaitFor: barrier}), fresh())
	told := func(merge, push string) {
		t.Helper()
		var f wire.Folder
		eventually(t, "the folder told", func() bool {
			w.srv.set(func(s *fakeServer) { f, _ = s.folderLocked("SVA") })
			return f.Merge == merge && f.Push == push
		})
		if f.Mode != wire.ModeWorktree {
			t.Fatalf("the folder told: %+v", f)
		}
	}
	w.serve()
	told(wire.MergeAuto, wire.PushAfterMerge)
	outcome := wire.Item{ID: id.New(), Seq: 81, Type: "handoff", Author: "@bea", Outcome: &wire.Outcome{Task: "SVA-7", Outcome: "done", Assignee: "builder"}}
	chat := w.srv.request(w.chat("C-30", outcome))
	var rec runRecord
	eventually(t, "the chat's run written down", func() bool {
		keys, _ := openRuns(w.dir)
		for _, k := range keys {
			if r, err := readRecord(w.dir, k); err == nil && r.Run == chat && r.Chat != nil {
				rec = r
				return true
			}
		}
		return false
	})
	if c := rec.Chat; c.Key != "C-30" || c.Asker != "bea" {
		t.Fatalf("the chat kept: %+v", c)
	}
	write(t, barrier, "")
	w.srv.waitEnd(t, chat)
	start := w.startOf(t, chat)
	if start.Env["QUADIT_RUNNER_DIR"] != w.dir {
		t.Fatalf("the program's QUADIT_RUNNER_DIR: %q", start.Env["QUADIT_RUNNER_DIR"])
	}
	for _, words := range []string{"never run `git merge`, `git push`, pull, rebase or reset in it yourself",
		"A done task's work goes into main with `quadit runner merge KEY`, once you have read its result.",
		"and says what it did or why it refused: tell @bea that, and never work around a refusal"} {
		if !strings.Contains(start.Stdin, words) {
			t.Fatalf("the chat's prompt has no %q:\n%s", words, start.Stdin)
		}
	}
	if err := w.stop(); err != nil {
		t.Fatal(err)
	}
	setup, err := ReadSetup(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	for i := range setup.Folders {
		if setup.Folders[i].Project == "SVA" {
			setup.Folders[i].Merge, setup.Folders[i].Push = wire.MergeAsk, wire.PushNever
		}
	}
	if err := WriteSetup(w.dir, setup); err != nil {
		t.Fatal(err)
	}
	w.serve()
	told(wire.MergeAsk, wire.PushNever)
	chat = w.srv.request(w.chat("C-31"))
	w.srv.waitEnd(t, chat)
	if p := w.startOf(t, chat).Stdin; !strings.Contains(p, "`quadit runner merge KEY --ask` asks @bea; end your turn") {
		t.Fatalf("the chat's prompt, asked first:\n%s", p)
	}
}

// C8a: a chat that merged a task's branch in the main checkout has the
// server told the worktree merged as its run ends, once its end is told,
// not at the next sweep (an hour away here); told only, nothing removed.
func TestAChatsMergeInTheMainCheckoutIsToldAsItsRunEnds(t *testing.T) {
	t.Parallel()
	w, _ := worktreeWorld(t, false)
	w.play(fresh(commitOf("one")), fresh(fakeagent.Step{Git: []string{"merge", "-q", "--no-edit", "--no-overwrite-ignore", "refs/heads/quadit/SVA-1-a-task"}}))
	task := w.srv.request(w.claim("SVA-1"))
	w.serve()
	if end := w.srv.waitEnd(t, task); end.State != wire.StateDone || end.Tree == nil || end.Tree.Merged || end.Tree.Ahead != 1 {
		t.Fatalf("the task's end: %+v", end)
	}
	// Closed meanwhile, and a removal by hand not told yet: the look after
	// the chat tells, and leaves both to the clock's sweep.
	w.srv.set(func(f *fakeServer) { f.closed[taskID("SVA-1")] = true })
	if err := addRemoved(t.Context(), w.dir, []string{taskID("SVA-9")}); err != nil {
		t.Fatal(err)
	}
	chat := w.srv.request(w.chat("C-30"))
	if end := w.srv.waitEnd(t, chat); end.State != wire.StateDone {
		t.Fatalf("the chat's end: %+v", end)
	}
	w.srv.waitFor(t, "SVA-1's worktree told merged", func(f *fakeServer) bool {
		for _, report := range f.sweeps {
			for _, h := range report.Held {
				if h.Key == "SVA-1" && h.Tree.Merged && h.Tree.Ahead == 0 {
					return true
				}
			}
		}
		return false
	})
	var calls []string
	var sweeps []wire.WorktreesReport
	w.srv.set(func(f *fakeServer) { calls, sweeps = slices.Clone(f.calls), slices.Clone(f.sweeps) })
	// The chat's end is told before the folder is looked at: a look that
	// takes long never costs the run its end.
	if end, look := slices.Index(calls, "end "+chat), slices.Index(calls, "worktrees"); end < 0 || look < end {
		t.Fatalf("the calls: %q", calls)
	}
	for _, report := range sweeps {
		if len(report.Removed) != 0 {
			t.Fatalf("a removal told after the chat: %+v", report)
		}
	}
	if _, err := os.Stat(w.worktree("SVA-1")); err != nil || !slices.Equal(readRemoved(w.dir), []string{taskID("SVA-9")}) {
		t.Fatalf("the worktree of a task closed: %v; the removals not told %q", err, readRemoved(w.dir))
	}
}

// C7: two chats of one folder take turns in its main checkout, by the
// folder's own lock, even when the server hands both out.
func TestTwoChatsOfOneFolderTakeTurnsInItsMainCheckout(t *testing.T) {
	t.Parallel()
	w, _ := worktreeWorld(t, false)
	w.srv.anyFolder = true
	goOn := filepath.Join(t.TempDir(), "go-on")
	w.play(fresh(fakeagent.Step{WaitFor: goOn}), fresh())
	first, second := w.srv.request(w.chat("C-30")), w.srv.request(w.chat("C-31"))
	w.serve()
	eventually(t, "one program started, the other chat waiting for the folder", func() bool {
		return len(w.starts()) == 1 && strings.Contains(w.out.String(), "waiting for the folder: run ")
	})
	time.Sleep(200 * time.Millisecond)
	if n := len(w.starts()); n != 1 {
		t.Fatalf("%d programs started in one main checkout", n)
	}
	write(t, goOn, "")
	for _, run := range []string{first, second} {
		if end := w.srv.waitEnd(t, run); end.State != wire.StateDone {
			t.Fatalf("the end: %+v", end)
		}
	}
}

// C7: the place a claim says must be the one the folder's mode and the
// task's kind make; any other pairing fails before anything is prepared,
// and nothing starts.
func TestAPlaceTheFolderAndTheKindDoNotMakeIsRefused(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		worktrees  bool
		chat       bool
		mode, want string
	}{
		{false, true, wire.ModeMain, "the server has main, Test Mac has in_place for a chat"},
		{false, true, wire.ModeWorktree, "the server has worktree, Test Mac has in_place for a chat"},
		{false, false, wire.ModeMain, "the server has main, Test Mac has in_place."},
		{false, false, wire.ModeWorktree, "the server has worktree, Test Mac has in_place."},
		{true, true, wire.ModeWorktree, "the server has worktree, Test Mac has main for a chat"},
		{true, true, wire.ModeInPlace, "the server has in_place, Test Mac has main for a chat"},
		{true, false, wire.ModeMain, "the server has main, Test Mac has worktree."},
		{true, false, wire.ModeInPlace, "the server has in_place, Test Mac has worktree."},
	} {
		name := fmt.Sprintf("worktrees=%v chat=%v %s", tc.worktrees, tc.chat, tc.mode)
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var w *world
			var dir string
			if tc.worktrees {
				w, dir = worktreeWorld(t, false)
			} else {
				w = newWorld(t, "claude")
			}
			c := w.claim("SVA-1")
			if tc.chat {
				c = w.chat("C-30")
			}
			c.Place.Mode = tc.mode
			if tc.mode == wire.ModeWorktree {
				c.Place.Base = "main"
			}
			run := w.srv.request(c)
			w.serve()
			if end := w.srv.waitEnd(t, run); end.Reason != wire.ReasonStartFailed || !strings.Contains(end.Final, "disagree on how the folder of SVA is worked in: "+tc.want) {
				t.Fatalf("the end: %+v", end)
			}
			if len(w.starts()) != 0 {
				t.Fatal("a program started")
			}
			if dir != "" {
				if out := gitT(t, dir, "worktree", "list", "--porcelain"); strings.Count(out, "worktree ") != 1 {
					t.Fatalf("a worktree was prepared:\n%s", out)
				}
			}
		})
	}
}

// A chat's fresh session is told the conversation so far (C13); the
// session resumes in the main checkout, its prompt the chat's later one;
// the place stays main.
func TestAChatResumesItsSessionInTheMainCheckout(t *testing.T) {
	t.Parallel()
	w, repo := worktreeWorld(t, false)
	w.play(fresh(), fresh())
	w.serve()
	c := w.chat("C-30")
	c.History, c.HistoryMore = []wire.Item{{ID: id.New(), Seq: 70, Type: "comment", Author: "@planner", Text: "I made SVA-1 for @builder."}}, true
	first := w.srv.request(c)
	if end := w.srv.waitEnd(t, first); end.State != wire.StateDone {
		t.Fatalf("the first run: %+v", end)
	}
	if p := w.starts()[0].Stdin; !strings.Contains(p, "older messages are on C-30") || !strings.Contains(p, "ITEM #70 comment C-30 from @planner:\n> I made SVA-1 for @builder.") {
		t.Fatalf("the fresh session's prompt, with the conversation so far:\n%s", p)
	}
	argv := w.starts()[0].Argv
	session := argv[slices.Index(argv, "--session-id")+1]
	c = w.chat("C-30", wire.Item{ID: id.New(), Seq: 90, Type: "comment", Author: "@bea", Text: "Make it remember the choice."})
	c.Session.NativeSession, c.Session.Resume, c.Session.Generation = session, true, 1
	again := w.srv.request(c)
	if end := w.srv.waitEnd(t, again); end.State != wire.StateDone {
		t.Fatalf("the resumed run: %+v", end)
	}
	start := w.starts()[1]
	if !slices.Contains(start.Argv, "--resume") || !slices.Contains(start.Argv, session) || start.Dir != repo {
		t.Fatalf("resumed as %q in %s", start.Argv, start.Dir)
	}
	if !strings.Contains(start.Stdin, "in the chat C-30 in this same session") || !strings.Contains(start.Stdin, "Plan as before") {
		t.Fatalf("the resumed prompt:\n%s", start.Stdin)
	}
	if acc := w.srv.run(again).accepted; acc == nil || acc.Place == nil || acc.Place.Mode != wire.ModeMain {
		t.Fatalf("the accept: %+v", acc)
	}
}
