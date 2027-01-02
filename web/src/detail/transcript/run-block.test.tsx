// @vitest-environment jsdom
// A run's block in the task's timeline (detail/transcript/run-block.tsx and
// what it draws): its line in every state; under it why it waits, how it
// starts, why it failed, how it was stopped; live, the agent's words and
// its work folded per stretch, with commands' output, edits' diffs and what
// failed a quiet count, red and open only where the run broke off; ended, its line and reply until opened, read once
// then; a server with no transcript said by nothing; the files it changed;
// its facts; Stop, Force stop and the three ways a stop reads; a long run
// newest first; and the setting for how much shows.

import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError, api, NetworkError } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { useRowEvenIfGone } from "@/data/selectors";
import { clearStore, loadBootstrap, mergeRows } from "@/data/store";
import { fakeTranscripts, page } from "@/test/fake-transcript";
import { WithQuery } from "@/test/query";
import type { Message, Decision, Member, Task, User, Workspace } from "@/types/core";
import type { Run, RunState, WaitsFor } from "@/types/runs";
import type { TranscriptItem } from "@/types/transcript";
import { showTranscript } from "@/detail/transcript/shows";
import { RunAlone } from "@/test/run-alone";
import { TooltipProvider } from "@/ui/tooltip";

const now = Date.UTC(2026, 11, 16, 12, 0);
const ITEMS = "/api/v1/w/acme/runs/r1/items";

const ann = { user_id: "u1", handle: "ann", name: "Ann", kind: "person", role: "owner" } as Member;
const bea = { user_id: "u2", handle: "bea", name: "Bea", kind: "person", role: "member" } as Member;
const ada = { user_id: "a1", handle: "ada", name: "Ada", kind: "agent", role: "member", program: "claude" } as Member;
const task = {
  id: "t1",
  thread_id: "th1",
  key: "SVA-12",
  project_id: "p1",
  status_id: "s1",
  title: "Boss fight",
} as Task;

function load(me: Member = ann, runs: Run[] = []) {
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
    runs,
  });
}

/** A run of @ada on SVA-12 that Ann asked for by assigning it. */
const run = (state: RunState, over: Partial<Run> = {}): Run => ({
  id: "r1",
  session_id: "c1",
  agent_id: "a1",
  thread_id: "th1",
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
  ...(state === "requested" ? {} : { program: "claude", claimed_at: now - 9 * 60_000 }),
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

const replyComment = (body: string): Message =>
  ({
    id: "reply",
    thread_id: "th1",
    kind: "plain",
    author_id: "a1",
    body,
    created_at: now - 60_000,
    run_id: "r1",
  }) as Message;

interface Shown {
  reply?: Message;
  newSession?: boolean;
  question?: Decision;
  waits?: WaitsFor;
  retryable?: boolean;
  fresh?: boolean;
  readOnly?: boolean;
}

function show(shown: Run, more: Shown = {}) {
  const view = (r: Run) => (
    <MemoryRouter>
      <WithQuery>
        <TooltipProvider>
          <RunAlone
            run={r}
            reply={more.reply ? { comment: more.reply, replies: [] } : undefined}
            newSession={more.newSession ?? false}
            question={more.question}
            waits={more.waits}
            now={now}
            on={{ task }}
            readOnly={more.readOnly ?? false}
            files={{}}
            history={{}}
            retryable={more.retryable}
            fresh={more.fresh}
          />
        </TooltipProvider>
      </WithQuery>
    </MemoryRouter>
  );
  const rendered = render(view(shown));
  return { rerender: (r: Run) => rendered.rerender(view(r)) };
}

const block = () => screen.getByRole("article", { name: "@ada's work: Ann assigned it" });

let server: ReturnType<typeof fakeTranscripts>;

beforeEach(() => {
  ordinal = 0;
  load();
  showTranscript("all");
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
    ["requested", "Working"],
    ["claimed", "Working"],
    ["running", "Working"],
    ["done", "Done"],
    ["failed", "Failed"],
    ["stopped", "Stopped"],
    ["not_started", "Not started"],
  ] as const)("says a %s run's state in words", (state, word) => {
    show(run(state));
    expect(within(block()).getByText(word, { exact: true })).toBeInTheDocument();
  });

  it("names the agent, what asked it and how long it took", () => {
    show(run("done"));
    expect(within(block()).getByText("Ada")).toBeInTheDocument();
    expect(within(block()).getByText("Ann assigned it")).toBeInTheDocument();
    expect(within(block()).getByText("took 8m")).toBeInTheDocument();
  });

  it("says a done run waits for an answer when its agent asked a question since", () => {
    const question = {
      id: "d1",
      thread_id: "th1",
      question: "Bye or ciao?",
      state: "open",
      created_by: "a1",
    } as Decision;
    show(run("done"), { question });
    expect(within(block()).getByText("Waiting for an answer")).toBeInTheDocument();
    // Its own address: opened in another tab, the task opens at the question.
    expect(within(block()).getByRole("link", { name: "@ada asked: “Bye or ciao?”" })).toHaveAttribute(
      "href",
      "/acme/task/SVA-12#decision-d1",
    );
  });

  it("says why a queued run waits", () => {
    show(run("requested"), { waits: { reason: "paused" } });
    expect(within(block()).getByText("Agents are paused.")).toBeInTheDocument();
  });

  it("says why a queued run of a workspace turned off waits", () => {
    show(run("requested"), { waits: { reason: "workspace_off" } });
    expect(
      within(block()).getByText(
        "Agents are turned off in this workspace. Its admins turn them on in the workspace's settings, under Agents.",
      ),
    ).toBeInTheDocument();
  });

  it("says it works from the start, and nothing of what is made ready", async () => {
    show(run("claimed", { claimed_at: now - 5_000 }));
    await waitFor(() => expect(server.streams).toHaveLength(1));
    act(() => server.streams[0]?.send("items", page([], { stage: "preparing", ended: false })));
    expect(within(block()).getByText("Working", { exact: true })).toBeInTheDocument();
    expect(within(block()).queryByText(/Prepar|Start|Resum|folder|worktree/)).toBeNull();
  });

  it("says when nothing came of it for longer than a start takes, and what to do", () => {
    show(run("claimed", { claimed_at: now - 3 * 60_000 }));
    expect(within(block()).getByText(/^Nothing from @ada for 3m, longer than usual/)).toBeInTheDocument();
  });

  it("has details once it was taken, not before", () => {
    show(run("requested"));
    expect(within(block()).queryByRole("button", { name: "Details" })).toBeNull();
    cleanup();
    show(run("running"));
    expect(within(block()).getByRole("button", { name: "Details" })).toBeInTheDocument();
  });

  it("says why a run failed and what to do", () => {
    show(run("failed", { reason: "not_signed_in" }));
    expect(within(block()).getByText("Claude Code is not signed in where Quadit runs agents.")).toBeInTheDocument();
  });

  it("says a new session began with it", () => {
    show(run("done"), { newSession: true });
    expect(screen.getByText("@ada started afresh: it does not remember what is above")).toBeInTheDocument();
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

  it("names a call still running, and keeps one that failed a quiet count that opens to its output", async () => {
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
    expect(await screen.findByText("go test")).toBeInTheDocument();
    expect(screen.getByText("1 failed")).not.toHaveClass("text-danger");
    expect(screen.queryByText("go vet")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /1 failed/ }));
    expect(screen.getByText("exit 2")).toBeInTheDocument();
    expect(screen.queryByLabelText("Failed")).toBeNull();
    expect(screen.queryByText("vet: bad")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /go vet/ }));
    expect(screen.getByText("vet: bad")).toBeInTheDocument();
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
        page([item({ kind: "notice", title: "Setting up the project with .quadit/setup" })], {
          ended: false,
        }),
      ),
    );
    expect(await screen.findByText("Setting up the project with .quadit/setup")).toBeInTheDocument();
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

    // Folded again, its line says what is under it.
    fireEvent.click(screen.getByRole("button", { name: "Hide what it did" }));
    fireEvent.click(screen.getByRole("button", { name: "Ran a command" }));
    expect(screen.getByText("Looking.")).toBeInTheDocument();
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
    // The lines of six files are not those of nine: no totals, and "all" says it is all of the listed.
    expect(within(list).queryByText("+21")).toBeNull();
    fireEvent.click(within(list).getByRole("button", { name: "Show all 6 listed" }));
    expect(within(list).getAllByRole("listitem")).toHaveLength(6);
    expect(within(list).getByText("and 3 more")).toBeInTheDocument();
  });

  it("totals the lines of the files it changed when every one is listed", () => {
    show(
      run("done", {
        files: [
          { path: "a.go", added: 3, removed: 1 },
          { path: "b.go", added: 2, removed: 4 },
        ],
      }),
    );
    const heading = screen.getByRole("heading", { name: /Changed 2 files/ });
    expect(heading).toHaveTextContent("+5 −5");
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
  /** The block of the run as the store holds it, so that what Stop shows at once and what the server sends both reach it. */
  function Stored() {
    const r = useRowEvenIfGone("runs", "r1");
    return r ? (
      <RunAlone run={r} newSession={false} now={now} on={{ task }} readOnly={false} files={{}} history={{}} />
    ) : null;
  }
  const showStored = (r: Run) => {
    load(ann, [r]);
    render(
      <MemoryRouter>
        <WithQuery>
          <TooltipProvider>
            <Stored />
          </TooltipProvider>
        </WithQuery>
      </MemoryRouter>,
    );
  };
  const posts = () => {
    const post = vi.spyOn(api, "post").mockResolvedValue({ results: [{}] });
    return {
      post,
      changes: () =>
        post.mock.calls.map(([, body]) => (body as { changes: { type: string; args: unknown }[] }).changes[0]),
    };
  };

  it("shows Stopping… at once, keeps the cursor on it, and sends one stop for two presses", async () => {
    const { changes } = posts();
    showStored(run("running"));
    const button = screen.getByRole("button", { name: "Stop @ada on SVA-12" });
    button.focus();
    fireEvent.click(button);
    fireEvent.click(button);
    const stopping = screen.getByRole("button", { name: "Stopping…" });
    expect(stopping).toHaveAttribute("aria-disabled", "true");
    expect(stopping).toBe(document.activeElement);
    await waitFor(() => expect(changes()).toMatchObject([{ type: "run.stop", args: { id: "r1" } }]));
    await new Promise((r) => setTimeout(r, 20));
    expect(changes()).toHaveLength(1);
  });

  it("offers Force stop while it stops, says what it cannot promise, and sends it once, now", async () => {
    const { changes } = posts();
    showStored(run("running", { stop_requested_at: now - 1000, stop_requested_by: "u1" }));
    fireEvent.click(screen.getByRole("button", { name: "Force stop" }));
    const dialog = screen.getByRole("dialog", { name: "Force stop @ada?" });
    expect(within(dialog).getByText(/Quadit ends it at once/)).toBeInTheDocument();
    expect(within(dialog).getByText(/may be left half made/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Force stop" }));
    await waitFor(() => expect(changes()).toMatchObject([{ type: "run.stop", args: { id: "r1", force: true } }]));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("says offline that the force stop was not sent, lets the confirm close, and never sends it later", async () => {
    const post = vi.spyOn(api, "post").mockRejectedValue(new NetworkError());
    showStored(run("running", { stop_requested_at: now - 1000, stop_requested_by: "u1" }));
    fireEvent.click(screen.getByRole("button", { name: "Force stop" }));
    const dialog = screen.getByRole("dialog", { name: "Force stop @ada?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Force stop" }));
    expect(await within(dialog).findByText(/the force stop was not sent/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await new Promise((r) => setTimeout(r, 1200));
    expect(post).toHaveBeenCalledTimes(1);
  });

  it("closes an open confirm once someone else forced the run, and says Force stopping…", async () => {
    posts();
    showStored(run("running", { stop_requested_at: now - 1000, stop_requested_by: "u1" }));
    fireEvent.click(screen.getByRole("button", { name: "Force stop" }));
    expect(screen.getByRole("dialog", { name: "Force stop @ada?" })).toBeInTheDocument();
    act(() =>
      mergeRows("runs", [
        run("running", { stop_requested_at: now - 1000, stop_requested_by: "u2", forced: true, updated_seq: 2 }),
      ]),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.getByRole("button", { name: "Force stopping…" })).toHaveAttribute("aria-disabled", "true");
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

  it("reads a run as it ends stopped, forced, or ended by the server, the last saying so first", async () => {
    posts();
    showStored(run("running", { stop_requested_at: now - 1000, stop_requested_by: "u1" }));
    const block = screen.getByRole("article");
    const ends = (over: Partial<Run>) =>
      act(() =>
        mergeRows("runs", [run("stopped", { stop_requested_at: now - 1000, stop_requested_by: "u1", ...over })]),
      );
    ends({ updated_seq: 2 });
    expect(within(block).getByText("Stopped by Ann.")).toBeInTheDocument();
    ends({ forced: true, updated_seq: 3 });
    expect(within(block).getByText("Force stopped by Ann.")).toBeInTheDocument();
    expect(within(block).queryByText(/could not confirm/)).toBeNull();
    ends({ forced: true, stop_confirmed: false, ended_at: Date.now() - 60_000, updated_seq: 4 });
    const notes = [...within(block).getByText("Force stopped by Ann.").parentElement!.children].map(
      (n) => n.textContent,
    );
    expect(notes[0]).toMatch(/^Quadit could not confirm that it ended/);
    expect(notes[1]).toBe("Force stopped by Ann.");
  });

  it("says the server ended it even when it does not know who asked", () => {
    show(run("stopped", { forced: true, stop_confirmed: false, ended_at: Date.now() - 60_000 }));
    expect(screen.getByText(/^Quadit could not confirm that it ended/)).toBeInTheDocument();
  });
});

describe("asking again and starting afresh", () => {
  const posts = () => {
    const post = vi.spyOn(api, "post").mockResolvedValue({ results: [{}] });
    return () => post.mock.calls.map(([, body]) => (body as { changes: { type: string; args: unknown }[] }).changes[0]);
  };

  it("offers Retry on a run the server says may be asked again, and asks it again", async () => {
    const changes = posts();
    show(run("failed", { reason: "program_error" }), { retryable: true });
    fireEvent.click(within(block()).getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(changes()).toMatchObject([{ type: "run.retry", args: { id: "r1" } }]));
  });

  it("offers Continue, not Retry, on work that was cut short", async () => {
    const changes = posts();
    show(run("failed", { reason: "interrupted" }), { retryable: true });
    expect(within(block()).queryByRole("button", { name: "Retry" })).toBeNull();
    fireEvent.click(within(block()).getByRole("button", { name: "Continue" }));
    await waitFor(() => expect(changes()).toMatchObject([{ type: "run.retry", args: { id: "r1" } }]));
  });

  it("asks once while Retry is on its way, and on a refusal says why and reads the task again", async () => {
    let answer: (v: unknown) => void = () => {};
    const post = vi.spyOn(api, "post").mockImplementation(() => new Promise((resolve) => (answer = resolve)));
    show(run("failed", { reason: "program_error" }), { retryable: true });
    const retry = within(block()).getByRole("button", { name: "Retry" });
    fireEvent.click(retry);
    await waitFor(() => expect(retry).toBeDisabled());
    fireEvent.click(retry);
    expect(post).toHaveBeenCalledOnce();
    act(() => answer({ results: [{}] }));
    await waitFor(() => expect(retry).toBeEnabled());

    const { toast } = await import("@/lib/toast");
    const said = vi.spyOn(toast, "error");
    const { queryClient } = await import("@/data/query");
    const readAgain = vi.spyOn(queryClient, "invalidateQueries");
    post.mockRejectedValueOnce(new ApiError(409, { code: "conflict", message: "the comment it asked is deleted" }));
    fireEvent.click(retry);
    await waitFor(() => expect(said).toHaveBeenCalledWith("the comment it asked is deleted"));
    await waitFor(() => expect(readAgain).toHaveBeenCalledWith(expect.objectContaining({ exact: true })));
  });

  it("offers no Retry the server did not say, nor to one who may only read", () => {
    show(run("failed", { reason: "program_error" }));
    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
    cleanup();
    show(run("stopped"), { retryable: true, readOnly: true });
    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
  });

  it("starts a new session from its menu, after saying what that does", async () => {
    const changes = posts();
    show(run("done"), { fresh: true });
    const menu = within(block()).getByRole("button", { name: "More for @ada" });
    fireEvent.pointerDown(menu, { button: 0, ctrlKey: false });
    fireEvent.click(await screen.findByRole("menuitem", { name: "Reset context…" }));
    const dialog = await screen.findByRole("dialog", { name: "Reset @ada's context?" });
    expect(within(dialog).getByText(/won't remember what was said here before/)).toBeInTheDocument();
    expect(changes()).toEqual([]);
    fireEvent.click(within(dialog).getByRole("button", { name: "Reset context" }));
    await waitFor(() =>
      expect(changes()).toMatchObject([{ type: "session.fresh", args: { task: "t1", agent: "a1" } }]),
    );
  });

  it("has no menu where the session may not start afresh", () => {
    show(run("done"));
    expect(screen.queryByRole("button", { name: "More for @ada" })).toBeNull();
  });
});

describe("as it is said", () => {
  /** Sends the run's stream a page of items, as the server's 400 ms tick does. */
  const tick = (items: TranscriptItem[]) => act(() => server.streams[0]?.send("items", page(items, { ended: false })));
  const said = (body: string, state = "running", rev = 1): TranscriptItem => ({
    ordinal: 1,
    rev,
    kind: "text",
    state,
    body,
  });

  it("shows a text as it grows, as one block, Markdown as far as it goes, then whole once said", async () => {
    show(run("running"));
    await waitFor(() => expect(server.streams).toHaveLength(1));
    tick([said("I'll look at **the bo")]);
    expect(await within(block()).findByText("the bo")).toHaveProperty("tagName", "STRONG");
    expect(block().querySelector("[aria-busy]")).toBeInTheDocument();
    tick([said("I'll look at **the boss** first.\n\nThen the te", "running", 2)]);
    expect(await within(block()).findByText(/Then the te/)).toBeInTheDocument();
    // One text, one block: the rewrite under the same ordinal replaced what it said.
    expect(within(block()).getAllByText(/I'll look at/)).toHaveLength(1);
    tick([said("I'll look at **the boss** first.\n\nThen the tests.", "ok", 3)]);
    expect(await within(block()).findByText("Then the tests.")).toBeInTheDocument();
    expect(block().querySelector("[aria-busy]")).toBeNull();
    expect(within(block()).getAllByText(/I'll look at/)).toHaveLength(1);
  });

  it("draws a block in progress past 8 KiB again at most once a second, and whole at once when said", async () => {
    vi.useFakeTimers({ now });
    try {
      const list = (n: number) =>
        "Steps:\n\n" + Array.from({ length: n }, (_, i) => `- step ${i + 1} of the long list, said in full`).join("\n");
      show(run("running"));
      await vi.waitFor(() => expect(server.streams).toHaveLength(1));
      tick([said(list(200))]);
      await vi.waitFor(() => expect(within(block()).getByText(/^step 200 of/)).toBeInTheDocument());
      tick([said(list(210), "running", 2)]);
      await act(() => vi.advanceTimersByTimeAsync(300));
      expect(within(block()).queryByText(/^step 210 of/)).toBeNull();
      tick([said(list(220), "running", 3)]);
      await act(() => vi.advanceTimersByTimeAsync(300));
      expect(within(block()).queryByText(/^step 220 of/)).toBeNull();
      // A second after the last drawing: the newest words.
      await act(() => vi.advanceTimersByTimeAsync(500));
      expect(within(block()).getByText(/^step 220 of/)).toBeInTheDocument();
      tick([said(list(230), "ok", 4)]);
      await act(() => vi.advanceTimersByTimeAsync(20));
      expect(within(block()).getByText(/^step 230 of/)).toBeInTheDocument();
      expect(block().querySelector("[aria-busy]")).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it("says a text still being said when its run ended is as far as it went", async () => {
    show(run("stopped"), { reply: undefined });
    fireEvent.click(screen.getByRole("button", { name: "Show what it did" }));
    server.read(`${ITEMS}?after=0`, page([said("Half a thou")]));
    await waitFor(() => expect(within(block()).getAllByText("Half a thou").length).toBeGreaterThan(0));
    expect(block().querySelector("[aria-busy]")).toBeNull();
  });

  it("reads as thinking while thinking is all it does, with how long so far, then as thought", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true, now });
    try {
      show(run("running"));
      await waitFor(() => expect(server.streams).toHaveLength(1));
      tick([{ ordinal: 1, rev: 1, kind: "thinking", state: "running", started_at: now - 4000 }]);
      expect(await within(block()).findByText("Thinking", { exact: true })).toBeInTheDocument();
      expect(within(block()).getByText(/^Thinking… \d+s$/)).toBeInTheDocument();
      // Something else under way: the line says it works.
      tick([{ ordinal: 2, rev: 2, kind: "tool", tool: "Bash", title: "ls", state: "running" }]);
      expect(await within(block()).findByText("Working", { exact: true })).toBeInTheDocument();
      tick([
        { ordinal: 1, rev: 3, kind: "thinking", state: "ok", meta: { ms: 6000 } },
        { ordinal: 2, rev: 4, kind: "tool", tool: "Bash", title: "ls", state: "ok" },
      ]);
      await waitFor(() => expect(within(block()).queryByText(/^Thinking…/)).toBeNull());
      fireEvent.click(within(block()).getByRole("button", { name: /^Ran a command/ }));
      expect(within(block()).getByText("Thought for 6s")).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });
  it("counts the thinking from when the page saw it while the program's clock is ahead, never falling back, and stops its tick", async () => {
    vi.useFakeTimers({ now });
    try {
      show(run("running"));
      await vi.waitFor(() => expect(server.streams).toHaveLength(1));
      tick([{ ordinal: 1, rev: 1, kind: "thinking", state: "running", started_at: now + 10_000 }]);
      await vi.waitFor(() => expect(within(block()).getByText("Thinking…")).toBeInTheDocument());
      const ticking = vi.getTimerCount();
      await act(() => vi.advanceTimersByTimeAsync(5_000));
      expect(within(block()).getByText("Thinking… 5s")).toBeInTheDocument();
      // Past the program's start: still counted from when the page saw it.
      await act(() => vi.advanceTimersByTimeAsync(10_000));
      expect(within(block()).getByText("Thinking… 15s")).toBeInTheDocument();
      tick([{ ordinal: 1, rev: 2, kind: "thinking", state: "ok", meta: { ms: 15_000 } }]);
      await vi.waitFor(() => expect(within(block()).queryByText(/^Thinking…/)).toBeNull());
      // Its tick is gone with it.
      expect(vi.getTimerCount()).toBe(ticking - 1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("stops thinking, writing and naming an entry once the transcript ended, the run's row still working", async () => {
    show(run("running"));
    await waitFor(() => expect(server.streams).toHaveLength(1));
    const items: TranscriptItem[] = [
      { ordinal: 1, rev: 1, kind: "plan", state: "running", title: "0 of 1 done", body: "[~] Fix" },
      { ordinal: 2, rev: 2, kind: "thinking", state: "running", started_at: now },
    ];
    tick(items);
    expect(await within(block()).findByText("Thinking", { exact: true })).toBeInTheDocument();
    expect(within(block()).getByText("Now: Fix")).toBeInTheDocument();
    tick([{ ...said("Half a thou"), ordinal: 3, rev: 3 }]);
    await waitFor(() => expect(block().querySelector("[aria-busy]")).toBeInTheDocument());
    act(() => server.streams[0]?.send("items", page([], { ended: true })));
    await waitFor(() => expect(block().querySelector("[aria-busy]")).toBeNull());
    expect(within(block()).getAllByText("Half a thou").length).toBeGreaterThan(0);
    expect(within(block()).queryByText(/^Now:/)).toBeNull();
    expect(within(block()).queryByText("Thinking", { exact: true })).toBeNull();
    expect(within(block()).queryByText(/^Thinking…/)).toBeNull();
  });
});

describe("the plan", () => {
  const plan = (body: string, title: string, state = "running", rev = 1): TranscriptItem => ({
    ordinal: 2,
    rev,
    kind: "plan",
    state,
    title,
    body,
  });
  const tick = (items: TranscriptItem[]) => act(() => server.streams[0]?.send("items", page(items, { ended: false })));
  const card = () => within(block()).getByRole("region", { name: "Plan" });

  it("is a card at its place with each entry's mark and the count, and the line names the entry in progress", async () => {
    show(run("running"));
    await waitFor(() => expect(server.streams).toHaveLength(1));
    tick([
      { ordinal: 1, rev: 1, kind: "tool", tool: "Bash", title: "ls", state: "ok" },
      plan("[x] Read the code\n[~] Fix the **boss**\n[ ] Run the tests\n… and 2 more", "1 of 5 done"),
      { ordinal: 3, rev: 3, kind: "tool", tool: "Bash", title: "pwd", state: "ok" },
    ]);
    expect(await within(block()).findByRole("region", { name: "Plan" })).toBeInTheDocument();
    expect(within(card()).getByText("1 of 5 done")).toBeInTheDocument();
    const entries = within(card())
      .getAllByRole("listitem")
      .map((li) => li.textContent);
    expect(entries).toEqual([
      "Done: Read the code",
      "In progress: Fix the **boss**",
      "To do: Run the tests",
      "… and 2 more",
    ]);
    // Plain text: no Markdown read in it.
    expect(card().querySelector("strong")).toBeNull();
    // Never counted as work: the commands either side of it are two stretches.
    expect(within(block()).getAllByRole("button", { name: /^Ran a command/ })).toHaveLength(2);
    expect(within(block()).getByText("Now: Fix the **boss**")).toBeInTheDocument();
    // What it showed first is not news.
    expect(card().querySelector("[aria-live=polite]")?.textContent).toBe("");

    // Rewritten in place; an entry done is said politely, once.
    tick([plan("[x] Read the code\n[x] Fix the **boss**\n[~] Run the tests", "2 of 3 done", "running", 4)]);
    await waitFor(() => expect(card().querySelector("[aria-live=polite]")?.textContent).toBe("2 of 3 done"));
    expect(within(card()).getByRole("heading")).toHaveTextContent("Plan2 of 3 done");
    expect(within(block()).getByText("Now: Run the tests")).toBeInTheDocument();
    expect(within(block()).getAllByRole("region", { name: "Plan" })).toHaveLength(1);
  });

  it("says an entry done again after one was taken back", async () => {
    show(run("running"));
    await waitFor(() => expect(server.streams).toHaveLength(1));
    const live = () => card().querySelector("[aria-live=polite]")?.textContent;
    tick([plan("[x] A\n[~] B\n[ ] C", "1 of 3 done")]);
    expect(await within(block()).findByRole("region", { name: "Plan" })).toBeInTheDocument();
    tick([plan("[x] A\n[x] B\n[~] C", "2 of 3 done", "running", 2)]);
    await waitFor(() => expect(live()).toBe("2 of 3 done"));
    tick([plan("[x] A\n[~] B\n[ ] C", "1 of 3 done", "running", 3)]);
    await waitFor(() => expect(live()).toBe(""));
    tick([plan("[x] A\n[x] B\n[~] C", "2 of 3 done", "running", 4)]);
    await waitFor(() => expect(live()).toBe("2 of 3 done"));
  });

  it("shows in every setting, and stays as it ended once its run did, naming no entry on the line", async () => {
    for (const shows of ["quiet", "messages"] as const) {
      cleanup();
      showTranscript(shows);
      server = fakeTranscripts();
      show(run("running"));
      await waitFor(() => expect(server.streams).toHaveLength(1));
      tick([plan("[~] Fix", "0 of 1 done")]);
      expect(await within(block()).findByRole("region", { name: "Plan" })).toBeInTheDocument();
    }
    cleanup();
    showTranscript("all");
    server = fakeTranscripts();
    server.read(`${ITEMS}?after=0`, page([plan("[x] Read\n[~] Fix", "1 of 2 done", "ok")]));
    show(run("stopped"));
    fireEvent.click(screen.getByRole("button", { name: "Show what it did" }));
    expect(await within(block()).findByRole("region", { name: "Plan" })).toBeInTheDocument();
    expect(within(card()).getByText("Fix")).toBeInTheDocument();
    expect(within(block()).queryByText(/^Now:/)).toBeNull();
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

  it("only counts the work when quiet, and opens to what failed", async () => {
    showTranscript("quiet");
    show(run("running"));
    await waitFor(() => expect(server.streams).toHaveLength(1));
    act(() => server.streams[0]?.send("items", work()));
    fireEvent.click(await screen.findByRole("button", { name: /Ran 2 commands/ }));
    expect(screen.queryByText("ls")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /go test/ }));
    expect(screen.getByText("FAIL")).toBeInTheDocument();
  });

  it("shows only the agent's words, and a line that opens to what failed, for messages only", async () => {
    showTranscript("messages");
    show(run("running"));
    await waitFor(() => expect(server.streams).toHaveLength(1));
    act(() => server.streams[0]?.send("items", work()));
    expect(await screen.findByText("Fixed.")).toBeInTheDocument();
    expect(screen.queryByText(/Ran/)).toBeNull();
    expect(screen.queryByText("go test")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "1 failed" }));
    fireEvent.click(screen.getByRole("button", { name: /go test/ }));
    expect(screen.getByText("FAIL")).toBeInTheDocument();
  });
});

describe("what the block keeps in view", () => {
  const sendLive = async (...pages: ReturnType<typeof page>[]) => {
    await waitFor(() => expect(server.streams).toHaveLength(1));
    for (const p of pages) act(() => server.streams[0]?.send("items", p));
  };

  const vetThenTest = () => [
    item({ tool: "Bash", title: "go vet", state: "failed", body: "vet: bad", meta: { exit: 2 } }),
    item({ tool: "Bash", title: "go test", state: "failed", body: "FAIL boss_test.go", meta: { exit: 1 } }),
  ];

  it("opens the failed command a watched run broke off at once it ends, and leaves it closed once the reader closes it", async () => {
    const view = show(run("running"));
    await sendLive(page(vetThenTest(), { ended: false }));
    expect(await screen.findByText("2 failed")).not.toHaveClass("text-danger");
    expect(screen.queryByText("go test")).toBeNull();
    // The run's end is heard before its stream's: the rest is read.
    server.read(`${ITEMS}?after=2`, page([], { rev: 2 }));
    view.rerender(run("failed", { reason: "program_error" }));
    expect(await screen.findByText("FAIL boss_test.go")).toBeInTheDocument();
    // The step is red; the count, which holds one the agent got past, is not.
    expect(screen.getByText("2 failed")).not.toHaveClass("text-danger");
    expect(screen.getByLabelText("Failed")).toBeInTheDocument();
    expect(screen.queryByText("go vet")).toBeNull();
    const row = screen.getByRole("button", { name: /go test/ });
    fireEvent.click(row);
    expect(screen.queryByText("FAIL boss_test.go")).toBeNull();
    view.rerender(run("failed", { reason: "program_error", reaped_at: now }));
    expect(screen.getByRole("button", { name: /go test/ })).toHaveAttribute("aria-expanded", "false");
  });

  it("is open at the failed command of a run that broke off before it was looked at", async () => {
    server.read(`${ITEMS}?after=0`, page(vetThenTest()));
    show(run("failed", { reason: "program_error" }));
    expect(await screen.findByText("FAIL boss_test.go")).toBeInTheDocument();
    expect(screen.queryByText("vet: bad")).toBeNull();
  });

  it("has nothing more to open where the one call it made is where the run broke off", async () => {
    server.read(`${ITEMS}?after=0`, page(vetThenTest().slice(1)));
    show(run("failed", { reason: "program_error" }));
    expect(await screen.findByText("1 failed")).toHaveClass("text-danger");
    expect(screen.queryByRole("button", { name: /Ran a command/ })).toBeNull();
  });

  it.each([
    run("failed", { reason: "usage_limit" }),
    run("failed", { reason: "interrupted" }),
    run("stopped", { stop_requested_by: "u1" }),
    run("done"),
  ])("blames no step of a run that ended $state $reason", async (ended) => {
    server.read(`${ITEMS}?after=0`, page(vetThenTest()));
    show(ended);
    fireEvent.click(screen.getByRole("button", { name: "Show what it did" }));
    expect(await screen.findByText("2 failed")).not.toHaveClass("text-danger");
    expect(screen.queryByText("go test")).toBeNull();
  });

  it("keeps the transcript's last words when they are not the reply's", async () => {
    server.read(`${ITEMS}?after=0`, page([text("Halfway: tests pass."), text("Done: hp is 20 now.")]));
    show(run("done"), { reply: replyComment("All done.") });
    fireEvent.click(screen.getByRole("button", { name: "Show what it did" }));
    expect(await screen.findByText("Done: hp is 20 now.")).toBeInTheDocument();
    expect(screen.getByText("All done.")).toBeInTheDocument();
  });

  it("leaves out the last words the reply says, the same once trimmed, or cut to 64 KiB", async () => {
    server.read(`${ITEMS}?after=0`, page([text("Looking."), text("  All done.\n")]));
    show(run("done"), { reply: replyComment("All done.") });
    fireEvent.click(screen.getByRole("button", { name: "Show what it did" }));
    expect(await screen.findByText("Looking.")).toBeInTheDocument();
    expect(screen.getAllByText("All done.")).toHaveLength(1);

    cleanup();
    // Lets the transcript of the block just gone go with it.
    await new Promise((r) => setTimeout(r, 0));
    ordinal = 0;
    const long = `${"a".repeat(70_000)} END`;
    server.read(`${ITEMS}?after=0`, page([text("Looking again."), text(long)]));
    show(run("done"), { reply: replyComment(long.slice(0, 65_536)) });
    fireEvent.click(screen.getByRole("button", { name: "Show what it did" }));
    expect(await screen.findByText("Looking again.")).toBeInTheDocument();
    expect(screen.queryByText(/END$/)).toBeNull();
  });

  it("shows a failed run's summary when its transcript holds no words, watched as it ended", async () => {
    server.read(`${ITEMS}/stream?after=0`, 404);
    server.read(`${ITEMS}?after=0`, 404);
    const view = show(run("running"));
    await waitFor(() => expect(server.requests).toContain(`${ITEMS}?after=0`));
    view.rerender(run("failed", { reason: "program_error", summary: "Gave up: the build is broken." }));
    expect(await screen.findByText("Gave up: the build is broken.")).toBeInTheDocument();
  });

  it("says a call still running when its run ended did not finish", async () => {
    server.read(`${ITEMS}?after=0`, page([item({ tool: "Bash", title: "go test", state: "running" })]));
    show(run("stopped", { stop_requested_by: "u1", stop_requested_at: now - 2000 }));
    fireEvent.click(screen.getByRole("button", { name: "Show what it did" }));
    expect(await screen.findByText("Did not finish")).toBeInTheDocument();
    expect(screen.queryByLabelText("Running")).toBeNull();
  });

  it("says so too for a call watched while its run ended, with no new word of the call", async () => {
    const view = show(run("running"));
    await sendLive(page([item({ tool: "Bash", title: "go test", state: "running" })], { ended: false }));
    expect(await screen.findAllByLabelText("Running")).not.toHaveLength(0);
    view.rerender(run("stopped", { stop_requested_by: "u1", stop_requested_at: now - 2000, stop_confirmed: false }));
    expect(await screen.findByText("Did not finish")).toBeInTheDocument();
    expect(screen.queryByLabelText("Running")).toBeNull();
  });

  it("names a call with no title, and shows a long command whole when opened", async () => {
    show(run("running"));
    const command = `go test ./... -run ${"TestBoss".repeat(10)}`;
    await sendLive(
      page(
        [
          item({ tool: "", title: "", body: "something" }),
          item({ tool: "Bash", title: command, state: "failed", body: "FAIL" }),
        ],
        { ended: false },
      ),
    );
    fireEvent.click(await screen.findByRole("button", { name: /Ran a command/ }));
    fireEvent.click(screen.getByRole("button", { name: /TestBoss/ }));
    expect(screen.getByText("A call with no name")).toBeInTheDocument();
    expect(screen.getAllByText(command).length).toBeGreaterThanOrEqual(2);
  });

  it("lets the keyboard reach a command's output, whose arrows scroll it and do not reach the page", async () => {
    show(run("running"));
    await sendLive(page([item({ tool: "Bash", title: "ls", state: "failed", body: "a\nb\nc" })], { ended: false }));
    fireEvent.click(await screen.findByRole("button", { name: /Ran a command/ }));
    fireEvent.click(screen.getByRole("button", { name: /^ls/ }));
    const output = await screen.findByLabelText("Output of ls");
    expect(output).toHaveAttribute("tabindex", "0");
    const page_ = vi.fn();
    window.addEventListener("keydown", page_);
    fireEvent.keyDown(output, { key: "ArrowDown" });
    window.removeEventListener("keydown", page_);
    expect(page_).not.toHaveBeenCalled();
  });

  it("shows an image in the agent's words as a link, loading nothing", async () => {
    show(run("running"));
    await sendLive(page([text("Here: ![the boss](https://example.com/boss.png)")], { ended: false }));
    const link = await screen.findByRole("link", { name: "the boss" });
    expect(link).toHaveAttribute("href", "https://example.com/boss.png");
    expect(document.querySelector('img[src="https://example.com/boss.png"]')).toBeNull();
  });

  it("shows an image in a run's summary as a link too", async () => {
    server.read(`${ITEMS}/stream?after=0`, 404);
    server.read(`${ITEMS}?after=0`, 404);
    const view = show(run("running"));
    await waitFor(() => expect(server.requests).toContain(`${ITEMS}?after=0`));
    view.rerender(
      run("failed", { reason: "program_error", summary: "Gave up: ![the log](https://example.com/log.png)" }),
    );
    expect(await screen.findByRole("link", { name: "the log" })).toHaveAttribute("href", "https://example.com/log.png");
    expect(document.querySelector("img")).toBeNull();
  });

  it("gives the cursor to the entries once the last earlier ones are shown", async () => {
    server.read(`${ITEMS}?after=0`, page(Array.from({ length: 40 }, (_, i) => text(`Words ${i + 1}`))));
    show(run("done"));
    fireEvent.click(screen.getByRole("button", { name: "Show what it did" }));
    const earlier = await screen.findByRole("button", { name: "Show earlier (10)" });
    earlier.focus();
    fireEvent.click(earlier);
    await waitFor(() => expect(document.activeElement).toBe(screen.getByText("Words 1").closest("[tabindex='-1']")));
  });

  it("shows the newest messages after the setting changes what the list holds", async () => {
    const items = Array.from({ length: 90 }, (_, i) =>
      i % 3 === 0 ? text(`Words ${i}`) : item({ tool: "Bash", title: `cmd ${i}` }),
    );
    server.read(`${ITEMS}?after=0`, page(items));
    show(run("done"));
    fireEvent.click(screen.getByRole("button", { name: "Show what it did" }));
    expect(await screen.findByRole("button", { name: /^Show earlier/ })).toBeInTheDocument();
    act(() => showTranscript("messages"));
    expect(screen.getByText("Words 87")).toBeInTheDocument();
  });
});

describe("its facts at their edges", () => {
  it("shows the meter at nothing used, and holds its value to the window past it", () => {
    show(run("done", { usage: { context_tokens: 0, context_window: 200_000 } }));
    fireEvent.click(screen.getByRole("button", { name: "Details" }));
    expect(screen.getByRole("meter", { name: "Context" })).toHaveAttribute("aria-valuenow", "0");
    cleanup();
    show(run("done", { usage: { context_tokens: 250_000, context_window: 200_000 } }));
    fireEvent.click(screen.getByRole("button", { name: "Details" }));
    const meter = screen.getByRole("meter", { name: "Context" });
    expect(meter).toHaveAttribute("aria-valuenow", "200000");
    expect(meter).toHaveAttribute("aria-valuetext", "250K of 200K (100%)");
  });

  it("shows what was written to the cache, a cost under a cent, and no length for a clock that went back", () => {
    show(
      run("done", {
        usage: { input_tokens: 10, cache_write_tokens: 4000, cost_usd: 0.001 },
        claimed_at: now - 60_000,
        ended_at: now - 120_000,
      }),
    );
    expect(within(block()).queryByText(/^took/)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Details" }));
    expect(screen.getByText("10 in · 4K written to cache")).toBeInTheDocument();
    expect(screen.getByText("under $0.01")).toBeInTheDocument();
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

  /** The read of a run as the server gives a long one: pages of 20, each saying the transcript's head, the last without more. */
  const inPages = (items: TranscriptItem[]) => {
    for (let at = 0; at < items.length; at += 20)
      server.read(
        `${ITEMS}?after=${at}`,
        page(items.slice(at, at + 20), { rev: items.length, more: at + 20 < items.length }),
      );
  };

  it("opens at its newest entries, in a bounded number of nodes, read in pages of 20", async () => {
    inPages(long());
    show(run("done"));
    const before = document.body.querySelectorAll("*").length;
    const started = performance.now();
    fireEvent.click(screen.getByRole("button", { name: "Show what it did" }));
    expect(await screen.findByText(/^Step 1999:/, {}, { timeout: 5000 })).toBeInTheDocument();
    await waitFor(() => expect(server.requests).toHaveLength(100));
    const took = performance.now() - started;
    const nodes = document.body.querySelectorAll("*").length - before;
    // Measured for the report (contract 4: what a 2,000-item run costs to open); bounds catch a regression.
    // oxlint-disable-next-line no-console -- the measure is this test's output
    console.info(`2,000-item run opened: ${took.toFixed(0)} ms (100 reads, fold and draw, jsdom), ${nodes} nodes`);
    expect(nodes).toBeLessThan(1500);
    expect(screen.queryByText(/^Step 1:/)).toBeNull();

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

  it("opens a working run that has done 2,000 things at its newest, its stream catching up in pages of 20", async () => {
    const items = long();
    show(run("running"));
    const before = document.body.querySelectorAll("*").length;
    await waitFor(() => expect(server.streams).toHaveLength(1));
    for (let at = 0; at < items.length; at += 20)
      act(() =>
        server.streams[0]?.send(
          "items",
          page(items.slice(at, at + 20), { rev: items.length, more: at + 20 < items.length, ended: false }),
        ),
      );
    expect(await screen.findByText(/^Step 1999:/)).toBeInTheDocument();
    expect(document.body.querySelectorAll("*").length - before).toBeLessThan(1500);
    expect(screen.queryByText(/^Step 1:/)).toBeNull();
  });
});
