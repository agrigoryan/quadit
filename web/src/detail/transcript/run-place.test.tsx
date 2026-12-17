// @vitest-environment jsdom
// Where a run works, as its block in the task's timeline says it
// (detail/transcript/run-place.tsx), and why a run waits for a task that
// blocks its own, with the way out (insights/agents/blocked-wait.tsx).

import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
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
import { TooltipProvider } from "@/ui/tooltip";

const now = Date.UTC(2026, 11, 17, 12, 0);
const ann = { user_id: "u1", handle: "ann", name: "Ann", kind: "person", role: "owner" } as Member;
const bea = { user_id: "u2", handle: "bea", name: "Bea", kind: "person", role: "member" } as Member;
const ada = { user_id: "a1", handle: "ada", name: "Ada", kind: "agent", role: "member", program: "claude" } as Member;
const task = { id: "t1", key: "SVA-12", project_id: "p1", status_id: "s1", title: "Boss fight" } as Task;
const blocker = { id: "t0", key: "SVA-11", project_id: "p1", status_id: "s2", title: "The arena" } as Task;
const BRANCH = "quadit/SVA-12-boss-fight";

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
const studio = (owner = "u1"): Computer => ({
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
          path: "~/.quadit/worktrees/SVA/SVA-12",
          task_key: "SVA-12",
          sessions: [{ agent_id: "a1", program: "claude", session: "0b9a77" }],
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

  it("gives the computer's owner the line to go on with the session in a terminal", async () => {
    computersAre(studio());
    load(ann, { worktrees: [tree()] });
    show(run("done", { place: inTree }));
    expect(await screen.findByText("cd ~/.quadit/worktrees/SVA/SVA-12 && claude --resume 0b9a77")).toBeInTheDocument();
    expect(screen.getByText("To go on with it in a terminal")).toBeInTheDocument();
  });

  it("gives that line to nobody else: not to another reader, not to an admin who does not own the computer", async () => {
    const reads = computersAre(studio("u9"));
    load(ann, { worktrees: [tree()] });
    show(run("done", { place: inTree }));
    await waitFor(() => expect(reads.length).toBeGreaterThan(0));
    expect(screen.queryByText(/claude --resume/)).toBeNull();
    // A run for someone else: its computer is not the reader's, and nothing is read for it.
    reads.length = 0;
    load(bea, { worktrees: [tree()] });
    show(run("done", { place: inTree }));
    expect(screen.queryByText(/claude --resume/)).toBeNull();
    expect(reads).toEqual([]);
  });
});

describe("a run that waits for a task that blocks it", () => {
  const blocks: Relation = { id: "rel1", task_id: "t0", related_task_id: "t1", type: "blocks" } as Relation;
  const blockerTree = tree({ id: "w0", task_id: "t0", branch: "quadit/SVA-11-the-arena", ahead: 2, dirty: 0 });

  it("says it starts once its blocker is closed, the key a link to it", () => {
    load(bea);
    show(run("requested"), { reason: "blocked", task: "SVA-11", cause: "open" });
    const block = screen.getByRole("article");
    expect(
      within(block).getByText(
        (_, el) => el?.tagName === "SPAN" && el.textContent === "Waits for SVA-11: it starts once SVA-11 is closed.",
      ),
    ).toBeInTheDocument();
    expect(within(block).getByRole("link", { name: "SVA-11" })).toHaveAttribute("href", "/acme/task/SVA-11");
    expect(screen.queryByRole("button", { name: "Remove the relation" })).toBeNull();
  });

  it("says a task the reader cannot see, and nothing of it", () => {
    load(bea);
    show(run("requested"), { reason: "blocked", cause: "not_merged" });
    expect(screen.getByText("Waits for a task you cannot see.")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /SVA-11/ })).toBeNull();
  });

  it("says a closed blocker's work is not merged, and the ways out: merge its branch, or remove the relation", async () => {
    computersAre();
    load(bea, { worktrees: [blockerTree], relations: [blocks] });
    show(run("requested"), { reason: "blocked", task: "SVA-11", cause: "not_merged", computer: "Studio" });
    expect(
      sentence("Waits for SVA-11: it is closed, but its work on Studio is not merged into main yet."),
    ).toBeInTheDocument();
    expect(sentence("Merge its branch quadit/SVA-11-the-arena into main, or remove the relation.")).toBeInTheDocument();
    const post = vi.spyOn(api, "post").mockResolvedValue({ results: [{}] });
    fireEvent.click(screen.getByRole("button", { name: "Remove the relation" }));
    const dialog = screen.getByRole("dialog", { name: "Stop waiting for SVA-11?" });
    expect(dialog).toHaveTextContent(
      "SVA-11 will no longer block SVA-12, and the run starts without its work. Undo puts the relation back.",
    );
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove the relation" }));
    await waitFor(() =>
      expect(post.mock.calls.map(([, body]) => (body as { changes: { type: string }[] }).changes[0])).toMatchObject([
        { type: "relation.remove", args: { id: "rel1" } },
      ]),
    );
  });

  it("says to merge its work when no worktree of it is in the reader's copy", () => {
    load(bea, { relations: [blocks] });
    show(run("requested"), { reason: "blocked", task: "SVA-11", cause: "not_merged", computer: "Studio" });
    expect(screen.getByText("Merge its work into its base branch, or remove the relation.")).toBeInTheDocument();
  });

  it("leads the owner to Settings, Computers inside the desktop app, where its worktree is removed", async () => {
    computersAre({ ...studio(), folders: [] });
    vi.stubGlobal("quaditDesktop", { version: "1", computer: vi.fn() });
    load(ann, { worktrees: [blockerTree], relations: [blocks] });
    show(run("requested"), { reason: "blocked", task: "SVA-11", cause: "not_merged", computer: "Studio" });
    expect(
      await screen.findByRole("link", { name: "Or remove its worktree in Settings, Computers." }),
    ).toBeInTheDocument();
  });

  it("tells the owner of the computer holding the blocker's worktree how to remove it there", async () => {
    computersAre({ ...studio(), folders: [] });
    load(ann, { worktrees: [blockerTree], relations: [blocks] });
    show(run("requested"), { reason: "blocked", task: "SVA-11", cause: "not_merged", computer: "Studio" });
    expect(await screen.findByText("quadit runner worktree remove SVA-11")).toBeInTheDocument();
    expect(screen.getByText("Or remove its worktree on Studio:")).toBeInTheDocument();
  });
});
