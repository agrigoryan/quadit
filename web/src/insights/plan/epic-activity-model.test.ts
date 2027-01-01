// An epic's activity (plan/epic-activity-model.ts): its history in words,
// one actor's changes within a minute on one line, and its comments as
// threads in their place.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import type { Message, FeedEvent, Member, User, Workspace } from "@/types/core";
import { buildActivity } from "@/insights/plan/epic-activity-model";

const ann = { user_id: "u1", role: "owner", name: "Ann", kind: "person", handle: "ann" } as Member;
const bob = { user_id: "u2", role: "member", name: "Bob", kind: "person", handle: "bob" } as Member;

beforeEach(() => {
  // The dates below are of 2026: one of another year is written with its year.
  vi.useFakeTimers({ toFake: ["Date"], now: new Date(2026, 10, 27, 12) });
});
afterEach(() => void vi.useRealTimers());

beforeEach(() => {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: ann,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    members: [ann, bob],
    milestones: [{ id: "m1", epic_id: "e1", name: "Beta", rank: "a", created_at: 0, updated_seq: 1 }],
  });
});

const event = (seq: number, type: string, data: FeedEvent["data"], over: Partial<FeedEvent> = {}): FeedEvent => ({
  seq,
  at: seq * 1000,
  actor_id: "u1",
  change_id: `ch${seq}`,
  type,
  entity_type: type.split(".")[0] ?? "",
  entity_id: "e1",
  scope_type: "epic",
  scope_id: "e1",
  data,
  ...over,
});

const lines = (events: FeedEvent[], comments: Record<string, Message> = {}) =>
  buildActivity("th-e1", events, comments).map((item) => (item.kind === "line" ? item.phrases : item.comment.body));

describe("an epic's activity", () => {
  it("says each change to the epic in words, one actor's within a minute on one line", () => {
    expect(
      lines([
        event(1, "epic.created", {}),
        event(2, "epic.updated", {
          changes: {
            state: { from: "planned", to: "active" },
            lead_id: { from: null, to: "u2" },
            target_on: { from: null, to: "2026-12-20" },
            priority: { from: 0, to: 1 },
            rank: { from: "a", to: "b" },
          },
        }),
      ]),
    ).toEqual([
      [
        "created this epic",
        "set the state to Active",
        "made Bob the lead",
        "set the target date to Dec 20",
        "set the priority to Urgent",
      ],
    ]);
  });

  it("names a milestone's changes, and keeps another actor's and later ones apart", () => {
    const out = lines([
      event(
        1,
        "milestone.updated",
        { changes: { target_on: { from: "2026-12-10", to: "2026-12-12" } } },
        { entity_id: "m1" },
      ),
      event(2, "milestone.deleted", {}, { entity_id: "m1", actor_id: "u2" }),
      event(200, "epic.updated", { changes: { start_on: { from: "2026-12-01", to: null } } }),
    ]);
    expect(out).toEqual([
      ["moved the milestone Beta to Dec 12"],
      ["removed the milestone Beta"],
      ["cleared the start date"],
    ]);
  });

  it("says a milestone moved up or down reordered the milestones, once for moves made together", () => {
    const moved = (seq: number) =>
      event(seq, "milestone.updated", { changes: { rank: { from: "a", to: "c" } } }, { entity_id: "m1" });
    expect(lines([moved(1), moved(2)])).toEqual([["reordered the milestones"]]);
  });

  it("puts each comment thread where it was written, and a new one last", () => {
    const comment = (id: string, created_seq: number, parent_id?: string) =>
      ({
        id,
        thread_id: "th-e1",
        kind: "plain",
        body: id,
        created_at: created_seq,
        created_seq,
        parent_id,
      }) as Message;
    const items = buildActivity(
      "th-e1",
      [
        event(30, "epic.updated", { changes: { name: { from: "Launch", to: "Launch day" } } }),
        event(10, "epic.created", {}),
      ],
      { c1: comment("c1", 20), c2: comment("c2", 25, "c1"), c3: comment("c3", 0) },
    );
    expect(items.map((i) => (i.kind === "line" ? i.phrases[0] : `${i.comment.id}+${i.replies.length}`))).toEqual([
      "created this epic",
      "c1+1",
      "renamed this from “Launch” to “Launch day”",
      "c3+0",
    ]);
  });
});
