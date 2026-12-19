// @vitest-environment jsdom
// The chat pages, drawn: the sidebar's Chats (the reader's own, newest
// first, at most 8, a dot where its agent works; New chat; All chats); a
// chat's page (its title, its timeline with what its tasks came to, its
// side with the tasks from it and no properties; archive and the trash for
// its person only); a task key at the chat's address and a chat's key at a
// task's going each to its own page; "From the chat" at a task's side; the
// composer in a chat handing to no one; a new chat; all chats.

import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { api, ApiError } from "@/data/api";
import { applyEvents, clearStore, loadBootstrap } from "@/data/store";
import { ChatPage } from "@/chats/chat-page";
import { ChatsPage, ProjectChatsPage } from "@/chats/chats-page";
import { NewChatPage } from "@/chats/new-chat";
import { clearOutbox } from "@/data/mutate";
import userEvent from "@testing-library/user-event";
import { FromTheChat } from "@/chats/chat-tasks";
import { SidebarChats } from "@/chats/sidebar-chats";
import { markChatSeen, useSeenChats } from "@/chats/list-state";
import { forgetStartingChat, startingChat } from "@/chats/starting";
import { TaskView } from "@/detail/task-view";
import { RunStop } from "@/detail/transcript/run-stop";
import { WithQuery } from "@/test/query";
import type { Message, Decision, FeedEvent, Member, Notification, Task, User, Workspace } from "@/types/core";
import type { Chat, Handoff } from "@/types/chats";
import type { Run } from "@/types/runs";
import type { Source } from "@/types/sources";
import { TooltipProvider } from "@/ui/tooltip";

beforeAll(() => {
  Element.prototype.scrollIntoView = vi.fn();
  // The pickers' lists measure themselves.
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

const mia = { user_id: "u1", role: "member", name: "Mia", kind: "person", handle: "mia" } as Member;
const ada = { user_id: "a1", role: "member", name: "Ada", kind: "agent", handle: "ada", program: "claude" } as Member;
const cody = { user_id: "a2", role: "member", name: "Cody", kind: "agent", handle: "cody" } as Member;

const chat = (n: number, over: Partial<Chat> = {}): Chat =>
  ({
    id: `c${n}`,
    thread_id: `th-c${n}`,
    key: `C-${n}`,
    number: n,
    title: `Chat ${n}`,
    project_id: "p1",
    agent_id: "a1",
    created_by: "u1",
    activity_seq: n,
    ...over,
  }) as Chat;

const task = (n: number, over: Partial<Task> = {}): Task =>
  ({
    id: `t${n}`,
    thread_id: `th-t${n}`,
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
  thread_id: "th-c1",
  task_id: taskId,
  how: "created",
  created_at: 1,
  updated_seq: 1,
});

interface Seed {
  me?: Member;
  chats?: Chat[];
  tasks?: Task[];
  handoffs?: Handoff[];
  runs?: Run[];
  notifications?: Notification[];
  decisions?: Decision[];
  comments?: Partial<Message>[];
  sources?: Source[];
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
    messages: seed.comments ?? [],
    project_sources: seed.sources ?? [],
  });
}

/** The project's source, a row of the copy. */
const sourceRow = (over: Partial<Source> = {}): Source => ({
  id: "s1",
  project_id: "p1",
  path: "/srv/game",
  mode: "worktree",
  merge: "auto",
  push: "after_merge",
  rev: 1,
  state: "ready",
  checking: false,
  ...over,
});

/** Where the page went. */
function Where() {
  const location = useLocation();
  return <output data-testid="where">{location.pathname + location.hash}</output>;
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
  scope_type: "chat",
  scope_id: "c1",
  data: { row: handoff(taskId), outcome: o },
});

/** The changes sent, as the server is asked for them. */
function posts() {
  const sent: { type: string; args: Record<string, unknown> }[] = [];
  vi.spyOn(api, "post").mockImplementation((_path: string, body?: unknown) => {
    const { changes } = body as { changes: { type: string; args: Record<string, unknown> }[] };
    sent.push(...changes.map(({ type, args }) => ({ type, args })));
    return Promise.resolve({ results: changes.map(() => ({})) });
  });
  return sent;
}

beforeEach(() => load());
afterEach(async () => {
  await clearOutbox();
  vi.restoreAllMocks();
  localStorage.clear();
  useSeenChats.setState({ seen: {} });
});

/** A sidebar row's title: its text without the avatar's letter or its mark. */
const titleOf = (row: Element) => row.querySelector("span.truncate")?.textContent ?? row.textContent ?? "";

/** The sidebar's chat rows by group heading, then New chat and All chats, as read. */
function sidebar() {
  const nav = document.querySelector("section") as HTMLElement;
  return Array.from(nav.querySelectorAll("h3, a, span.group")).map((el) =>
    el.tagName === "H3" ? `# ${el.textContent}` : titleOf(el),
  );
}

describe("the sidebar's Chats", () => {
  it("lists the reader's own chats, those at work first, then by activity, at most 8, with New chat and All chats", () => {
    const mine = Array.from({ length: 10 }, (_, i) => chat(i + 1));
    load({
      chats: [...mine, chat(20, { created_by: "u9" })],
      runs: [{ id: "r1", thread_id: "th-c9", agent_id: "a1", state: "running", requested_at: 1 } as Run],
    });
    at("/acme/my-work", <SidebarChats slug="acme" collapsed={false} />);
    expect(sidebar()).toEqual([
      "# Working",
      "Chat 9",
      "# Recent",
      "Chat 10",
      "Chat 8",
      "Chat 7",
      "Chat 6",
      "Chat 5",
      "Chat 4",
      "Chat 3",
      "New chat",
      "All chats",
    ]);
    expect(screen.getByRole("link", { name: "Chat 9, Working" })).toHaveTextContent("Working");
    expect(screen.getByRole("link", { name: "New chat" }).getAttribute("href")).toBe("/acme/chats/new");
    expect(screen.getByRole("link", { name: "All chats" }).getAttribute("href")).toBe("/acme/chats");
  });

  it("marks each chat once: needs you (a question only), working, failed, unread, by that order", () => {
    markChatSeen("c5", 2);
    markChatSeen("c6", 6);
    load({
      chats: [chat(1), chat(2), chat(3), chat(4), chat(5), chat(6)],
      decisions: [{ id: "d1", thread_id: "th-c1", kind: "approval", state: "open", asked_id: "u1" } as Decision],
      notifications: [
        { id: "n2", user_id: "u1", seq: 5, thread_id: "th-c2", entity_type: "message", created_at: 5 } as Notification,
        { id: "n3", user_id: "u1", seq: 5, thread_id: "th-c3", read_at: 6, created_at: 5 } as Notification,
      ],
      runs: [
        { id: "r1", thread_id: "th-c1", agent_id: "a1", state: "running", requested_at: 1 } as Run,
        { id: "r3", thread_id: "th-c3", agent_id: "a1", state: "running", requested_at: 1 } as Run,
        { id: "r4", thread_id: "th-c4", agent_id: "a1", state: "failed", requested_at: 2 } as Run,
        { id: "r4a", thread_id: "th-c4", agent_id: "a1", state: "done", requested_at: 1 } as Run,
      ],
    });
    at("/acme/my-work", <SidebarChats slug="acme" collapsed={false} />);
    expect(sidebar().slice(0, 9)).toEqual([
      "# Needs you",
      "Chat 1",
      "# Working",
      "Chat 3",
      "# Recent",
      "Chat 6",
      "Chat 5",
      "Chat 4",
      "Chat 2",
    ]);
    const row = (name: string) => screen.getByRole("link", { name });
    expect(row("Chat 1, Needs you")).toHaveTextContent(/Needs you$/);
    // An unread reply in the inbox: unread, the title in medium weight, nothing louder.
    expect(row("Chat 2, New since you looked").querySelector(".font-medium")).toBeTruthy();
    expect(row("Chat 2, New since you looked")).not.toHaveTextContent(/Needs you/);
    expect(row("Chat 3, Working")).toHaveTextContent(/Working$/);
    expect(row("Chat 4, Failed")).toHaveTextContent(/Failed$/);
    // Moved since it was last open here: its title in medium weight, said in words to those who cannot see it.
    expect(row("Chat 5, New since you looked").querySelector(".font-medium")).toBeTruthy();
    expect(row("Chat 6").textContent).toBe("AChat 6");
  });

  it("offers an agent no New chat", () => {
    load({ me: cody, chats: [chat(1, { created_by: "a2" })] });
    at("/acme/my-work", <SidebarChats slug="acme" collapsed={false} />);
    expect(screen.queryByRole("link", { name: "New chat" })).toBeNull();
    expect(screen.getByRole("link", { name: "All chats" })).toBeTruthy();
  });

  it("moves a chat up when a message arrives in it, not while the pointer is over the list", () => {
    load({ chats: [chat(1), chat(2)] });
    at("/acme/my-work", <SidebarChats slug="acme" collapsed={false} />);
    const order = () => sidebar().slice(0, 2);
    expect(order()).toEqual(["Chat 2", "Chat 1"]);
    const list = document.querySelector("section > div > div") as HTMLElement;
    fireEvent.pointerEnter(list);
    act(() =>
      applyEvents(
        [
          {
            seq: 11,
            at: 11_000,
            actor_id: "a1",
            change_id: "ch11",
            type: "message.created",
            entity_type: "message",
            entity_id: "m9",
            scope_type: "chat",
            scope_id: "c1",
            data: { row: { id: "m9", thread_id: "th-c1", author_id: "a1", created_seq: 11 } },
          },
        ],
        true,
      ),
    );
    expect(order()).toEqual(["Chat 2", "Chat 1"]);
    fireEvent.pointerLeave(list);
    expect(order()).toEqual(["Chat 1", "Chat 2"]);
  });

  it("lists a chat being started as starting, until its row comes", () => {
    load({ chats: [chat(1)] });
    act(() => startingChat({ id: "c7", projectId: "p1", agentId: "a1", message: "Plan the arena\nand more", at: 1 }));
    at("/acme/my-work", <SidebarChats slug="acme" collapsed={false} />);
    expect(sidebar().slice(0, 4)).toEqual(["# Working", "Plan the arena", "# Recent", "Chat 1"]);
    expect(screen.getByText("Starting")).toBeTruthy();
    act(() => forgetStartingChat("c7"));
  });
});

describe("a chat's page", () => {
  function open(seed: Seed, events: FeedEvent[] = []) {
    load(seed);
    vi.spyOn(api, "get").mockImplementation(async (path: string) => {
      if (path.includes("/events?")) return { events, more: false };
      if (path.includes("/chats/C-1?raw=1")) return { chat: chat(1), messages: [], attachments: [], runs: [] };
      throw new Error(`unexpected ${path}`);
    });
    // Its side panel open, as its person left it.
    localStorage.setItem("quadit.chat.side", "true");
    at("/acme/chat/C-1", <ChatPage />, "/acme/chat/:key");
  }

  it("shows its title, its tasks with their state, what they came to, and no properties", async () => {
    open(
      {
        chats: [chat(1)],
        tasks: [task(2), task(3)],
        handoffs: [handoff("t2"), handoff("t3"), handoff("t9")],
        runs: [{ id: "r2", thread_id: "th-t2", state: "running", requested_at: 1 } as Run],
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

  it("sends a task's key to the task's page, at the same place", async () => {
    load({ tasks: [task(4)] });
    at("/acme/chat/SVA-4#comment-m1", <ChatPage />, "/acme/chat/:key");
    await waitFor(() => expect(screen.getAllByTestId("where")[0]?.textContent).toBe("/acme/task/SVA-4#comment-m1"));
  });

  it("lets its person answer an approval and a question with options asked of them", async () => {
    const sent = posts();
    const approval = {
      id: "d1",
      thread_id: "th-c1",
      kind: "approval",
      question: "Make the two tasks?",
      state: "open",
      asked_id: "u1",
      created_by: "a1",
      rank: "a",
      created_at: 5,
      updated_seq: 5,
    } as Decision;
    const options = {
      ...approval,
      id: "d2",
      kind: "choice",
      question: "Round or square?",
      rank: "b",
      options: [
        { id: "o1", decision_id: "d2", label: "Round", rank: "a" },
        { id: "o2", decision_id: "d2", label: "Square", rank: "b" },
      ],
    } as Decision;
    open({ chats: [chat(1)], decisions: [approval, options] });
    await userEvent.click(await screen.findByRole("button", { name: "Approve" }));
    await waitFor(() =>
      expect(sent).toContainEqual({ type: "decision.pick", args: expect.objectContaining({ id: "d1" }) }),
    );
    const square = await screen.findByLabelText("Square");
    await userEvent.click(within(square).getByRole("button", { name: "This one" }));
    await waitFor(() =>
      expect(sent).toContainEqual({
        type: "decision.pick",
        args: expect.objectContaining({ id: "d2", option: "o2" }),
      }),
    );
  });

  it("says how its project's folder merges and pushes the tasks' branches, as the source says now", async () => {
    const draw = (source: Source) => {
      load({ chats: [chat(1)], sources: [source] });
      vi.spyOn(api, "get").mockImplementation(async (path: string) => {
        if (path.includes("/events?")) return { events: [], more: false };
        if (path.includes("/chats/C-1?raw=1")) return { chat: chat(1), messages: [], attachments: [], runs: [] };
        throw new Error(`unexpected ${path}`);
      });
      localStorage.setItem("quadit.chat.side", "true");
      at("/acme/chat/C-1", <ChatPage />, "/acme/chat/:key");
    };
    draw(sourceRow({ merge: "ask" }));
    expect(
      await screen.findByText(
        "Its project's folder: merges after a person approves, then pushes to origin if only the tasks' work would go",
      ),
    ).toBeTruthy();
    cleanup();
    vi.restoreAllMocks();
    draw(sourceRow({ mode: "in_place", merge: null, push: null }));
    await new Promise((r) => setTimeout(r, 20));
    expect(screen.queryByText(/Its project's folder/)).toBeNull();
  });

  it("renames it with Enter, and Escape leaves the title as it was", async () => {
    const sent = posts();
    open({ chats: [chat(1)] });
    const title = screen.getByRole("textbox", { name: "Title of the chat" });
    expect(title.getAttribute("title")).toBe("Chat 1");
    await userEvent.clear(title);
    await userEvent.type(title, "Not this{Escape}");
    expect(title).toHaveValue("Chat 1");
    await userEvent.clear(title);
    await userEvent.type(title, "The arena{Enter}");
    await waitFor(() => expect(sent).toContainEqual({ type: "chat.update", args: { id: "c1", title: "The arena" } }));
    expect(sent.filter((c) => c.type === "chat.update")).toHaveLength(1);
  });

  it("archives it with the button, and moves it to the trash and back", async () => {
    const sent = posts();
    open({ chats: [chat(1)] });
    await userEvent.click(screen.getByRole("button", { name: "Archive" }));
    await waitFor(() => expect(sent).toContainEqual({ type: "chat.update", args: { id: "c1", archived: true } }));
    await userEvent.click(screen.getByRole("button", { name: "Take out of archive" }));
    await userEvent.click(screen.getByRole("button", { name: "Chat actions" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: "Move to trash" }));
    await waitFor(() => expect(sent).toContainEqual({ type: "chat.delete", args: { id: "c1" } }));
    expect(await screen.findByText("This chat is in the trash.")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Restore" }));
    await waitFor(() => expect(sent).toContainEqual({ type: "chat.restore", args: { id: "c1" } }));
  });

  it("shows the trash and the way back as the feed tells them", async () => {
    open({ chats: [chat(1)] });
    const change = (seq: number, type: string, to: number | null) =>
      ({
        seq,
        at: seq * 1000,
        actor_id: "u1",
        change_id: `ch${seq}`,
        type,
        entity_type: "chat",
        entity_id: "c1",
        scope_type: "chat",
        scope_id: "c1",
        data: { changes: { deleted_at: { from: to ? null : 5, to } } },
      }) as FeedEvent;
    act(() => applyEvents([change(11, "chat.deleted", 11_000)], true));
    expect(await screen.findByText("This chat is in the trash.")).toBeTruthy();
    act(() => applyEvents([change(12, "chat.restored", null)], true));
    await waitFor(() => expect(screen.queryByText("This chat is in the trash.")).toBeNull());
  });

  it("drops what a task came to once the reader no longer reaches the task", async () => {
    open({ chats: [chat(1)], tasks: [task(3)], handoffs: [handoff("t3")] }, [
      outcome(8, "t3", { task: "SVA-3", title: "Task 3", outcome: "done", by: "u1" }),
    ]);
    expect(await screen.findByText(/was closed by Mia/)).toBeTruthy();
    act(() =>
      applyEvents(
        [
          {
            seq: 11,
            at: 11_000,
            actor_id: "u1",
            change_id: "ch11",
            type: "task.moved_out",
            entity_type: "task",
            entity_id: "t3",
            project_id: "p1",
            scope_type: "task",
            scope_id: "t3",
            data: { id: "t3", gone: true, key: "SVA-3" },
          },
        ],
        true,
      ),
    );
    await waitFor(() => expect(screen.queryByText(/was closed by Mia/)).toBeNull());
  });
});

describe("a chat's key at a task's address", () => {
  it("goes to the chat's page, at the same place", async () => {
    load({ chats: [chat(1)] });
    render(
      <MemoryRouter initialEntries={["/acme/task/C-1#decision-d1"]}>
        <WithQuery>
          <TooltipProvider>
            <Routes>
              <Route path="/acme/task/:key" element={<TaskView taskKey="C-1" layout="page" onClose={() => {}} />} />
              <Route path="*" element={<Where />} />
            </Routes>
          </TooltipProvider>
        </WithQuery>
      </MemoryRouter>,
    );
    await waitFor(() => expect(screen.getByTestId("where").textContent).toBe("/acme/chat/C-1#decision-d1"));
  });
});

describe("a run in a chat", () => {
  it("can be stopped by the chat's person", async () => {
    const sent = posts();
    const run = { id: "r1", thread_id: "th-c1", agent_id: "a1", state: "running", requested_at: 1 } as Run;
    load({ chats: [chat(1)], runs: [run] });
    render(<RunStop run={run} />);
    await userEvent.click(screen.getByRole("button", { name: /Stop @ada/ }));
    await waitFor(() => expect(sent).toContainEqual({ type: "run.stop", args: { id: "r1" } }));
  });
});

describe("a task from a chat", () => {
  it("says the chat at its side, with a link", () => {
    load({ chats: [chat(1)], tasks: [task(2)], handoffs: [handoff("t2")] });
    at("/acme/my-work", <FromTheChat task={task(2)} />);
    expect(screen.getByText("From the chat")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Chat 1" }).getAttribute("href")).toBe("/acme/chat/C-1");
  });

  it("links back to a projectless chat that handed off the task", () => {
    load({ chats: [chat(1, { project_id: "" })], tasks: [task(2)], handoffs: [handoff("t2")] });
    at("/acme/my-work", <FromTheChat task={task(2)} />);
    expect(screen.getByText("From the chat")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Chat 1" }).getAttribute("href")).toBe("/acme/chat/C-1");
  });
});

describe("a new chat", () => {
  it("says before sending that agents are paused, and Enter starts the chat and opens it", async () => {
    load();
    vi.spyOn(api, "get").mockImplementation(async (path: string) => {
      if (path.includes("/projects/SVA/run-outlook?agent=@ada")) return { outlook: "paused" };
      throw new Error(`unexpected ${path}`);
    });
    const sent: { type: string; args: Record<string, unknown> }[] = [];
    vi.spyOn(api, "post").mockImplementation((_path: string, body?: unknown) => {
      const { changes } = body as { changes: { type: string; args: Record<string, unknown> }[] };
      sent.push(...changes);
      return Promise.resolve({ results: changes.map(() => ({ key: "C-5" })) });
    });
    at("/acme/chats/new", <NewChatPage />, "/acme/chats/new");
    // The pickers say what they pick and what is picked: the agent with a program, Ada (Cody has none).
    expect(screen.getByRole("button", { name: "Samurai vs Aliens" })).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Agent: @ada" }));
    expect(await screen.findByRole("option", { name: /Ada/ })).toBeTruthy();
    expect(screen.queryByRole("option", { name: /Cody/ })).toBeNull();
    await userEvent.keyboard("{Escape}");
    expect(await screen.findByText(/Agents are paused/, { selector: "p" })).toBeTruthy();
    const box = screen.getByRole("textbox");
    await userEvent.type(box, "Plan the arena{Enter}");
    await waitFor(() => expect(sent.map((c) => c.type)).toEqual(["chat.create"]));
    expect(sent[0]?.args).toEqual(expect.objectContaining({ project: "p1", agent: "a1", message: "Plan the arena" }));
    await waitFor(() => expect(screen.getAllByTestId("where")[0]?.textContent).toBe("/acme/chat/C-5"));
  });

  it("starts a chat without a project: drops the project from the heading, asks /chats/run-outlook, and sends no project", async () => {
    load();
    const get = vi.spyOn(api, "get").mockImplementation(async (path: string) => {
      if (path.includes("/projects/SVA/run-outlook")) return { outlook: "starts", mode: "worktree" };
      if (path.includes("/chats/run-outlook?agent=@ada")) return { outlook: "starts" };
      throw new Error(`unexpected ${path}`);
    });
    const sent: { type: string; args: Record<string, unknown> }[] = [];
    vi.spyOn(api, "post").mockImplementation((_path: string, body?: unknown) => {
      const { changes } = body as { changes: { type: string; args: Record<string, unknown> }[] };
      sent.push(...changes);
      return Promise.resolve({ results: changes.map(() => ({ key: "C-9" })) });
    });
    at("/acme/chats/new", <NewChatPage />, "/acme/chats/new");
    await userEvent.click(screen.getByRole("button", { name: "Samurai vs Aliens" }));
    await userEvent.click(await screen.findByRole("option", { name: "No project" }));
    expect(screen.getByRole("heading", { level: 2, name: "What should we work on?" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Project: No project" })).toBeTruthy();
    expect(
      await screen.findByText(
        "Runs in this chat's own folder, with the projects you and this agent can work in open to it.",
      ),
    ).toBeTruthy();
    expect(get).toHaveBeenCalledWith(expect.stringMatching(/\/chats\/run-outlook\?agent=@ada$/), expect.anything());
    await userEvent.type(screen.getByRole("textbox"), "Check across projects{Enter}");
    await waitFor(() => expect(sent.map((c) => c.type)).toEqual(["chat.create"]));
    expect(sent[0]?.args).toEqual(expect.objectContaining({ agent: "a1", message: "Check across projects" }));
    expect(sent[0]?.args.project).toBeUndefined();
    await waitFor(() => expect(screen.getAllByTestId("where")[0]?.textContent).toBe("/acme/chat/C-9"));
  });
});

describe("a new chat as the empty chat", () => {
  it("asks in which project, picked in the sentence, as the address says", () => {
    load();
    vi.spyOn(api, "get").mockResolvedValue({ outlook: "starts" });
    at("/acme/chats/new?project=sva", <NewChatPage />, "/acme/chats/new");
    expect(
      screen.getByRole("heading", { level: 2, name: "What should we work on in Samurai vs Aliens?" }),
    ).toBeTruthy();
    expect(screen.getByRole("button", { name: "Samurai vs Aliens" })).toHaveAttribute("aria-haspopup");
  });

  it("says where it will run, under the box", async () => {
    load();
    vi.spyOn(api, "get").mockResolvedValue({ outlook: "starts", mode: "worktree" });
    at("/acme/chats/new", <NewChatPage />, "/acme/chats/new");
    expect(
      await screen.findByText("Runs in the project's main checkout; the tasks it makes get worktrees of their own."),
    ).toBeTruthy();
  });

  it("says how the tasks it makes are merged and pushed, as the project's source says", async () => {
    load({ sources: [sourceRow({ merge: "ask", push: "never" })] });
    vi.spyOn(api, "get").mockResolvedValue({ outlook: "starts", mode: "worktree" });
    at("/acme/chats/new", <NewChatPage />, "/acme/chats/new");
    expect(
      await screen.findByText(
        "Runs in the project's main checkout; the tasks it makes get worktrees of their own. Their branches: merges after a person approves; you push.",
      ),
    ).toBeTruthy();
  });

  it("keeps what is written per project in this browser, the agent with it, until it starts", async () => {
    load();
    vi.spyOn(api, "get").mockResolvedValue({ outlook: "starts" });
    at("/acme/chats/new", <NewChatPage />, "/acme/chats/new");
    await userEvent.type(screen.getByRole("textbox"), "Plan the arena");
    cleanup();
    at("/acme/chats/new", <NewChatPage />, "/acme/chats/new");
    expect(screen.getByRole("textbox")).toHaveValue("Plan the arena");
    expect(JSON.parse(localStorage.getItem("quadit.chat.new") ?? "{}")).toEqual({
      p1: { text: "Plan the arena", agentId: "a1" },
    });
  });

  it("shows the message at once, and a refusal puts it back in the box with the server's words", async () => {
    load();
    vi.spyOn(api, "get").mockResolvedValue({ outlook: "starts" });
    let refuse = (_err: Error) => {};
    vi.spyOn(api, "post").mockImplementation(
      () =>
        new Promise((_resolve, reject) => {
          refuse = reject;
        }),
    );
    at("/acme/chats/new", <NewChatPage />, "/acme/chats/new");
    await userEvent.type(screen.getByRole("textbox"), "Plan the arena{Enter}");
    // Sent: the reader's message and the agent starting, under the chat's title to come.
    const log = await screen.findByRole("log", { name: "Conversation" });
    expect(within(log).getByRole("article", { name: "Your message" })).toHaveTextContent("Plan the arena");
    expect(within(log).getByText("Starting")).toBeTruthy();
    expect(screen.getByRole("heading", { name: "Plan the arena" })).toBeTruthy();
    await act(async () => refuse(new ApiError(422, { code: "invalid", message: "the agent is suspended" })));
    expect(await screen.findByRole("alert")).toHaveTextContent("The chat was not started: the agent is suspended");
    expect(screen.getByRole("textbox")).toHaveValue("Plan the arena");
  });
});

describe("a new chat, being written", () => {
  function write() {
    load();
    vi.spyOn(api, "get").mockResolvedValue({ outlook: "ok" });
    const sent = posts();
    at("/acme/chats/new", <NewChatPage />, "/acme/chats/new");
    return sent;
  }

  it("sends nothing on the Enter that ends an input method's word", async () => {
    const sent = write();
    const box = screen.getByRole("textbox");
    await userEvent.type(box, "Plan");
    fireEvent.keyDown(box, { key: "Enter", isComposing: true });
    fireEvent.keyDown(box, { key: "Enter", metaKey: true, isComposing: true });
    await new Promise((r) => setTimeout(r, 20));
    expect(sent).toEqual([]);
  });

  it("does not send to another agent when the one it was for can no longer be given work", async () => {
    const sent = write();
    const box = screen.getByRole("textbox");
    await userEvent.type(box, "Plan the arena");
    // Ada loses her program while the message is written.
    act(() =>
      applyEvents(
        [
          {
            seq: 11,
            at: 11_000,
            actor_id: "u1",
            change_id: "ch11",
            type: "member.updated",
            entity_type: "member",
            entity_id: "a1",
            scope_type: "",
            scope_id: "",
            data: { row: { ...ada, program: "" } },
          },
        ],
        true,
      ),
    );
    expect(await screen.findByRole("alert")).toHaveTextContent("@ada can no longer be given work in this project");
    await userEvent.type(box, "{Enter}");
    await new Promise((r) => setTimeout(r, 20));
    expect(sent).toEqual([]);
  });

  it("is not offered to an agent", () => {
    load({ me: cody });
    at("/acme/chats/new", <NewChatPage />, "/acme/chats/new");
    expect(screen.getByText(/an agent cannot start one/)).toBeTruthy();
    expect(screen.queryByRole("textbox")).toBeNull();
  });
});

describe("all chats", () => {
  it("lists every chat the reader reaches with its last message, project, agent and mark; archived ones under the switch", async () => {
    load();
    const view = (n: number, over: object = {}) => ({
      id: `c${n}`,
      thread_id: `th-c${n}`,
      number: n,
      key: `C-${n}`,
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
        path.endsWith("/chats?limit=50&archived=1")
          ? { chats: [view(2, { archived_at: 4 }), view(1)] }
          : { chats: [view(1, { run: "working", last: { author: "@ada", text: "Two tasks made.", seq: 3 } })] },
      );
    at("/acme/chats", <ChatsPage />, "/acme/chats");
    const row = (await screen.findByRole("link", { name: "Chat 1" })).closest("li") as HTMLElement;
    expect(row.textContent).toBe("AChat 1@ada: Two tasks made.SVA · @adaWorking");
    expect(screen.queryByRole("link", { name: "Chat 2" })).toBeNull();
    await userEvent.click(screen.getByRole("switch", { name: "Show archived" }));
    expect(await screen.findByRole("link", { name: "Chat 2" })).toBeTruthy();
    expect(get).toHaveBeenCalledWith(expect.stringMatching(/\/chats\?limit=50&archived=1$/), expect.anything());
  });

  it("says a chat waits on the reader, and loads fifty more at a time", async () => {
    load({
      decisions: [
        { id: "d1", thread_id: "th-c3", kind: "approval", question: "Go?", state: "open", asked_id: "u1" } as Decision,
      ],
    });
    const view = (n: number) => ({
      id: `c${n}`,
      thread_id: `th-c${n}`,
      number: n,
      key: `C-${n}`,
      title: `Chat ${n}`,
      project: "SVA",
      agent: "@ada",
      person: "@mia",
    });
    const get = vi.spyOn(api, "get").mockImplementation(async (path: string) => {
      const limit = Number(/limit=(\d+)/.exec(path)?.[1]);
      return { chats: Array.from({ length: Math.min(limit, 70) }, (_, i) => view(i + 1)) };
    });
    at("/acme/chats", <ChatsPage />, "/acme/chats");
    const row = (await screen.findByRole("link", { name: "Chat 3" })).closest("li") as HTMLElement;
    expect(row).toHaveTextContent("Needs you");
    expect(screen.getAllByRole("listitem")).toHaveLength(50);
    await userEvent.click(screen.getByRole("button", { name: "Load more" }));
    await waitFor(() => expect(screen.getAllByRole("listitem")).toHaveLength(70));
    expect(get).toHaveBeenCalledWith(expect.stringMatching(/\/chats\?limit=100$/), expect.anything());
    // All there: no more to load.
    expect(screen.queryByRole("button", { name: "Load more" })).toBeNull();
  });

  it("filters by project and agent and searches by title, over the newest 500", async () => {
    load();
    const view = (n: number, over: object = {}) => ({
      id: `c${n}`,
      thread_id: `th-c${n}`,
      number: n,
      key: `C-${n}`,
      title: `Chat ${n}`,
      project: "SVA",
      agent: "@ada",
      person: "@mia",
      ...over,
    });
    const get = vi.spyOn(api, "get").mockResolvedValue({
      chats: [view(1, { title: "Plan the arena" }), view(2, { agent: "@cody" }), view(3, { project: "OPS" })],
    });
    at("/acme/chats", <ChatsPage />, "/acme/chats");
    await screen.findByRole("link", { name: "Plan the arena" });
    expect(screen.getAllByRole("listitem")).toHaveLength(3);
    await userEvent.click(screen.getByRole("button", { name: "Show the chats of a project" }));
    await userEvent.click(await screen.findByRole("option", { name: /Samurai vs Aliens/ }));
    await waitFor(() => expect(screen.getAllByRole("listitem")).toHaveLength(2));
    expect(get).toHaveBeenLastCalledWith(expect.stringMatching(/\/chats\?limit=500$/), expect.anything());
    await userEvent.click(screen.getByRole("button", { name: "Show the chats with an agent" }));
    await userEvent.click(await screen.findByRole("option", { name: /Ada/ }));
    await waitFor(() => expect(screen.getAllByRole("listitem")).toHaveLength(1));
    await userEvent.type(screen.getByRole("searchbox", { name: "Search by title" }), "nothing");
    expect(await screen.findByText("No chat matches")).toBeTruthy();
  });

  it("renames, archives and trashes a chat from its row, for its person", async () => {
    load({ chats: [chat(1)] });
    const sent = posts();
    vi.spyOn(api, "get").mockResolvedValue({
      chats: [{ id: "c1", thread_id: "th-c1", number: 1, key: "C-1", title: "Chat 1", project: "SVA", agent: "@ada" }],
    });
    at("/acme/chats", <ChatsPage />, "/acme/chats");
    await userEvent.click(await screen.findByRole("button", { name: "Actions on Chat 1" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: "Rename" }));
    const field = await screen.findByRole("textbox", { name: "Title of the chat" });
    await userEvent.clear(field);
    await userEvent.type(field, "Arena{Enter}");
    await userEvent.click(await screen.findByRole("button", { name: "Actions on Arena" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: "Archive" }));
    await userEvent.click(await screen.findByRole("button", { name: "Actions on Arena" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: /trash|Delete/i }));
    await waitFor(() => expect(sent.map((c) => c.type)).toEqual(["chat.update", "chat.update", "chat.delete"]));
    expect(sent[0]?.args).toEqual({ id: "c1", title: "Arena" });
    expect(sent[1]?.args).toEqual({ id: "c1", archived: true });
  });

  it("lists one project's chats with the project fixed, and its New chat picks the project", async () => {
    load();
    const view = (n: number, over: object = {}) => ({
      id: `c${n}`,
      thread_id: `th-c${n}`,
      number: n,
      key: `C-${n}`,
      title: `Chat ${n}`,
      project: "SVA",
      agent: "@ada",
      ...over,
    });
    const get = vi.spyOn(api, "get").mockResolvedValue({ chats: [view(1), view(2, { project: "OPS" })] });
    at("/acme/p/SVA/chats", <ProjectChatsPage />, "/acme/p/:key/chats");
    expect(await screen.findByRole("link", { name: "Chat 1" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "Chat 2" })).toBeNull();
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Samurai vs Aliens chats");
    // The project is the page's: no project filter; the agent filter, the search and the archive stay.
    expect(screen.queryByRole("button", { name: "Show the chats of a project" })).toBeNull();
    expect(screen.getByRole("button", { name: "Show the chats with an agent" })).toBeTruthy();
    expect(screen.getByRole("searchbox", { name: "Search by title" })).toBeTruthy();
    expect(screen.getByRole("switch", { name: "Show archived" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "New chat" }).getAttribute("href")).toBe("/acme/chats/new?project=SVA");
    // Read as All chats reads, the newest 500, narrowed here.
    expect(get).toHaveBeenCalledWith(expect.stringMatching(/\/chats\?limit=500$/), expect.anything());
  });

  it("is the new chat's box for the project while it has no chat", async () => {
    load();
    vi.spyOn(api, "get").mockImplementation(async (path: string) =>
      path.includes("/run-outlook") ? { outlook: "starts" } : { chats: [] },
    );
    at("/acme/p/SVA/chats", <ProjectChatsPage />, "/acme/p/:key/chats");
    const question = await screen.findByRole("heading", { level: 2 });
    expect(question).toHaveAccessibleName("What should we work on in Samurai vs Aliens?");
    // Named, not picked: this page is the project's.
    expect(within(question).queryByRole("button")).toBeNull();
    expect(screen.getByRole("textbox", { name: "Message to @ada" })).toBeTruthy();
    expect(screen.queryByText("No chats yet")).toBeNull();
  });

  it("filters by No project and renders projectless and standing chats without a stray dot", async () => {
    load();
    const view = (n: number, over: object = {}) => ({
      id: `c${n}`,
      thread_id: `th-c${n}`,
      number: n,
      key: `C-${n}`,
      title: `Chat ${n}`,
      project: "SVA",
      agent: "@ada",
      person: "@mia",
      ...over,
    });
    vi.spyOn(api, "get").mockResolvedValue({
      chats: [
        view(1, { title: "Project chat", project: "SVA" }),
        view(2, { title: "Quick note", project: "" }),
        view(3, { title: "Standing with Ada", project: "", standing: true }),
      ],
    });
    at("/acme/chats", <ChatsPage />, "/acme/chats");
    const quick = (await screen.findByRole("link", { name: "Quick note" })).closest("li") as HTMLElement;
    expect(quick.textContent).toContain("No project · @ada");
    const standing = screen.getByRole("link", { name: "Standing with Ada" }).closest("li") as HTMLElement;
    expect(standing.textContent).toContain("Standing chat");
    expect(standing.textContent).toContain("No project · @ada");
    await userEvent.click(screen.getByRole("button", { name: "Show the chats of a project" }));
    await userEvent.click(await screen.findByRole("option", { name: "No project" }));
    await waitFor(() => expect(screen.getAllByRole("listitem")).toHaveLength(2));
    expect(screen.queryByRole("link", { name: "Project chat" })).toBeNull();
    expect(screen.getByRole("link", { name: "Quick note" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "Standing with Ada" })).toBeTruthy();
  });

  it("says what a chat is for when there is none", async () => {
    load();
    vi.spyOn(api, "get").mockResolvedValue({ chats: [] });
    at("/acme/chats", <ChatsPage />, "/acme/chats");
    expect(await screen.findByText("No chats yet")).toBeTruthy();
    expect(screen.getByText(/Talk with an agent about a project/)).toBeTruthy();
  });
});
