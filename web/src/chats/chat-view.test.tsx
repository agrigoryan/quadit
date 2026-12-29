// @vitest-environment jsdom
// A chat's page as a conversation: the reader's message a bubble, its
// agent's run and reply one turn with a folded line and the task it made
// under it; a working run open with its live words, Stop in the message box;
// a failed run open on why; Enter sending and Shift+Enter a new line; and
// the side panel, closed on a narrow window, opened from the header and
// remembered.

import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { ChatPage } from "@/chats/chat-page";
import { foldWords } from "@/chats/agent-turn";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { clearStore, loadBootstrap } from "@/data/store";
import { fakeTranscripts, page } from "@/test/fake-transcript";
import { WithQuery } from "@/test/query";
import type { Chat, Handoff } from "@/types/chats";
import type { FeedEvent, Member, Message, Task, User, Workspace } from "@/types/core";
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

afterEach(async () => {
  await clearOutbox();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
});

const mia = { user_id: "u1", role: "member", name: "Mia", kind: "person", handle: "mia" } as Member;
const ada = { user_id: "a1", role: "member", name: "Ada", kind: "agent", handle: "ada", program: "claude" } as Member;
const cody = { user_id: "a2", role: "member", name: "Cody", kind: "agent", handle: "cody" } as Member;

const chat = {
  id: "c1",
  thread_id: "th-c1",
  key: "C-1",
  number: 1,
  title: "Plan the arena",
  project_id: "p1",
  agent_id: "a1",
  created_by: "u1",
  activity_seq: 1,
} as Chat;

const message = (id: string, seq: number, over: Partial<Message> = {}): Message =>
  ({
    id,
    thread_id: "th-c1",
    kind: "plain",
    author_id: "u1",
    body: id,
    created_at: seq * 1000,
    created_seq: seq,
    ...over,
  }) as Message;

const run = (over: Partial<Run> = {}): Run => ({
  id: "r1",
  session_id: "s",
  agent_id: "a1",
  thread_id: "th-c1",
  project_id: "p1",
  state: "done",
  reason: "",
  by_agent: false,
  generation: 1,
  attempt: 1,
  changes: 0,
  requested_at: 2000,
  accepted_at: 2000,
  ended_at: 7000,
  cause_seq: 2,
  updated_seq: 5,
  asked_by: "u1",
  ...over,
});

const task = {
  id: "t2",
  thread_id: "th-t2",
  key: "SVA-2",
  number: 2,
  title: "Build the floor",
  project_id: "p1",
  status_id: "s1",
  assignee_id: "a2",
} as Task;
const handoff: Handoff = {
  id: "h1",
  thread_id: "th-c1",
  task_id: "t2",
  run_id: "r1",
  how: "created",
  created_at: 4000,
  updated_seq: 4,
};

interface Seed {
  runs?: Run[];
  messages?: Message[];
  events?: FeedEvent[];
}

/** What was asked of the server. */
function posts() {
  const sent: { type: string; args: Record<string, unknown> }[] = [];
  vi.spyOn(api, "post").mockImplementation((_path: string, body?: unknown) => {
    const { changes } = body as { changes: { type: string; args: Record<string, unknown> }[] };
    sent.push(...changes.map(({ type, args }) => ({ type, args })));
    return Promise.resolve({ results: changes.map(() => ({})) });
  });
  return sent;
}

function open({ runs = [], messages = [], events = [] }: Seed = {}) {
  cleanup();
  clearStore();
  loadBootstrap("acme", {
    seq: 10,
    me: mia,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Samurai vs Aliens", rank: "a" }],
    statuses: [{ id: "s1", project_id: "p1", name: "Todo", category: "unstarted", rank: "a" }],
    members: [mia, ada, cody],
    chats: [chat],
    tasks: [task],
    handoffs: [handoff],
    runs,
    notifications: [],
    decisions: [],
    messages,
  });
  vi.spyOn(api, "get").mockImplementation(async (path: string) => {
    if (path.includes("/events?")) return { events, more: false };
    if (path.includes("/chats/C-1?raw=1")) return { chat, messages, attachments: [], runs };
    if (path.includes("/run-outlook")) return { outlook: "starts", mode: "in_place" };
    if (path.includes("/items")) return page([], { ended: false });
    return {};
  });
  render(
    <MemoryRouter initialEntries={["/acme/chat/C-1"]}>
      <WithQuery>
        <TooltipProvider>
          <Routes>
            <Route path="/acme/chat/:key" element={<ChatPage />} />
          </Routes>
        </TooltipProvider>
      </WithQuery>
    </MemoryRouter>,
  );
}

describe("a chat's conversation", () => {
  it("draws the reader's message as a bubble, and the run and its reply as one turn with the task it made", async () => {
    open({
      runs: [run()],
      messages: [
        message("m1", 1, { body: "Plan the arena, please." }),
        message("m2", 5, { author_id: "a1", run_id: "r1", body: "Two tasks made." }),
      ],
    });
    const log = screen.getByRole("log", { name: "Conversation" });
    const mine = within(log).getByRole("article", { name: "Your message" });
    expect(within(mine).getByText("Plan the arena, please.")).toBeInTheDocument();
    // No name or avatar on the reader's own.
    expect(within(mine).queryByText("Mia")).toBeNull();

    const turns = within(log).getAllByRole("article", { name: "Ada's turn" });
    expect(turns).toHaveLength(1);
    const turn = turns[0] as HTMLElement;
    const fold = within(turn).getByRole("button", { name: /^Worked for 5s/ });
    // Folded once it ended.
    expect(fold).toHaveAttribute("aria-expanded", "false");
    expect(within(turn).getByText("Two tasks made.")).toBeInTheDocument();
    const cards = within(turn).getByRole("list", { name: "Tasks made in this turn" });
    const card = within(cards).getByRole("link", { name: /Build the floor/ });
    expect(card.getAttribute("href")).toBe("/acme/task/SVA-2");
    expect(card).toHaveTextContent("SVA-2");
    expect(card).toHaveTextContent("Todo");
    expect(card).toHaveTextContent("Cody");

    await userEvent.click(fold);
    expect(fold).toHaveAttribute("aria-expanded", "true");
  });

  it("keeps a working run open with its live words, and its message box offers Stop", async () => {
    const server = fakeTranscripts();
    const sent = posts();
    open({ runs: [run({ state: "running", ended_at: undefined })], messages: [message("m1", 1)] });
    const turn = screen.getByRole("article", { name: "Ada's turn" });
    expect(within(turn).getByRole("button", { expanded: true })).toBeInTheDocument();
    await waitFor(() => expect(server.streams).toHaveLength(1));
    act(() =>
      server.streams[0]?.send(
        "items",
        page([{ ordinal: 1, rev: 1, kind: "text", state: "ok", body: "Looking at the floor plan." }], { ended: false }),
      ),
    );
    expect(await within(turn).findByText("Looking at the floor plan.")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Stop @ada's run on C-1" }));
    await waitFor(() => expect(sent).toContainEqual({ type: "run.stop", args: { id: "r1" } }));
    // Asked: the turn says it is stopping, and offers Force stop.
    expect(await within(turn).findByText("Stopping…")).toBeInTheDocument();
  });

  it("stops the run at work and sends in one change with Stop and send", async () => {
    fakeTranscripts();
    const post = vi.fn((_path: string, _body?: unknown) => Promise.resolve({ results: [{}, {}] }));
    open({ runs: [run({ state: "running", ended_at: undefined })], messages: [message("m1", 1)] });
    vi.spyOn(api, "post").mockImplementation(post);
    expect(screen.queryByRole("button", { name: "Stop and send" })).toBeNull();
    await userEvent.type(screen.getByRole("textbox", { name: "New message" }), "In red instead");
    await userEvent.click(screen.getByRole("button", { name: "Stop and send" }));
    await waitFor(() => expect(post).toHaveBeenCalledOnce());
    expect(post.mock.calls[0]?.[1]).toMatchObject({
      changes: [
        { type: "run.stop", args: { id: "r1", keep: true } },
        { type: "message.create", args: { chat: "c1", body: "In red instead" } },
      ],
    });
  });

  it("says a run not taken yet is starting, and leaves out the line that made the chat", async () => {
    const made = (seq: number, type: string, entity: string, data: FeedEvent["data"] = {}): FeedEvent => ({
      seq,
      at: seq * 1000,
      actor_id: "u1",
      change_id: `ch${seq}`,
      type,
      entity_type: type.split(".")[0] as string,
      entity_id: entity,
      scope_type: "chat",
      scope_id: "c1",
      data,
    });
    open({
      runs: [run({ state: "requested", claimed_at: undefined, ended_at: undefined })],
      messages: [message("m1", 1)],
      events: [
        made(1, "chat.created", "c1"),
        made(2, "chat.updated", "c1", { changes: { title: { from: "Chat", to: "Plan the arena" } } }),
      ],
    });
    const turn = screen.getByRole("article", { name: "Ada's turn" });
    expect(within(turn).getByRole("button", { name: /^Starting/ })).toBeInTheDocument();
    const log = screen.getByRole("log", { name: "Conversation" });
    expect(await within(log).findByText(/renamed this/)).toBeInTheDocument();
    expect(within(log).queryByText(/created this/)).toBeNull();
  });

  it("says a run taken is working once rows come, not starting", async () => {
    const server = fakeTranscripts();
    // A run of its own: transcripts read by earlier tests stay held by run id.
    open({ runs: [run({ id: "r-taken", state: "claimed", ended_at: undefined })], messages: [message("m1", 1)] });
    const turn = screen.getByRole("article", { name: "Ada's turn" });
    // Taken, nothing written yet: at work, not Starting (that is a run not taken yet).
    expect(within(turn).getByRole("button", { name: /^Working/ })).toBeInTheDocument();
    await waitFor(() => expect(server.streams).toHaveLength(1));
    act(() => server.streams[0]?.send("items", page([], { ended: false, stage: "preparing", rev: 1 })));
    expect(await within(turn).findByRole("button", { name: /^Preparing/ })).toBeInTheDocument();
    act(() =>
      server.streams[0]?.send(
        "items",
        page([{ ordinal: 1, rev: 2, kind: "text", state: "ok", body: "Looking at the floor plan." }], { ended: false }),
      ),
    );
    expect(await within(turn).findByText("Looking at the floor plan.")).toBeInTheDocument();
    // Rows under it, though its row still says claimed and its stage said preparing: working.
    expect(within(turn).getByRole("button", { name: /^Working/ })).toBeInTheDocument();
    expect(within(turn).queryByRole("button", { name: /^(Starting|Preparing)/ })).toBeNull();
  });

  it("says a failed run in its line, and keeps it open on why", () => {
    open({ runs: [run({ state: "failed", reason: "program_error" })], messages: [message("m1", 1)] });
    const turn = screen.getByRole("article", { name: "Ada's turn" });
    const fold = within(turn).getByRole("button", { name: /^Failed after 5s/ });
    expect(fold).toHaveAttribute("aria-expanded", "true");
  });

  it("shows Held or Waiting without spinning when a requested run is waiting on a hold", () => {
    const req = run({ state: "requested", claimed_at: undefined, ended_at: undefined });
    expect(foldWords(req, 1000, undefined, false, false)).toBe("Starting");
    expect(foldWords(req, 1000, undefined, false, false, { reason: "account_held", until: 9999 })).toBe("Held");
    expect(foldWords(req, 1000, undefined, false, false, { reason: "paused" })).toBe("Waiting");
  });

  it("sends with Enter, makes a new line with Shift+Enter, and says where its agent would start", async () => {
    const sent = posts();
    open();
    const box = screen.getByRole("textbox", { name: "New message" });
    expect(box.getAttribute("placeholder")).toBe("Message @ada…");
    await userEvent.type(box, "First line{Shift>}{Enter}{/Shift}second line");
    expect(box).toHaveValue("First line\nsecond line");
    expect(sent).toHaveLength(0);
    await userEvent.type(box, "{Enter}");
    await waitFor(() =>
      expect(sent).toContainEqual({
        type: "message.create",
        args: expect.objectContaining({ chat: "c1", body: "First line\nsecond line" }),
      }),
    );
    expect(box).toHaveValue("");
    // No run open: Send, not Stop.
    expect(screen.queryByRole("button", { name: /^Stop / })).toBeNull();
    expect(await screen.findByText(/starts when you send this/)).toBeInTheDocument();
  });
});

describe("a chat's header and side panel", () => {
  it("names its key, project and tasks; the side panel starts closed on a narrow window, opens and is remembered", async () => {
    open({ runs: [run()] });
    const header = screen.getByRole("banner");
    expect(within(header).getByText("C-1")).toBeInTheDocument();
    expect(within(header).getByRole("link", { name: /Samurai vs Aliens/ })).toBeInTheDocument();
    expect(within(header).getByRole("button", { name: "1 task" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Tasks from this chat" })).toBeNull();

    await userEvent.click(within(header).getByRole("button", { name: "Show the side panel" }));
    expect(screen.getByRole("region", { name: "Tasks from this chat" })).toBeInTheDocument();
    expect(localStorage.getItem("quadit.chat.side")).toBe("true");

    open({ runs: [run()] });
    expect(screen.getByRole("region", { name: "Tasks from this chat" })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Hide the side panel" }));
    expect(screen.queryByRole("region", { name: "Tasks from this chat" })).toBeNull();
    expect(localStorage.getItem("quadit.chat.side")).toBe("false");
  });
});
