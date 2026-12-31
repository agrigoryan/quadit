// @vitest-environment jsdom
// A task's worktrees (detail/task-trees.tsx), against mocked answers of the
// routes of the runners design v3.2, 4.1: each tree in words; to a project
// admin as a person, inspect again, remove (asked first, by the tree's id),
// abandon, accept a loss; a removal stopped at what it found, listed and
// confirmed against that inventory; an interrupted merge closed after a
// look, an interrupted removal asked again; a waiting one canceled, a
// started one not; refusals in words. To whom may change the task, Merge on
// its latest tree while nothing works in it, asked first, followed through
// the feed.

import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { queryClient } from "@/data/query";
import { clearStore, loadBootstrap } from "@/data/store";
import { taskKeys } from "@/data/task-detail";
import { TaskTrees } from "@/detail/task-trees";
import { type FakeServer, fakeServer, refuse } from "@/test/fake-server";
import { WithQuery } from "@/test/query";
import type { Member, Task, User, Workspace } from "@/types/core";
import type { Run } from "@/types/runs";
import type { Source } from "@/types/sources";
import type { Operation, Worktree } from "@/types/worktrees";
import { TooltipProvider } from "@/ui/tooltip";

const W = "/api/v1/w/acme";
const now = Date.now();
const admin = { user_id: "u1", role: "admin", name: "Ann", kind: "person", handle: "ann" } as Member;
const member = { ...admin, user_id: "u2", role: "member", handle: "bea" } as Member;
const task = { id: "t1", thread_id: "th1", key: "SVA-12", project_id: "p1", status_id: "s1", title: "Boss" } as Task;
let server: FakeServer;

const tree = (over: Partial<Worktree> = {}): Worktree => ({
  id: "w1",
  project_id: "p1",
  source_id: "s1",
  source_rev: 1,
  task_id: "t1",
  generation: 1,
  slot: 0,
  agent_id: "a1",
  branch: "quadit/SVA-12-boss",
  base: "main",
  setup: "done",
  disk: "made",
  ahead: 2,
  behind: 0,
  dirty: 1,
  seen_at: now - 60_000,
  created_at: now - 3_600_000,
  foreign: false,
  updated_seq: 4,
  ...over,
});

const op = (over: Partial<Operation> = {}): Operation => ({
  id: "o1",
  kind: "remove",
  task_id: "t1",
  worktree_id: "w1",
  state: "queued",
  outcome: "",
  created_at: now - 1000,
  updated_seq: 5,
  ...over,
});

beforeEach(() => {
  server = fakeServer();
});

afterEach(() => cleanup());

function show(
  trees: Worktree[],
  operations: Operation[] = [],
  me: Member = admin,
  more: { runs?: Run[]; project_sources?: Source[]; members?: Member[] } = {},
) {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me,
    user: { id: me.user_id } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Game", rank: "a" }],
    members: [me],
    tasks: [task],
    worktrees: trees,
    operations,
    ...more,
  });
  render(
    <MemoryRouter>
      <TooltipProvider>
        <TaskTrees task={task} />
      </TooltipProvider>
    </MemoryRouter>,
    { wrapper: WithQuery },
  );
}

/** Every body posted to `path`, answered with `answer`. */
function posted(path: string, answer: unknown) {
  const bodies: unknown[] = [];
  server.post(path, (body: unknown) => {
    bodies.push(body);
    return answer;
  });
  return bodies;
}

/** Opens the menu of what is seldom done to the branch. */
const openMenu = () =>
  fireEvent.pointerDown(screen.getByRole("button", { name: "More for quadit/SVA-12-boss" }), {
    button: 0,
    ctrlKey: false,
  });

describe("a task's worktrees", () => {
  it("says each, latest first, and offers a project admin what may be done", () => {
    show([
      tree({ id: "w0", generation: 1, branch: "quadit/SVA-12-old", end_state: "removed", disk: "gone", ended_at: 1 }),
      tree({ generation: 2, path: "/data/agents/work/w1" }),
    ]);
    const items = screen.getAllByRole("listitem");
    expect(within(items[0]!).getByText("2 commits · 1 file changed")).toBeInTheDocument();
    expect(within(items[1]!).getByText("removed")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "More for quadit/SVA-12-old" })).toBeNull();
    openMenu();
    expect(screen.getAllByRole("menuitem").map((item) => item.textContent)).toEqual([
      "Check again",
      "Copy the path of its folder",
      "Remove branch…",
      "Abandon branch…",
    ]);
  });

  it("offers a member who may change the task only Merge", () => {
    show([tree()], [], member);
    expect(screen.getByText("2 commits · 1 file changed")).toBeInTheDocument();
    expect(screen.getAllByRole("button").map((b) => b.getAttribute("aria-label"))).toEqual([
      "Merge quadit/SVA-12-boss",
    ]);
  });

  it("merges the task's work, asked first, saying the branch, the base and the push; Merging… while held", async () => {
    const source = { id: "s1", project_id: "p1", push: "after_merge" } as Source;
    show([tree()], [], member, { project_sources: [source] });
    const held = server.hold(`${W}/tasks/SVA-12/merge`, "POST");
    fireEvent.click(screen.getByRole("button", { name: "Merge quadit/SVA-12-boss" }));
    const dialog = screen.getByRole("dialog", { name: "Merge quadit/SVA-12-boss into main and push to origin?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Merge" }));
    await waitFor(() => expect(held.calls).toHaveLength(1));
    expect(held.calls[0]?.body).toEqual({ request_id: expect.any(String), intent: "merge" });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByText("Merging…")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Merge quadit/SVA-12-boss" })).toBeNull();
    held.calls[0]?.answer(refuse(409, "busy", "tree_busy"));
    expect(
      await screen.findByText("Other work, a merge or a removal is using it. Try again once it ends."),
    ).toBeInTheDocument();
    expect(screen.queryByText("Merging…")).toBeNull();
  });

  it("merges a change that waits for its review only after saying what that leaves out", async () => {
    const reviewing = { id: "r1", thread_id: "th1", state: "running", review_id: "v1", requested_at: now } as Run;
    const agent = { user_id: "a2", kind: "agent", handle: "codex", name: "Codex" } as Member;
    show([tree()], [], member, { runs: [reviewing], members: [member, agent] });
    queryClient.setQueryData(taskKeys.detail("acme", "t1"), {
      review: {
        applies: true,
        needed: true,
        why: "every",
        small: 20,
        last: { id: "v1", state: "asked", reviewer_id: "a2" },
      },
    });
    const bodies = posted(`${W}/tasks/SVA-12/merge`, { operation: op({ kind: "merge" }) });
    fireEvent.click(await screen.findByRole("button", { name: "Merge quadit/SVA-12-boss" }));
    const dialog = await screen.findByRole("dialog", { name: "Merge SVA-12 without a review?" });
    expect(within(dialog).getByText(/@codex hasn't finished/)).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Wait for the review" })).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Merge anyway" }));
    await waitFor(() =>
      expect(bodies).toEqual([{ request_id: expect.any(String), intent: "merge", without_review: true }]),
    );
  });

  it("asks without the push when the source never pushes", () => {
    show([tree()], [], member, { project_sources: [{ id: "s1", project_id: "p1", push: "never" } as Source] });
    fireEvent.click(screen.getByRole("button", { name: "Merge quadit/SVA-12-boss" }));
    expect(screen.getByRole("dialog", { name: "Merge quadit/SVA-12-boss into main?" })).toBeInTheDocument();
  });

  it("offers no Merge while a run of the task or a merge or removal is open, nor on an older tree, nor to an agent", () => {
    const merge = "Merge quadit/SVA-12-boss";
    const running = { id: "r1", thread_id: "th1", state: "running" } as Run;
    show([tree()], [], member, { runs: [running] });
    expect(screen.queryByRole("button", { name: merge })).toBeNull();
    cleanup();
    show([tree()], [op({ worktree_id: "w0", state: "unresolved" })], member);
    expect(screen.queryByRole("button", { name: merge })).toBeNull();
    cleanup();
    show([tree(), tree({ id: "w2", generation: 2, branch: "quadit/SVA-12-new", disk: "making" })], [], member);
    expect(screen.queryByRole("button", { name: /^Merge / })).toBeNull();
    cleanup();
    show([tree()], [], { ...member, kind: "agent" });
    expect(screen.queryByRole("button", { name: merge })).toBeNull();
  });

  it("tells the merge, not the clean-up Quadit did after it", () => {
    const merged = op({
      id: "o1",
      kind: "merge",
      origin: "system",
      state: "done",
      outcome: "merged",
      created_at: now - 2000,
    });
    const cleaned = op({
      id: "o2",
      kind: "remove",
      origin: "system",
      state: "done",
      outcome: "removed",
      created_at: now - 1000,
    });
    show([tree({ end_state: "merged", disk: "gone" })], [cleaned, merged], member);
    expect(screen.getByText("Merged into main · by Quadit, when the task finished")).toBeInTheDocument();
    expect(screen.queryByText("Removed")).toBeNull();
  });

  it("says who asked a person's merge", () => {
    show([tree()], [op({ kind: "merge", origin: "person", asked_by: "u2", state: "running" })], member);
    expect(screen.getByText(/Merging · asked by Ann/)).toBeInTheDocument();
  });

  it("says Quadit merged a direct task when it finished, and its outcome in the merge's words", () => {
    show([tree()], [op({ kind: "merge", origin: "system", state: "running" })], member);
    expect(screen.getByText("Merging · by Quadit, when the task finished")).toBeInTheDocument();
    cleanup();
    const done = op({ kind: "merge", origin: "system", state: "done", outcome: "merged_pushed", ended_at: now });
    show([tree({ end_state: "merged" })], [done], member);
    expect(
      screen.getByText("Merged into main and pushed to origin · by Quadit, when the task finished"),
    ).toBeInTheDocument();
  });

  it("removes one by its id, asked first, and says why it was refused", async () => {
    show([tree()]);
    const bodies = posted(`${W}/worktrees/w1/remove`, refuse(409, "busy", "tree_busy"));
    openMenu();
    fireEvent.click(screen.getByRole("menuitem", { name: "Remove branch…" }));
    const dialog = screen.getByRole("dialog", { name: "Remove this branch?" });
    expect(within(dialog).getByRole("button", { name: "Cancel" })).toHaveFocus();
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove" }));
    expect(
      await within(dialog).findByText("Other work, a merge or a removal is using it. Try again once it ends."),
    ).toBeInTheDocument();
    expect(bodies).toEqual([{ request_id: expect.any(String) }]);
  });

  it("shows what a removal found at risk, and removes anyway against that inventory", async () => {
    const stopped = op({ state: "failed", outcome: "needs_confirmation", inventory_id: "inv1", ended_at: now });
    server.get(`${W}/operations/o1`, {
      operation: {
        ...stopped,
        inventory: {
          id: "inv1",
          mode: "tree",
          digest: `sha256:${"a".repeat(64)}`,
          at: now,
          facts: {
            at_risk: ["0123456789abcdef", "fedcba9876543210"],
            working: [{ fact: { path: "src/arena.ts" } }],
            untracked: [{ path: "notes.md" }],
            ignored_files: 3,
            ignored_bytes: 2048,
          },
        },
      },
    });
    show([tree()], [stopped]);
    expect(screen.getByText("Not removed: something there is not saved elsewhere")).toBeInTheDocument();
    expect(await screen.findByText(/^2 commits on no other branch/)).toBeInTheDocument();
    expect(screen.getByText("src/arena.ts")).toBeInTheDocument();
    expect(screen.getByText("notes.md")).toBeInTheDocument();
    expect(screen.getByText(/^Also 3 ignored files/)).toBeInTheDocument();
    const bodies = posted(`${W}/worktrees/w1/remove`, {
      operation: op({ id: "o2", state: "done", outcome: "removed" }),
    });
    fireEvent.click(screen.getByRole("button", { name: "Remove anyway" }));
    const dialog = screen.getByRole("dialog", { name: "Delete this for good?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove anyway" }));
    await waitFor(() => expect(bodies).toEqual([{ request_id: expect.any(String), confirms: "inv1" }]));
  });

  it("reads what a removal of a plain folder found, its branch's commits among it, in the folder mode's shape", async () => {
    const at_risk = { commits: 1, changed: 0, untracked: 1, refs: 0 };
    const stopped = op({ state: "failed", outcome: "needs_confirmation", result: { at_risk, inventory: "inv-1" } });
    const facts = {
      folder: { digest: "f", folder_id: "x", entries: [{ path: "notes.md" }], bytes: 10 },
      branch: { digest: "b", branch: { name: "quadit/SVA-12-boss" }, at_risk: ["0123456789abcdef"] },
    };
    server.get(`${W}/operations/o1`, {
      operation: { ...stopped, inventory: { id: "inv-1", mode: "folder", digest: "d", at: now, facts } },
    });
    show([tree()], [stopped]);
    expect(await screen.findByText(/^1 commit on no other branch/)).toBeInTheDocument();
    expect(screen.getByText("notes.md")).toBeInTheDocument();
    const bodies = posted(`${W}/worktrees/w1/remove`, {
      operation: op({ id: "o2", state: "done", outcome: "removed" }),
    });
    fireEvent.click(screen.getByRole("button", { name: "Remove anyway" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Remove anyway" }));
    await waitFor(() => expect(bodies).toEqual([{ request_id: expect.any(String), confirms: "inv-1" }]));
  });

  it("says what a removal found at risk in counts when the read shows no inventory", async () => {
    const at_risk = { commits: 2, changed: 0, untracked: 1, refs: 0 };
    const stopped = op({ state: "failed", outcome: "needs_confirmation", result: { at_risk, inventory: "inv-1" } });
    server.get(`${W}/operations/o1`, { operation: { ...stopped, steps: [{ n: 1, step: "inspected", at: now }] } });
    show([tree()], [stopped]);
    expect(await screen.findByText("2 commits on no other branch")).toBeInTheDocument();
    expect(screen.getByText("1 new file not committed")).toBeInTheDocument();
  });

  it("closes an interrupted merge after a look, and says what the checkout holds", async () => {
    show([tree()], [op({ kind: "merge", state: "unresolved", step: "merging:before", started_at: now - 5000 })]);
    expect(screen.getByText(/^Merge interrupted: Quadit cannot tell how far it got\./)).toBeInTheDocument();
    // Nothing else is done to the tree while the merge is open.
    expect(screen.getAllByRole("button").map((b) => b.textContent)).not.toContain("Remove");
    const bodies = posted(`${W}/operations/o1/close`, {
      request: { id: "q1", kind: "op_close", state: "open", asked_at: now },
    });
    server.get("/api/v1/host-requests/q1", {
      request: {
        id: "q1",
        kind: "op_close",
        state: "done",
        asked_at: now,
        answered_at: now,
        answer: { tip: "abc", contains: true },
      },
    });
    fireEvent.click(screen.getByRole("button", { name: "I have looked: close it" }));
    const dialog = screen.getByRole("dialog", { name: "Close the interrupted merge?" });
    fireEvent.change(within(dialog).getByLabelText("What you found (optional)"), {
      target: { value: "merged by hand" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "I have looked: close it" }));
    expect(
      await screen.findByText("The project's folder holds the merge: the branch counts as merged."),
    ).toBeInTheDocument();
    expect(bodies).toEqual([{ words: "merged by hand" }]);
  });

  it("asks an interrupted removal again", async () => {
    show([tree({ disk: "unknown" })], [op({ state: "unresolved", step: "moving:before", started_at: now - 5000 })]);
    const bodies = posted(`${W}/operations/o1/close`, { operation: op({ id: "o2", state: "queued" }) });
    fireEvent.click(screen.getByRole("button", { name: "Remove again" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Remove again" }));
    await waitFor(() => expect(bodies).toEqual([{ words: "", request_id: expect.any(String) }]));
  });

  it("cancels one that waits to start, and says a started one cannot be", async () => {
    show([tree()], [op({ asked_by: "u1" })]);
    const bodies = posted(`${W}/operations/o1/cancel`, { operation: op({ state: "canceled", outcome: "by_person" }) });
    fireEvent.click(screen.getByRole("button", { name: "Cancel the waiting merge or removal" }));
    await waitFor(() => expect(bodies).toHaveLength(1));
    cleanup();
    show([tree()], [op({ state: "running", step: "inspected", started_at: now })]);
    expect(screen.getByText(/cannot be canceled once it started/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Cancel the waiting merge or removal" })).toBeNull();
  });

  it("says a lost tree holds its task's work back until the loss is accepted", async () => {
    show([tree({ end_state: "lost", disk: "gone", ended_at: now })]);
    expect(screen.getByText(/^lost: its folder and branch are gone/)).toBeInTheDocument();
    expect(screen.getByText(/wait until a project admin accepts the loss/)).toBeInTheDocument();
    const bodies = posted(`${W}/worktrees/w1/accept-loss`, {
      worktree: tree({ end_state: "lost", disk: "gone", ended_by: "u1" }),
    });
    fireEvent.click(screen.getByRole("button", { name: "Accept the loss" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Accept the loss" }));
    await waitFor(() => expect(bodies).toHaveLength(1));
  });

  it("inspects one again as a request, followed to what it found", async () => {
    show([tree({ disk: "unknown" })]);
    expect(screen.getByText(/Its agent waits until it is known what is on disk/)).toBeInTheDocument();
    posted(`${W}/worktrees/w1/inspect`, { request: { id: "q2", kind: "tree_inspect", state: "open", asked_at: now } });
    server.get("/api/v1/host-requests/q2", {
      request: {
        id: "q2",
        kind: "tree_inspect",
        state: "done",
        asked_at: now,
        answered_at: now,
        answer: { disk: "gone" },
      },
    });
    fireEvent.click(screen.getByRole("button", { name: "Check quadit/SVA-12-boss again" }));
    expect(await screen.findByText("Checked: gone from disk")).toBeInTheDocument();
  });

  it("abandons one of an earlier machine, the only way out of it, with the version it was read at", async () => {
    show([tree({ foreign: true, disk: "unknown" })]);
    expect(screen.getAllByRole("button").map((b) => b.textContent)).not.toContain("Remove");
    const bodies = posted(`${W}/worktrees/w1/abandon`, { worktree: tree({ end_state: "abandoned" }) });
    fireEvent.click(screen.getByRole("button", { name: "Abandon quadit/SVA-12-boss" }));
    const dialog = screen.getByRole("dialog", { name: "Abandon this branch?" });
    expect(within(dialog).getByText(/It is of an earlier machine that ran the agents/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Abandon" }));
    await waitFor(() => expect(bodies).toEqual([{ expect: { version: 4 }, words: "" }]));
  });
});
