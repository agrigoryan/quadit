// @vitest-environment jsdom
// What an epic's page reads besides the copy (plan/epic-data.ts): its
// contents take out only rows that were gone before they were asked for.

import { renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { applyEvents, clearStore, getState, loadBootstrap } from "@/data/store";
import type { Comment, Epic, FeedEvent, Member, User, Workspace } from "@/types/core";
import { useEpicContents } from "@/insights/plan/epic-data";
import { WithQuery } from "@/test/query";

const EPIC = { id: "e1", project_id: "p1", name: "Launch", state: "active", priority: 0, rank: "a" } as Epic;

const comment = (id: string, seq: number): Comment => ({
  id,
  epic_id: "e1",
  subject_type: "epic",
  subject_id: "e1",
  kind: "comment",
  author_id: "u1",
  body: id,
  created_at: seq,
  created_seq: seq,
  updated_seq: seq,
});

const event = (seq: number, type: string, entityId: string, data: FeedEvent["data"]): FeedEvent => ({
  seq,
  at: seq,
  actor_id: "u1",
  change_id: `ch${seq}`,
  type,
  entity_type: type.split(".")[0] ?? "",
  entity_id: entityId,
  scope_type: "epic",
  scope_id: "e1",
  data,
});

/** A read held open until the test answers it. */
function held<T>() {
  let answer: (value: T) => void = () => {};
  const promise = new Promise<T>((resolve) => (answer = resolve));
  return { promise, answer };
}

beforeEach(() => {
  clearStore();
  loadBootstrap("acme", {
    seq: 10,
    me: { user_id: "u1", role: "owner" } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Live", rank: "a" }],
    epics: [EPIC],
    comments: [comment("gone", 5)],
  });
});

afterEach(() => vi.restoreAllMocks());

describe("an epic's contents", () => {
  it("take out a comment deleted unseen, and keep one that came live while they were read", async () => {
    const contents = held<unknown>();
    vi.spyOn(api, "get").mockImplementation(() => contents.promise);
    const { result } = renderHook(() => useEpicContents("e1"), { wrapper: WithQuery });
    // Written after the server read the epic, heard before its answer came.
    applyEvents([event(11, "comment.created", "new", { row: { ...comment("new", 11) } })], true);
    contents.answer({ epic: EPIC, comments: [], links: [], attachments: [] });
    await waitFor(() => expect(result.current.ready).toBe(true));
    expect(getState().collections.comments.gone).toBeUndefined();
    expect(getState().collections.comments.new).toBeDefined();
  });
});
