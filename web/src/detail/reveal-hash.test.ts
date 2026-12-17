// @vitest-environment jsdom
// Opening a task at a question or comment older than the history read
// (detail/reveal-hash.ts): its history is read back, a page at a time, until
// it holds what made it, and REVEAL_PAGES pages at most.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { queryClient } from "@/data/query";
import { clearStore, loadBootstrap } from "@/data/store";
import { heldHistory, taskKeys } from "@/data/task-detail";
import { readBackTo, REVEAL_PAGES } from "@/detail/reveal-hash";
import type { FeedEvent, Member, User, Workspace } from "@/types/core";

const ev = (seq: number, entity = "t1", type = "task.updated") =>
  ({
    seq,
    at: seq,
    type,
    entity_type: "task",
    entity_id: entity,
    scope_type: "task",
    scope_id: "t1",
    data: {},
  }) as FeedEvent;

/** A page of ten events read back from `before`, the target's among them when it is that old. */
const pageBefore = (before: number, target?: { seq: number; id: string }) => ({
  events: Array.from({ length: 10 }, (_, i) => before - 10 + i).map((seq) =>
    seq === target?.seq ? ev(seq, target.id, "comment.created") : ev(seq),
  ),
  more: before - 10 > 1,
});

beforeEach(() => {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: { user_id: "u1" } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
  });
  queryClient.setQueryData(taskKeys.detail("acme", "t1"), { events: [ev(1000)], earlier: true });
});

afterEach(() => {
  vi.restoreAllMocks();
  queryClient.clear();
});

const beforeOf = (path: string) => Number(/before=(\d+)/.exec(path)?.[1]);

describe("reading back to what an address names", () => {
  it("reads earlier pages until it holds the event that made it, and no further", async () => {
    const read = vi
      .spyOn(api, "get")
      .mockImplementation((path: string) => Promise.resolve(pageBefore(beforeOf(path), { seq: 975, id: "c-old" })));
    await readBackTo("t1", "c-old", () => true);
    expect(read).toHaveBeenCalledTimes(3);
    expect(heldHistory("t1")?.events.some((e) => e.entity_id === "c-old")).toBe(true);
  });

  it("gives up after REVEAL_PAGES pages", async () => {
    const read = vi.spyOn(api, "get").mockImplementation((path: string) => Promise.resolve(pageBefore(beforeOf(path))));
    await readBackTo("t1", "c-gone", () => true);
    expect(read).toHaveBeenCalledTimes(REVEAL_PAGES);
  });

  it("reads nothing when what it names is already held", async () => {
    queryClient.setQueryData(taskKeys.detail("acme", "t1"), {
      events: [ev(999, "c-new", "comment.created"), ev(1000)],
      earlier: true,
    });
    const read = vi.spyOn(api, "get");
    await readBackTo("t1", "c-new", () => true);
    expect(read).not.toHaveBeenCalled();
  });
});
