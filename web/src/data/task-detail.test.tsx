// @vitest-environment jsdom
// An opened task (data/task-detail.ts): its rows go to the store, its history,
// what mentions it and why its queued runs wait are kept beside it (the
// history grows with live events), a failure says why, and the task is
// fetched again when the live stream comes back, when a run of it is
// queued or changes state, and when a comment is written on it while one of
// its runs is open; which comments wait for an agent's run, and which runs
// the reader may ask again, are the server's, read with it. The history is
// read newest first, and earlier pages when asked; a chat's messages, which
// come a page at a time, are read back as far as its history shown.

import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { getRowEvenIfGone } from "@/data/selectors";
import { applyEvents, clearStore, loadBootstrap, mergeRows, useStore } from "@/data/store";
import {
  readEarlier,
  useEarlierHistory,
  useAsks,
  useRetryable,
  useRunWaits,
  useTaskDetail,
  useTaskEvents,
  useTaskMentions,
} from "@/data/task-detail";
import type { FeedEvent, Member, User, Workspace } from "@/types/core";
import { fakeChat } from "@/test/fake-chat";
import { type FakeServer, fakeServer, refuse } from "@/test/fake-server";
import { WithQuery } from "@/test/query";

const TASK = "/api/v1/w/acme/tasks/t1?raw=1";
const EVENTS = "/api/v1/w/acme/events?task=t1&before=0&limit=500";

const raw = (comments: { id: string; body: string }[]) => ({
  task: {
    id: "t1",
    thread_id: "th1",
    key: "SVA-1",
    project_id: "p1",
    title: "Ship",
    description: "the whole text",
    updated_seq: 1,
  },
  messages: comments.map((c) => ({ ...c, thread_id: "th1" })),
  links: [],
  watchers: [],
  attachments: [],
  runs: [],
  mentioned_in: [{ from_scope_type: "doc", from_scope_id: "d1", to_type: "task", to_id: "t1", title: "Plan" }],
});

const event = (seq: number) =>
  ({ seq, type: "message.created", scope_type: "task", scope_id: "t1", entity_type: "message" }) as FeedEvent;

let server: FakeServer;

beforeEach(() => {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: { user_id: "u1", role: "member", name: "Ann", kind: "person", handle: "ann" } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    tasks: [{ id: "t1", thread_id: "th1", key: "SVA-1", project_id: "p1", title: "Ship", updated_seq: 1 }],
    messages: [{ id: "c-gone", thread_id: "th1", body: "deleted meanwhile" }],
  });
  useStore.setState({ stream: "live" });
  server = fakeServer();
});

afterEach(() => vi.unstubAllGlobals());

const open = () =>
  renderHook(() => ({ status: useTaskDetail("t1"), events: useTaskEvents("t1"), mentions: useTaskMentions("t1") }), {
    wrapper: WithQuery,
  });

describe("useTaskDetail", () => {
  it("puts the task's rows in the store and keeps its history, with live events added", async () => {
    server.get(TASK, raw([{ id: "c1", body: "hello" }]));
    server.get(EVENTS, { events: [event(1)] });
    const { result } = open();
    await waitFor(() => expect(result.current.status).toBe("ready"));
    expect(getRowEvenIfGone("tasks", "t1")?.description).toBe("the whole text");
    expect(getRowEvenIfGone("messages", "c1")?.body).toBe("hello");
    expect(getRowEvenIfGone("messages", "c-gone")).toBeUndefined();
    expect(result.current.events.map((e) => e.seq)).toEqual([1]);
    act(() => applyEvents([{ ...event(2), data: { row: { id: "c2", thread_id: "th1", body: "more" } } }], true));
    await waitFor(() => expect(result.current.events.map((e) => e.seq)).toEqual([1, 2]));
    expect(result.current.mentions.map((m) => m.title)).toEqual(["Plan"]);
    // One fetch for every reader of the task.
    expect(server.count(TASK)).toBe(1);
  });

  it("says why the task could not be read, and reads it when the stream is back", async () => {
    server.get(TASK, refuse(500, "database is down"));
    server.get(EVENTS, { events: [] });
    const { result } = open();
    await waitFor(() => expect(result.current.status).toBe("database is down"));
    server.get(TASK, raw([]));
    act(() => useStore.setState({ stream: "down" }));
    act(() => useStore.setState({ stream: "live" }));
    await waitFor(() => expect(result.current.status).toBe("ready"));
  });

  it("says it waits while the server cannot be reached, asking nothing, and reads the task once it can", async () => {
    server.get(TASK, raw([]));
    server.get(EVENTS, { events: [] });
    act(() => useStore.setState({ stream: "down" }));
    const { result } = open();
    await waitFor(() => expect(result.current.status).toBe("waiting"));
    expect(server.count(TASK)).toBe(0);
    act(() => useStore.setState({ stream: "live" }));
    await waitFor(() => expect(result.current.status).toBe("ready"));
  });

  it("keeps why each queued run waits, and reads the task again when a run of it is queued", async () => {
    server.get(TASK, { ...raw([]), waits_for: { r1: { reason: "paused" } } });
    server.get(EVENTS, { events: [] });
    const { result } = renderHook(() => ({ status: useTaskDetail("t1"), waits: useRunWaits("t1", false) }), {
      wrapper: WithQuery,
    });
    await waitFor(() => expect(result.current.status).toBe("ready"));
    expect(result.current.waits).toEqual({ r1: { reason: "paused" } });

    const run = (seq: number, data: FeedEvent["data"]) =>
      ({
        seq,
        type: "run.updated",
        scope_type: "task",
        scope_id: "t1",
        entity_type: "run",
        entity_id: "r1",
        data,
      }) as FeedEvent;
    // A change that leaves its state changes nothing about why runs wait: no read.
    act(() => applyEvents([run(2, { changes: { model: { from: null, to: "opus" } } })], true));
    await new Promise((r) => setTimeout(r, 10));
    expect(server.count(TASK)).toBe(1);
    // A run back in the queue: read again, with why it waits now.
    server.get(TASK, { ...raw([]), waits_for: { r1: { reason: "busy" } } });
    act(() => applyEvents([run(3, { changes: { state: { from: "claimed", to: "requested" } } })], true));
    await waitFor(() => expect(result.current.waits).toEqual({ r1: { reason: "busy" } }));
    expect(server.count(TASK)).toBe(2);
  });

  it("reads the task again on a beat while a run of it is queued, and stops once none is", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    server.get(TASK, { ...raw([]), waits_for: { r1: { reason: "busy" } } });
    server.get(EVENTS, { events: [] });
    const { result, rerender } = renderHook(
      ({ queued }) => ({ status: useTaskDetail("t1"), waits: useRunWaits("t1", queued) }),
      { wrapper: WithQuery, initialProps: { queued: true } },
    );
    await waitFor(() => expect(result.current.status).toBe("ready"));
    expect(server.count(TASK)).toBe(1);
    // A place came free meanwhile, with no event to say so: the next beat reads it.
    server.get(TASK, { ...raw([]), waits_for: { r1: { reason: "" } } });
    await act(() => vi.advanceTimersByTimeAsync(15_000));
    await waitFor(() => expect(result.current.waits).toEqual({ r1: { reason: "" } }));
    expect(server.count(TASK)).toBe(2);

    rerender({ queued: false });
    await act(() => vi.advanceTimersByTimeAsync(45_000));
    expect(server.count(TASK)).toBe(2);
    vi.useRealTimers();
  });

  it("keeps how far each comment got with its agents and which runs may be asked again, read again as runs move", async () => {
    const waits = { agent: "@ada", state: "waiting" };
    const received = { agent: "@ada", state: "received" };
    server.get(TASK, {
      ...raw([
        { id: "c1", body: "and red" },
        { id: "c2", body: "thanks" },
      ]),
      messages: [
        { id: "c1", thread_id: "th1", body: "and red", asks: [waits] },
        { id: "c2", thread_id: "th1", body: "thanks" },
      ],
      runs: [{ id: "r1", thread_id: "th1", agent_id: "a1", session_id: "v1", state: "running", requested_at: 1 }],
      retryable: ["r0"],
    });
    server.get(EVENTS, { events: [] });
    const { result } = renderHook(
      () => ({ status: useTaskDetail("t1"), asks: useAsks("t1"), retry: useRetryable("t1") }),
      { wrapper: WithQuery },
    );
    await waitFor(() => expect(result.current.status).toBe("ready"));
    expect(result.current.asks).toEqual({ c1: [waits] });
    expect([...result.current.retry]).toEqual(["r0"]);
    // How far a comment got is not the row's.
    expect(getRowEvenIfGone("messages", "c1")).not.toHaveProperty("asks");

    // A comment written while a run is open may wait for it: read again.
    server.get(TASK, {
      ...raw([]),
      messages: [
        { id: "c1", thread_id: "th1", body: "and red", asks: [waits] },
        { id: "c3", thread_id: "th1", body: "and blue", asks: [waits] },
      ],
      runs: [{ id: "r1", thread_id: "th1", agent_id: "a1", session_id: "v1", state: "running", requested_at: 1 }],
    });
    act(() =>
      applyEvents(
        [{ ...event(2), entity_id: "c3", data: { row: { id: "c3", thread_id: "th1", body: "and blue" } } }],
        true,
      ),
    );
    await waitFor(() => expect(result.current.asks).toEqual({ c1: [waits], c3: [waits] }));
    expect(result.current.retry.size).toBe(0);

    // The agent took one as it works: read again.
    server.get(TASK, {
      ...raw([]),
      messages: [
        { id: "c1", thread_id: "th1", body: "and red", asks: [received] },
        { id: "c3", thread_id: "th1", body: "and blue", asks: [waits] },
      ],
      runs: [{ id: "r1", thread_id: "th1", agent_id: "a1", session_id: "v1", state: "running", requested_at: 1 }],
    });
    act(() =>
      applyEvents(
        [
          {
            ...event(3),
            type: "run.updated",
            entity_type: "run",
            entity_id: "r1",
            data: { changes: { heard_at: { from: null, to: 9 } } },
          },
        ],
        true,
      ),
    );
    await waitFor(() => expect(result.current.asks).toEqual({ c1: [received], c3: [waits] }));

    // The run ends and the next takes both: read again, nothing waits.
    server.get(TASK, { ...raw([]), runs: [] });
    act(() =>
      applyEvents(
        [
          {
            ...event(4),
            type: "run.updated",
            entity_type: "run",
            entity_id: "r1",
            data: { changes: { state: { from: "running", to: "done" } } },
          },
        ],
        true,
      ),
    );
    await waitFor(() => expect(result.current.asks).toEqual({}));
    expect(server.count(TASK)).toBe(4);
  });

  it("keeps saying it loads after a 401: the person is on the way to sign in", async () => {
    server.get(TASK, refuse(401, "signed out"));
    server.get(EVENTS, { events: [] });
    const { result } = open();
    await waitFor(() => expect(server.count(TASK)).toBe(1));
    await new Promise((r) => setTimeout(r, 10));
    expect(result.current.status).toBe("loading");
  });
});

describe("a task's history past one read", () => {
  const seqs = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, i) => event(from + i));
  const openPaged = () =>
    renderHook(() => ({ status: useTaskDetail("t1"), events: useTaskEvents("t1"), earlier: useEarlierHistory("t1") }), {
      wrapper: WithQuery,
    });

  it("reads the newest events first, and the earlier ones when asked, until none remain", async () => {
    server.get(TASK, raw([]));
    server.get(EVENTS, { events: seqs(501, 1000), more: true });
    const { result } = openPaged();
    await waitFor(() => expect(result.current.status).toBe("ready"));
    expect(result.current.events.map((e) => e.seq)).toEqual(seqs(501, 1000).map((e) => e.seq));
    expect(result.current.earlier).toBe(true);
    server.get("/api/v1/w/acme/events?task=t1&before=501&limit=500", { events: seqs(1, 500), more: false });
    await act(() => readEarlier("t1"));
    await waitFor(() => expect(result.current.events).toHaveLength(1000));
    expect(result.current.events[0]?.seq).toBe(1);
    expect(result.current.earlier).toBe(false);
  });

  it("keeps the earlier events read when the newest are read again, and starts over past a gap", async () => {
    server.get(TASK, raw([]));
    server.get(EVENTS, { events: seqs(501, 1000), more: true });
    const { result } = openPaged();
    await waitFor(() => expect(result.current.status).toBe("ready"));
    server.get("/api/v1/w/acme/events?task=t1&before=501&limit=500", { events: seqs(1, 500), more: false });
    await act(() => readEarlier("t1"));
    await waitFor(() => expect(result.current.events).toHaveLength(1000));
    // Read again (the stream came back): what came meanwhile joins what is held.
    server.get(EVENTS, { events: seqs(511, 1010), more: true });
    act(() => useStore.setState({ stream: "down" }));
    act(() => useStore.setState({ stream: "live" }));
    await waitFor(() => expect(result.current.events).toHaveLength(1010));
    expect(result.current.earlier).toBe(false);
    // More came while it was away than one read gives: the newest alone, with earlier ones to read.
    server.get(EVENTS, { events: seqs(2001, 2500), more: true });
    act(() => useStore.setState({ stream: "down" }));
    act(() => useStore.setState({ stream: "live" }));
    await waitFor(() => expect(result.current.events[0]?.seq).toBe(2001));
    expect(result.current.events).toHaveLength(500);
    expect(result.current.earlier).toBe(true);
  });

  it("drops an earlier page that answers after the history was started over", async () => {
    server.get(TASK, raw([]));
    server.get(EVENTS, { events: seqs(501, 1000), more: true });
    const { result } = openPaged();
    await waitFor(() => expect(result.current.status).toBe("ready"));
    const held = server.hold("/api/v1/w/acme/events?task=t1&before=501&limit=500");
    const reading = readEarlier("t1");
    await waitFor(() => expect(held.calls).toHaveLength(1));
    // Meanwhile the task is read again past a gap: the history starts over at 2001.
    server.get(EVENTS, { events: seqs(2001, 2500), more: true });
    act(() => useStore.setState({ stream: "down" }));
    act(() => useStore.setState({ stream: "live" }));
    await waitFor(() => expect(result.current.events[0]?.seq).toBe(2001));
    held.calls[0]?.answer({ events: seqs(1, 500), more: false });
    expect(await reading).toBe(false);
    expect(result.current.events[0]?.seq).toBe(2001);
    expect(result.current.earlier).toBe(true);
  });

  it("reads the runs a page names that the task's read left out, older ones with the page that made them", async () => {
    const made = (seq: number, id: string) =>
      ({ ...event(seq), type: "run.created", entity_type: "run", entity_id: id, data: {} }) as FeedEvent;
    const theRun = (id: string) => ({ id, thread_id: "th1", agent_id: "a1", session_id: "c", state: "done" });
    server.get(TASK, { ...raw([]), runs: [theRun("r-new")] });
    server.get(EVENTS, { events: [made(900, "r-new"), made(901, "r-mid")], more: true });
    server.get("/api/v1/w/acme/tasks/t1/runs?ids=r-mid", { runs: [theRun("r-mid")] });
    const { result } = openPaged();
    await waitFor(() => expect(result.current.status).toBe("ready"));
    expect(getRowEvenIfGone("runs", "r-mid")).toBeDefined();
    expect(server.count(/\/runs\?ids=/)).toBe(1);
    server.get("/api/v1/w/acme/events?task=t1&before=900&limit=500", { events: [made(5, "r-old")], more: false });
    server.get("/api/v1/w/acme/tasks/t1/runs?ids=r-old", { runs: [theRun("r-old")] });
    await act(() => readEarlier("t1"));
    expect(getRowEvenIfGone("runs", "r-old")).toBeDefined();
  });
});

describe("a chat's messages, a page at a time", () => {
  const said = (from: number, to: number) =>
    Array.from({ length: to - from + 1 }, (_, i) => ({
      id: `m${from + i}`,
      thread_id: "th-c1",
      body: "",
      created_seq: from + i,
    }));
  const history = (from: number, to: number) =>
    said(from, to).map((m) => ({ ...event(m.created_seq), scope_type: "chat", scope_id: "c1" }));
  const read = (messages: object[], older: boolean) => ({
    chat: fakeChat(),
    messages,
    older,
    attachments: [],
    runs: [],
  });
  const CHAT = "/api/v1/w/acme/chats/C-1?raw=1";
  const FEED = "/api/v1/w/acme/events?chat=c1&before=";
  const held = () =>
    Object.values(useStore.getState().collections.messages)
      .filter((m) => m.thread_id === "th-c1")
      .map((m) => m.created_seq)
      .sort((a, b) => a - b);

  beforeEach(() => mergeRows("chats", [fakeChat()]));

  it("are read back to where the history shown starts, then further with each earlier page", async () => {
    server.get(CHAT, read(said(41, 50), true));
    server.get(`${FEED}0&limit=500`, { events: history(25, 50), more: true });
    server.get(`${CHAT}&before=41`, read(said(31, 40), true));
    server.get(`${CHAT}&before=31`, read(said(21, 30), true));
    const { result } = renderHook(() => useTaskDetail("c1"), { wrapper: WithQuery });
    await waitFor(() => expect(result.current).toBe("ready"));
    expect(held()[0]).toBe(21);
    server.get(`${FEED}25&limit=500`, { events: history(1, 24), more: false });
    server.get(`${CHAT}&before=21`, read(said(1, 20), false));
    await act(() => readEarlier("c1"));
    expect(held()).toEqual(said(1, 50).map((m) => m.created_seq));
  });

  it("read again, keep the older ones held, drop one deleted meanwhile, and fill a gap", async () => {
    server.get(CHAT, read(said(1, 20), false));
    server.get(`${FEED}0&limit=500`, { events: history(1, 20), more: false });
    const { result } = renderHook(() => useTaskDetail("c1"), { wrapper: WithQuery });
    await waitFor(() => expect(result.current).toBe("ready"));
    const again = () => {
      act(() => useStore.setState({ stream: "down" }));
      act(() => useStore.setState({ stream: "live" }));
    };
    // The latest page alone, without the 15th, deleted: those before the page stay, with nothing more asked.
    server.get(
      CHAT,
      read(
        said(11, 22).filter((m) => m.id !== "m15"),
        true,
      ),
    );
    server.get(`${FEED}0&limit=500`, { events: history(1, 22), more: false });
    again();
    await waitFor(() => expect(held()).toHaveLength(21));
    expect(held()).not.toContain(15);
    expect(server.count(/before=11$/)).toBe(0);
    // More was said while away than a page holds: what lies between is read too.
    server.get(CHAT, read(said(41, 50), true));
    server.get(`${CHAT}&before=41`, read(said(21, 40), true));
    server.get(`${CHAT}&before=21`, read(said(1, 20), false));
    server.get(`${FEED}0&limit=500`, { events: history(1, 50), more: false });
    again();
    await waitFor(() => expect(held()).toHaveLength(50));
  });

  it("read again, keep one said while the answer was on its way, and the earlier page read meanwhile", async () => {
    server.get(CHAT, read(said(41, 50), true));
    server.get(`${FEED}0&limit=500`, { events: history(41, 50), more: true });
    const { result } = renderHook(() => ({ status: useTaskDetail("c1"), events: useTaskEvents("c1") }), {
      wrapper: WithQuery,
    });
    await waitFor(() => expect(result.current.status).toBe("ready"));
    const page = server.hold(`${FEED}0&limit=500`);
    act(() => useStore.setState({ stream: "down" }));
    act(() => useStore.setState({ stream: "live" }));
    await waitFor(() => expect(page.calls).toHaveLength(1));
    server.get(`${FEED}41&limit=500`, { events: history(31, 40), more: true });
    server.get(`${CHAT}&before=41`, read(said(31, 40), true));
    await act(() => readEarlier("c1"));
    act(() => mergeRows("messages", said(51, 51) as never));
    await act(async () => page.calls[0]?.answer({ events: history(41, 50), more: true }));
    await waitFor(() => expect(result.current.events[0]?.seq).toBe(31));
    expect(held()).toEqual(said(31, 51).map((m) => m.created_seq));
  });
});
