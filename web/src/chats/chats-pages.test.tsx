// @vitest-environment jsdom
// The chat pages, drawn: the sidebar's Chats (the reader's own, newest
// first, at most 8, a dot where its agent works; New chat; All chats); a
// chat's page (its title, its timeline with what its tasks came to, its
// side with the tasks from it and no properties; archive and the trash for
// its person only); a task key at the chat's address and a chat's key at a
// task's going each to its own page; "From the chat" at a task's side; the
// composer in a chat handing to no one; a new chat; all chats.

import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearStore, loadBootstrap } from "@/data/store";
import { ChatPage } from "@/chats/chat-page";
import { ChatsPage } from "@/chats/chats-page";
import { NewChatPage } from "@/chats/new-chat";
import { clearOutbox } from "@/data/mutate";
import userEvent from "@testing-library/user-event";
import { FromTheChat } from "@/chats/chat-tasks";
import { SidebarChats } from "@/chats/sidebar-chats";
import { Composer } from "@/detail/composer";
import { WithQuery } from "@/test/query";
import type { Decision, FeedEvent, Member, Notification, Task, User, Workspace } from "@/types/core";
import type { Handoff } from "@/types/chats";
import type { Run } from "@/types/runs";
import { TooltipProvider } from "@/ui/tooltip";

beforeAll(() => {
  Element.prototype.scrollIntoView = vi.fn();
});

const mia = { user_id: "u1", role: "member", name: "Mia", kind: "person", handle: "mia" } as Member;
const ada = { user_id: "a1", role: "member", name: "Ada", kind: "agent", handle: "ada", program: "claude" } as Member;
const cody = { user_id: "a2", role: "member", name: "Cody", kind: "agent", handle: "cody" } as Member;

const chat = (n: number, over: Partial<Task> = {}): Task =>
  ({
    id: `c${n}`,
    key: `SVA-${n}`,
    number: n,
    kind: "chat",
    title: `Chat ${n}`,
    project_id: "p1",
    status_id: "s1",
    assignee_id: "a1",
    created_by: "u1",
    activity_seq: n,
    ...over,
  }) as Task;

const task = (n: number, over: Partial<Task> = {}): Task =>
  ({
    id: `t${n}`,
    key: `SVA-${n}`,
    number: n,
    title: `Task ${n}`,
    project_id: "p1",
    status_id: "s1",
    assignee_id: "a2",
    ...over,
  }) as Task;

const handoff = (taskId: string): Handoff => ({
  id: `h-${taskId}`,
  chat_id: "c1",
  task_id: taskId,
  how: "created",
  created_at: 1,
  updated_seq: 1,
});

interface Seed {
  me?: Member;
  chats?: Task[];
  tasks?: Task[];
  handoffs?: Handoff[];
  runs?: Run[];
  notifications?: Notification[];
  decisions?: Decision[];
}

function load(seed: Seed = {}) {
  cleanup();
  clearStore();
  loadBootstrap("acme", {
    seq: 10,
    me: seed.me ?? mia,
    user: { id: (seed.me ?? mia).user_id } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Samurai vs Aliens", rank: "a" }],
    statuses: [{ id: "s1", project_id: "p1", name: "Todo", category: "unstarted", rank: "a" }],
    members: [mia, ada, cody],
    chats: seed.chats ?? [],
    tasks: seed.tasks ?? [],
    handoffs: seed.handoffs ?? [],
    runs: seed.runs ?? [],
    notifications: seed.notifications ?? [],
    decisions: seed.decisions ?? [],
  });
}

/** Where the page went. */
function Where() {
  const location = useLocation();
  return <output data-testid="where">{location.pathname}</output>;
}

function at(path: string, element: React.ReactNode, route = "*") {
  render(
    <MemoryRouter initialEntries={[path]}>
      <WithQuery>
        <TooltipProvider>
          <Routes>
            <Route path={route} element={element} />
            <Route path="/acme/task/:key" element={<Where />} />
          </Routes>
          <Where />
        </TooltipProvider>
      </WithQuery>
    </MemoryRouter>,
  );
}

const outcome = (seq: number, taskId: string, o: Record<string, unknown>): FeedEvent => ({
  seq,
  at: seq * 1000,
  actor_id: "u1",
  change_id: `ch${seq}`,
  type: "handoff.updated",
  entity_type: "handoff",
  entity_id: `h-${taskId}`,
  scope_type: "task",
  scope_id: "c1",
  data: { row: handoff(taskId), outcome: o },
});

beforeEach(() => load());
afterEach(async () => {
  await clearOutbox();
  vi.restoreAllMocks();
  localStorage.clear();
});

describe("the sidebar's Chats", () => {
  it("lists the reader's own chats, newest activity first, at most 8, with New chat and All chats", () => {
    const mine = Array.from({ length: 10 }, (_, i) => chat(i + 1));
    load({
      chats: [...mine, chat(20, { created_by: "u9" })],
      runs: [{ id: "r1", task_id: "c9", state: "running" } as Run],
    });
    at("/acme/my-work", <SidebarChats slug="acme" collapsed={false} />);
    const links = screen.getAllByRole("link");
    expect(links.map((l) => l.textContent?.replace("New in this chat", "").trim())).toEqual([
      "Chat 10",
      "Chat 9",
      "Chat 8",
      "Chat 7",
      "Chat 6",
      "Chat 5",
      "Chat 4",
      "Chat 3",
      "New chat",
      "All chats",
    ]);
    // Its agent at work: a dot.
    expect(within(links[1] as HTMLElement).getByRole("img", { name: "New in this chat" })).toBeTruthy();
    expect(within(links[0] as HTMLElement).queryByRole("img")).toBeNull();
    expect(screen.getByRole("link", { name: "New chat" }).getAttribute("href")).toBe("/acme/chats/new");
    expect(screen.getByRole("link", { name: "All chats" }).getAttribute("href")).toBe("/acme/chats");
  });
});

describe("a chat's page", () => {
  function open(seed: Seed, events: FeedEvent[] = []) {
    load(seed);
    vi.spyOn(api, "get").mockImplementation(async (path: string) => {
      if (path.includes("/events?")) return { events, more: false };
      if (path.includes("/tasks/c1?raw=1"))
        return { task: chat(1), comments: [], links: [], watchers: [], attachments: [], runs: [] };
      throw new Error(`unexpected ${path}`);
    });
    at("/acme/chat/SVA-1", <ChatPage />, "/acme/chat/:key");
  }

  it("shows its title, its tasks with their state, what they came to, and no properties", async () => {
    open(
      {
        chats: [chat(1)],
        tasks: [task(2), task(3)],
        handoffs: [handoff("t2"), handoff("t3"), handoff("t9")],
        runs: [{ id: "r2", task_id: "t2", state: "running", requested_at: 1 } as Run],
      },
      [outcome(8, "t3", { task: "SVA-3", title: "Task 3", outcome: "done", by: "u1" })],
    );
    expect(screen.getByRole("textbox", { name: "Title of the chat" })).toHaveValue("Chat 1");
    const tasks = screen.getByRole("region", { name: "Tasks from this chat" });
    // The task the reader does not have shows nothing.
    expect(within(tasks).getAllByRole("listitem")).toHaveLength(2);
    expect(within(tasks).getByRole("link", { name: "Task 2" })).toBeTruthy();
    expect(within(tasks).getAllByText(/Todo · Working/)).toHaveLength(1);
    expect(screen.queryByRole("button", { name: /Status/ })).toBeNull();
    const line = await screen.findByText(/was closed by Mia/);
    expect(within(line).getByRole("link", { name: "SVA-3" }).getAttribute("href")).toBe("/acme/task/SVA-3");
    expect(screen.getByRole("button", { name: "Archive" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Chat actions" })).toBeTruthy();
  });

  it("gives an agent reading it no rename, archive or trash", () => {
    open({ me: { ...cody, role: "admin" }, chats: [chat(1)] });
    expect(screen.queryByRole("textbox", { name: "Title of the chat" })).toBeNull();
    expect(screen.getByRole("heading", { name: "Chat 1" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Archive" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Chat actions" })).toBeNull();
  });

  it("says when it is archived, and takes it out for its person", () => {
    open({ chats: [chat(1, { archived_at: 5 })] });
    expect(screen.getByText(/This chat is archived/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "Take out of archive" })).toBeTruthy();
  });

  it("sends a task's key to the task's page", async () => {
    load({ tasks: [task(4)] });
    at("/acme/chat/SVA-4", <ChatPage />, "/acme/chat/:key");
    await waitFor(() => expect(screen.getAllByTestId("where")[0]?.textContent).toBe("/acme/task/SVA-4"));
  });
});

describe("a task from a chat", () => {
  it("says the chat at its side, with a link", () => {
    load({ chats: [chat(1)], tasks: [task(2)], handoffs: [handoff("t2")] });
    at("/acme/my-work", <FromTheChat task={task(2)} />);
    expect(screen.getByText("From the chat")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Chat 1" }).getAttribute("href")).toBe("/acme/chat/SVA-1");
  });
});

describe("the composer in a chat", () => {
  it("hands to no one and says it writes to the chat's agent", () => {
    load({ chats: [chat(1)] });
    render(
      <MemoryRouter>
        <WithQuery>
          <TooltipProvider>
            <Composer task={chat(1)} />
          </TooltipProvider>
        </WithQuery>
      </MemoryRouter>,
    );
    expect(screen.getByRole("textbox", { name: "New message" }).getAttribute("placeholder")).toBe("Message @ada…");
    expect(screen.queryByRole("button", { name: "Then hand to…" })).toBeNull();
  });
});

describe("a new chat", () => {
  it("says before sending that no computer serves the project, and Enter starts the chat and opens it", async () => {
    load();
    vi.spyOn(api, "get").mockImplementation(async (path: string) => {
      if (path.includes("/projects/SVA/run-outlook?agent=@ada")) return { outlook: "no_computer" };
      throw new Error(`unexpected ${path}`);
    });
    const sent: { type: string; args: Record<string, unknown> }[] = [];
    vi.spyOn(api, "post").mockImplementation((_path: string, body?: unknown) => {
      const { changes } = body as { changes: { type: string; args: Record<string, unknown> }[] };
      sent.push(...changes);
      return Promise.resolve({ results: changes.map(() => ({ key: "SVA-5" })) });
    });
    at("/acme/chats/new", <NewChatPage />, "/acme/chats/new");
    // The agent with a program, Ada (Cody has none).
    expect(screen.getByRole("button", { name: /With @ada/ })).toBeTruthy();
    expect(await screen.findByText(/no computer/i, { selector: "p" })).toBeTruthy();
    const box = screen.getByRole("textbox");
    await userEvent.type(box, "Plan the arena{Enter}");
    await waitFor(() => expect(sent.map((c) => c.type)).toEqual(["chat.create"]));
    expect(sent[0]?.args).toEqual(expect.objectContaining({ project: "p1", agent: "a1", message: "Plan the arena" }));
    await waitFor(() => expect(screen.getAllByTestId("where")[0]?.textContent).toBe("/acme/chat/SVA-5"));
  });
});

describe("all chats", () => {
  it("lists every chat the reader reaches with its project, agent, person, last message and state; archived ones under the switch", async () => {
    load();
    const view = (n: number, over: object = {}) => ({
      id: `c${n}`,
      key: `SVA-${n}`,
      title: `Chat ${n}`,
      project: "SVA",
      agent: "@ada",
      person: "@mia",
      activity_seq: n,
      ...over,
    });
    const get = vi
      .spyOn(api, "get")
      .mockImplementation(async (path: string) =>
        path.endsWith("/chats?archived=1")
          ? { chats: [view(2, { archived_at: 4 }), view(1)] }
          : { chats: [view(1, { run: "working", last: { author: "@ada", text: "Two tasks made.", seq: 3 } })] },
      );
    at("/acme/chats", <ChatsPage />, "/acme/chats");
    const row = (await screen.findByRole("link", { name: "Chat 1" })).closest("li") as HTMLElement;
    expect(row.textContent).toBe("Chat 1SVA@ada with @mia@ada: Two tasks made.Working");
    expect(screen.queryByRole("link", { name: "Chat 2" })).toBeNull();
    await userEvent.click(screen.getByRole("switch", { name: "Show archived" }));
    expect(await screen.findByRole("link", { name: "Chat 2" })).toBeTruthy();
    expect(get).toHaveBeenCalledWith(expect.stringMatching(/\/chats\?archived=1$/), expect.anything());
  });

  it("says what a chat is for when there is none", async () => {
    load();
    vi.spyOn(api, "get").mockResolvedValue({ chats: [] });
    at("/acme/chats", <ChatsPage />, "/acme/chats");
    expect(await screen.findByText("No chats yet")).toBeTruthy();
    expect(screen.getByText(/Talk with an agent about a project/)).toBeTruthy();
  });
});
