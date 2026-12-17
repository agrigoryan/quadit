// @vitest-environment jsdom
// A task's code links (insights/task-work.tsx): a computer's branch link
// says how far it is ahead of its base, or merged; and a closed task says
// once why its worktree is kept (detail/worktree-kept.tsx).

import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearStore, loadBootstrap } from "@/data/store";
import { WithQuery } from "@/test/query";
import type { Member, Task, TaskLink, User, Workspace } from "@/types/core";
import type { Computer, Worktree } from "@/types/runners";
import { TaskWork } from "@/insights/task-work";
import { TooltipProvider } from "@/ui/tooltip";

const me = { user_id: "u1", handle: "ann", name: "Ann", kind: "person", role: "owner" } as Member;
const task = { id: "t1", key: "SVA-12", project_id: "p1", status_id: "done", title: "Boss fight" } as Task;
const BRANCH = "quadit/SVA-12-boss-fight";

const link = (over: Partial<TaskLink> = {}): TaskLink => ({
  id: "l1",
  task_id: "t1",
  kind: "branch",
  ref: BRANCH,
  state: "open",
  data: { ahead: 3, base: "main", worktree: "w1" },
  created_by: "u1",
  created_at: 1,
  updated_at: 1,
  updated_seq: 1,
  ...over,
});

const tree = (over: Partial<Worktree> = {}): Worktree => ({
  id: "w1",
  runner_id: "c1",
  project_id: "p1",
  task_id: "t1",
  branch: BRANCH,
  base: "main",
  ahead: 0,
  behind: 0,
  dirty: 2,
  pushed: false,
  merged: true,
  kept: "not_committed",
  told_at: 5,
  created_at: 1,
  updated_seq: 1,
  ...over,
});

function show(status: "done" | "started", links: TaskLink[], worktrees: Worktree[] = []) {
  cleanup();
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Game", rank: "a" }],
    statuses: [
      { id: "done", project_id: "p1", name: "Done", category: "done", rank: "b" },
      { id: "started", project_id: "p1", name: "Doing", category: "started", rank: "a" },
    ],
    members: [me],
    tasks: [{ ...task, status_id: status }],
    links,
    worktrees,
  });
  render(
    <MemoryRouter>
      <WithQuery>
        <TooltipProvider>
          <TaskWork task={{ ...task, status_id: status }} />
        </TooltipProvider>
      </WithQuery>
    </MemoryRouter>,
  );
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("a task's branch link from its worktree", () => {
  it("says how many commits it is ahead of its base", () => {
    show("started", [link()]);
    expect(screen.getByText(BRANCH)).toBeInTheDocument();
    expect(screen.getByText("3 commits ahead of main")).toBeInTheDocument();
  });

  it("says merged, and counts nothing once nothing is ahead", () => {
    show("started", [link({ state: "merged", data: { ahead: 0, base: "main", worktree: "w1" } })]);
    expect(screen.getByText("Merged")).toBeInTheDocument();
    expect(screen.queryByText(/commits?, merged/)).toBeNull();
  });
});

describe("a closed task's kept worktree", () => {
  const studio = { id: "c1", owner_id: "u2", name: "Studio" } as Computer;

  it("says once, near the link, on which computer it is kept and why", async () => {
    vi.spyOn(api, "get").mockResolvedValue({ runners: [studio] });
    show("done", [link()], [tree()]);
    expect(await screen.findByText("Its worktree on Studio is kept: 2 files not committed")).toBeInTheDocument();
    expect(screen.getAllByText(/is kept/)).toHaveLength(1);
  });

  it("says it with no link left, and nothing while the task is open", async () => {
    vi.spyOn(api, "get").mockResolvedValue({ runners: [studio] });
    show("done", [], [tree({ kept: "not_pushed", ahead: 2, merged: false, dirty: 0 })]);
    expect(await screen.findByText("Its worktree on Studio is kept: 2 commits not pushed")).toBeInTheDocument();
    show("started", [link()], [tree()]);
    expect(screen.queryByText(/is kept/)).toBeNull();
  });

  it("says it at once, from what the run's end told, before its computer said why; and names a computer with no name", async () => {
    vi.spyOn(api, "get").mockResolvedValue({ runners: [{ ...studio, name: "" }] });
    show("done", [link()], [tree({ kept: undefined, dirty: 3 })]);
    expect(await screen.findByText("Its worktree on its computer is kept: 3 files not committed")).toBeInTheDocument();
  });
});
