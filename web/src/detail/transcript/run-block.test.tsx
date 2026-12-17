// @vitest-environment jsdom
// A run's block in the task's timeline (detail/transcript/run-block.tsx and
// what it draws): its line in every state; under it why it waits, how it
// starts, why it failed, how it was stopped; live, the agent's words and
// its work folded per stretch, with commands' output, edits' diffs and what
// failed standing out; ended, its line and reply until opened, read once
// then; a server with no transcript said by nothing; the files it changed;
// its facts; Stop, Force stop and the three ways a stop reads; a long run
// newest first; and the setting for how much shows.

import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { clearStore, loadBootstrap } from "@/data/store";
import { fakeTranscripts, page } from "@/test/fake-transcript";
import { WithQuery } from "@/test/query";
import type { Comment, Decision, Member, Task, User, Workspace } from "@/types/core";
import type { RunState, WaitsFor } from "@/types/runs";
import type { TranscriptItem, TranscriptRun } from "@/types/transcript";
import { RunBlock } from "@/detail/transcript/run-block";
import { setTranscriptShows } from "@/detail/transcript/shows";
import { TooltipProvider } from "@/ui/tooltip";

const now = Date.UTC(2026, 11, 16, 12, 0);
const ITEMS = "/api/v1/w/acme/runs/r1/items";

const ann = { user_id: "u1", handle: "ann", name: "Ann", kind: "person", role: "owner" } as Member;
const bea = { user_id: "u2", handle: "bea", name: "Bea", kind: "person", role: "member" } as Member;
const ada = { user_id: "a1", handle: "ada", name: "Ada", kind: "agent", role: "member", program: "claude" } as Member;
const task = { id: "t1", key: "SVA-12", project_id: "p1", status_id: "s1", title: "Boss fight" } as Task;

function load(me: Member = ann) {
  cleanup();
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me,
    user: { id: me.user_id } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Game", rank: "a" }],
    members: [ann, bea, ada],
    tasks: [task],
  });
}

/** A run of @ada on SVA-12 that Ann asked for by assigning it, taken by Studio once claimed. */
const run = (state: RunState, over: Partial<TranscriptRun> = {}): TranscriptRun => ({
  id: "r1",
  conversation_id: "c1",
  agent_id: "a1",
  task_id: "t1",
  project_id: "p1",
  state,
  reason: "",
  cause_type: "assigned",
  by_agent: false,
  asked_by: "u1",
  generation: 1,
  attempt: 1,
  changes: 0,
  requested_at: now - 10 * 60_000,
  updated_seq: 1,
  ...(state === "requested" ? {} : { program: "claude", machine_name: "Studio", claimed_at: now - 9 * 60_000 }),
  ...(state === "requested" || state === "claimed" ? {} : { accepted_at: now - 8 * 60_000 }),
  ...(state === "requested" || state === "claimed" || state === "running" ? {} : { ended_at: now - 60_000 }),
  ...over,
});

let ordinal = 0;
const item = (over: Partial<TranscriptItem>): TranscriptItem => {
  ordinal++;
  return { ordinal, rev: ordinal, kind: "tool", state: "ok", ...over };
};
const text = (body: string) => item({ kind: "text", body });

const replyComment = (body: string): Comment =>
  ({
    id: "reply",
    task_id: "t1",
    subject_type: "task",
    subject_id: "t1",
    kind: "comment",
    author_id: "a1",
    body,
    created_at: now - 60_000,
    run_id: "r1",
  }) as Comment;

interface Shown {
  reply?: Comment;
  newSession?: boolean;
  question?: Decision;
  waits?: WaitsFor;
}

function show(shown: TranscriptRun, more: Shown = {}) {
  const view = (r: TranscriptRun) => (
    <MemoryRouter>
      <WithQuery>
        <TooltipProvider>
          <RunBlock
            run={r}
            reply={more.reply ? { comment: more.reply, replies: [] } : undefined}
            newSession={more.newSession ?? false}
            question={more.question}
            waits={more.waits}
            now={now}
            on={{ task }}
            readOnly={false}
            files={{}}
            history={{}}
          />
        </TooltipProvider>
      </WithQuery>
    </MemoryRouter>
  );
  const rendered = render(view(shown));
  return { rerender: (r: TranscriptRun) => rendered.rerender(view(r)) };
}

const block = () => screen.getByRole("article", { name: "Run of @ada: Ann assigned it" });

let server: ReturnType<typeof fakeTranscripts>;

beforeEach(() => {
  ordinal = 0;
  load();
  setTranscriptShows("all");
  server = fakeTranscripts();
});

afterEach(async () => {
  cleanup();
  await clearOutbox();
  await new Promise((r) => setTimeout(r, 0));
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
});

describe("a run's line", () => {
  it.each([
    ["requested", "Queued"],
    ["claimed", "Starting"],
    ["running", "Working"],
    ["done", "Done"],
    ["failed", "Failed"],
    ["stopped", "Stopped"],
    ["not_started", "Not started"],
  ] as const)("says a %s run's state in words", (state, word) => {
    show(run(state));
    expect(within(block()).getByText(word, { exact: true })).toBeInTheDocument();
  });

  it("names the agent, what asked it, the computer and how long it took", () => {
    show(run("done"));
    expect(within(block()).getByText("Ada")).toBeInTheDocument();
    expect(within(block()).getByText("Ann assigned it")).toBeInTheDocument();
    expect(within(block()).getByText("Studio")).toBeInTheDocument();
    expect(within(block()).getByText("took 7m")).toBeInTheDocument();
  });

  it("says a done run waits for an answer when its agent asked a question since", () => {
    const question = { id: "d1", task_id: "t1", question: "Bye or ciao?", state: "open", created_by: "a1" } as Decision;
    show(run("done"), { question });
    expect(within(block()).getByText("Waiting for an answer")).toBeInTheDocument();
    expect(within(block()).getByRole("link", { name: "@ada asked: “Bye or ciao?”" })).toBeInTheDocument();
  });

  it("says why a queued run waits", () => {
    show(run("requested"), { waits: { reason: "no_computer" } });
    expect(within(block()).getByText(/^You have no computer set up to run agents\./)).toBeInTheDocument();
  });

  it("says where a starting run is, by its stage", async () => {
    show(run("claimed"));
    expect(within(block()).getByText("Starting Claude Code on Studio.")).toBeInTheDocument();
    await waitFor(() => expect(server.streams).toHaveLength(1));
    act(() => server.streams[0]?.send("items", page([], { stage: "preparing", ended: false })));
    expect(await within(block()).findByText("Preparing its folder on Studio.")).toBeInTheDocument();
    expect(within(block()).getByText("Preparing", { exact: true })).toBeInTheDocument();
  });

  it("says why a run failed and what to do", () => {
    show(run("failed", { reason: "not_signed_in" }));
    expect(within(block()).getByText("Claude Code is not signed in on Studio.")).toBeInTheDocument();
  });

  it("says a new session began with it", () => {
    show(run("done"), { newSession: true });
    expect(screen.getByText("New session of Claude Code")).toBeInTheDocument();
  });
});

describe("a working run", () => {
  it("shows the agent's words as it says them and its work folded per stretch", async () => {
    show(run("running"));
    await waitFor(() => expect(server.streams).toHaveLength(1));
    expect(server.streams[0]?.url).toBe(`${ITEMS}/stream?after=0`);
    act(() =>
      server.streams[0]?.send(
        "items",
        page(
          [
            text("I'll run the **tests**."),
            item({ tool: "Bash", title: "go test ./...", body: "PASS: game 0.4s", meta: { exit: 0 } }),
            item({
              tool: "Edit",
              title: "boss.go",
              body: "--- a/boss.go\n+++ b/boss.go\n@@ -1 +1 @@\n-hp := 10\n+hp := 20\n",
              meta: { path: "boss.go", added: 1, removed: 1 },
            }),
          ],
          { ended: false, stage: "working" },
        ),
      ),
    );
    expect(await screen.findByText("tests")).toBeInTheDocument();
    const fold = screen.getByRole("button", { name: "Ran a command and edited a file" });
    expect(fold).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByText("go test ./...")).toBeNull();

    fireEvent.click(fold);
    fireEvent.click(screen.getByRole("button", { name: /go test \.\/\.\.\./ }));
    expect(screen.getByText("PASS: game 0.4s")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /boss\.go/ }));
    const diff = screen.getByLabelText("Changes to boss.go");
    expect(within(diff).getByText("+hp := 20")).toBeInTheDocument();
    expect(within(diff).getByText("-hp := 10")).toBeInTheDocument();
  });

  it("shows a call still running, and one that failed with its output, without a click", async () => {
    show(run("running"));
    await waitFor(() => expect(server.streams).toHaveLength(1));
    act(() =>
      server.streams[0]?.send(
        "items",
        page(
          [
            item({ tool: "Bash", title: "ls" }),
            item({ tool: "Bash", title: "go vet", state: "failed", body: "vet: bad", meta: { exit: 2 } }),
            item({ tool: "Bash", title: "go test", state: "running" }),
          ],
          { ended: false },
        ),
      ),
    );
    expect(await screen.findByText("vet: bad")).toBeInTheDocument();
    expect(screen.getByText("exit 2")).toBeInTheDocument();
    expect(screen.getByText("go test")).toBeInTheDocument();
    expect(screen.getByText("1 failed")).toBeInTheDocument();
    expect(screen.queryByText("ls")).toBeNull();
  });

  it("opens a subagent's row to its own words and work", async () => {
    show(run("running"));
    await waitFor(() => expect(server.streams).toHaveLength(1));
    const sub = item({ kind: "subagent", tool: "Task", title: "Find the slow test", body: "It is boss_test.go." });
    act(() =>
      server.streams[0]?.send(
        "items",
        page(
          [
            sub,
            item({ kind: "text", body: "Looking.", parent: sub.ordinal }),
            item({ tool: "Grep", title: "Sleep", parent: sub.ordinal }),
          ],
          { ended: false },
        ),
      ),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Started a subagent" }));
    fireEvent.click(screen.getByRole("button", { name: /Find the slow test/ }));
    expect(screen.getByText("Looking.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Searched once" })).toBeInTheDocument();
    expect(screen.getByText("It is boss_test.go.")).toBeInTheDocument();
  });

  it("shows a compaction as a divider", async () => {
    show(run("running"));
    await waitFor(() => expect(server.streams).toHaveLength(1));
    act(() =>
      server.streams[0]?.send(
        "items",
        page(
          [item({ kind: "notice", title: "Compacted: 152k to 31k tokens", meta: { before: 152_000, after: 31_000 } })],
          {
            ended: false,
          },
        ),
      ),
    );
    expect(await screen.findByText("Compacted: 152k to 31k tokens")).toBeInTheDocument();
  });

  it("stays open with what it did once it ends while watched", async () => {
    const view = show(run("running"));
    await waitFor(() => expect(server.streams).toHaveLength(1));
    act(() => server.streams[0]?.send("items", page([text("Halfway.")], { ended: false })));
    expect(await screen.findByText("Halfway.")).toBeInTheDocument();
    act(() => server.streams[0]?.send("end"));
    view.rerender(run("stopped", { stop_requested_by: "u1", stop_requested_at: now - 2000 }));
    expect(screen.getByText("Halfway.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Hide what it did" })).toBeInTheDocument();
  });
});

describe("an ended run", () => {
  it("is its line and its reply until opened, then read once, its final words not said twice", async () => {
    server.read(
      `${ITEMS}?after=0`,
      page([text("Looking."), item({ tool: "Bash", title: "go test" }), text("Done: hp 20.")]),
    );
    show(run("done"), { reply: replyComment("Done: hp 20.") });
    expect(within(block()).getByText("Done: hp 20.")).toBeInTheDocument();
    expect(server.requests).toEqual([]);

    fireEvent.click(screen.getByRole("button", { name: "Show what it did" }));
    expect(await screen.findByText("Looking.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Ran a command" })).toBeInTheDocument();
    expect(within(block()).getAllByText("Done: hp 20.")).toHaveLength(1);

    fireEvent.click(screen.getByRole("button", { name: "Hide what it did" }));
    fireEvent.click(screen.getByRole("button", { name: "Show what it did" }));
    expect(server.requests).toHaveLength(1);
  });

  it("is read when it is scrolled to", async () => {
    const observed: Element[] = [];
    let seen: (entries: { isIntersecting: boolean }[]) => void = () => {};
    vi.stubGlobal(
      "IntersectionObserver",
      class {
        constructor(callback: (entries: { isIntersecting: boolean }[]) => void) {
          seen = callback;
        }
        observe(element: Element) {
          observed.push(element);
        }
        disconnect() {}
      },
    );
    server.read(`${ITEMS}?after=0`, page([text("Gave up: no tests.")]));
    show(run("failed", { reason: "not_signed_in" }));
    expect(observed).toEqual([block()]);
    act(() => seen([{ isIntersecting: true }]));
    // A failed run shows its last words, read with it, without being opened.
    expect(await screen.findByText("Gave up: no tests.")).toBeInTheDocument();
  });

  it("shows its line, state and reply, and nothing else, when the server keeps no transcript", async () => {
    server.read(`${ITEMS}?after=0`, 404);
    show(run("done"), { reply: replyComment("All done.") });
    fireEvent.click(screen.getByRole("button", { name: "Show what it did" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: /what it did/ })).toBeNull());
    expect(within(block()).getByText("All done.")).toBeInTheDocument();
    expect(within(block()).getByText("Done", { exact: true })).toBeInTheDocument();
    expect(screen.queryByText(/Could not/)).toBeNull();
  });

  it("says when what it did could not be read, and reads it again on asking", async () => {
    server.read(`${ITEMS}?after=0`, 500);
    show(run("done"));
    fireEvent.click(screen.getByRole("button", { name: "Show what it did" }));
    expect(await screen.findByText("Could not read what it did: nope")).toBeInTheDocument();
    server.read(`${ITEMS}?after=0`, page([text("Second try.")]));
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("Second try.")).toBeInTheDocument();
  });

  it("shows the files it changed, the first few, and how many more", () => {
    const files = ["a.go", "b.go", "c.go", "d.go", "e.go", "f.go"].map((path, i) => ({
      path,
      added: i + 1,
      removed: 1,
    }));
    show(run("done", { files, files_more: 3 }));
    const list = screen.getByRole("region", { name: "Changed 9 files" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(5);
    fireEvent.click(within(list).getByRole("button", { name: "Show all 6" }));
    expect(within(list).getAllByRole("listitem")).toHaveLength(6);
    expect(within(list).getByText("and 3 more")).toBeInTheDocument();
  });

  it("opens a long run at its newest entries, the earlier ones on asking", async () => {
    const items = Array.from({ length: 80 }, (_, i) => text(`Words ${i + 1}`));
    server.read(`${ITEMS}?after=0`, page(items));
    show(run("done"));
    fireEvent.click(screen.getByRole("button", { name: "Show what it did" }));
    expect(await screen.findByText("Words 80")).toBeInTheDocument();
    expect(screen.queryByText("Words 50")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Show earlier (50)" }));
    expect(screen.getByText("Words 21")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Show earlier (20)" }));
    expect(screen.getByText("Words 1")).toBeInTheDocument();
  });
});

describe("its facts", () => {
  it("shows the model, the context meter, tokens and cost when told", () => {
    show(
      run("done", {
        model: "claude-sonnet-4-5",
        usage: {
          input_tokens: 12_300,
          output_tokens: 4100,
          context_tokens: 48_000,
          context_window: 200_000,
          cost_usd: 0.42,
        },
      }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Details" }));
    expect(screen.getByText("claude-sonnet-4-5")).toBeInTheDocument();
    const meter = screen.getByRole("meter", { name: "Context" });
    expect(meter).toHaveAttribute("aria-valuetext", "48K of 200K (24%)");
    expect(screen.getByText("12.3K in · 4.1K out")).toBeInTheDocument();
    expect(screen.getByText("$0.42")).toBeInTheDocument();
  });

  it("has no meter where the program tells no window, and no cost where it tells none", () => {
    show(run("done", { usage: { input_tokens: 10, output_tokens: 5 } }));
    fireEvent.click(screen.getByRole("button", { name: "Details" }));
    expect(screen.queryByRole("meter")).toBeNull();
    expect(screen.queryByText("Cost")).toBeNull();
  });

  it("follows the usage a working run's stream tells", async () => {
    show(run("running"));
    await waitFor(() => expect(server.streams).toHaveLength(1));
    act(() =>
      server.streams[0]?.send(
        "items",
        page([], { ended: false, usage: { context_tokens: 190_000, context_window: 200_000 } }),
      ),
    );
    fireEvent.click(screen.getByRole("button", { name: "Details" }));
    expect(await screen.findByRole("meter", { name: "Context" })).toHaveAttribute("aria-valuenow", "190000");
  });
});

describe("Stop", () => {
  const sent = () => {
    const post = vi.spyOn(api, "post").mockResolvedValue({ results: [{}] });
    return () => post.mock.calls.map(([, body]) => (body as { changes: { type: string; args: unknown }[] }).changes[0]);
  };

  it("asks a working run to stop", async () => {
    const changes = sent();
    show(run("running"));
    fireEvent.click(screen.getByRole("button", { name: "Stop @ada's run on SVA-12" }));
    await waitFor(() => expect(changes()).toMatchObject([{ type: "run.stop", args: { id: "r1" } }]));
  });

  it("offers Force stop while it stops, and asks before it kills the program", async () => {
    const changes = sent();
    show(run("running", { stop_requested_at: now - 1000, stop_requested_by: "u1" }));
    expect(screen.getByRole("button", { name: "Stopping…" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Force stop" }));
    const dialog = screen.getByRole("dialog", { name: "Force stop @ada?" });
    expect(within(dialog).getByText(/killed on Studio at once/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Force stop" }));
    await waitFor(() => expect(changes()).toMatchObject([{ type: "run.stop", args: { id: "r1", force: true } }]));
  });

  it("says Force stopping… once a force stop is asked", () => {
    show(run("running", { stop_requested_at: now - 1000, stop_requested_by: "u1", forced: true }));
    expect(screen.getByRole("button", { name: "Force stopping…" })).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Force stop" })).toBeNull();
  });

  it("offers no Force stop for a queued run, which stops at once", () => {
    show(run("requested", { stop_requested_at: now - 1000, stop_requested_by: "u1" }));
    expect(screen.queryByRole("button", { name: "Force stop" })).toBeNull();
  });

  it("is not there for one who may only read, nor on an ended run", () => {
    load({ ...bea, scope: { read_only: true } });
    show(run("running"));
    expect(screen.queryByRole("button", { name: /Stop/ })).toBeNull();
    load();
    show(run("done"));
    expect(screen.queryByRole("button", { name: /Stop/ })).toBeNull();
  });

  it.each([
    [{}, "Stopped by Ann.", false],
    [{ forced: true }, "Force stopped by Ann.", false],
    [{ forced: true, stop_confirmed: false }, "Force stopped by Ann.", true],
  ] as const)("reads a stopped run as it was stopped", (over, words, unconfirmed) => {
    show(run("stopped", { stop_requested_at: now - 2000, stop_requested_by: "u1", ...over }));
    expect(screen.getByText(words)).toBeInTheDocument();
    expect(!!screen.queryByText(/The server ended it: the computer did not answer/)).toBe(unconfirmed);
  });
});

describe("how much shows", () => {
  const work = () =>
    page(
      [
        text("Trying."),
        item({ tool: "Bash", title: "ls" }),
        item({ tool: "Bash", title: "go test", state: "failed", body: "FAIL" }),
        text("Fixed."),
      ],
      { ended: false },
    );

  it("only counts the work that went well when quiet", async () => {
    setTranscriptShows("quiet");
    show(run("running"));
    await waitFor(() => expect(server.streams).toHaveLength(1));
    act(() => server.streams[0]?.send("items", work()));
    expect(await screen.findByText("Ran 2 commands")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Ran 2 commands/ })).toBeNull();
    expect(screen.getByText("FAIL")).toBeInTheDocument();
  });

  it("shows only the agent's words and what failed for messages only", async () => {
    setTranscriptShows("messages");
    show(run("running"));
    await waitFor(() => expect(server.streams).toHaveLength(1));
    act(() => server.streams[0]?.send("items", work()));
    expect(await screen.findByText("Fixed.")).toBeInTheDocument();
    expect(screen.queryByText(/Ran/)).toBeNull();
    expect(screen.getByText("FAIL")).toBeInTheDocument();
  });
});

describe("a run of 2,000 items", () => {
  /** A long run as the programs make one: the agent's words, then reads, commands, an edit and a search, over and over. */
  const long = () => {
    const diff = "--- a/x.go\n+++ b/x.go\n@@ -1,3 +1,3 @@\n-a\n+b\n c\n";
    return Array.from({ length: 2000 }, (_, i) => {
      const n = i + 1;
      switch (i % 6) {
        case 0:
          return item({ kind: "text", body: `Step ${n}: I'll look at **x.go** and run the tests again.` });
        case 1:
          return item({ tool: "Read", title: `src/file${n}.go`, meta: { path: `src/file${n}.go` } });
        case 2:
          return item({ tool: "Bash", title: "go test ./...", body: "ok ".repeat(300), meta: { exit: 0, ms: 1200 } });
        case 3:
          return item({ tool: "Edit", title: "x.go", body: diff, meta: { path: "x.go", added: 1, removed: 1 } });
        case 4:
          return item({ tool: "Grep", title: "func Boss" });
        default:
          return item({ tool: "Bash", title: "go vet ./...", state: i % 60 === 5 ? "failed" : "ok", body: "vet: ok" });
      }
    });
  };

  it("opens at its newest entries, in a bounded number of nodes", async () => {
    server.read(`${ITEMS}?after=0`, page(long()));
    show(run("done"));
    const before = document.body.querySelectorAll("*").length;
    const started = performance.now();
    fireEvent.click(screen.getByRole("button", { name: "Show what it did" }));
    await screen.findByRole("button", { name: /^Show earlier/ });
    const took = performance.now() - started;
    const nodes = document.body.querySelectorAll("*").length - before;
    // Measured for the report (contract 4: what a 2,000-item run costs to open); bounds catch a regression.
    // oxlint-disable-next-line no-console -- the measure is this test's output
    console.info(`2,000-item run opened: ${took.toFixed(0)} ms (read, fold and draw, jsdom), ${nodes} nodes`);
    expect(nodes).toBeLessThan(1500);

    // Everything shown, every earlier entry asked for: what a reader who wants it all pays.
    const asked = performance.now();
    for (let more = screen.queryByRole("button", { name: /^Show earlier/ }); more;) {
      fireEvent.click(more);
      more = screen.queryByRole("button", { name: /^Show earlier/ });
    }
    const all = performance.now() - asked;
    const allNodes = document.body.querySelectorAll("*").length - before;
    // oxlint-disable-next-line no-console -- the measure is this test's output
    console.info(`all of it shown: ${all.toFixed(0)} ms more, ${allNodes} nodes`);
    expect(screen.getByText(/^Step 1:/)).toBeInTheDocument();
  });
});
