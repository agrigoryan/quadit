// @vitest-environment jsdom
// A task's timeline as the conversation (detail/timeline.tsx): runs as
// blocks and questions as cards at their place, D answering the question
// asked of me; following the bottom while the reader is there and the "New
// activity" pill when they are not; runs' states and others' messages told
// politely; the timeline's own menu for how much of agents' work shows; and
// a history longer than one read, starting at its newest.

import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { taskOwner } from "@/data/threads";
import { MemoryRouter } from "react-router";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { queryClient } from "@/data/query";
import { clearStore, loadBootstrap, mergeRows } from "@/data/store";
import { type MessageAsk, taskKeys } from "@/data/task-detail";
import { fakeTranscripts, page } from "@/test/fake-transcript";
import { WithQuery } from "@/test/query";
import type { Message, Decision, FeedEvent, Member, Task, User, Workspace } from "@/types/core";
import type { Run } from "@/types/runs";
import type { TranscriptItem } from "@/types/transcript";
import { Timeline } from "@/detail/timeline";
import { showTranscript, useTranscriptShows } from "@/detail/transcript/shows";
import { TooltipProvider } from "@/ui/tooltip";

const ann = { user_id: "u1", handle: "ann", name: "Ann", kind: "person", role: "owner" } as Member;
const bea = { user_id: "u2", handle: "bea", name: "Bea", kind: "person", role: "member" } as Member;
const ada = { user_id: "a1", handle: "ada", name: "Ada", kind: "agent", role: "member", program: "claude" } as Member;
const task = { id: "t1", thread_id: "th1", key: "SVA-1", project_id: "p1", status_id: "s1", title: "Boss" } as Task;

const ev = (seq: number, type: string, over: Partial<FeedEvent> = {}): FeedEvent => ({
  seq,
  at: seq * 1000,
  actor_id: "u1",
  change_id: `ch${seq}`,
  type,
  entity_type: type.split(".")[0] ?? "",
  entity_id: "t1",
  scope_type: "task",
  scope_id: "t1",
  data: {},
  ...over,
});

const comment = (id: string, seq: number, over: Partial<Message> = {}): Message =>
  ({
    id,
    thread_id: "th1",
    kind: "plain",
    author_id: "u1",
    body: `Comment ${id}`,
    created_at: seq * 1000,
    created_seq: seq,
    ...over,
  }) as Message;

const run = (over: Partial<Run> = {}): Run => ({
  id: "r1",
  session_id: "conv",
  agent_id: "a1",
  thread_id: "th1",
  project_id: "p1",
  state: "done",
  reason: "",
  cause_type: "comment",
  cause_seq: 10,
  by_agent: false,
  asked_by: "u1",
  generation: 1,
  attempt: 1,
  changes: 0,
  requested_at: 10_500,
  ended_at: 11_000,
  updated_seq: 1,
  ...over,
});

const question = {
  id: "d1",
  thread_id: "th1",
  kind: "choice",
  question: "Blue or green?",
  state: "open",
  created_by: "a1",
  asked_id: "u1",
  rank: "a",
  created_at: 12_000,
  options: [
    { id: "o1", label: "Blue" },
    { id: "o2", label: "Green" },
  ],
} as Decision;

function load(more: { comments?: Message[]; runs?: Run[]; decisions?: Decision[] } = {}, events: FeedEvent[] = []) {
  cleanup();
  clearStore();
  loadBootstrap("acme", {
    seq: 100,
    me: ann,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Game", rank: "a" }],
    members: [ann, bea, ada],
    tasks: [task],
    messages: more.comments ?? [],
    runs: more.runs ?? [],
    decisions: more.decisions ?? [],
  });
  queryClient.setQueryData(taskKeys.detail("acme", "t1"), { events, mentionedIn: [], mentions: [], waitsFor: {} });
}

/** The task's scroll, measured as the test says: jsdom lays nothing out. */
const scroll = { height: 2000, client: 500, top: 0 };
let scrolledTo: number | undefined;

function view(loading: boolean) {
  return (
    <MemoryRouter>
      <WithQuery>
        <TooltipProvider>
          <div data-task-scroll data-testid="scroll">
            <Timeline task={taskOwner(task)} loading={loading} />
          </div>
        </TooltipProvider>
      </WithQuery>
    </MemoryRouter>
  );
}

/** The timeline, the task's contents still loading when asked; `loaded()` says they arrived. */
function show(loading = false) {
  const rendered = render(view(loading));
  const scroller = screen.getByTestId("scroll");
  Object.defineProperty(scroller, "scrollHeight", { get: () => scroll.height });
  Object.defineProperty(scroller, "clientHeight", { get: () => scroll.client });
  Object.defineProperty(scroller, "scrollTop", {
    get: () => scroll.top,
    set: (value: number) => {
      scroll.top = value;
    },
  });
  scroller.scrollTo = ((options: ScrollToOptions) => void (scrolledTo = options.top)) as typeof scroller.scrollTo;
  return Object.assign(scroller, { loaded: () => rendered.rerender(view(false)) });
}

const scrollTo = (scroller: HTMLElement, top: number) => {
  scroll.top = top;
  fireEvent.scroll(scroller);
};

beforeAll(() => {
  Element.prototype.scrollIntoView = () => {};
  window.matchMedia ??= (query: string) => ({ matches: false, media: query }) as MediaQueryList;
});

beforeEach(() => {
  Object.assign(scroll, { height: 2000, client: 500, top: 0 });
  scrolledTo = undefined;
  showTranscript("all");
  fakeTranscripts();
});

afterEach(async () => {
  cleanup();
  await clearOutbox();
  await new Promise((r) => setTimeout(r, 0));
  vi.unstubAllGlobals();
  localStorage.clear();
});

describe("the timeline", () => {
  it("draws a run's block after what asked it, its reply inside, and a question's card where it was asked", () => {
    const events = [
      ev(10, "message.created", { entity_id: "c1" }),
      ev(11, "run.created", { entity_id: "r1" }),
      ev(12, "decision.opened", { entity_id: "d1", actor_id: "a1", data: { row: { ...question } } }),
      ev(13, "message.created", { entity_id: "c2" }),
    ];
    load(
      {
        comments: [
          comment("c1", 10),
          comment("reply", 11, { author_id: "a1", run_id: "r1", body: "I made it blue." }),
          comment("c2", 13),
        ],
        runs: [run()],
        decisions: [question],
      },
      events,
    );
    show();
    const list = screen.getByRole("region", { name: "Activity" }).querySelector("ol") as HTMLElement;
    const order = [...list.children].map((li) =>
      within(li as HTMLElement).queryByText("Comment c1")
        ? "c1"
        : within(li as HTMLElement).queryByRole("article", { name: "@ada's work: Ann commented" })
          ? "run"
          : within(li as HTMLElement).queryByRole("article", { name: "Blue or green?" })
            ? "question"
            : within(li as HTMLElement).queryByText("Comment c2")
              ? "c2"
              : "other",
    );
    expect(order).toEqual(["c1", "run", "question", "c2"]);
    const block = screen.getByRole("article", { name: "@ada's work: Ann commented" });
    expect(within(block).getByText("I made it blue.")).toBeInTheDocument();
    expect(screen.getAllByText("I made it blue.")).toHaveLength(1);
  });

  it("lets D answer the question asked of me, in its card in the timeline", () => {
    load({ decisions: [question] }, [
      ev(12, "decision.opened", { entity_id: "d1", actor_id: "a1", data: { row: { ...question } } }),
    ]);
    show();
    act(() => void fireEvent.keyDown(document.body, { key: "d", code: "KeyD" }));
    const card = screen.getByRole("article", { name: "Blue or green?" });
    expect(card.contains(document.activeElement)).toBe(true);
  });
});

describe("a comment written as the agent works", () => {
  const asked = [comment("c1", 1), comment("c2", 4)];
  const working = (id: string, over: Partial<Run> = {}) =>
    run({ id, state: "running", cause_seq: 1, requested_at: 1500, claimed_at: 2000, ended_at: undefined, ...over });
  const said = (ordinal: number, body: string, started_at: number): TranscriptItem => ({
    ordinal,
    rev: ordinal,
    kind: "text",
    state: "ok",
    body,
    started_at,
  });
  const list = () => screen.getByRole("list", { name: "" });
  /** The words given, in the order the page has them, each as often as it does. */
  const order = (...words: string[]) => {
    const all = list().textContent ?? "";
    return words
      .flatMap((one) =>
        [...all.matchAll(new RegExp(one.replace(/[.?]/g, "\\$&"), "g"))].map((m) => [m.index, one] as const),
      )
      .sort(([a], [b]) => a - b)
      .map(([, one]) => one);
  };
  const reply = (id: string, body: string) => comment("reply", 9, { author_id: "a1", run_id: id, body });
  const words = ["Comment c1", "The floor first.", "Comment c2", "Red it is."];

  it("has what the agent does next under it, and its reply there when it is done", async () => {
    const server = fakeTranscripts();
    const id = "r-goes-on";
    load({ comments: asked, runs: [working(id)] });
    show();
    await waitFor(() => expect(server.streams).toHaveLength(1));
    const send = (items: TranscriptItem[], ended: boolean) =>
      act(() => server.streams[0]?.send("items", page(items, { ended })));
    send([said(1, "The floor first.", 3000), said(2, "Red it is.", 5000)], false);
    await screen.findByText("Red it is.");
    expect(order(...words)).toEqual(words);
    const before = screen.getByText("Comment c2").closest("li");
    send([], true);
    act(() => {
      mergeRows("runs", [working(id, { state: "done", ended_at: 9000, heard_at: 4000, updated_seq: 9 })]);
      mergeRows("messages", [reply(id, "Red it is.")]);
    });
    expect(order(...words)).toEqual(words);
    expect(screen.getByText("Comment c2").closest("li")).toBe(before);
    expect(screen.getByText("Red it is.").closest("[id]")).toHaveAttribute("id", "comment-reply");
  });

  it("has each of several answers where it was given, and the whole reply once its work is folded", async () => {
    const server = fakeTranscripts();
    const id = "r-goes-on-joined";
    load({ comments: asked, runs: [working(id)] });
    show();
    await waitFor(() => expect(server.streams).toHaveLength(1));
    act(() =>
      server.streams[0]?.send(
        "items",
        page([said(1, "The floor first.", 3000), said(2, "Red it is.", 5000)], { ended: true }),
      ),
    );
    await screen.findByText("Red it is.");
    act(() => {
      mergeRows("runs", [working(id, { state: "done", ended_at: 9000, heard_at: 4000, updated_seq: 9 })]);
      mergeRows("messages", [reply(id, "The floor first.\n\nRed it is.")]);
    });
    expect(order(...words)).toEqual(words);
    fireEvent.click(screen.getByRole("button", { name: "Hide what it did" }));
    expect(order(...words)).toEqual(["Comment c1", "Comment c2", "The floor first.", "Red it is."]);
  });

  it("opened later, has the reply under the last comment the agent took, as its own card", () => {
    fakeTranscripts();
    const id = "r-goes-on-later";
    load({
      comments: [...asked, comment("c3", 6), reply(id, "Red it is.")],
      runs: [working(id, { state: "done", ended_at: 9000, heard_at: 4000 })],
    });
    show();
    expect(order("Comment c2", "Red it is.", "Comment c3")).toEqual(["Comment c2", "Red it is.", "Comment c3"]);
    expect(screen.queryByText("continued")).toBeNull();
  });

  it("has a review's notes with its reply, under what the reviewer wrote before it", () => {
    fakeTranscripts();
    const id = "r-goes-on-review";
    load({
      comments: [
        comment("c1", 1),
        comment("progress", 4, { author_id: "a1" }),
        comment("reply", 9, { author_id: "a1", run_id: id, body: "It holds." }),
      ],
      runs: [working(id, { state: "done", ended_at: 9000, review_id: "v1" })],
    });
    const notes = ["The door could be wider."];
    act(() =>
      mergeRows("reviews", [
        { id: "v1", task_id: "t1", round: 1, state: "passed", verdict: "pass", notes, updated_seq: 9 } as never,
      ]),
    );
    show();
    expect(order("Comment progress", "It holds.")).toEqual(["Comment progress", "It holds."]);
    const last = screen.getByText("It holds.").closest("li") as HTMLElement;
    fireEvent.click(within(last).getByRole("button", { name: /note/i }));
    expect(within(last).getByText("The door could be wider.")).toBeInTheDocument();
  });

  it("repeats nothing of a reply its question's card says", async () => {
    const server = fakeTranscripts();
    const id = "r-goes-on-question";
    load({ comments: asked, runs: [working(id)], decisions: [question] });
    show();
    await waitFor(() => expect(server.streams).toHaveLength(1));
    const both = [said(1, "Blue is calm.", 3000), said(2, "Green is not.", 5000)];
    act(() => server.streams[0]?.send("items", page(both, { ended: true })));
    await screen.findByText("Green is not.");
    act(() => {
      mergeRows("runs", [working(id, { state: "done", ended_at: 9000, updated_seq: 9 })]);
      mergeRows("messages", [
        comment("reply", 9, { author_id: "a1", run_id: id, decision_id: "d1", body: "Blue is calm.\n\nGreen is not." }),
      ]);
    });
    // The card says it, folded or not: here it is said no second time.
    for (const words of ["Blue is calm.", "Green is not."])
      expect((document.body.textContent ?? "").split(words).length - 1, words).toBeLessThanOrEqual(1);
  });

  it("leaves it to the server how far an edited one got", () => {
    fakeTranscripts();
    const edited = comment("c2", 4, { body: "@ada in red", edited_at: 5000 });
    load({ comments: [comment("c1", 1), edited], runs: [working("r-edited")] });
    show();
    expect(screen.queryByText("Waiting for @ada")).toBeNull();
  });

  it("says at once how far it got when it is for the agent, and nothing when it is not", () => {
    fakeTranscripts();
    load({
      comments: [comment("c1", 1), comment("c2", 4, { body: "@ada in red" }), comment("c3", 5)],
      runs: [working("r-asks")],
    });
    show();
    expect(screen.getAllByText("Waiting for @ada")).toHaveLength(1);
    expect(screen.getByText("Waiting for @ada").closest("li")).toHaveTextContent("in red");
  });
});

describe("a new session", () => {
  it("is offered for an agent still here, not one suspended or removed", () => {
    load({ comments: [comment("c1", 10)], runs: [run()] }, [ev(10, "message.created", { entity_id: "c1" })]);
    show();
    expect(screen.getByRole("button", { name: "More for @ada" })).toBeInTheDocument();
    act(() => mergeRows("members", [{ ...ada, suspended_at: 5 }]));
    expect(screen.queryByRole("button", { name: "More for @ada" })).toBeNull();
    act(() => mergeRows("members", [{ ...ada, suspended_at: undefined, removed_at: 6 }]));
    expect(screen.queryByRole("button", { name: "More for @ada" })).toBeNull();
  });
});

describe("following the bottom", () => {
  it("does not move the reader who scrolled up, and offers the new activity", () => {
    load({ comments: [comment("c1", 10)] }, [ev(10, "message.created", { entity_id: "c1" })]);
    const scroller = show();
    scrollTo(scroller, 200);
    act(() => mergeRows("messages", [comment("c2", 20, { author_id: "u2" })]));
    expect(scroll.top).toBe(200);
    fireEvent.click(screen.getByRole("button", { name: "New activity" }));
    expect(scrolledTo).toBe(2000);
    expect(screen.queryByRole("button", { name: "New activity" })).toBeNull();
  });

  it("keeps the reader at the bottom there as activity comes", () => {
    load({ comments: [comment("c1", 10)] }, [ev(10, "message.created", { entity_id: "c1" })]);
    const scroller = show();
    scrollTo(scroller, 1500);
    scroll.height = 2400;
    act(() => mergeRows("messages", [comment("c2", 20, { author_id: "u2" })]));
    expect(scroll.top).toBe(2400);
    expect(screen.queryByRole("button", { name: "New activity" })).toBeNull();
  });

  it("offers what a working agent adds to one who scrolled up, and drops the offer back at the bottom", async () => {
    const server = fakeTranscripts();
    load({ runs: [run({ state: "running", ended_at: undefined, accepted_at: 10_600 })] }, [
      ev(10, "message.created", { entity_id: "c1" }),
    ]);
    const scroller = show();
    scrollTo(scroller, 100);
    await waitFor(() => expect(server.streams).toHaveLength(1));
    act(() =>
      server.streams[0]?.send(
        "items",
        page([{ ordinal: 1, rev: 1, kind: "text", state: "ok", body: "Working on it." }], { ended: false }),
      ),
    );
    expect(await screen.findByRole("button", { name: "New activity" })).toBeInTheDocument();
    scrollTo(scroller, 1500);
    expect(screen.queryByRole("button", { name: "New activity" })).toBeNull();
  });

  it("follows from a cold load: contents that arrive are not activity, what comes after is", () => {
    // Nothing of the task yet: a spinner, no list.
    load();
    const scroller = show(true);
    act(() => mergeRows("messages", [comment("c1", 10)]));
    scroller.loaded();
    expect(screen.queryByRole("button", { name: "New activity" })).toBeNull();
    scrollTo(scroller, 200);
    act(() => mergeRows("messages", [comment("c2", 20, { author_id: "u2" })]));
    expect(screen.getByRole("button", { name: "New activity" })).toBeInTheDocument();
    scrollTo(scroller, 1500);
    scroll.height = 2400;
    act(() => mergeRows("messages", [comment("c3", 21, { author_id: "u2" })]));
    expect(scroll.top).toBe(2400);
  });

  it("does not offer my own message, nor history read while the page loads; a reply in a thread is news", () => {
    load({ comments: [comment("c1", 10)] }, [ev(10, "message.created", { entity_id: "c1" })]);
    const scroller = show(true);
    act(() => mergeRows("messages", [comment("old", 5, { author_id: "u2" })]));
    scroller.loaded();
    scrollTo(scroller, 200);
    act(() => mergeRows("messages", [comment("mine", 20)]));
    expect(screen.queryByRole("button", { name: "New activity" })).toBeNull();
    act(() => mergeRows("messages", [comment("answer", 21, { author_id: "u2", parent_id: "c1" })]));
    expect(screen.getByRole("button", { name: "New activity" })).toBeInTheDocument();
  });

  it("offers nothing for work the setting does not show, nor for another task's agent", async () => {
    const server = fakeTranscripts();
    showTranscript("messages");
    load({ runs: [run({ state: "running", ended_at: undefined, accepted_at: 10_600 })] });
    const scroller = show();
    scrollTo(scroller, 100);
    await waitFor(() => expect(server.streams).toHaveLength(1));
    act(() =>
      server.streams[0]?.send(
        "items",
        page([{ ordinal: 1, rev: 1, kind: "tool", tool: "Bash", title: "ls", state: "ok" }], { ended: false }),
      ),
    );
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryByRole("button", { name: "New activity" })).toBeNull();
  });

  it("holds still while the reader holds the pointer or a selection, and after opening a row until back at the bottom", () => {
    load({ comments: [comment("c1", 10)] }, [ev(10, "message.created", { entity_id: "c1" })]);
    const scroller = show();
    scrollTo(scroller, 1500);
    const words = screen.getByText("Comment c1");

    fireEvent.pointerDown(words);
    scroll.height = 2400;
    act(() => mergeRows("messages", [comment("c2", 20, { author_id: "u2" })]));
    expect(scroll.top).toBe(1500);
    fireEvent.pointerUp(window);

    const selection = document.getSelection();
    selection?.selectAllChildren(words);
    scroll.height = 2800;
    act(() => mergeRows("messages", [comment("c3", 21, { author_id: "u2" })]));
    expect(scroll.top).toBe(1500);
    selection?.removeAllRanges();

    scrollTo(scroller, 2300);
    const opener = document.createElement("button");
    opener.setAttribute("aria-expanded", "false");
    words.append(opener);
    fireEvent.click(opener);
    scroll.height = 3200;
    act(() => mergeRows("messages", [comment("c4", 22, { author_id: "u2" })]));
    expect(scroll.top).toBe(2300);
    scrollTo(scroller, 2700);
    scroll.height = 3600;
    act(() => mergeRows("messages", [comment("c5", 23, { author_id: "u2" })]));
    expect(scroll.top).toBe(3600);
  });
});

describe("what is told politely", () => {
  const told = () => document.querySelector("[aria-live=polite]")?.textContent;

  it("tells the same news twice when it comes twice, and nothing of the history read while the page loads", () => {
    load({ comments: [comment("c1", 10)], runs: [run({ state: "running", ended_at: undefined })] });
    const scroller = show(true);
    act(() => mergeRows("messages", [comment("old", 5, { author_id: "u2" })]));
    scroller.loaded();
    expect(told()).toBe("");
    act(() => mergeRows("messages", [comment("one", 20, { author_id: "u2" })]));
    const first = told();
    act(() => mergeRows("messages", [comment("two", 21, { author_id: "u2" })]));
    expect(told()?.trim()).toBe("New message from Bea");
    expect(told()).not.toBe(first);
  });

  it("tells a run's new state and someone else's new message, not my own nor what was there", () => {
    load({ comments: [comment("c1", 10)], runs: [run({ state: "running", ended_at: undefined })] });
    show();
    expect(told()).toBe("");
    act(() => mergeRows("messages", [comment("mine", 20)]));
    expect(told()).toBe("");
    act(() => mergeRows("runs", [run({ state: "done", updated_seq: 2 })]));
    expect(told()).toBe("@ada: Done");
    act(() => mergeRows("messages", [comment("hers", 21, { author_id: "u2" })]));
    expect(told()).toBe("New message from Bea");
  });

  it("tells a waiting message an agent took", async () => {
    load({ comments: [comment("c1", 10)], runs: [run({ state: "running", ended_at: undefined })] }, [
      ev(10, "message.created", { entity_id: "c1" }),
    ]);
    const detail = (asks: Record<string, MessageAsk[]>) =>
      void queryClient.setQueryData(taskKeys.detail("acme", "t1"), {
        events: [ev(10, "message.created", { entity_id: "c1" })],
        mentionedIn: [],
        mentions: [],
        waitsFor: {},
        asks,
      });
    act(() => detail({ c1: [{ agent: "@ada", state: "waiting" }] }));
    show();
    expect(told()).toBe("");
    act(() => detail({ c1: [{ agent: "@ada", state: "received" }] }));
    await waitFor(() => expect(told()).toBe("@ada took a waiting message"));
  });

  it("tells a new session someone asked for, not one that was there", async () => {
    const fresh = (seq: number) =>
      ev(seq, "session.fresh", {
        entity_type: "session",
        entity_id: "conv",
        actor_id: "u2",
        data: { id: "conv", agent_id: "a1" },
      });
    load({ comments: [comment("c1", 10)], runs: [run()] }, [ev(10, "message.created", { entity_id: "c1" }), fresh(11)]);
    act(() =>
      mergeRows("runs", [run({ id: "r2", cause_seq: 11, requested_at: 11_500, generation: 2, accepted_at: 11_600 })]),
    );
    show();
    expect(told()).toBe("");
    act(() => {
      queryClient.setQueryData(taskKeys.detail("acme", "t1"), {
        events: [
          ev(10, "message.created", { entity_id: "c1" }),
          fresh(11),
          ev(12, "run.created", { entity_type: "run", entity_id: "r2" }),
          fresh(13),
        ],
        mentionedIn: [],
        mentions: [],
        waitsFor: {},
      });
    });
    await waitFor(() => expect(told()).toBe("@ada's context was reset"));
  });
});

describe("the timeline's menu", () => {
  it("changes how much of agents' work shows", () => {
    load();
    show();
    fireEvent.keyDown(screen.getByRole("button", { name: "Agents' work" }), { key: "Enter" });
    fireEvent.click(screen.getByRole("menuitemradio", { name: "Messages only" }));
    let shows = "";
    function Read() {
      shows = useTranscriptShows();
      return null;
    }
    render(<Read />);
    expect(shows).toBe("messages");
  });
});

describe("a history longer than one read", () => {
  it("starts at the first event read, keeping a run still open in reach, and shows the earlier ones when asked", async () => {
    load(
      {
        comments: [comment("c-old", 5), comment("c-new", 601)],
        runs: [
          run({ id: "r-done", cause_seq: 6 }),
          run({ id: "r-open", cause_seq: 7, state: "running", ended_at: undefined }),
        ],
      },
      [ev(600, "message.created", { entity_id: "c-new" })],
    );
    queryClient.setQueryData(taskKeys.detail("acme", "t1"), (have: object) => ({ ...have, earlier: true }));
    const read = vi.spyOn(api, "get").mockResolvedValue({
      events: [ev(1, "task.created"), ev(5, "message.created", { entity_id: "c-old" })],
      more: false,
    });
    const { container } = render(view(false));
    expect(screen.getByText("Comment c-new")).toBeInTheDocument();
    expect(screen.queryByText("Comment c-old")).toBeNull();
    expect(screen.queryByText("created this task")).toBeNull();
    expect(container.querySelector('[data-run="r-done"]')).toBeNull();
    expect(container.querySelector('[data-run="r-open"]')).not.toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "Show earlier activity" }));
    expect(await screen.findByText("Comment c-old")).toBeInTheDocument();
    expect(read).toHaveBeenCalledWith("/api/v1/w/acme/events?task=t1&before=600&limit=500", undefined);
    expect(screen.getByText("created this task")).toBeInTheDocument();
    expect(container.querySelector('[data-run="r-done"]')).not.toBeNull();
    expect(screen.queryByRole("button", { name: "Show earlier activity" })).toBeNull();
  });

  it("shows what began earlier when anything in it falls in what was read: a reply, a run's end", () => {
    load(
      {
        comments: [
          comment("c-old", 5),
          comment("c-reply", 610, { parent_id: "c-old" }),
          comment("c-quiet", 6),
          comment("c-asked", 7),
          // Just written here: not placed in the feed yet.
          comment("c-sent", 0, { parent_id: "c-asked", created_seq: undefined }),
        ],
        runs: [
          run({ id: "r-ended", cause_seq: 8, updated_seq: 650 }),
          run({ id: "r-still", cause_seq: 9, updated_seq: 9 }),
        ],
      },
      [ev(600, "task.updated", { data: { changes: { title: { from: "Boss", to: "Big boss" } } } })],
    );
    queryClient.setQueryData(taskKeys.detail("acme", "t1"), (have: object) => ({ ...have, earlier: true }));
    const { container } = render(view(false));
    expect(screen.getByText("Comment c-old")).toBeInTheDocument();
    expect(screen.getByText("Comment c-reply")).toBeInTheDocument();
    expect(screen.getByText("Comment c-asked")).toBeInTheDocument();
    expect(screen.queryByText("Comment c-quiet")).toBeNull();
    expect(container.querySelector('[data-run="r-ended"]')).not.toBeNull();
    expect(container.querySelector('[data-run="r-still"]')).toBeNull();
  });

  it("tells nothing of the earlier activity read in", async () => {
    load({ comments: [comment("c-new", 601)] }, [ev(600, "message.created", { entity_id: "c-new" })]);
    queryClient.setQueryData(taskKeys.detail("acme", "t1"), (have: object) => ({ ...have, earlier: true }));
    mergeRows("messages", [comment("c-old", 5, { author_id: "u2" })]);
    vi.spyOn(api, "get").mockResolvedValue({
      events: [ev(5, "message.created", { entity_id: "c-old", actor_id: "u2" })],
      more: false,
    });
    render(view(false));
    fireEvent.click(screen.getByRole("button", { name: "Show earlier activity" }));
    expect(await screen.findByText("Comment c-old")).toBeInTheDocument();
    expect(document.querySelector("[aria-live=polite]")?.textContent).toBe("");
    expect(screen.queryByRole("button", { name: "New activity" })).toBeNull();
  });
});

describe("where a task opens", () => {
  afterEach(() => window.history.replaceState({}, "", "/"));

  it("at its newest when it is a conversation, following from there", () => {
    load({ runs: [run()] }, [ev(10, "message.created", { entity_id: "c1" })]);
    show(true).loaded();
    expect(scroll.top).toBe(2000);
    act(() => mergeRows("messages", [comment("c2", 20, { author_id: "u2" })]));
    expect(screen.queryByRole("button", { name: "New activity" })).toBeNull();
  });

  it("at its top when it has no run, or is opened at an anchor", () => {
    load({ comments: [comment("c1", 10)] }, [ev(10, "message.created", { entity_id: "c1" })]);
    show(true).loaded();
    expect(scroll.top).toBe(0);
    window.history.replaceState({}, "", "/acme/task/SVA-1#comment-c1");
    load({ runs: [run()] }, [ev(10, "message.created", { entity_id: "c1" })]);
    show(true).loaded();
    expect(scroll.top).toBe(0);
  });
});
