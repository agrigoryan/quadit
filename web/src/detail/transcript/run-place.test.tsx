// @vitest-environment jsdom
// Where a run works, as its block in the task's timeline says it
// (detail/transcript/run-place.tsx); the line that goes on with its session,
// at the side of the task's page (run-aside.tsx); and why a run waits for a
// task that blocks its own, with the way out (insights/agents/blocked-wait.tsx).

import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { type BootstrapData, clearStore, loadBootstrap } from "@/data/store";
import { fakeTranscripts } from "@/test/fake-transcript";
import { WithQuery } from "@/test/query";
import type { Member, Relation, Task, User, Workspace } from "@/types/core";
import type { Computer, Worktree } from "@/types/runners";
import type { Run, RunState, WaitsFor } from "@/types/runs";
import { RunBlock } from "@/detail/transcript/run-block";
import { RunsAside } from "@/detail/transcript/run-aside";
import { TooltipProvider } from "@/ui/tooltip";

const now = Date.UTC(2026, 11, 17, 12, 0);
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
const blocker = {
  id: "t0",
  thread_id: "th0",
  key: "SVA-11",
  project_id: "p1",
  status_id: "s2",
  title: "The arena",
} as Task;
const BRANCH = "quadit/SVA-12-boss-fight";
const SESSION = "0b9a77c2-1111-4222-8333-444455556666";

const tree = (over: Partial<Worktree> = {}): Worktree => ({
  id: "w1",
  runner_id: "c1",
  project_id: "p1",
  task_id: "t1",
  branch: BRANCH,
  base: "main",
  ahead: 3,
  behind: 0,
  dirty: 2,
  pushed: false,
  merged: false,
  told_at: now - 60_000,
  created_at: now - 3_600_000,
  updated_seq: 1,
  ...over,
});

/** Ann's computer Studio, with the worktree of SVA-12 and @ada's session made there; `owner` owns it. */
const studio = (
  owner = "u1",
  path = "~/.quadit/worktrees/SVA/SVA-12",
  generation = 1,
  program = "claude",
): Computer => ({
  id: "c1",
  owner_id: owner,
  name: "Studio",
  parallel: 2,
  paused: false,
  created_at: 1,
  online: true,
  details: true,
  folders: [
    {
      project_id: "p1",
      project_key: "SVA",
      label: "~/game",
      mode: "worktree",
      worktrees: [
        {
          ...tree(),
          path,
          task_key: "SVA-12",
          sessions: [{ agent_id: "a1", program, session: SESSION, generation }],
        },
      ],
    },
  ],
});

function load(me: Member, more: Partial<BootstrapData> = {}) {
  cleanup();
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me,
    user: { id: me.user_id } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Game", rank: "a" }],
    members: [ann, bea, ada],
    tasks: [task, blocker],
    ...more,
  });
}

/** A run of @ada on SVA-12 that Ann asked for, taken by Studio once claimed. */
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
  ...(state === "requested"
    ? {}
    : { program: "claude", machine_name: "Studio", runner_id: "c1", claimed_at: now - 9 * 60_000 }),
  ...(state === "requested" || state === "claimed" || state === "running" ? {} : { ended_at: now - 60_000 }),
  ...over,
});
const inTree = { mode: "worktree" as const, branch: BRANCH, base: "main" };

function show(r: Run, waits?: WaitsFor) {
  render(
    <MemoryRouter>
      <WithQuery>
        <TooltipProvider>
          <RunBlock
            run={r}
            newSession={false}
            waits={waits}
            now={now}
            on={{ task }}
            readOnly={false}
            files={{}}
            history={{}}
          />
        </TooltipProvider>
      </WithQuery>
    </MemoryRouter>,
  );
}

/** The side of the task's page, as the task's runs in the copy have it. */
function showAside() {
  render(
    <MemoryRouter>
      <WithQuery>
        <TooltipProvider>
          <RunsAside threadId="th1" />
        </TooltipProvider>
      </WithQuery>
    </MemoryRouter>,
  );
}

/** GET /runners answers `computers`; every read of it is counted. */
function computersAre(...computers: Computer[]) {
  const reads: string[] = [];
  const get = api.get.bind(api);
  vi.spyOn(api, "get").mockImplementation((path, signal, opts) => {
    if (!path.endsWith("/runners")) return get(path, signal, opts);
    reads.push(path);
    return Promise.resolve({ runners: computers }) as never;
  });
  return reads;
}

/** The element that reads `text` whole, its links and all: the innermost one. */
const sentence = (text: string) =>
  screen.getByText(
    (_, el) => el?.textContent === text && ![...el.children].some((child) => child.textContent === text),
  );

beforeEach(() => {
  fakeTranscripts();
});

afterEach(async () => {
  cleanup();
  await clearOutbox();
  await new Promise((r) => setTimeout(r, 0));
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("where a run works", () => {
  it("says its own worktree on its computer, its branch and its base", () => {
    computersAre();
    load(bea);
    show(run("running", { place: inTree }));
    expect(screen.getByText("In its own worktree on Studio · quadit/SVA-12-boss-fight from main")).toBeInTheDocument();
    // At work, what it holds is not said yet: its computer tells at its end.
    expect(screen.queryByText(/not pushed/)).toBeNull();
  });

  it("says the worktree alone before its computer named the branch, and nothing in place", () => {
    load(bea);
    show(run("claimed", { place: { mode: "worktree" } }));
    expect(screen.getByText("In its own worktree on Studio")).toBeInTheDocument();
    cleanup();
    show(run("running", { place: { mode: "in_place" } }));
    expect(screen.queryByText(/In its own worktree/)).toBeNull();
  });

  it("says after its end what the worktree holds, from its row, and removed once the row is gone", () => {
    load(bea, { worktrees: [tree()] });
    show(run("done", { place: inTree }));
    expect(screen.getByText("3 commits · 2 files not committed · not pushed")).toBeInTheDocument();
    load(bea, { worktrees: [tree({ ahead: 0, dirty: 0, merged: true })] });
    show(run("done", { place: inTree }));
    expect(screen.getByText("merged into main")).toBeInTheDocument();
    load(bea);
    show(run("done", { place: inTree }));
    expect(screen.getByText("removed")).toBeInTheDocument();
  });

  it("says a run is working in it while another run of its task works there", () => {
    load(bea, { worktrees: [tree()], runs: [run("running", { id: "r2", place: inTree })] });
    show(run("done", { place: inTree }));
    expect(screen.getByText("a run is working in it")).toBeInTheDocument();
  });

  it("gives no line to run in a run's block, even to the computer's owner", async () => {
    const reads = computersAre(studio());
    load(ann, { worktrees: [tree()] });
    show(run("done", { place: inTree }));
    await new Promise((r) => setTimeout(r, 0));
    expect(screen.queryByText(/--resume/)).toBeNull();
    expect(reads).toEqual([]);
  });
});

describe("the line that goes on with a run's session, at the side of its task", () => {
  const ended = (over: Partial<Run> = {}) => run("done", { place: inTree, ...over });

  it("gives the computer's owner the run's own session, once it ended, while its worktree is there", async () => {
    computersAre(studio());
    load(ann, { worktrees: [tree()], runs: [ended()] });
    showAside();
    expect(
      await screen.findByText(`cd -- ~/'.quadit/worktrees/SVA/SVA-12' && claude --resume ${SESSION}`),
    ).toBeInTheDocument();
    expect(screen.getByText("To go on with it in a terminal")).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "@ada's last run" })).toBeInTheDocument();
  });

  /** Each alone hides the line: what it is given, and the computers GET /runners answers. */
  const hidden: [string, Partial<BootstrapData>, Computer[]][] = [
    ["the run still works", { worktrees: [tree()], runs: [run("running", { place: inTree })] }, [studio()]],
    ["its worktree is removed", { worktrees: [], runs: [ended()] }, [studio()]],
    ["the session is of a later generation", { worktrees: [tree()], runs: [ended()] }, [studio("u1", undefined, 2)]],
    [
      "the session is of another program",
      { worktrees: [tree()], runs: [ended()] },
      [studio("u1", undefined, 1, "codex")],
    ],
    ["the computer is not the reader's", { worktrees: [tree()], runs: [ended()] }, [studio("u9")]],
    ["the run was for someone else", { worktrees: [tree()], runs: [ended({ asked_by: "u2" })] }, [studio()]],
  ];
  for (const [why, rows, computers] of hidden)
    it(`gives none when ${why}`, async () => {
      const reads = computersAre(...computers);
      load(ann, rows);
      showAside();
      await new Promise((r) => setTimeout(r, 10));
      expect(screen.queryByText(/--resume/)).toBeNull();
      expect(screen.queryByRole("region", { name: "@ada's last run" })).toBeNull();
      if (why === "the run was for someone else" || why === "the run still works") expect(reads).toEqual([]);
      else await waitFor(() => expect(reads.length).toBeGreaterThan(0));
    });

  it("shows a Windows folder and the session apart, with no line to run", async () => {
    computersAre(studio("u1", "C:\\Users\\ann\\quadit & co\\SVA-12"));
    load(ann, { worktrees: [tree()], runs: [ended()] });
    showAside();
    expect(await screen.findByText("C:\\Users\\ann\\quadit & co\\SVA-12")).toBeInTheDocument();
    expect(screen.getByText(SESSION)).toBeInTheDocument();
    expect(screen.getByText("Its folder")).toBeInTheDocument();
    expect(screen.getByText("Its session")).toBeInTheDocument();
    expect(screen.queryByText(/^cd /)).toBeNull();
  });
});

describe("a run that waits for a task that blocks it", () => {
  const blocks: Relation = { id: "rel1", task_id: "t0", related_task_id: "t1", type: "blocks" } as Relation;
  const blockerTree = tree({ id: "w0", task_id: "t0", branch: "quadit/SVA-11-the-arena", ahead: 2, dirty: 0 });
  const waitsOn = (cause: WaitsFor["cause"], over: Partial<WaitsFor> = {}): WaitsFor => ({
    reason: "blocked",
    task: "SVA-11",
    cause,
    computer: "Studio",
    computer_id: "c1",
    ...over,
  });

  it("says an open blocker must be closed and its work merged, the key a link to it, and no way out", () => {
    load(bea, { relations: [blocks] });
    show(run("requested"), { reason: "blocked", task: "SVA-11", cause: "open" });
    expect(
      sentence("Waits for SVA-11: it is still open. It can start once SVA-11 is closed and its work is merged."),
    ).toBeInTheDocument();
    expect(within(screen.getByRole("article")).getByRole("link", { name: "SVA-11" })).toHaveAttribute(
      "href",
      "/acme/task/SVA-11",
    );
    expect(screen.queryByRole("button", { name: "Remove the relation" })).toBeNull();
  });

  it("says a task the reader cannot see, and nothing of it", () => {
    load(bea);
    show(run("requested"), { reason: "blocked", cause: "not_merged" });
    expect(screen.getByText("Waits for a task you cannot see.")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /SVA-11/ })).toBeNull();
  });

  it("says a closed blocker's agent still works, and offers only removing the relation", () => {
    load(bea, { worktrees: [blockerTree], relations: [blocks] });
    show(run("requested"), waitsOn("working"));
    expect(sentence("Waits for SVA-11: it is closed, and its agent is still working on Studio.")).toBeInTheDocument();
    expect(screen.queryByText(/Merge its/)).toBeNull();
    expect(screen.getByRole("button", { name: "Remove the relation" })).toBeInTheDocument();
  });

  it("says a closed blocker's work is not known to be merged yet, before its computer told", () => {
    load(bea, { worktrees: [tree({ ...blockerTree, told_at: undefined })], relations: [blocks] });
    show(run("requested"), waitsOn("not_known"));
    expect(
      sentence("Waits for SVA-11: it is closed, but its work on Studio is not known to be merged yet."),
    ).toBeInTheDocument();
  });

  it("names its computer even when its name is blank", () => {
    load(bea, { relations: [blocks] });
    show(run("requested"), waitsOn("not_merged", { computer: "" }));
    expect(
      sentence("Waits for SVA-11: it is closed, but its work on its computer is not merged into its base branch yet."),
    ).toBeInTheDocument();
  });

  it("says a closed blocker's work is not merged, and the ways out: merge its branch, or remove the relation, tried again", async () => {
    computersAre();
    load(bea, { worktrees: [blockerTree], relations: [blocks] });
    show(run("requested"), waitsOn("not_merged"));
    expect(
      sentence("Waits for SVA-11: it is closed, but its work on Studio is not merged into main yet."),
    ).toBeInTheDocument();
    expect(sentence("Merge its branch quadit/SVA-11-the-arena into main, or remove the relation.")).toBeInTheDocument();
    const post = vi.spyOn(api, "post").mockResolvedValue({ results: [{}] });
    fireEvent.click(screen.getByRole("button", { name: "Remove the relation" }));
    const dialog = screen.getByRole("dialog", { name: "Stop waiting for SVA-11?" });
    const warning =
      "SVA-11 will no longer block SVA-12, and its run is tried again without SVA-11's work. Undo puts the relation back, but not a run started meanwhile.";
    expect(dialog).toHaveAccessibleDescription(warning);
    // The cursor starts on Cancel: Enter does not remove it unread.
    expect(within(dialog).getByRole("button", { name: "Cancel" })).toHaveFocus();
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove the relation" }));
    await waitFor(() =>
      expect(post.mock.calls.map(([, body]) => (body as { changes: { type: string }[] }).changes[0])).toMatchObject([
        { type: "relation.remove", args: { id: "rel1" } },
      ]),
    );
  });

  it("closes the question when the relation it asked about is gone, removing nothing", async () => {
    const post = vi.spyOn(api, "post").mockResolvedValue({ results: [{}] });
    load(bea, { worktrees: [blockerTree], relations: [blocks] });
    show(run("requested"), waitsOn("not_merged"));
    fireEvent.click(screen.getByRole("button", { name: "Remove the relation" }));
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    // Another relation takes its place (removed and added again elsewhere).
    const { applyEvents } = await import("@/data/store");
    act(() =>
      applyEvents(
        [
          {
            seq: 2,
            at: now,
            actor_id: "u2",
            change_id: "x",
            type: "relation.removed",
            entity_type: "relation",
            entity_id: "rel1",
            scope_type: "",
            scope_id: "",
            data: { id: "rel1", gone: true },
          },
          {
            seq: 3,
            at: now,
            actor_id: "u2",
            change_id: "y",
            type: "relation.added",
            entity_type: "relation",
            entity_id: "rel2",
            scope_type: "",
            scope_id: "",
            data: { row: { ...blocks, id: "rel2" } },
          },
        ],
        true,
      ),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(post).not.toHaveBeenCalled();
  });

  it("says to merge its work when no worktree of it is in the reader's copy", () => {
    load(bea, { relations: [blocks] });
    show(run("requested"), waitsOn("not_merged"));
    expect(screen.getByText("Merge its work into its base branch, or remove the relation.")).toBeInTheDocument();
  });

  it("takes the worktree of the computer the wait names, not another one's of the same task", async () => {
    computersAre({ ...studio(), folders: [] }, { ...studio(), id: "c2", name: "Laptop", folders: [] });
    load(ann, {
      worktrees: [
        blockerTree,
        tree({ id: "w9", task_id: "t0", runner_id: "c2", branch: "quadit/SVA-11-arena-2", base: "develop", ahead: 1 }),
      ],
      relations: [blocks],
    });
    show(run("requested"), waitsOn("not_merged", { computer: "Laptop", computer_id: "c2" }));
    expect(
      sentence("Waits for SVA-11: it is closed, but its work on Laptop is not merged into develop yet."),
    ).toBeInTheDocument();
    expect(
      sentence("Merge its branch quadit/SVA-11-arena-2 into develop, or remove the relation."),
    ).toBeInTheDocument();
    expect(await screen.findByText("Or remove its worktree on Laptop:")).toBeInTheDocument();
  });

  it("leads the owner to Settings, Computers inside the desktop app on the very computer that holds it", async () => {
    computersAre({ ...studio(), folders: [] });
    const here = (id: string) => ({
      ok: true,
      kept: false,
      seq: 1,
      status: {
        for: "here",
        state: "serving",
        view: { computer: { id, name: "Studio" }, serving: true, folders: [], programs: [], runs: [], closed: [] },
      },
    });
    vi.stubGlobal("quaditDesktop", { version: "1", computer: vi.fn(() => Promise.resolve(here("c1"))) });
    load(ann, { worktrees: [blockerTree], relations: [blocks] });
    show(run("requested"), waitsOn("not_merged"));
    expect(
      await screen.findByRole("link", { name: "Or remove its worktree in Settings, Computers." }),
    ).toBeInTheDocument();
  });

  it("in the app on another computer, gives the command for the computer that holds it", async () => {
    computersAre({ ...studio(), folders: [] });
    const elsewhere = {
      ok: true,
      kept: false,
      seq: 1,
      status: {
        for: "here",
        state: "serving",
        view: { computer: { id: "c7", name: "Desk" }, serving: true, folders: [], programs: [], runs: [], closed: [] },
      },
    };
    vi.stubGlobal("quaditDesktop", { version: "1", computer: vi.fn(() => Promise.resolve(elsewhere)) });
    load(ann, { worktrees: [blockerTree], relations: [blocks] });
    show(run("requested"), waitsOn("not_merged"));
    expect(await screen.findByText("quadit runner worktree remove SVA-11")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Settings, Computers/ })).toBeNull();
  });

  it("tells the owner of the computer holding the blocker's worktree how to remove it there", async () => {
    computersAre({ ...studio(), folders: [] });
    load(ann, { worktrees: [blockerTree], relations: [blocks] });
    show(run("requested"), waitsOn("not_merged"));
    expect(await screen.findByText("quadit runner worktree remove SVA-11")).toBeInTheDocument();
    expect(screen.getByText("Or remove its worktree on Studio:")).toBeInTheDocument();
  });
});
