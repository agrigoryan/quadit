// @vitest-environment jsdom
// An epic's page (plan/epic-page.tsx): its milestones' descriptions are
// written in place, and the next milestone is marked.

import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { clearStore, loadBootstrap } from "@/data/store";
import type { Epic, Member, Milestone, Task, User, Workspace } from "@/types/core";
import { EpicPage } from "@/insights/plan/epic-page";
import { WithQuery } from "@/test/query";
import { TooltipProvider } from "@/ui/tooltip";

type Sent = { type: string; args: Record<string, unknown> };
let sent: Sent[] = [];

const EPIC: Epic = {
  id: "e1",
  project_id: "p1",
  name: "Launch",
  state: "active",
  rank: "a",
  created_by: "u1",
  created_at: 0,
  updated_at: 0,
  updated_seq: 1,
};

const milestone = (id: string, name: string, target_on: string | undefined, rank: string): Milestone => ({
  id,
  epic_id: "e1",
  name,
  target_on,
  rank,
  created_at: 0,
  updated_seq: 1,
});

const task = (id: string, milestone_id: string, status_id: string): Task =>
  ({
    id,
    key: `SVA-${id}`,
    project_id: "p1",
    title: `Task ${id}`,
    status_id,
    epic_id: "e1",
    milestone_id,
    rank: id,
    created_at: 0,
    updated_at: 0,
  }) as Task;

beforeAll(() => {
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

beforeEach(() => {
  vi.useFakeTimers({ now: new Date(2026, 11, 1, 12), toFake: ["Date"] });
  sent = [];
  vi.spyOn(api, "post").mockImplementation((_path: string, body?: unknown) => {
    const changes = (body as { changes: Sent[] }).changes;
    sent.push(...changes.map(({ type, args }) => ({ type, args })));
    return Promise.resolve({ results: changes.map(() => ({})) });
  });
  // The page's own reads (comments, activity, the chart) answer nothing here.
  vi.spyOn(api, "get").mockImplementation(() => new Promise(() => {}));
});

afterEach(async () => {
  vi.useRealTimers();
  await clearOutbox();
  vi.restoreAllMocks();
});

function show(milestones: Milestone[], tasks: Task[] = []) {
  const me = { user_id: "u1", role: "owner", name: "Me", kind: "person", handle: "me" } as Member;
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    members: [me],
    projects: [{ id: "p1", key: "SVA", name: "Live", rank: "a" }],
    statuses: [
      { id: "s-todo", project_id: "p1", name: "Todo", category: "unstarted", rank: "a" },
      { id: "s-done", project_id: "p1", name: "Done", category: "done", rank: "b" },
    ],
    epics: [EPIC],
    milestones,
    tasks,
  });
  render(
    <MemoryRouter initialEntries={["/acme/p/SVA/epics/e1"]}>
      <TooltipProvider>
        <Routes>
          <Route path="/:ws/p/:key/epics/:id" element={<EpicPage />} />
        </Routes>
      </TooltipProvider>
    </MemoryRouter>,
    { wrapper: WithQuery },
  );
}

describe("a milestone's description", () => {
  it("is written in place from the milestone's heading and sent", async () => {
    show([milestone("m1", "Beta", "2026-12-10", "a")]);
    fireEvent.click(screen.getByRole("button", { name: "Add a description to Beta" }));
    fireEvent.change(screen.getByRole("textbox", { name: "Description of Beta" }), {
      target: { value: "Ready for the first ten users" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toEqual({
      type: "milestone.update",
      args: { id: "m1", description: "Ready for the first ten users" },
    });
    expect(screen.getByText("Ready for the first ten users")).toBeInTheDocument();
  });

  it("is shown under its heading, and Escape leaves it as it was", () => {
    show([{ ...milestone("m1", "Beta", "2026-12-10", "a"), description: "First ten users" }]);
    const group = screen.getByRole("region", { name: "Beta" });
    fireEvent.click(within(group).getByRole("button", { name: "Edit the description of Beta" }));
    const box = screen.getByRole("textbox", { name: "Description of Beta" });
    fireEvent.change(box, { target: { value: "Something else" } });
    fireEvent.keyDown(box, { key: "Escape" });
    expect(within(group).getByText("First ten users")).toBeInTheDocument();
    expect(sent).toHaveLength(0);
  });
});

describe("the next milestone", () => {
  it("is the first by date, from today on, whose tasks are not all done", () => {
    show(
      [
        milestone("m0", "Alpha", "2026-11-20", "a"),
        milestone("m1", "Beta", "2026-12-05", "b"),
        milestone("m2", "Gamma", "2026-12-12", "c"),
        milestone("m3", "Launch day", "2026-12-20", "d"),
      ],
      [task("1", "m0", "s-todo"), task("2", "m1", "s-done"), task("3", "m2", "s-todo")],
    );
    expect(within(screen.getByRole("region", { name: "Gamma" })).getByText("Next")).toBeInTheDocument();
    for (const name of ["Alpha", "Beta", "Launch day"])
      expect(within(screen.getByRole("region", { name })).queryByText("Next")).toBeNull();
  });
});
