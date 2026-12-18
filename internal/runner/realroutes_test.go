package runner

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// realComputer is a computer of the owner's on a real server, registered
// with Claude Code signed in, with a folder for each project given (by
// its id), and the runner's client for it.
func realComputer(t *testing.T, rs *realServer, machine string, projects ...string) (string, wire.Server) {
	t.Helper()
	computerID, token := rs.computer("Computer " + machine[:4])
	srv := wire.NewHTTPServer(rs.url, token, &http.Client{})
	ctx := context.Background()
	computer, err := srv.Register(ctx, wire.Registration{MachineID: machine, Name: "Computer " + machine[:4], Version: "1.0.0-test",
		Programs: []wire.ProgramFound{{Program: "claude", Version: "2.1.331", SignedIn: true}, {Program: "codex", Version: "0.170.0", SignedIn: true}}})
	if err != nil || computer.ID != computerID || !computer.Online || computer.Workspace.Slug != "games" || computer.Workspace.ID == "" {
		t.Fatalf("registered %+v: %v", computer, err)
	}
	for _, project := range projects {
		if _, err := srv.SetFolder(ctx, project, wire.FolderSpec{Label: "~/folder-" + project[len(project)-4:]}); err != nil {
			t.Fatalf("the folder for %s: %v", project, err)
		}
	}
	return computerID, srv
}

// claimNow claims the run a test just asked for.
func claimNow(t *testing.T, srv wire.Server) *wire.Claim {
	t.Helper()
	c, err := srv.Claim(context.Background(), 5*time.Second)
	if err != nil || c == nil {
		t.Fatalf("claimed %+v: %v", c, err)
	}
	return c
}

func TestTheClientHoldsToTheRealRoutesFromClaimToEnd(t *testing.T) {
	t.Parallel()
	rs := startRealServer(t)
	project := rs.project("SVA")
	rs.agent("artist", "claude")
	_, srv := realComputer(t, rs, "3f9c0a7d5e21b864", project)
	ctx := context.Background()
	key := rs.task("SVA", "Draw the boss")
	rs.assign(key, "artist")

	c := claimNow(t, srv)
	if c.Run.LeaseMS != 45_000 || c.Run.AcceptMS != 600_000 || c.NextOrdinal != 1 || c.Task.ProjectID != project || c.Task.Key != key || !auth.IsAPIToken(c.Token) ||
		c.Agent.Program != "claude" || c.AskedBy != "@aram" || c.Agent.Handle != "@artist" || len(c.Items) != 1 || c.Items[0].Type != "assigned" {
		t.Fatalf("the claim: %+v", c)
	}
	if lease, err := srv.Renew(ctx, c.Run.ID, c.Run.ClaimID); err != nil || lease != 45*time.Second {
		t.Fatalf("renewed for %s: %v", lease, err)
	}
	if w, err := srv.Watch(ctx, c.Run.ID, c.Run.ClaimID, time.Second); err != nil || w.Stop || w.Ended || w.State != "claimed" {
		t.Fatalf("watched %+v: %v", w, err)
	}
	accept := wire.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true}
	if err := srv.Accept(ctx, c.Run.ID, c.Run.ClaimID, accept); err != nil {
		t.Fatal(err)
	}
	// A write is an upsert by ordinal: an item written again is the same
	// item, as it is now.
	at := time.Now().UnixMilli()
	running := wire.RunItem{Ordinal: 1, Kind: wire.ItemTool, State: wire.ItemRunning, Tool: "Bash", Title: "go test ./...", StartedAt: at}
	if taken, err := srv.Items(ctx, c.Run.ID, c.Run.ClaimID, wire.ItemsWrite{Items: []wire.RunItem{running}, Stage: wire.StageWorking}); err != nil || taken.Stop || taken.Force {
		t.Fatalf("items taken %+v: %v", taken, err)
	}
	exit := 0
	ended := running
	ended.State, ended.Body, ended.Meta, ended.EndedAt = wire.ItemOK, "ok", &wire.Meta{Exit: &exit, MS: 900}, at+900
	usage := &wire.Usage{Model: "claude-opus-4-7", InputTokens: 1200, OutputTokens: 40, Turns: 1}
	if _, err := srv.Items(ctx, c.Run.ID, c.Run.ClaimID, wire.ItemsWrite{Items: []wire.RunItem{ended}, Usage: usage}); err != nil {
		t.Fatalf("the item again: %v", err)
	}
	end := wire.Ended{ID: id.New(), State: wire.StateDone, Final: "The boss is drawn.", SessionState: wire.SessionOK, Usage: usage, Model: usage.Model,
		Files: []wire.FileChange{{Path: "boss.png"}, {Path: "notes.md", Added: 3, Removed: 1}}, FilesMore: 1}
	if err := srv.End(ctx, c.Run.ID, c.Run.ClaimID, end); err != nil {
		t.Fatal(err)
	}
	page := rs.page(key)
	if len(page.Runs) != 1 || page.Runs[0].State != wire.StateDone || page.Runs[0].Summary != end.Final {
		t.Fatalf("the run: %+v", page.Runs)
	}
	if got := rs.items(c.Run.ID); len(got.Items) != 1 || got.Items[0].State != wire.ItemOK || got.Items[0].Body != "ok" || got.Usage == nil ||
		got.Usage.OutputTokens != 40 || !got.Ended {
		t.Fatalf("the transcript: %+v", got)
	}
	if len(page.Comments) != 1 || page.Comments[0].Body != end.Final || page.Comments[0].RunID != c.Run.ID {
		t.Fatalf("the reply: %+v", page.Comments)
	}
	// The end sent again (its answer lost) is answered done, though the
	// claim holds no more; anything else of the claim is lost.
	if err := srv.End(ctx, c.Run.ID, c.Run.ClaimID, end); err != nil {
		t.Fatalf("the end again: %v", err)
	}
	if _, err := srv.Renew(ctx, c.Run.ID, c.Run.ClaimID); !errors.Is(err, wire.ErrNotYours) || errors.Is(err, wire.ErrComputerGone) {
		t.Fatalf("renewed after the end: %v", err)
	}
	if _, err := srv.Items(ctx, c.Run.ID, c.Run.ClaimID, wire.ItemsWrite{Items: []wire.RunItem{ended}}); !errors.Is(err, wire.ErrNotYours) {
		t.Fatalf("items after the end: %v", err)
	}
	if w, err := srv.Watch(ctx, c.Run.ID, c.Run.ClaimID, time.Second); err != nil || !w.Ended {
		t.Fatalf("watched after the end %+v: %v", w, err)
	}
	if _, err := srv.Renew(ctx, id.New(), c.Run.ClaimID); !errors.Is(err, wire.ErrNotYours) {
		t.Fatalf("renewed a run there is not: %v", err)
	}
}

func TestTheClientHoldsToTheRealRoutesOnAStop(t *testing.T) {
	t.Parallel()
	rs := startRealServer(t)
	project := rs.project("SVA")
	rs.agent("artist", "claude")
	_, srv := realComputer(t, rs, "3f9c0a7d5e21b864", project)
	ctx := context.Background()
	key := rs.task("SVA", "Draw the boss")
	rs.assign(key, "artist")
	c := claimNow(t, srv)
	if err := srv.Accept(ctx, c.Run.ID, c.Run.ClaimID, wire.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true}); err != nil {
		t.Fatal(err)
	}
	rs.change("run.stop", map[string]any{"id": c.Run.ID})
	if w, err := srv.Watch(ctx, c.Run.ID, c.Run.ClaimID, 5*time.Second); err != nil || !w.Stop || w.Ended {
		t.Fatalf("watched %+v: %v", w, err)
	}
	// The claim is still renewed, so the program is stopped in good order.
	if _, err := srv.Renew(ctx, c.Run.ID, c.Run.ClaimID); err != nil {
		t.Fatalf("renewed after the stop: %v", err)
	}
	// The program's last words after a stop are still its transcript's.
	last := wire.RunItem{Ordinal: 1, Kind: wire.ItemText, State: wire.ItemOK, Body: "Stopping.", StartedAt: time.Now().UnixMilli()}
	if taken, err := srv.Items(ctx, c.Run.ID, c.Run.ClaimID, wire.ItemsWrite{Items: []wire.RunItem{last}}); err != nil || !taken.Stop || taken.Force {
		t.Fatalf("items after the stop %+v: %v", taken, err)
	}
	rs.change("run.stop", map[string]any{"id": c.Run.ID, "force": true})
	if w, err := srv.Watch(ctx, c.Run.ID, c.Run.ClaimID, 5*time.Second); err != nil || !w.Stop || !w.Force {
		t.Fatalf("watched after a force stop %+v: %v", w, err)
	}
	if taken, err := srv.Items(ctx, c.Run.ID, c.Run.ClaimID, wire.ItemsWrite{Items: []wire.RunItem{}}); err != nil || !taken.Stop || !taken.Force {
		t.Fatalf("items after a force stop %+v: %v", taken, err)
	}
	if err := srv.End(ctx, c.Run.ID, c.Run.ClaimID, wire.Ended{ID: id.New(), State: wire.StateDone, Final: "Done anyway."}); !wire.RefusedAs(err, http.StatusConflict, "stop_requested") {
		t.Fatalf("done after the stop: %v", err)
	}
	if err := srv.End(ctx, c.Run.ID, c.Run.ClaimID, wire.Ended{ID: id.New(), State: wire.StateStopped, Final: "Stopped halfway."}); err != nil {
		t.Fatalf("stopped: %v", err)
	}
	page := rs.page(key)
	if page.Runs[0].State != wire.StateStopped || len(page.Comments) != 0 {
		t.Fatalf("after the stop: %+v", page)
	}
}

// An accept without its session is refused for good; the run, still
// claimed, then ends failed with program_error, which the server takes,
// as it refuses a done.
func TestTheClientHoldsToTheRealRoutesOnAnAcceptRefused(t *testing.T) {
	t.Parallel()
	rs := startRealServer(t)
	project := rs.project("SVA")
	rs.agent("artist", "codex")
	_, srv := realComputer(t, rs, "3f9c0a7d5e21b864", project)
	ctx := context.Background()
	key := rs.task("SVA", "Draw the boss")
	rs.assign(key, "artist")
	c := claimNow(t, srv)
	if err := srv.Accept(ctx, c.Run.ID, c.Run.ClaimID, wire.Accepted{ID: id.New(), Fresh: true}); !wire.Refused(err) || errors.Is(err, wire.ErrNotYours) {
		t.Fatalf("an accept without its session: %v", err)
	}
	if err := srv.End(ctx, c.Run.ID, c.Run.ClaimID, wire.Ended{ID: id.New(), State: wire.StateDone, Final: "Drawn."}); !wire.RefusedAs(err, http.StatusBadRequest, "") {
		t.Fatalf("done without an accept: %v", err)
	}
	e := wire.Ended{ID: id.New(), State: wire.StateDone, Final: "Drawn."}
	notDone(&e, "refused")
	if err := srv.End(ctx, c.Run.ID, c.Run.ClaimID, e); err != nil {
		t.Fatalf("failed, program_error, on a claimed run: %v", err)
	}
	if page := rs.page(key); page.Runs[0].State != wire.StateFailed || page.Runs[0].Reason != wire.ReasonProgramError || len(page.Comments) != 0 {
		t.Fatalf("the run: %+v", page)
	}
}

// What a claim says of the conversation's session: its generation counts
// the sessions begun, and resume says whether this computer, in this
// folder, may go on in it. An earlier session not to be resumed is one of
// generation above zero without resume.
func TestTheClaimSaysWhetherAnEarlierSessionCanBeResumed(t *testing.T) {
	t.Parallel()
	rs := startRealServer(t)
	project := rs.project("SVA")
	rs.agent("artist", "claude")
	_, srv := realComputer(t, rs, "3f9c0a7d5e21b864", project)
	ctx := context.Background()
	key := rs.task("SVA", "Draw the boss")
	rs.assign(key, "artist")
	session := id.New()
	work := func(fresh bool) *wire.Claim {
		t.Helper()
		c := claimNow(t, srv)
		if err := srv.Accept(ctx, c.Run.ID, c.Run.ClaimID, wire.Accepted{ID: id.New(), ProgramSession: session, Fresh: fresh}); err != nil {
			t.Fatal(err)
		}
		if err := srv.End(ctx, c.Run.ID, c.Run.ClaimID, wire.Ended{ID: id.New(), State: wire.StateDone, Final: "Done.", SessionState: wire.SessionOK}); err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := work(true); c.Session.Generation != 0 || c.Session.Resume || c.Session.NativeSession != "" {
		t.Fatalf("the first claim: %+v", c.Session)
	}
	rs.change("message.create", map[string]any{"task": key, "body": "And the hero, please."})
	if c := work(false); c.Session.Generation != 1 || !c.Session.Resume || c.Session.NativeSession != session {
		t.Fatalf("a claim that resumes: %+v", c.Session)
	}
	if _, err := srv.SetFolder(ctx, project, wire.FolderSpec{Label: "~/elsewhere"}); err != nil {
		t.Fatal(err)
	}
	rs.change("message.create", map[string]any{"task": key, "body": "And the castle, please."})
	if c := claimNow(t, srv); c.Session.Generation != 1 || c.Session.Resume || c.Session.NativeSession != "" {
		t.Fatalf("a claim in another folder: %+v", c.Session)
	}
}

func TestTheClientHoldsToTheRealRoutesOnALapseAndAComputerRemoved(t *testing.T) {
	t.Parallel()
	rs := startRealServer(t)
	project := rs.project("SVA")
	rs.agent("artist", "claude")
	computerID, srv := realComputer(t, rs, "3f9c0a7d5e21b864", project)
	ctx := context.Background()
	rs.assign(rs.task("SVA", "Draw the boss"), "artist")
	c := claimNow(t, srv)
	rs.advance(46 * time.Second) // no renewal taken within the lease
	if _, err := srv.Renew(ctx, c.Run.ID, c.Run.ClaimID); !errors.Is(err, wire.ErrNotYours) || errors.Is(err, wire.ErrComputerGone) {
		t.Fatalf("renewed past the lease: %v", err)
	}
	if err := srv.Accept(ctx, c.Run.ID, c.Run.ClaimID, wire.Accepted{ID: id.New(), ProgramSession: id.New()}); !errors.Is(err, wire.ErrNotYours) {
		t.Fatalf("accepted past the lease: %v", err)
	}
	if _, err := srv.Watch(ctx, c.Run.ID, c.Run.ClaimID, time.Second); !errors.Is(err, wire.ErrNotYours) {
		t.Fatalf("watched past the lease: %v", err)
	}
	// The folder goes by the project's id; then the computer itself.
	if err := srv.RemoveFolder(ctx, project); err != nil {
		t.Fatal(err)
	}
	rs.do(nil, rs.owner, "DELETE", ws+"/runners/"+computerID, nil, 200, nil)
	if _, err := srv.Claim(ctx, time.Second); !errors.Is(err, wire.ErrComputerGone) {
		t.Fatalf("claimed by a computer removed: %v", err)
	}
	if _, err := srv.Register(ctx, wire.Registration{MachineID: "3f9c0a7d5e21b864", Name: "x", Version: "1"}); !errors.Is(err, wire.ErrComputerGone) {
		t.Fatalf("registered a computer removed: %v", err)
	}
}

func TestAClaimGivenUpClaimsNothing(t *testing.T) {
	t.Parallel()
	rs := startRealServer(t)
	project := rs.project("SVA")
	rs.agent("artist", "claude")
	_, srv := realComputer(t, rs, "3f9c0a7d5e21b864", project)
	ctx, cancel := context.WithCancel(context.Background())
	asked := make(chan error, 1)
	seen := rs.see("/runner/claim")
	go func() {
		_, err := srv.Claim(ctx, 10*time.Second)
		asked <- err
	}()
	within5(t, seen.entered, "the claim never came")
	cancel()
	<-asked
	within5(t, seen.noticed, "the server did not notice the caller left")
	key := rs.task("SVA", "Draw the boss")
	rs.assign(key, "artist")
	within5(t, seen.exited, "the claim's handler went on")
	if run := rs.runOf(key); run.State != "requested" {
		t.Fatalf("a claim given up took the run: %+v", run)
	}
}

// A claim sent with a body (net/http notices a closed connection only once
// the body was read) is noticed when its caller leaves all the same: the
// server reads a waiting request's body first, and claims nothing for no
// one.
func TestAClaimWithABodyGivenUpClaimsNothing(t *testing.T) {
	t.Parallel()
	rs := startRealServer(t)
	project := rs.project("SVA")
	rs.agent("artist", "claude")
	_, token := rs.computer("Computer")
	srv := wire.NewHTTPServer(rs.url, token, &http.Client{})
	if _, err := srv.Register(context.Background(), wire.Registration{MachineID: "3f9c0a7d5e21b864", Name: "Computer", Version: "1",
		Programs: []wire.ProgramFound{{Program: "claude", Version: "2", SignedIn: true}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.SetFolder(context.Background(), project, wire.FolderSpec{Label: "~/sva"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, rs.url+ws+"/runner/claim?wait=10", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	seen := rs.see("/runner/claim")
	go func() {
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	within5(t, seen.entered, "the claim never came")
	cancel()
	within5(t, seen.noticed, "the server did not notice the caller left")
	key := rs.task("SVA", "Draw the boss")
	rs.assign(key, "artist")
	within5(t, seen.exited, "the claim's handler went on")
	if run := rs.runOf(key); run.State != "requested" {
		t.Fatalf("a claim given up took the run: %+v", run)
	}
}

// refusals are what the real routes refuse of a claimed run, put to a
// server: the fake must refuse them alike.
func refusals(t *testing.T, srv wire.Server, c *wire.Claim) {
	t.Helper()
	ctx := context.Background()
	run, claim := c.Run.ID, c.Run.ClaimID
	if err := srv.End(ctx, run, claim, wire.Ended{ID: id.New(), State: wire.StateDone, Final: "Done before it began."}); !wire.RefusedAs(err, http.StatusBadRequest, "") {
		t.Fatalf("done before the accept: %v", err)
	}
	if err := srv.Accept(ctx, run, claim, wire.Accepted{ID: id.New(), Fresh: true}); !wire.RefusedAs(err, http.StatusBadRequest, "") {
		t.Fatalf("an accept without its session: %v", err)
	}
	first := wire.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true}
	if err := srv.Accept(ctx, run, claim, first); err != nil {
		t.Fatalf("the accept: %v", err)
	}
	if err := srv.Accept(ctx, run, claim, first); err != nil {
		t.Fatalf("the same accept again: %v", err)
	}
	if err := srv.Accept(ctx, run, claim, wire.Accepted{ID: id.New(), ProgramSession: id.New()}); !errors.Is(err, wire.ErrNotYours) || errors.Is(err, wire.ErrComputerGone) {
		t.Fatalf("a second accept: %v", err)
	}
	if err := srv.End(ctx, run, claim, wire.Ended{ID: first.ID, State: wire.StateDone, Final: "x"}); !wire.RefusedAs(err, http.StatusConflict, "") {
		t.Fatalf("an end under the accept's id: %v", err)
	}
	text := wire.RunItem{Ordinal: 1, Kind: wire.ItemText, State: wire.ItemOK, Body: "Looking.", StartedAt: 1}
	if _, err := srv.Items(ctx, run, claim, wire.ItemsWrite{Items: []wire.RunItem{text}}); err != nil {
		t.Fatalf("an item: %v", err)
	}
	asTool := text
	asTool.Kind = wire.ItemTool
	if _, err := srv.Items(ctx, run, claim, wire.ItemsWrite{Items: []wire.RunItem{asTool}}); !wire.RefusedAs(err, http.StatusBadRequest, "") {
		t.Fatalf("an item's kind changed: %v", err)
	}
	child := wire.RunItem{Ordinal: 2, Kind: wire.ItemTool, Parent: 1, State: wire.ItemRunning, Tool: "Bash", StartedAt: 1}
	if _, err := srv.Items(ctx, run, claim, wire.ItemsWrite{Items: []wire.RunItem{child}}); !wire.RefusedAs(err, http.StatusBadRequest, "") {
		t.Fatalf("a parent that is no subagent: %v", err)
	}
	subagent := wire.RunItem{Ordinal: 3, Kind: wire.ItemSubagent, State: wire.ItemRunning, Tool: "Agent", StartedAt: 1}
	child.Parent = 3
	if _, err := srv.Items(ctx, run, claim, wire.ItemsWrite{Items: []wire.RunItem{child, subagent}}); !wire.RefusedAs(err, http.StatusBadRequest, "") {
		t.Fatalf("a subagent's child made before it: %v", err)
	}
	child.Ordinal = 4
	if _, err := srv.Items(ctx, run, claim, wire.ItemsWrite{Items: []wire.RunItem{child, subagent}}); err != nil {
		t.Fatalf("a subagent's child, the subagent in the same write: %v", err)
	}
	many := make([]wire.RunItem, wire.MaxItemsWrite+1)
	for i := range many {
		many[i] = wire.RunItem{Ordinal: 10 + i, Kind: wire.ItemText, State: wire.ItemOK, StartedAt: 1}
	}
	if _, err := srv.Items(ctx, run, claim, wire.ItemsWrite{Items: many}); !wire.RefusedAs(err, http.StatusBadRequest, "") {
		t.Fatalf("101 items: %v", err)
	}
}

func TestTheFakeAndTheRealRoutesRefuseAlike(t *testing.T) {
	t.Parallel()
	t.Run("real", func(t *testing.T) {
		rs := startRealServer(t)
		project := rs.project("SVA")
		rs.agent("artist", "claude")
		_, srv := realComputer(t, rs, "3f9c0a7d5e21b864", project)
		rs.assign(rs.task("SVA", "Draw the boss"), "artist")
		refusals(t, srv, claimNow(t, srv))
	})
	t.Run("fake", func(t *testing.T) {
		w := newWorld(t, "claude")
		w.srv.request(w.claim("SVA-12"))
		refusals(t, w.srv, claimNow(t, w.srv))
	})
}

// sendAll sends every write a transcript makes to a real server, as the
// runner does, the claim renewed before each: a write refused is cut in
// halves until its bad item is let go of. It fails the test on any error
// but a refusal.
func sendAll(t *testing.T, srv wire.Server, c *wire.Claim, tr *transcript) (writes, refusals int) {
	t.Helper()
	for w, ok := tr.take(); ok; w, ok = tr.take() {
		writes++
		// Renewed before each write, as a serving runner does on its own
		// timer: a slow machine does not let the claim lapse.
		if _, err := srv.Renew(context.Background(), c.Run.ID, c.Run.ClaimID); err != nil {
			t.Fatalf("the renewal before write %d: %v", writes, err)
		}
		_, err := srv.Items(context.Background(), c.Run.ID, c.Run.ClaimID, w.ItemsWrite)
		switch {
		case err == nil:
			tr.sent(w)
		case wire.Refused(err) && !errors.Is(err, wire.ErrNotYours):
			refusals++
			tr.refused(w)
		default:
			t.Fatalf("write %d: %v", writes, err)
		}
		if writes > 500 {
			t.Fatal("the writes do not end")
		}
	}
	return writes, refusals
}

// What the transcript sends fits the real server's bounds as it counts
// them: a body with a NUL at its bound, writes of 100 bodies that escape
// to six times their size, a meta whose path escapes past 4 KiB, usage
// past the server's range; and one item the server refuses loses none of
// its neighbors.
func TestTheTranscriptFitsTheRealServersBounds(t *testing.T) {
	t.Parallel()
	rs := startRealServer(t)
	project := rs.project("SVA")
	rs.agent("artist", "claude")
	_, srv := realComputer(t, rs, "3f9c0a7d5e21b864", project)
	key := rs.task("SVA", "Draw the boss")
	rs.assign(key, "artist")
	c := claimNow(t, srv)
	if err := srv.Accept(context.Background(), c.Run.ID, c.Run.ClaimID, wire.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true}); err != nil {
		t.Fatal(err)
	}
	tr := newTranscript(c.NextOrdinal, func(s string) string { return s }, func(s string) string { return s }, time.Now)
	tr.workIn("/home/p/game", true)
	huge := 1 << 60
	events := []agent.Event{
		agent.TextSaid{Text: strings.Repeat("a", wire.MaxTextBody-1) + "\x00"},
		agent.ToolBegun{ID: "e", Call: agent.ToolCall{Tool: "Edit", Class: agent.ToolEdit, Path: "/home/p/game/" + strings.Repeat("&<", wire.MaxMetaPath)}},
		agent.ToolEnded{ID: "e", Result: agent.ToolResult{Diff: "+a", Added: huge, Exit: &huge}},
		agent.UsageSaid{Usage: wire.Usage{Model: "m", InputTokens: 1 << 60, Turns: 1<<53 + 1, CostUSD: 1 << 54}},
	}
	for range wire.MaxItemsWrite {
		events = append(events, agent.TextSaid{Text: strings.Repeat("<", wire.MaxTextBody)})
	}
	tr.said(events)
	// One the server refuses, among the rest: a kind it does not know.
	tr.mu.Lock()
	tr.held[50].item.Kind = "bogus"
	tr.mu.Unlock()
	writes, refusals := sendAll(t, srv, c, tr)
	got := rs.items(c.Run.ID)
	byOrdinal := map[int]wire.RunItem{}
	for page := got; ; {
		for _, it := range page.Items {
			byOrdinal[it.Ordinal] = it
		}
		if !page.More {
			break
		}
		page = runItems{}
		rs.do(nil, rs.owner, "GET", fmt.Sprintf("%s/runs/%s/items?after=%d&limit=1000", ws, c.Run.ID, got.Rev), nil, 200, &page)
		got.Rev = page.Rev
	}
	got.Items = nil
	for _, ordinal := range slices.Sorted(maps.Keys(byOrdinal)) {
		got.Items = append(got.Items, byOrdinal[ordinal])
	}
	notice, lost := lostNotice(got.Items)
	if len(got.Items) != 2+wire.MaxItemsWrite || lost != 1 || notice.Kind != wire.ItemNotice || refusals == 0 || writes < 3 {
		t.Fatalf("%d items taken (%d lost) in %d writes, %d refused", len(got.Items), lost, writes, refusals)
	}
	if len(got.Items[0].Body) > wire.MaxTextBody || !strings.HasSuffix(got.Items[0].Body, "a") && !strings.HasSuffix(got.Items[0].Body, "�") {
		t.Fatalf("the body at its bound: %d bytes", len(got.Items[0].Body))
	}
	if got.Usage == nil || got.Usage.Turns != 0 || got.Usage.CostUSD != 0 || got.Usage.InputTokens != 0 || got.Usage.Model != "m" {
		t.Fatalf("the usage %+v", got.Usage)
	}
	// The server's own bound, past which the runner never sends.
	if _, err := srv.Items(context.Background(), c.Run.ID, c.Run.ClaimID, wire.ItemsWrite{Items: []wire.RunItem{}, Usage: &wire.Usage{Turns: 1<<53 + 1}}); !wire.Refused(err) {
		t.Fatalf("usage past 2^53 taken: %v", err)
	}
}

// A run forced before its accept is ended by the real server at once: the
// watch answers it ended and forced, and the runner's watch hears the
// force first.
func TestTheRealServerEndsAForcedClaimedRunAndSaysItWasForced(t *testing.T) {
	t.Parallel()
	rs := startRealServer(t)
	project := rs.project("SVA")
	rs.agent("artist", "claude")
	_, srv := realComputer(t, rs, "3f9c0a7d5e21b864", project)
	key := rs.task("SVA", "Draw the boss")
	rs.assign(key, "artist")
	c := claimNow(t, srv)
	rs.change("run.stop", map[string]any{"id": c.Run.ID, "force": true})
	w, err := srv.Watch(context.Background(), c.Run.ID, c.Run.ClaimID, 5*time.Second)
	if err != nil || !w.Ended || !w.Force {
		t.Fatalf("watched %+v: %v", w, err)
	}
	r := &run{s: &serving{srv: srv, times: *testTimings()}, c: c, stopAsked: make(chan struct{}), forceAsked: make(chan struct{}), lost: make(chan struct{})}
	r.watch(context.Background())
	if !closed(r.forceAsked) || !closed(r.lost) {
		t.Fatalf("the watch heard: force %v, lost %v", closed(r.forceAsked), closed(r.lost))
	}
}

// A text said as it grows (a recording of Claude Code with partial
// messages) is written running, longer, then ok, under one ordinal, and
// the real server takes each write as it is.
func TestTheRealServerTakesATextAsItGrows(t *testing.T) {
	t.Parallel()
	rs := startRealServer(t)
	project := rs.project("SVA")
	rs.agent("artist", "claude")
	_, srv := realComputer(t, rs, "3f9c0a7d5e21b864", project)
	key := rs.task("SVA", "Draw the boss")
	rs.assign(key, "artist")
	c := claimNow(t, srv)
	if err := srv.Accept(context.Background(), c.Run.ID, c.Run.ClaimID, wire.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true}); err != nil {
		t.Fatal(err)
	}
	tr := newTranscript(c.NextOrdinal, func(s string) string { return s }, func(s string) string { return s }, time.Now)
	tr.workIn("/home/p/game", true)
	reader := agent.ClaudeCode{}.Reader(agent.RunSpec{Now: time.Now})
	var written []wire.RunItem // the first text as the server has it, each time it changed
	for _, line := range recordedLines(t, "claude-recorded-partial-tools") {
		tr.said(reader.Line([]byte(line)))
		if _, refusals := sendAll(t, srv, c, tr); refusals > 0 {
			t.Fatalf("a write refused after %s", line)
		}
		for _, it := range rs.items(c.Run.ID).Items {
			if it.Kind == wire.ItemText && (len(written) == 0 || it.Ordinal == written[0].Ordinal && it.Body+it.State != written[len(written)-1].Body+written[len(written)-1].State) {
				written = append(written, it)
				break
			}
		}
	}
	if len(written) < 3 {
		t.Fatalf("the text written %d times", len(written))
	}
	whole := written[len(written)-1]
	for i, it := range written[:len(written)-1] {
		if it.State != wire.ItemRunning || !strings.HasPrefix(whole.Body, it.Body) || i > 0 && len(it.Body) <= len(written[i-1].Body) {
			t.Fatalf("written %d: %+v, then %+v", i, it, whole)
		}
	}
	if whole.State != wire.ItemOK || whole.EndedAt == 0 {
		t.Fatalf("the text at last %+v", whole)
	}
}

// The plan (a recording of Claude Code keeping a to-do list) is one item
// the real server takes: running as the list changes, ok at the run's end.
func TestTheRealServerTakesThePlan(t *testing.T) {
	t.Parallel()
	rs := startRealServer(t)
	project := rs.project("SVA")
	rs.agent("artist", "claude")
	_, srv := realComputer(t, rs, "3f9c0a7d5e21b864", project)
	key := rs.task("SVA", "Draw the boss")
	rs.assign(key, "artist")
	c := claimNow(t, srv)
	if err := srv.Accept(context.Background(), c.Run.ID, c.Run.ClaimID, wire.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true}); err != nil {
		t.Fatal(err)
	}
	tr := newTranscript(c.NextOrdinal, func(s string) string { return s }, func(s string) string { return s }, time.Now)
	tr.workIn("/home/p/game", true)
	reader := agent.ClaudeCode{}.Reader(agent.RunSpec{Now: time.Now})
	var titles []string // the plan as the server had it, each time it changed
	plan := func() wire.RunItem {
		var plans []wire.RunItem
		for _, it := range rs.items(c.Run.ID).Items {
			if it.Kind == wire.ItemPlan {
				plans = append(plans, it)
			}
		}
		if len(plans) > 1 {
			t.Fatalf("%d plans", len(plans))
		}
		if len(plans) == 0 {
			return wire.RunItem{}
		}
		return plans[0]
	}
	for _, line := range recordedLines(t, "claude-recorded-plan") {
		tr.said(reader.Line([]byte(line)))
		if _, refusals := sendAll(t, srv, c, tr); refusals > 0 {
			t.Fatalf("a write refused after %s", line)
		}
		if p := plan(); p.Title != "" && (len(titles) == 0 || titles[len(titles)-1] != p.State+" "+p.Title) {
			titles = append(titles, p.State+" "+p.Title)
		}
	}
	tr.endOpen()
	sendAll(t, srv, c, tr)
	p := plan()
	titles = append(titles, p.State+" "+p.Title)
	want := []string{"running 0 of 1 done", "running 0 of 2 done", "running 0 of 3 done", "running 1 of 3 done", "running 2 of 3 done", "running 3 of 3 done", "ok 3 of 3 done"}
	if !slices.Equal(titles, want) || p.Body != "[x] xxx\n[x] xxx\n[x] xxxxx" {
		t.Fatalf("the plan written as %q, at last %+v", titles, p)
	}
}
