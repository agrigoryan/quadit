// @vitest-environment jsdom
// A task's epic as a row shows it (tasks/task-chips.tsx EpicChip): a link to
// the epic's page, with a card about the epic when the pointer rests on it or
// the keyboard reaches it.

import { fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { beforeEach, describe, expect, it } from "vitest";
import { useRow } from "@/data/selectors";
import { clearStore, loadBootstrap } from "@/data/store";
import { formatDay } from "@/lib/time";
import type { Member, Task, User, Workspace } from "@/types/core";
import { EpicChip } from "@/tasks/task-chips";
import { WithQuery } from "@/test/query";

const task = (id: string, status_id: string, epic_id = "e1") =>
  ({ id, project_id: "p1", key: `SVA-${id}`, title: id, status_id, epic_id, priority: 0, rank: "a" }) as Task;

beforeEach(() => {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: { user_id: "u1" } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Game", rank: "a" }],
    statuses: [
      { id: "todo", project_id: "p1", name: "Todo", category: "unstarted", rank: "a" },
      { id: "done", project_id: "p1", name: "Done", category: "done", rank: "b" },
      { id: "dropped", project_id: "p1", name: "Canceled", category: "canceled", rank: "c" },
    ],
    members: [{ user_id: "u2", handle: "bo", name: "Bo Lead", kind: "person", role: "member" }],
    epics: [
      {
        id: "e1",
        project_id: "p1",
        name: "Spring launch",
        state: "active",
        lead_id: "u2",
        start_on: "2026-10-20",
        target_on: "2026-12-18",
        rank: "a",
      },
    ],
    // Counted as the epics page counts: one of two done, the canceled one left out, another epic's not counted.
    tasks: [task("1", "done"), task("2", "todo"), task("3", "dropped"), task("4", "done", "e2")],
  });
});

/** Where a click led. */
function Address() {
  return <output aria-label="address">{useLocation().pathname}</output>;
}

function Chip() {
  const epic = useRow("epics", "e1");
  return epic ? <EpicChip epic={epic} /> : null;
}

function show() {
  render(
    <MemoryRouter initialEntries={["/acme/tasks"]}>
      <WithQuery>
        <Routes>
          <Route path="*" element={<Chip />} />
        </Routes>
        <Address />
      </WithQuery>
    </MemoryRouter>,
  );
}

const card = () => screen.findByRole("tooltip", {}, { timeout: 2000 });

describe("a task's epic chip", () => {
  it("is a link to the epic's page", () => {
    show();
    const chip = screen.getByRole("link", { name: "Spring launch" });
    expect(chip).toHaveAttribute("href", "/acme/p/SVA/epics/e1");
    fireEvent.click(chip);
    expect(screen.getByRole("status", { name: "address" })).toHaveTextContent("/acme/p/SVA/epics/e1");
  });

  it("shows a card about the epic when the pointer rests on it: state, dates, progress and lead", async () => {
    show();
    await userEvent.hover(screen.getByRole("link", { name: "Spring launch" }));
    const about = await card();
    expect(within(about).getByText("Spring launch")).toBeInTheDocument();
    expect(within(about).getByText("Active")).toBeInTheDocument();
    expect(within(about).getByText(`${formatDay("2026-10-20")} to ${formatDay("2026-12-18")}`)).toBeInTheDocument();
    expect(within(about).getByText("1 of 2 done")).toBeInTheDocument();
    expect(within(about).getByText("Bo Lead")).toBeInTheDocument();
  });

  it("shows the card when the keyboard reaches it, and is described by it", async () => {
    show();
    await userEvent.tab();
    const chip = screen.getByRole("link", { name: "Spring launch" });
    expect(chip).toHaveFocus();
    await card();
    expect(chip).toHaveAccessibleDescription(/Active.*1 of 2 done.*Bo Lead/);
  });
});
