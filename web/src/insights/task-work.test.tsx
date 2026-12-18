// @vitest-environment jsdom
// A task's code links (insights/task-work.tsx): a worktree's branch link
// says how far it is ahead of its base, or merged.

import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import { WithQuery } from "@/test/query";
import type { Member, Task, TaskLink, User, Workspace } from "@/types/core";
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

function show(status: "done" | "started", links: TaskLink[]) {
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
