// @vitest-environment jsdom
// Where a run works, as its block in the task's timeline says it
// (detail/transcript/run-place.tsx); and why a run waits for a task that
// blocks its own, with the way out (insights/agents/blocked-wait.tsx).

import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { type BootstrapData, clearStore, loadBootstrap } from "@/data/store";
import { fakeTranscripts } from "@/test/fake-transcript";
import { WithQuery } from "@/test/query";
import type { Member, Relation, Task, User, Workspace } from "@/types/core";
import type { Run, RunState, WaitsFor } from "@/types/runs";
import type { Worktree } from "@/types/worktrees";
import { RunBlock } from "@/detail/transcript/run-block";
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

const tree = (over: Partial<Worktree> = {}): Worktree => ({
  id: "w1",
  project_id: "p1",
  source_id: "src1",
  source_rev: 1,
  task_id: "t1",
  generation: 1,
  slot: 0,
  agent_id: "a1",
  branch: BRANCH,
  base: "main",
  setup: "done",
  disk: "made",
  ahead: 3,
  behind: 0,
  dirty: 2,
  seen_at: now - 60_000,
  created_at: now - 3_600_000,
  foreign: false,
  updated_seq: 1,
  ...over,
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

/** A run of @ada on SVA-12 that Ann asked for. */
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
  it("is told in its details, by its branch and its base, and not before they are opened", () => {
    load(bea);
    show(run("running", { place: inTree }));
    const branch = "quadit/SVA-12-boss-fight from main";
    expect(screen.queryByText(branch)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Details" }));
    expect(screen.getByText(branch)).toBeInTheDocument();
  });

  it("names no branch where there is none", () => {
    load(bea);
    show(run("running", { place: { mode: "main" } }));
    fireEvent.click(screen.getByRole("button", { name: "Details" }));
    expect(screen.queryByText("Branch")).toBeNull();
    expect(screen.queryByText(/checkout|worktree/)).toBeNull();
  });

  it("says after its end what the worktree holds, from its row, or how it ended", () => {
    load(bea, { worktrees: [tree()] });
    show(run("done", { place: inTree }));
    expect(screen.getByText("3 commits · 2 files changed")).toBeInTheDocument();
    load(bea, { worktrees: [tree({ end_state: "merged", disk: "gone", ended_at: now })] });
    show(run("done", { place: inTree }));
    expect(screen.getByText("merged into main")).toBeInTheDocument();
    load(bea, { worktrees: [tree({ end_state: "removed", disk: "gone", ended_at: now })] });
    show(run("done", { place: inTree }));
    expect(screen.getByText("removed")).toBeInTheDocument();
    load(bea, { worktrees: [tree({ disk: "unknown" })] });
    show(run("done", { place: inTree }));
    expect(screen.getByText("not known what is on disk")).toBeInTheDocument();
  });

  it("says nothing of what it left while another run of its task works on it", () => {
    load(bea, { worktrees: [tree()], runs: [run("running", { id: "r2", place: inTree })] });
    show(run("done", { place: inTree }));
    expect(screen.queryByText(/commits|worked on/)).toBeNull();
  });

  it("says nothing of a branch it left as it was", () => {
    load(bea, { worktrees: [tree({ ahead: 0, dirty: 0 })] });
    show(run("done", { place: inTree }));
    expect(screen.queryByText("no changes")).toBeNull();
  });
});

describe("a run that waits for a task that blocks it", () => {
  const blocks: Relation = { id: "rel1", task_id: "t0", related_task_id: "t1", type: "blocks" } as Relation;
  const blockerTree = tree({ id: "w0", task_id: "t0", branch: "quadit/SVA-11-the-arena", ahead: 2, dirty: 0 });
  const waitsOn = (cause: WaitsFor["cause"], over: Partial<WaitsFor> = {}): WaitsFor => ({
    reason: "blocked",
    task: "SVA-11",
    cause,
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
    expect(sentence("Waits for SVA-11: it is closed, and its agent is still working on it.")).toBeInTheDocument();
    expect(screen.queryByText(/Merge its/)).toBeNull();
    expect(screen.getByRole("button", { name: "Remove the relation" })).toBeInTheDocument();
  });

  it("says whether a closed blocker's work is merged is not known yet, before it was told", () => {
    load(bea, { worktrees: [tree({ ...blockerTree, seen_at: undefined })], relations: [blocks] });
    show(run("requested"), waitsOn("not_known"));
    expect(
      sentence("Waits for SVA-11: it is closed, but whether its work is merged is not known yet."),
    ).toBeInTheDocument();
  });

  it("says a blocker's work went into another branch than this task's, and which to merge into which", () => {
    load(bea, {
      worktrees: [tree({ ...blockerTree, base: "faster", end_state: "merged", ended_at: 5 })],
      relations: [blocks],
    });
    show(run("requested"), waitsOn("elsewhere", { apart: { from: "faster", into: "main" } }));
    expect(
      sentence(
        "Waits for SVA-11: its work was merged into another branch than this task goes into, and has not reached this one's yet.",
      ),
    ).toBeInTheDocument();
    expect(sentence("Merge faster into main, or remove the relation.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Remove the relation" })).toBeInTheDocument();
  });

  it("says a closed blocker's work is not merged, and the ways out: merge its branch, or remove the relation, tried again", async () => {
    load(bea, { worktrees: [blockerTree], relations: [blocks] });
    show(run("requested"), waitsOn("not_merged"));
    expect(sentence("Waits for SVA-11: it is closed, but its work is not merged into main yet.")).toBeInTheDocument();
    expect(sentence("Merge its branch quadit/SVA-11-the-arena into main, or remove the relation.")).toBeInTheDocument();
    const post = vi.spyOn(api, "post").mockResolvedValue({ results: [{}] });
    fireEvent.click(screen.getByRole("button", { name: "Remove the relation" }));
    const dialog = screen.getByRole("dialog", { name: "Stop waiting for SVA-11?" });
    const warning =
      "SVA-11 will no longer block SVA-12, and SVA-12 is tried again without SVA-11's work. Undo puts the relation back, but does not stop work begun meanwhile.";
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
});
