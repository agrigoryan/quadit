import { describe, expect, it } from "vitest";
import { type ChatMark, chatMark, groupChats, type MarkFacts } from "@/chats/list-state";
import type { Chat } from "@/types/chats";
import type { Run } from "@/types/runs";

const chat = (id: string, activity: number): Chat =>
  ({ id, thread_id: `t-${id}`, key: id.toUpperCase(), title: id, activity_seq: activity }) as Chat;

const run = (thread: string, state: Run["state"], at: number, more: Partial<Run> = {}): Run =>
  ({ id: `r-${thread}-${at}`, thread_id: thread, state, requested_at: at, ...more }) as Run;

const facts = (over: Partial<MarkFacts> = {}): MarkFacts => ({
  asked: new Set(),
  unreadItems: new Set(),
  lastRun: new Map(),
  seen: {},
  ...over,
});

describe("chatMark", () => {
  const a = chat("a", 10);

  it("needs the reader only when a question or an approval waits on them, above all else", () => {
    const working = new Map([["t-a", run("t-a", "running", 1)]]);
    expect(chatMark(a, facts({ asked: new Set(["t-a"]), lastRun: working }))).toBe("needs");
  });

  it("is unread, nothing louder, when an item of it in the reader's inbox is unread (an ordinary reply)", () => {
    expect(chatMark(a, facts({ unreadItems: new Set(["t-a"]) }))).toBe("unread");
    // At work, it says so first.
    const working = new Map([["t-a", run("t-a", "running", 1)]]);
    expect(chatMark(a, facts({ unreadItems: new Set(["t-a"]), lastRun: working }))).toBe("working");
  });

  it("is working while its newest run is claimed or running", () => {
    expect(chatMark(a, facts({ lastRun: new Map([["t-a", run("t-a", "claimed", 1)]]) }))).toBe("working");
    expect(chatMark(a, facts({ lastRun: new Map([["t-a", run("t-a", "running", 1)]]) }))).toBe("working");
  });

  it("starting while its newest run is asked for and not taken yet", () => {
    expect(chatMark(a, facts({ lastRun: new Map([["t-a", run("t-a", "requested", 1)]]) }))).toBe("starting");
  });

  it("held or waiting when a requested run is held on a usage limit or waiting", () => {
    const prior = run("t-a", "failed", 1, { reason: "usage_limit" });
    const next = run("t-a", "requested", 2, { continues_run: prior.id });
    expect(chatMark(a, facts({ lastRun: new Map([["t-a", next]]), runsById: new Map([[prior.id, prior]]) }))).toBe(
      "held",
    );
    const plain = run("t-a", "requested", 3);
    expect(
      chatMark(
        a,
        facts({ lastRun: new Map([["t-a", plain]]), waitsByRun: { [plain.id]: { reason: "account_held" } } }),
      ),
    ).toBe("held");
    expect(
      chatMark(a, facts({ lastRun: new Map([["t-a", plain]]), waitsByRun: { [plain.id]: { reason: "paused" } } })),
    ).toBe("waiting");
  });

  it("failed when its newest run failed or the server stopped it, not when a person did", () => {
    expect(chatMark(a, facts({ lastRun: new Map([["t-a", run("t-a", "failed", 1)]]) }))).toBe("failed");
    expect(chatMark(a, facts({ lastRun: new Map([["t-a", run("t-a", "stopped", 1)]]) }))).toBe("failed");
    const asked = run("t-a", "stopped", 1, { stop_requested_by: "u1" });
    expect(chatMark(a, facts({ lastRun: new Map([["t-a", asked]]) }))).toBeNull();
  });

  it("unread when its activity moved since it was last open here; never opened here is not unread", () => {
    expect(chatMark(a, facts({ seen: { a: 9 } }))).toBe("unread");
    expect(chatMark(a, facts({ seen: { a: 10 } }))).toBeNull();
    expect(chatMark(a, facts())).toBeNull();
  });
});

describe("groupChats", () => {
  const chats = [chat("a", 1), chat("b", 5), chat("c", 3), chat("d", 4), chat("e", 2), chat("f", 0)];
  const marks = new Map<string, ChatMark>([
    ["a", "needs"],
    ["c", "working"],
    ["d", "failed"],
    ["e", "unread"],
    ["f", "starting"],
  ]);

  it("puts those that need the reader first, then those at work or starting, then the rest by activity", () => {
    const g = groupChats(chats, marks, 10);
    expect(g.needs.map((c) => c.id)).toEqual(["a"]);
    expect(g.working.map((c) => c.id)).toEqual(["c", "f"]);
    expect(g.recent.map((c) => c.id)).toEqual(["b", "d", "e"]);
  });

  it("caps the whole, the recent ones giving way first", () => {
    const g = groupChats(chats, marks, 4);
    expect([...g.needs, ...g.working, ...g.recent].map((c) => c.id)).toEqual(["a", "c", "f", "b"]);
    expect(groupChats(chats, marks, 1).recent).toEqual([]);
  });

  it("keeps held and waiting chats out of working and in recent", () => {
    const heldMarks = new Map<string, ChatMark>([
      ["a", "held"],
      ["b", "waiting"],
      ["c", "working"],
    ]);
    const g = groupChats([chat("a", 10), chat("b", 9), chat("c", 8)], heldMarks, 10);
    expect(g.working.map((c) => c.id)).toEqual(["c"]);
    expect(g.recent.map((c) => c.id)).toEqual(["a", "b"]);
  });
});
