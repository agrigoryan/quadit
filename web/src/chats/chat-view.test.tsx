// @vitest-environment jsdom
// A chat's page as a conversation: the reader's message a bubble, its
// agent's run and reply one turn with a folded line and the task it made
// under it; a working run open with its live words, Stop in the message box;
// a failed run open on why; Enter sending and Shift+Enter a new line; who
// answers, picked before the first message and changed later; the context
// reset, with its line; and the side panel, closed on a narrow window,
// opened from the top bar and remembered.

import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { ChatPage, ProjectChatPage, WorkspaceChatPage } from "@/chats/chat-page";
import { foldWords } from "@/chats/agent-turn";
import { api, ApiError } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { clearStore, loadBootstrap, mergeRows } from "@/data/store";
import { fakeTranscripts, page } from "@/test/fake-transcript";
import { fakeChat } from "@/test/fake-chat";
import { PageActionsPlace } from "@/ui/page-actions";
import { WithQuery } from "@/test/query";
import type { Chat, Handoff } from "@/types/chats";
import type { FeedEvent, Member, Message, Task, User, Workspace } from "@/types/core";
import type { Run } from "@/types/runs";
import type { TranscriptItem } from "@/types/transcript";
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
const ada = {
  user_id: "a1",
  role: "member",
  name: "Ada",
  kind: "agent",
  handle: "ada",
  program: "claude",
} as Member;
const cody = {
  user_id: "a2",
  role: "member",
  name: "Cody",
  kind: "agent",
  handle: "cody",
} as Member;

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
  chat?: Chat;
  members?: Member[];
  /** What an ended run's transcript reads as. */
  items?: TranscriptItem[];
  /** The address opened: the chat's own without. */
  at?: string;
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

const theChat = (seq: number, type: string, data: FeedEvent["data"] = {}): FeedEvent => ({
  seq,
  at: seq * 1000,
  actor_id: "u1",
  change_id: `ch${seq}`,
  type,
  entity_type: "chat",
  entity_id: "c1",
  scope_type: "chat",
  scope_id: "c1",
  data,
});

function Address() {
  return <output aria-label="address">{useLocation().pathname}</output>;
}
const address = () => screen.getByRole("status", { name: "address" }).textContent;

function open({
  runs = [],
  messages = [],
  events = [],
  chat = fakeChat(),
  members = [mia, ada, cody],
  items,
  at = "/acme/p/SVA/chat",
}: Seed = {}) {
  cleanup();
  clearStore();
  loadBootstrap("acme", {
    seq: 10,
    me: mia,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Samurai vs Aliens", rank: "a" }],
    statuses: [{ id: "s1", project_id: "p1", name: "Todo", category: "unstarted", rank: "a" }],
    members,
    chats: [chat],
    tasks: [task],
    // Made by the first run.
    handoffs: runs.some((r) => r.id === handoff.run_id) ? [handoff] : [],
    runs,
    notifications: [],
    decisions: [],
    messages,
  });
  vi.spyOn(api, "get").mockImplementation(async (path: string) => {
    if (path.includes("/events?")) return { events, more: false };
    if (path.includes("/chats/C-1?raw=1")) return { chat, messages, attachments: [], runs };
    if (path.includes("/run-outlook")) return { outlook: "starts", mode: "in_place" };
    if (path.includes("/items")) return items ? page(items) : page([], { ended: false });
    return {};
  });
  render(
    <MemoryRouter initialEntries={[at]}>
      <WithQuery>
        <TooltipProvider>
          <header>
            <PageActionsPlace />
          </header>
          <Routes>
            <Route path="/acme/p/:key/chat" element={<ProjectChatPage />} />
            <Route path="/acme/chat" element={<WorkspaceChatPage />} />
            <Route path="/acme/chat/:key" element={<ChatPage />} />
          </Routes>
          <Address />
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

  it("says on a finished turn's line what was done, which opens to the command and its output", async () => {
    // The turn is on screen, so its transcript is read without a click.
    vi.stubGlobal(
      "IntersectionObserver",
      class {
        constructor(private seen: (entries: { isIntersecting: boolean }[]) => void) {}
        observe() {
          this.seen([{ isIntersecting: true }]);
        }
        disconnect() {}
      },
    );
    open({
      runs: [run({ id: "r9" })],
      messages: [message("m1", 1), message("m2", 5, { author_id: "a1", run_id: "r9", body: "All green." })],
      items: [
        { ordinal: 1, rev: 1, kind: "text", state: "ok", body: "Testing first." },
        {
          ordinal: 2,
          rev: 2,
          kind: "tool",
          state: "ok",
          tool: "Bash",
          title: "go test ./...",
          body: "every package passed",
        },
        { ordinal: 3, rev: 3, kind: "tool", state: "ok", tool: "Edit", title: "x.go", meta: { path: "x.go" } },
        { ordinal: 4, rev: 4, kind: "text", state: "ok", body: "All green." },
      ],
    });
    const turn = screen.getByRole("article", { name: "Ada's turn" });
    const line = await within(turn).findByRole("button", { name: "Worked for 5s · Ran a command and edited a file" });
    await userEvent.click(line);
    expect(within(turn).getByText("Testing first.")).toBeInTheDocument();
    await userEvent.click(within(turn).getByRole("button", { name: "Ran a command and edited a file" }));
    await userEvent.click(within(turn).getByRole("button", { name: /go test/ }));
    expect(within(turn).getByText("every package passed")).toBeInTheDocument();
  });

  it("names the program beside the agent only where two agents share a name", () => {
    open();
    const picker = () => screen.getAllByRole("button", { name: "Agent that answers here: @ada" })[0];
    expect(picker()).not.toHaveTextContent("Claude Code");
    open({ members: [mia, { ...ada, program: "claude" }, { ...cody, name: "Ada", program: "codex" }] });
    expect(picker()).toHaveTextContent("Claude Code");
  });

  it("keeps a working run open with its live words, and its message box offers Stop", async () => {
    const server = fakeTranscripts();
    const sent = posts();
    const at = { claimed_at: Date.now(), accepted_at: Date.now(), ended_at: undefined };
    open({ runs: [run({ state: "running", ...at })], messages: [message("m1", 1)] });
    const turn = screen.getByRole("article", { name: "Ada's turn" });
    // Nothing to fold away yet.
    expect(within(turn).queryByRole("button")).toBeNull();
    await waitFor(() => expect(server.streams).toHaveLength(1));
    act(() =>
      server.streams[0]?.send(
        "items",
        page([{ ordinal: 1, rev: 1, kind: "text", state: "ok", body: "Looking at the floor plan." }], { ended: false }),
      ),
    );
    expect(await within(turn).findByText("Looking at the floor plan.")).toBeInTheDocument();
    expect(within(turn).getByRole("button", { expanded: true })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Stop @ada on C-1" }));
    await waitFor(() => expect(sent).toContainEqual({ type: "run.stop", args: { id: "r1" } }));
    // Asked: the turn says it is stopping, and offers Force stop.
    expect(await within(turn).findByText("Stopping…")).toBeInTheDocument();
  });

  it("keeps a turn that ends while it is watched as it was: open, its last words now its reply, said once", async () => {
    const server = fakeTranscripts();
    open({ runs: [run({ state: "running", ended_at: undefined })], messages: [message("m1", 1)] });
    const turn = screen.getByRole("article", { name: "Ada's turn" });
    await waitFor(() => expect(server.streams).toHaveLength(1));
    const items: TranscriptItem[] = [
      { ordinal: 1, rev: 1, kind: "text", state: "ok", body: "Looking first." },
      { ordinal: 2, rev: 2, kind: "text", state: "running", body: "The floor is" },
    ];
    act(() => server.streams[0]?.send("items", page(items, { ended: false })));
    expect(await within(turn).findByText("The floor is")).toBeInTheDocument();
    // The run ends, its reply in, before the end of its transcript came.
    act(() => {
      mergeRows("runs", [run()]);
      mergeRows("messages", [message("m2", 5, { author_id: "a1", run_id: "r1", body: "The floor is built." })]);
    });
    expect(await within(turn).findByText("The floor is built.")).toBeInTheDocument();
    expect(within(turn).queryByText("The floor is")).toBeNull();
    expect(within(turn).getByText("Looking first.")).toBeInTheDocument();
    expect(within(turn).getByRole("button", { name: /^Worked for/ })).toHaveAttribute("aria-expanded", "true");
  });

  it("says once each answer of a run that answered as it heard messages, which its reply joins", async () => {
    const server = fakeTranscripts();
    open({ runs: [run({ state: "running", ended_at: undefined })], messages: [message("m1", 1)] });
    const turn = screen.getByRole("article", { name: "Ada's turn" });
    await waitFor(() => expect(server.streams).toHaveLength(1));
    const said = (ordinal: number, body: string): TranscriptItem => ({
      ordinal,
      rev: ordinal,
      kind: "text",
      state: "ok",
      body,
    });
    const items = [
      said(1, "Let me look."),
      said(2, "The floor is built."),
      said(3, "Checking."),
      said(4, "Red it is."),
    ];
    act(() => server.streams[0]?.send("items", page(items, { ended: true })));
    expect(await within(turn).findByText("Red it is.")).toBeInTheDocument();
    const body = "The floor is built.\n\nRed it is.";
    act(() => {
      mergeRows("runs", [run()]);
      mergeRows("messages", [message("m2", 5, { author_id: "a1", run_id: "r1", body })]);
    });
    await within(turn).findByRole("button", { name: /^Worked for/ });
    for (const words of ["Let me look.", "The floor is built.", "Checking.", "Red it is."])
      expect(within(turn).getAllByText(words)).toHaveLength(1);
  });

  describe("with a message sent as its agent works", () => {
    const said = (ordinal: number, body: string, started_at: number): TranscriptItem => ({
      ordinal,
      rev: ordinal,
      kind: "text",
      state: "ok",
      body,
      started_at,
    });
    const log = () => screen.getByRole("log", { name: "Conversation" });
    /** The list's words in order, each once, of those asked about. */
    const order = (...words: string[]) => {
      const text = log().textContent ?? "";
      for (const word of words) expect(text.split(word), word).toHaveLength(2);
      return [...words].sort((a, b) => text.indexOf(a) - text.indexOf(b));
    };
    const reply = (id: string, body: string) => message("m3", 7, { author_id: "a1", run_id: id, body });
    const working = (id: string) => run({ id, state: "running", claimed_at: 2000, ended_at: undefined });
    const asked = [message("m1", 1, { body: "Build it." }), message("m2", 4, { body: "In red." })];

    it("goes on under it, and its reply stays where its words were said", async () => {
      const server = fakeTranscripts();
      open({ runs: [working("r-said-1")], messages: asked });
      await waitFor(() => expect(server.streams).toHaveLength(1));
      const items = [said(1, "Looking first.", 3000), said(2, "The floor is red.", 5000)];
      act(() => server.streams[0]?.send("items", page(items, { ended: false })));
      await within(log()).findByText("The floor is red.");
      const words = ["Build it.", "Looking first.", "In red.", "The floor is red."];
      expect(order(...words)).toEqual(words);
      act(() => {
        mergeRows("runs", [run({ id: "r-said-1", claimed_at: 2000, heard_at: 4000 })]);
        mergeRows("messages", [reply("r-said-1", "The floor is red.")]);
      });
      await within(log()).findByRole("button", { name: /^Worked for/ });
      expect(order(...words)).toEqual(words);
      // One line folds all of its work, and leaves the reply.
      await userEvent.click(within(log()).getByRole("button", { name: /^Worked for/ }));
      expect(log()).not.toHaveTextContent("Looking first.");
      expect(order("In red.", "The floor is red.")).toEqual(["In red.", "The floor is red."]);
    });

    it("leaves the words it was saying as the message came, now its reply, above it", async () => {
      const server = fakeTranscripts();
      open({ runs: [working("r-said-2")], messages: asked });
      await waitFor(() => expect(server.streams).toHaveLength(1));
      act(() => server.streams[0]?.send("items", page([said(1, "The floor is blue.", 3000)], { ended: false })));
      await within(log()).findByText("The floor is blue.");
      // It ended without having taken it: the next run does.
      act(() => {
        mergeRows("runs", [run({ id: "r-said-2", claimed_at: 2000 })]);
        mergeRows("messages", [reply("r-said-2", "The floor is blue.")]);
      });
      await within(log()).findByText(/^Worked for/);
      expect(order("The floor is blue.", "In red.")).toEqual(["The floor is blue.", "In red."]);
    });

    it("leaves each answer where it was given, though its reply joins them; opened later, says them as one", async () => {
      const server = fakeTranscripts();
      const ended = run({ id: "r-said-3", claimed_at: 2000, heard_at: 4000 });
      const joined = reply("r-said-3", "The floor is built.\n\nRed it is.");
      open({ runs: [working("r-said-3")], messages: asked });
      await waitFor(() => expect(server.streams).toHaveLength(1));
      const items = [said(1, "The floor is built.", 3000), said(2, "Red it is.", 5000)];
      act(() => server.streams[0]?.send("items", page(items, { ended: true })));
      await within(log()).findByText("Red it is.");
      act(() => {
        mergeRows("runs", [ended]);
        mergeRows("messages", [joined]);
      });
      await within(log()).findByRole("button", { name: /^Worked for/ });
      const words = ["The floor is built.", "In red.", "Red it is."];
      expect(order(...words)).toEqual(words);
      open({ runs: [ended], messages: [...asked, joined], items });
      expect(order(...words)).toEqual(["In red.", "The floor is built.", "Red it is."]);
    });

    it.each([
      ["not begun", []],
      ["half said", [{ ...said(2, "Red it", 5000), state: "running" as const }]],
      ["still behind other words", [said(2, "Checking the paint.", 4500)]],
    ])("says each answer once as the reply that joins them comes with the last one %s", async (how, trailing) => {
      const server = fakeTranscripts();
      const id = `r-said-${how}`;
      open({ runs: [working(id)], messages: asked });
      await waitFor(() => expect(server.streams).toHaveLength(1));
      const first = said(1, "The floor is built.", 3000);
      act(() => server.streams[0]?.send("items", page([first, ...trailing], { ended: false })));
      await within(log()).findByText("The floor is built.");
      // The rest of the transcript is on its way as the run ends.
      let arrive: (answer: unknown) => void = () => undefined;
      const rest = new Promise((resolve) => void (arrive = resolve));
      const get = vi.mocked(api.get).getMockImplementation();
      vi.mocked(api.get).mockImplementation((path, ...more) =>
        path.includes("/items") ? rest : (get?.(path, ...more) as never),
      );
      act(() => {
        mergeRows("runs", [run({ id, claimed_at: 2000, heard_at: 4000 })]);
        mergeRows("messages", [reply(id, "The floor is built.\n\nRed it is.")]);
      });
      const words = ["The floor is built.", "In red.", "Red it is."];
      await within(log()).findByText("Red it is.");
      expect(order(...words)).toEqual(words);
      await act(async () =>
        arrive(page([{ ...said(trailing[0]?.state === "ok" ? 3 : 2, "Red it is.", 5000), rev: 3 }], { ended: true })),
      );
      expect(order(...words)).toEqual(words);
      // Folded, they are one reply; opened again, each is where it was given.
      const line = () => within(log()).getByRole("button", { name: /^Worked for/ });
      await userEvent.click(line());
      expect(order(...words)).toEqual(["In red.", "The floor is built.", "Red it is."]);
      await userEvent.click(line());
      expect(order(...words)).toEqual(words);
    });

    it("says under it how far it got from the start, before the server does, and still once the run ended", async () => {
      fakeTranscripts();
      const id = "r-said-asks";
      open({ runs: [working(id)], messages: asked });
      expect(within(log()).getByText("Waiting for @ada")).toBeInTheDocument();
      act(() => mergeRows("runs", [{ ...working(id), heard_at: 4000, updated_seq: 6 }]));
      expect(await within(log()).findByText("Received by @ada")).toBeInTheDocument();
      act(() => mergeRows("runs", [run({ id, claimed_at: 2000, heard_at: 4000, updated_seq: 7 })]));
      expect(within(log()).getByText("Received by @ada")).toBeInTheDocument();
    });

    it("keeps what is being written on a question above it", async () => {
      fakeTranscripts();
      const id = "r-said-question";
      const question = { id: "d1", thread_id: "th-c1", question: "Which red?", state: "open", options: [] };
      open({
        runs: [working(id)],
        messages: [message("m1", 1)],
        events: [
          {
            ...theChat(3, "decision.opened", { row: question }),
            entity_type: "decision",
            entity_id: "d1",
            actor_id: "a1",
          },
        ],
      });
      act(() => mergeRows("decisions", [{ ...question, asked_by: "a1", created_at: 3000, updated_seq: 3 } as never]));
      const card = (await within(log()).findByText("Which red?")).closest("li");
      act(() => mergeRows("messages", [message("m2", 4, { body: "In red." })]));
      await within(log()).findByText("In red.");
      // The same card, with what its reader had begun in it.
      expect(within(log()).getByText("Which red?").closest("li")).toBe(card);
    });

    it("opened later, says the reply under the last message it took, above one that waited for the next run", () => {
      const later = message("m4", 6, { body: "And a door." });
      open({
        runs: [run({ id: "r-said-4", claimed_at: 2000, heard_at: 4000 })],
        messages: [...asked, later, reply("r-said-4", "It is red.")],
      });
      const words = ["Build it.", "In red.", "It is red.", "And a door."];
      expect(order(...words)).toEqual(words);
    });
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
        { type: "run.stop", args: { id: "r1" } },
        { type: "message.create", args: { chat: "c1", body: "In red instead" } },
      ],
    });
  });

  it("says it works from the moment a message is sent", () => {
    fakeTranscripts();
    const asked = run({ id: "r-asked", state: "requested", accepted_at: undefined, ended_at: undefined });
    open({ runs: [{ ...asked, requested_at: Date.now() }], messages: [message("m1", 1)] });
    const turn = within(screen.getByRole("article", { name: "Ada's turn" }));
    expect(turn.getByText("Working")).toBeInTheDocument();
  });

  it("tells the one person of a chat too that its agent does not remember what was said above", () => {
    fakeTranscripts();
    const first = run({ id: "r-first", generation: 1, session_id: "s1" });
    const later = run({ id: "r-later", generation: 2, session_id: "s1", requested_at: 9000, accepted_at: 9000 });
    open({ runs: [first, later], messages: [message("m1", 1)] });
    expect(screen.getByText("@ada started afresh: it does not remember what is above")).toBeInTheDocument();
  });

  it("goes on saying it works once it is taken, whatever is made ready", async () => {
    const server = fakeTranscripts();
    const turn = () => within(screen.getByRole("article", { name: "Ada's turn" }));
    const taken = { state: "claimed", claimed_at: Date.now(), accepted_at: undefined, ended_at: undefined } as const;
    open({ runs: [run({ id: "r-taken", ...taken })], messages: [message("m1", 1)] });
    expect(turn().getByText("Working")).toBeInTheDocument();
    await waitFor(() => expect(server.streams).toHaveLength(1));
    act(() => server.streams[0]?.send("items", page([], { ended: false, stage: "resuming", rev: 1 })));
    expect(turn().getByText("Working")).toBeInTheDocument();
    expect(turn().queryByText(/Start|Resum|Prepar|session|Claude Code/)).toBeNull();
    act(() =>
      server.streams[0]?.send(
        "items",
        page([{ ordinal: 1, rev: 2, kind: "text", state: "ok", body: "Looking at the floor plan." }], { ended: false }),
      ),
    );
    expect(await turn().findByText("Looking at the floor plan.")).toBeInTheDocument();
    expect(turn().getByRole("button", { name: /^Working/ })).toBeInTheDocument();
  });

  it("says when nothing came for longer than usual, for how long, and what to do", () => {
    fakeTranscripts();
    const claimed_at = Date.now() - 3 * 60_000;
    open({ runs: [run({ id: "r-slow", state: "claimed", claimed_at, accepted_at: undefined, ended_at: undefined })] });
    const turn = screen.getByRole("article", { name: "Ada's turn" });
    expect(
      within(turn).getByText(/^Nothing from @ada for 3m, longer than usual\. You can stop it/),
    ).toBeInTheDocument();
  });

  it("offers a run's details only where others read the chat too, and names whom it was for when not the reader", async () => {
    const ran = run({ state: "failed", reason: "program_error", asked_by: "u2" });
    open({ runs: [ran], messages: [message("m1", 1)] });
    const turn = () => within(screen.getByRole("article", { name: "Ada's turn" }));
    expect(turn().queryByRole("button", { name: "Details" })).toBeNull();
    // One who does not read this project does not share its chat.
    const bea = { ...mia, user_id: "u2", name: "Bea", handle: "bea" };
    open({ runs: [ran], messages: [message("m1", 1)], members: [mia, ada, { ...bea, scope: { projects: ["p2"] } }] });
    expect(turn().queryByRole("button", { name: "Details" })).toBeNull();
    open({ runs: [ran], messages: [message("m1", 1)], members: [mia, ada, bea] });
    await userEvent.click(turn().getByRole("button", { name: "Details" }));
    expect(turn().getByText("Bea")).toBeInTheDocument();
    open({ runs: [{ ...ran, asked_by: "u1" }], messages: [message("m1", 1)], members: [mia, ada, bea] });
    await userEvent.click(turn().getByRole("button", { name: "Details" }));
    expect(turn().queryByText("Mia")).toBeNull();
  });

  it("says a failed run in its line, and keeps it open on why", () => {
    open({ runs: [run({ state: "failed", reason: "program_error" })], messages: [message("m1", 1)] });
    const turn = screen.getByRole("article", { name: "Ada's turn" });
    const fold = within(turn).getByRole("button", { name: /^Failed after 5s/ });
    expect(fold).toHaveAttribute("aria-expanded", "true");
  });

  it("keeps a failed step a quiet count, red and open only where the run broke off", async () => {
    const items: TranscriptItem[] = [
      { ordinal: 1, rev: 1, kind: "tool", tool: "Bash", title: "grep boss", state: "failed", body: "no such file" },
      { ordinal: 2, rev: 2, kind: "tool", tool: "Bash", title: "go test", state: "failed", body: "FAIL" },
    ];
    open({ runs: [run({ state: "failed", reason: "program_error" })], messages: [message("m1", 1)], items });
    expect(await screen.findByText("FAIL")).toBeInTheDocument();
    expect(screen.queryByText("grep boss")).toBeNull();
    open({
      runs: [run({ id: "r-limit", state: "failed", reason: "usage_limit" })],
      messages: [message("m1", 1)],
      items,
    });
    expect(await screen.findByText("2 failed")).not.toHaveClass("text-danger");
    expect(screen.getByText("Ran 2 commands · 2 failed")).toHaveClass("text-ink-2");
    expect(screen.queryByText("FAIL")).toBeNull();
  });

  it("says Waiting, or that a usage limit was reached, only when something is known to keep it", () => {
    const req = run({ state: "requested", claimed_at: undefined, ended_at: undefined });
    expect(foldWords(req, 1000, false)).toBe("Working");
    expect(foldWords(req, 1000, false, { reason: "account_held", until: 9999 })).toBe("Usage limit reached");
    expect(foldWords(req, 1000, false, { reason: "paused" })).toBe("Waiting");
    const cut = { ...req, state: "failed", reason: "interrupted", claimed_at: 1000, ended_at: 61_000 } as Run;
    expect(foldWords(cut, 99_000, false)).toMatch(/^Interrupted after 1/);
  });

  it("sends with Enter, makes a new line with Shift+Enter, and says nothing of how its agent starts", async () => {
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
    expect(screen.queryByText(/starts when you send this/)).toBeNull();
  });
});

const cody2 = { ...cody, program: "codex" } as Member;

describe("who answers in a chat", () => {
  it("is asked before the first message with several agents, and the message goes to the one picked", async () => {
    const sent = posts();
    open({ chat: fakeChat({ agent_id: undefined }), members: [mia, ada, cody2] });
    expect(await screen.findByText("What should we work on in Samurai vs Aliens?")).toBeInTheDocument();
    await userEvent.type(screen.getByRole("textbox", { name: "New message" }), "Plan it{Enter}");
    expect(sent).toHaveLength(0);
    await userEvent.click(await screen.findByRole("option", { name: /Cody/ }));
    await waitFor(() => expect(sent.map((c) => c.type)).toEqual(["chat.set_agent", "message.create"]));
    expect(sent[0]?.args).toEqual({ id: "c1", agent: "a2" });
    expect(sent[1]?.args).toEqual(expect.objectContaining({ chat: "c1", body: "Plan it" }));
  });

  it("refused since another agent answers by now, the message is back in the box", async () => {
    const said: unknown[] = [];
    open();
    vi.spyOn(api, "post").mockImplementation((_path, body) => {
      said.push(...(body as { changes: unknown[] }).changes);
      return Promise.reject(new ApiError(409, { message: "another agent was chosen", reason: "agent_changed" }));
    });
    const box = screen.getByRole("textbox", { name: "New message" });
    await userEvent.type(box, "For Ada{Enter}");
    await waitFor(() => expect(box).toHaveValue("For Ada"));
    expect(said).toEqual([expect.objectContaining({ args: expect.objectContaining({ chat: "c1", agent: "a1" }) })]);
  });

  it("is the only agent there is, with nothing to pick: the first message makes it so", async () => {
    const sent = posts();
    open({ chat: fakeChat({ agent_id: undefined }), members: [mia, ada] });
    await userEvent.type(screen.getByRole("textbox", { name: "New message" }), "Plan it{Enter}");
    await waitFor(() => expect(sent.map((c) => c.type)).toEqual(["chat.set_agent", "message.create"]));
    expect(sent[0]?.args).toEqual({ id: "c1", agent: "a1" });
  });

  it("is named in the message box, and changed there, with the model chosen for the one before gone; the conversation says so, and whose turn is whose", async () => {
    const sent = posts();
    open({
      chat: fakeChat({ effort: "high" }),
      members: [mia, ada, cody2],
      runs: [run(), run({ id: "r2", session_id: "s2", agent_id: "a2", cause_seq: 7, requested_at: 7000 })],
      messages: [
        message("m1", 1),
        message("m2", 5, { author_id: "a1", run_id: "r1", body: "Two tasks made." }),
        message("m3", 7),
        message("m4", 9, { author_id: "a2", run_id: "r2", body: "One more." }),
      ],
      events: [theChat(6, "chat.updated", { changes: { agent_id: { from: "a1", to: "a2" } } })],
    });
    const log = screen.getByRole("log", { name: "Conversation" });
    expect(await within(log).findByText(/chose @cody to answer here/)).toBeInTheDocument();
    expect(within(screen.getByRole("article", { name: "Cody's turn" })).getByText("Cody")).toBeInTheDocument();
    expect(within(screen.getByRole("article", { name: "Ada's turn" })).queryByText("Ada")).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Agent that answers here: @ada" }));
    await userEvent.click(await screen.findByRole("option", { name: /Cody/ }));
    await waitFor(() => expect(sent).toEqual([{ type: "chat.set_agent", args: { id: "c1", agent: "a2" } }]));
    expect(screen.getByRole("button", { name: "Agent that answers here: @cody" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Model: .*High/ })).toBeNull();
  });

  it("picked again keeps its model; the only one there is, picked, is then chosen, with what was set before", async () => {
    const sent = posts();
    const pick = async () => {
      await userEvent.click(screen.getByRole("button", { name: "Agent that answers here: @ada" }));
      await userEvent.click(await screen.findByRole("option", { name: /Ada/ }));
    };
    open({ chat: fakeChat({ effort: "high" }) });
    await pick();
    open({ chat: fakeChat({ agent_id: undefined, effort: "high" }), members: [mia, ada] });
    await pick();
    await waitFor(() => expect(sent).toEqual([{ type: "chat.set_agent", args: { id: "c1", agent: "a1" } }]));
  });
});

describe("a chat's context reset", () => {
  it("is asked at its side, and refused while a reply is in progress", async () => {
    const sent = posts();
    localStorage.setItem("quadit.chat.side", "true");
    open({ runs: [run({ state: "running", ended_at: undefined })] });
    expect(screen.getByRole("button", { name: "Reset context" })).toBeDisabled();
    open({ runs: [run()] });
    await userEvent.click(screen.getByRole("button", { name: "Reset context" }));
    const dialog = await screen.findByRole("dialog");
    await userEvent.click(within(dialog).getByRole("button", { name: "Reset context" }));
    await waitFor(() => expect(sent).toEqual([{ type: "chat.reset", args: { id: "c1" } }]));
  });

  it("leaves what was said to read, with a line where it was reset", async () => {
    open({
      messages: [message("m1", 1, { body: "Before" }), message("m2", 9, { body: "After" })],
      events: [theChat(5, "chat.updated", { changes: { context_from_seq: { from: null, to: 5 } } })],
    });
    const log = screen.getByRole("log", { name: "Conversation" });
    expect(await within(log).findByText(/Mia reset the context/)).toBeInTheDocument();
    expect(within(log).getByText("Before")).toBeInTheDocument();
    expect(within(log).getByText("After")).toBeInTheDocument();
  });
});

describe("a chat's address", () => {
  it("by its key leads to its project's Chat, and a person's own to the workspace chat", async () => {
    open({ at: "/acme/chat/C-1" });
    await waitFor(() => expect(address()).toBe("/acme/p/SVA/chat"));
    open({ at: "/acme/chat/c-1", chat: fakeChat({ project_id: undefined, person_id: "u1" }) });
    await waitFor(() => expect(address()).toBe("/acme/chat"));
    expect(await screen.findByText("What should we work on?")).toBeInTheDocument();
  });
});

describe("a chat's side panel and its switch in the top bar", () => {
  it("counts its tasks; the side panel starts closed on a narrow window, opens and is remembered", async () => {
    open({ runs: [run()] });
    const header = screen.getByRole("banner");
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
