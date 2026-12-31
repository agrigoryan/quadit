import { describe, expect, it } from "vitest";
import { chatMark, type MarkFacts, runOfThread } from "@/chats/marks";
import type { Chat } from "@/types/chats";
import type { Run } from "@/types/runs";

const chat = (id: string, activity: number): Chat =>
  ({ id, thread_id: `t-${id}`, key: id.toUpperCase(), activity_seq: activity }) as Chat;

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

  it("does not call work that was cut short failed", () => {
    const last = (reason: Run["reason"]) => new Map([["t-a", run("t-a", "failed", 1, { reason })]]);
    expect(chatMark(a, facts({ lastRun: last("interrupted") }))).toBeNull();
    expect(chatMark(a, facts({ lastRun: last("idle") }))).toBe("failed");
  });

  it("is unread, nothing louder, when an item of it in the reader's inbox is unread (an ordinary reply)", () => {
    expect(chatMark(a, facts({ unreadItems: new Set(["t-a"]) }))).toBe("unread");
    // At work, it says so first.
    const working = new Map([["t-a", run("t-a", "running", 1)]]);
    expect(chatMark(a, facts({ unreadItems: new Set(["t-a"]), lastRun: working }))).toBe("working");
  });

  it("is working while its newest run is running", () => {
    expect(chatMark(a, facts({ lastRun: new Map([["t-a", run("t-a", "running", 1)]]) }))).toBe("working");
  });

  it("working from the moment its newest run is asked for, one that starts next included", () => {
    expect(chatMark(a, facts({ lastRun: new Map([["t-a", run("t-a", "claimed", 1)]]) }))).toBe("working");
    const asked = run("t-a", "requested", 1);
    const lastRun = new Map([["t-a", asked]]);
    expect(chatMark(a, facts({ lastRun }))).toBe("working");
    expect(chatMark(a, facts({ lastRun, waitsByRun: { [asked.id]: { reason: "" } } }))).toBe("working");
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
        facts({
          lastRun: new Map([["t-a", plain]]),
          waitsByRun: { [plain.id]: { reason: "account_held" } },
        }),
      ),
    ).toBe("held");
    expect(
      chatMark(
        a,
        facts({
          lastRun: new Map([["t-a", plain]]),
          waitsByRun: { [plain.id]: { reason: "paused" } },
        }),
      ),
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

describe("the run that stands for a thread", () => {
  it("is the one at work, before a newer one that waits for it; else the newest", () => {
    const at = [run("t-a", "running", 1), run("t-a", "requested", 2), run("t-b", "running", 3)];
    expect(runOfThread(at, "t-a")).toBe(at[0]);
    expect(runOfThread([run("t-a", "done", 1), at[1] as Run], "t-a")).toBe(at[1]);
  });
});
