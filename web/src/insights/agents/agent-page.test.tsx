// @vitest-environment jsdom
// An agent's own page (insights/agents/agent-page.tsx): the new chat's box
// with the agent fixed, in the project of my last chat with it; what it runs
// now, each run with what it is on and its Stop; its chats (the chat list
// with the agent fixed: no agent filter); the tasks it has, open first;
// turning it off for an admin, and its settings.

import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { clearStore, loadBootstrap } from "@/data/store";
import { AgentPage } from "@/insights/agents/agent-page";
import { WithQuery } from "@/test/query";
import type { Chat } from "@/types/chats";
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

function show(me: Member = mia, over: { runs?: Run[]; chats?: Chat[]; agent?: Member } = {}) {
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
    chats: over.chats ?? [],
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

function server(chats: object[] = []) {
  return vi
    .spyOn(api, "get")
    .mockImplementation(async (path: string) => (path.includes("/run-outlook") ? { outlook: "starts" } : { chats }));
}

describe("an agent's page", () => {
  it("has the standing chat's box with the agent fixed and no project picker, and links an existing standing chat", async () => {
    server();
    const chat = {
      id: "c1",
      key: "C-1",
      project_id: "",
      standing: true,
      agent_id: "a1",
      created_by: "u1",
      activity_seq: 4,
    } as Chat;
    show(mia, { chats: [chat] });
    const question = await screen.findByRole("heading", { level: 2, name: "What should Ada work on?" });
    expect(within(question).queryByRole("button")).toBeNull();
    // The agent is the page's: named, not picked; open standing chat link is offered.
    expect(screen.getByRole("link", { name: "Open standing chat" })).toHaveAttribute("href", "/acme/chat/C-1");
    expect(screen.getByRole("textbox", { name: "Message to @ada" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /^Agent/ })).toBeNull();
  });

  it("pins the standing chat at the top of the agent's chats list", async () => {
    server([
      {
        id: "c1",
        thread_id: "th-c1",
        number: 1,
        key: "C-1",
        title: "Recent project chat",
        project: "SVA",
        agent: "@ada",
      },
      {
        id: "c2",
        thread_id: "th-c2",
        number: 2,
        key: "C-2",
        title: "Ada",
        project: "",
        standing: true,
        agent: "@ada",
      },
    ]);
    show(mia);
    await screen.findByRole("link", { name: "Recent project chat" });
    const links = screen.getAllByRole("link", { name: /^(Ada|Recent project chat)$/ });
    expect(links.map((el) => el.textContent)).toEqual(["Ada", "Recent project chat"]);
  });

  it("lists what it runs now, with what each is on and its Stop", async () => {
    server();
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

  it("lists its chats with the agent fixed: no agent filter, no second New chat", async () => {
    const get = server([
      { id: "c1", thread_id: "th-c1", number: 1, key: "C-1", title: "Plan", project: "SVA", agent: "@ada" },
      { id: "c2", thread_id: "th-c2", number: 2, key: "C-2", title: "Other", project: "SVA", agent: "@cody" },
    ]);
    const row = {
      id: "c1",
      thread_id: "th-c1",
      key: "C-1",
      number: 1,
      title: "Plan",
      project_id: "p1",
      agent_id: "a1",
      created_by: "u1",
      activity_seq: 1,
    } as Chat;
    show(mia, { chats: [row] });
    expect(await screen.findByRole("link", { name: "Plan" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "Other" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Show the chats with an agent" })).toBeNull();
    expect(screen.queryByRole("link", { name: "New chat" })).toBeNull();
    expect(screen.getByRole("button", { name: "Actions on Plan" })).toBeTruthy();
    expect(get).toHaveBeenCalledWith(expect.stringMatching(/\/chats\?limit=500$/), expect.anything());
  });

  it("lists the tasks it has, open ones first, each linked", () => {
    server();
    show();
    const tasks = screen.getByRole("region", { name: /Its tasks/ });
    const keys = within(tasks)
      .getAllByRole("link")
      .map((a) => a.textContent?.match(/SVA-\d+/)?.[0]);
    expect(keys).toEqual(["SVA-4", "SVA-2", "SVA-1"]);
  });

  it("lets an admin turn it off, asking first, and on again; its settings are a link", async () => {
    server();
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
    // Turned off: no box to write to it.
    expect(screen.queryByRole("textbox", { name: "Message to @ada" })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Lift suspension" }));
    await waitFor(() => expect(sent).toContainEqual({ type: "member.update", args: { id: "a1", suspended: false } }));
  });

  it("offers turning it off to no one but an admin", () => {
    server();
    show(mia);
    expect(screen.queryByRole("button", { name: "Suspend agent" })).toBeNull();
  });

  it("is not found for a handle no agent has", () => {
    server();
    show(mia, { agent: { ...ada, handle: "bob" } });
    expect(screen.queryByRole("heading", { name: /^Ada/ })).toBeNull();
  });
});
