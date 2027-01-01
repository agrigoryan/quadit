// @vitest-environment jsdom
// The branch a task's work is merged into, on its panel
// (tasks/properties/merge-into.tsx, drawn by detail/properties.tsx).

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { Properties } from "@/detail/properties";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { useRow } from "@/data/selectors";
import { clearStore, loadBootstrap } from "@/data/store";
import { WithQuery } from "@/test/query";
import type { Member, Task, User, Workspace } from "@/types/core";
import type { Source } from "@/types/sources";
import type { Worktree } from "@/types/worktrees";
import { TooltipProvider } from "@/ui/tooltip";

type Sent = { type: string; args: Record<string, unknown> };
let sent: Sent[] = [];

beforeAll(() => {
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  Element.prototype.scrollIntoView = vi.fn();
});

const row = (id: string, over: Partial<Task> = {}) => ({
  id,
  project_id: "p1",
  number: 1,
  key: `SVA-${id}`,
  title: "Load faster",
  status_id: "s1",
  priority: 0,
  rank: "a",
  assignee_id: "a1",
  ...over,
});

function show(mode: Source["mode"], task: Partial<Task> = {}, worktrees: Partial<Worktree>[] = []) {
  loadBootstrap("acme", {
    seq: 1,
    me: { user_id: "u1", handle: "ann", name: "Ann", kind: "person", role: "owner" } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Game" }],
    statuses: [{ id: "s1", project_id: "p1", name: "Todo", category: "unstarted", rank: "a" }],
    members: [
      { user_id: "u1", handle: "ann", name: "Ann", kind: "person", role: "owner" },
      { user_id: "a1", handle: "coder", name: "Coder", kind: "agent", role: "member" },
    ],
    project_sources: [{ id: "src", project_id: "p1", path: "/game", mode, base: mode === "worktree" ? "main" : null }],
    tasks: [row("1", task), row("2", { merge_into: "faster" })],
    worktrees,
  });
  render(
    <WithQuery>
      <MemoryRouter>
        <TooltipProvider>
          <Panel />
        </TooltipProvider>
      </MemoryRouter>
    </WithQuery>,
  );
}

function Panel() {
  const task = useRow("tasks", "1");
  return task ? <Properties task={task} /> : null;
}

beforeEach(() => {
  sent = [];
  vi.spyOn(api, "post").mockImplementation((_path: string, body?: unknown) => {
    const changes = (body as { changes: Sent[] }).changes;
    sent.push(...changes.map(({ type, args }) => ({ type, args })));
    return Promise.resolve({ results: changes.map(() => ({})) });
  });
  vi.spyOn(api, "get").mockReturnValue(new Promise(() => {}));
  clearStore();
});

afterEach(async () => {
  await clearOutbox();
  vi.restoreAllMocks();
});

describe("the branch a task is merged into", () => {
  it("is the project's until another is picked, from those in use or typed", async () => {
    show("worktree");
    fireEvent.click(screen.getByRole("button", { name: "Merges into: main" }));
    fireEvent.click(await screen.findByRole("option", { name: "faster" }));
    await waitFor(() => expect(sent).toEqual([{ type: "task.update", args: { id: "1", merge_into: "faster" } }]));

    fireEvent.click(screen.getByRole("button", { name: "Merges into: faster" }));
    fireEvent.change(await screen.findByPlaceholderText("Pick or type a branch…"), { target: { value: "smaller" } });
    fireEvent.click(screen.getByRole("option", { name: "Merge into “smaller”" }));
    await waitFor(() => expect(sent[1]).toEqual({ type: "task.update", args: { id: "1", merge_into: "smaller" } }));
  });

  it("stays where the work started from", () => {
    show("worktree", {}, [{ id: "w1", task_id: "1", project_id: "p1", base: "main", disk: "made" }]);
    expect(screen.getByRole("button", { name: "Merges into: main" })).toBeDisabled();
  });

  it("is not there where agents work in the project's folder itself", () => {
    show("in_place");
    expect(screen.queryByRole("button", { name: /Merges into/ })).toBeNull();
  });
});
