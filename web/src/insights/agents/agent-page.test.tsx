// @vitest-environment jsdom
// An agent's own page (insights/agents/agent-page.tsx): what it runs
// now, each run with what it is on and its Stop; the tasks it has, open
// first; turning it off for an admin, and its settings.

import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { clearStore, loadBootstrap } from "@/data/store";
import { AgentPage } from "@/insights/agents/agent-page";
import { WithQuery } from "@/test/query";
import type { Member, Task, User, Workspace } from "@/types/core";
import type { Run } from "@/types/runs";
import { TooltipProvider } from "@/ui/tooltip";

beforeAll(() => {
  Element.prototype.scrollIntoView = vi.fn();
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

const mia = { user_id: "u1", role: "member", name: "Mia", kind: "person", handle: "mia" } as Member;
const boss = { ...mia, role: "admin" } as Member;
const ada = { user_id: "a1", role: "member", name: "Ada", kind: "agent", handle: "ada", program: "claude" } as Member;

const task = (n: number, status: string, over: Partial<Task> = {}): Task =>
  ({
    id: `t${n}`,
    thread_id: `th-t${n}`,
    key: `SVA-${n}`,
    number: n,
    title: `Task ${n}`,
    project_id: "p1",
    status_id: status,
    assignee_id: "a1",
    ...over,
  }) as Task;

function show(me: Member = mia, over: { runs?: Run[]; agent?: Member } = {}) {
  cleanup();
  clearStore();
  loadBootstrap("acme", {
    seq: 10,
    me,
    user: { id: me.user_id } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    projects: [
      { id: "p1", key: "SVA", name: "Samurai vs Aliens", rank: "a" },
      { id: "p2", key: "ARC", name: "Arcade", rank: "b" },
    ],
    statuses: [
      { id: "s1", project_id: "p1", name: "Todo", category: "unstarted", rank: "a" },
      { id: "s2", project_id: "p1", name: "Done", category: "done", rank: "b" },
    ],
    members: [me, over.agent ?? ada],
    tasks: [task(1, "s2"), task(2, "s1"), task(3, "s1", { assignee_id: "u1" }), task(4, "s1")],
    runs: over.runs ?? [],
  });
  render(
    <MemoryRouter initialEntries={["/acme/agents/ada"]}>
      <WithQuery>
        <TooltipProvider>
          <Routes>
            <Route path="/:ws/agents/:handle" element={<AgentPage />} />
          </Routes>
        </TooltipProvider>
      </WithQuery>
    </MemoryRouter>,
  );
}

afterEach(async () => {
  await clearOutbox();
  vi.restoreAllMocks();
  localStorage.clear();
});

describe("an agent's page", () => {
  it("lists what it runs now, with what each is on and its Stop", async () => {
    const run = {
      id: "r1",
      agent_id: "a1",
      asked_by: "u1",
      thread_id: "th-t2",
      state: "running",
      requested_at: 1,
      claimed_at: 1,
    } as Run;
    show(mia, { runs: [run, { ...run, id: "r2", state: "done", ended_at: 2 }] });
    const running = screen.getByRole("region", { name: /Running now/ });
    expect(within(running).getByRole("link", { name: /SVA-2/ })).toBeTruthy();
    expect(within(running).getAllByRole("button", { name: /Stop/ })).toHaveLength(1);
  });

  it("lists the tasks it has, open ones first, each linked", () => {
    show();
    const tasks = screen.getByRole("region", { name: /Its tasks/ });
    const keys = within(tasks)
      .getAllByRole("link")
      .map((a) => a.textContent?.match(/SVA-\d+/)?.[0]);
    expect(keys).toEqual(["SVA-4", "SVA-2", "SVA-1"]);
  });

  it("lets an admin turn it off, asking first, and on again; its settings are a link", async () => {
    const sent: { type: string; args: Record<string, unknown> }[] = [];
    vi.spyOn(api, "post").mockImplementation((_path: string, body?: unknown) => {
      const { changes } = body as { changes: { type: string; args: Record<string, unknown> }[] };
      sent.push(...changes.map(({ type, args }) => ({ type, args })));
      return Promise.resolve({ results: changes.map(() => ({})) });
    });
    show(boss);
    expect(screen.getByRole("link", { name: "Settings" })).toHaveAttribute("href", "/acme/settings/agents/ada");
    await userEvent.click(screen.getByRole("button", { name: "Suspend agent" }));
    await userEvent.click(await screen.findByRole("button", { name: "Suspend" }));
    await waitFor(() => expect(sent).toContainEqual({ type: "member.update", args: { id: "a1", suspended: true } }));
    show(boss, { agent: { ...ada, suspended_at: 5 } });
    await userEvent.click(screen.getByRole("button", { name: "Lift suspension" }));
    await waitFor(() => expect(sent).toContainEqual({ type: "member.update", args: { id: "a1", suspended: false } }));
  });

  it("offers turning it off to no one but an admin", () => {
    show(mia);
    expect(screen.queryByRole("button", { name: "Suspend agent" })).toBeNull();
  });

  it("is not found for a handle no agent has", () => {
    show(mia, { agent: { ...ada, handle: "bob" } });
    expect(screen.queryByRole("heading", { name: /^Ada/ })).toBeNull();
  });
});
