// A task's timeline as the conversation (detail/timeline-model.ts): a run's
// block at the place it was asked (after the comment or the assignment that
// asked it, else where it was made), its reply inside it, a new session
// said where one began, and where a person asked for one; a question's
// card where it was asked, in place of
// the line that asked it; and lines that do not join across a block.

import { beforeEach, describe, expect, it } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import type { Message, Decision, FeedEvent, Member, User, Workspace } from "@/types/core";
import type { Run } from "@/types/runs";
import { buildTimeline, type TimelineItem, type TimelineSources } from "@/detail/timeline-model";

const NO_ROWS = { comments: {}, attachments: {}, links: {}, relations: {}, decisions: {} };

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
    body: id,
    created_at: seq * 1000,
    created_seq: seq,
    ...over,
  }) as Message;

const run = (id: string, over: Partial<Run> = {}): Run => ({
  id,
  session_id: "conv",
  agent_id: "a1",
  thread_id: "th1",
  project_id: "p1",
  state: "done",
  reason: "",
  by_agent: false,
  generation: 1,
  attempt: 1,
  changes: 0,
  requested_at: 1000,
  updated_seq: 1,
  ...over,
});

const question = (id: string, over: Partial<Decision> = {}): Decision =>
  ({
    id,
    thread_id: "th1",
    kind: "choice",
    question: `Q ${id}`,
    state: "open",
    created_by: "a1",
    rank: id,
    created_at: 1000,
    ...over,
  }) as Decision;

function timeline(sources: Partial<TimelineSources>): TimelineItem[] {
  return buildTimeline(
    { id: "t1", thread_id: "th1" },
    { events: [], comments: {}, stored: NO_ROWS, runs: [], decisions: [], ...sources },
  );
}

/** Each item by what it is: "comment:c1", "run:r1", "on:r1" where the run goes on ("on:r1+reply" with its reply), "question:d1", or a line's words. */
const said = (items: TimelineItem[]) =>
  items.map((item) =>
    item.kind === "comment"
      ? `comment:${item.comment.id}`
      : item.kind === "run"
        ? `run:${item.run.id}`
        : item.kind === "more"
          ? `on:${item.of.run.id}${item.part === item.of.ends && item.of.reply ? "+reply" : ""}`
          : item.kind === "question"
            ? `question:${item.decision.id}`
            : item.kind === "fresh"
              ? `fresh:${item.agentId}`
              : item.kind === "outcome"
                ? `outcome:${item.outcome.task}:${item.outcome.outcome}`
                : item.phrases.join(", "),
  );

beforeEach(() => {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: { user_id: "u1", handle: "ann", name: "Ann", kind: "person" } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    members: [
      { user_id: "u1", handle: "ann", name: "Ann", kind: "person" },
      { user_id: "a1", handle: "ada", name: "Ada", kind: "agent" },
    ],
    projects: [{ id: "p1", key: "SVA", name: "Live", rank: "a" }],
    tasks: [
      {
        id: "t1",
        thread_id: "th1",
        project_id: "p1",
        number: 1,
        key: "SVA-1",
        title: "Boss",
        status_id: "s1",
        priority: 0,
      },
    ],
  });
});

describe("buildTimeline", () => {
  it("tells of a chat's own row who answers there now and where its context was reset, nothing else", () => {
    const events = [
      ev(10, "chat.created", { entity_type: "chat" }),
      ev(11, "chat.updated", { data: { changes: { agent_id: { from: "a1", to: "u1" } } } }),
      ev(12, "chat.updated", { data: { changes: { context_from_seq: { from: null, to: 12 } } } }),
      ev(13, "chat.updated", { data: { changes: { activity_seq: { from: 12, to: 13 } } } }),
    ];
    const items = timeline({ events });
    // The reset names no agent: it is for whichever answers there.
    expect(said(items)).toEqual(["chose Ann to answer here", "fresh:undefined"]);
  });

  it("puts a run's block just after the comment that asked it, before what came next", () => {
    const events = [
      ev(10, "message.created", { entity_id: "c1" }),
      ev(11, "run.created", { entity_id: "r1" }),
      ev(12, "message.created", { entity_id: "c2" }),
    ];
    const items = timeline({
      events,
      comments: { c1: comment("c1", 10), c2: comment("c2", 12) },
      runs: [run("r1", { cause_seq: 10, requested_at: 10_500 })],
    });
    expect(said(items)).toEqual(["comment:c1", "run:r1", "comment:c2"]);
  });

  it("puts a run asked by an assignment just after the line that says so", () => {
    const events = [
      ev(5, "task.created"),
      ev(20, "task.updated", { data: { changes: { assignee_id: { from: null, to: "a1" } } } }),
      ev(30, "message.created", { entity_id: "c1" }),
    ];
    const items = timeline({
      events,
      comments: { c1: comment("c1", 30) },
      runs: [run("r1", { cause_seq: 20, cause_type: "assigned", requested_at: 20_000 })],
    });
    expect(said(items)).toEqual(["created this task", "assigned this to @ada", "run:r1", "comment:c1"]);
  });

  it("puts a run with no cause where it was made: by its own event, else by when it was asked", () => {
    const events = [ev(10, "message.created", { entity_id: "c1" }), ev(12, "message.created", { entity_id: "c2" })];
    const comments = { c1: comment("c1", 10), c2: comment("c2", 12) };
    expect(
      said(
        timeline({
          events: [...events, ev(11, "run.created", { entity_id: "r1" })].sort((a, b) => a.seq - b.seq),
          comments,
          runs: [run("r1")],
        }),
      ),
    ).toEqual(["comment:c1", "run:r1", "comment:c2"]);
    expect(said(timeline({ events, comments, runs: [run("r1", { requested_at: 11_000 })] }))).toEqual([
      "comment:c1",
      "run:r1",
      "comment:c2",
    ]);
  });

  it("keeps a run after its cause when the cause is past the history read, and one with none after the comments before it", () => {
    // The history read stops at seq 12; c3 (seq 600) came live, and a run it asked for, and one asked later with no cause.
    const events = [ev(10, "message.created", { entity_id: "c1" }), ev(12, "message.created", { entity_id: "c2" })];
    const comments = { c1: comment("c1", 10), c2: comment("c2", 12), c3: comment("c3", 600) };
    const items = timeline({
      events,
      comments,
      runs: [run("asked", { cause_seq: 600, requested_at: 600_500 }), run("later", { requested_at: 601_000 })],
    });
    expect(said(items)).toEqual(["comment:c1", "comment:c2", "comment:c3", "run:asked", "run:later"]);
  });

  it("orders runs one comment asked for alike on every load: by when each was made, then by id", () => {
    const events = [
      ev(10, "message.created", { entity_id: "c1" }),
      ev(11, "run.created", { entity_id: "rb" }),
      ev(12, "run.created", { entity_id: "ra" }),
    ];
    const runs = [
      run("ra", { cause_seq: 10, requested_at: 10_000 }),
      run("rb", { cause_seq: 10, requested_at: 10_000 }),
    ];
    const comments = { c1: comment("c1", 10) };
    expect(said(timeline({ events, comments, runs }))).toEqual(["comment:c1", "run:rb", "run:ra"]);
    expect(said(timeline({ events, comments, runs: runs.toReversed() }))).toEqual(["comment:c1", "run:rb", "run:ra"]);
    // Neither made in the history read: by id.
    expect(said(timeline({ events: events.slice(0, 1), comments, runs: runs.toReversed() }))).toEqual([
      "comment:c1",
      "run:ra",
      "run:rb",
    ]);
  });

  it("puts a run's reply inside its block, and leaves a reply whose run is not known as a message", () => {
    const events = [ev(10, "message.created", { entity_id: "c1" }), ev(14, "message.created", { entity_id: "reply" })];
    const reply = comment("reply", 14, { author_id: "a1", run_id: "r1" });
    const answer = comment("answer", 15, { parent_id: "reply" });
    const items = timeline({
      events,
      comments: { c1: comment("c1", 10), reply, answer },
      runs: [run("r1", { cause_seq: 10 })],
    });
    expect(said(items)).toEqual(["comment:c1", "run:r1"]);
    const block = items[1];
    expect(block?.kind === "run" && block.reply).toEqual({ comment: reply, replies: [answer] });

    const alone = timeline({ events, comments: { c1: comment("c1", 10), reply }, runs: [] });
    expect(said(alone)).toEqual(["comment:c1", "comment:reply"]);
  });

  it("puts the reply of a run after the messages its person wrote to it as it worked, and those alone", () => {
    const reply = comment("reply", 15, { author_id: "a1", run_id: "r1" });
    const answer = comment("answer", 16, { parent_id: "reply" });
    const sources = {
      events: [10, 12, 13, 14, 15].map((seq, i) =>
        ev(seq, "message.created", { entity_id: ["c1", "heard", "other", "later", "reply"][i] }),
      ),
      comments: {
        c1: comment("c1", 10),
        heard: comment("heard", 12),
        other: comment("other", 13, { author_id: "u2" }),
        later: comment("later", 14),
        reply,
        answer,
      },
    };
    const at = (id: "heard" | "other") => sources.comments[id].created_at;
    const heardOne = run("r1", { asked_by: "u1", cause_seq: 10, claimed_at: 11_000, heard_at: at("other") });
    const items = timeline({ ...sources, runs: [heardOne] });
    expect(said(items)).toEqual([
      "comment:c1",
      "run:r1",
      "comment:heard",
      "on:r1+reply",
      "comment:other",
      "comment:later",
      "on:r1",
    ]);
    expect(items[1]).toMatchObject({ kind: "run", reply: { comment: reply, replies: [answer] } });
    // Seen at work, its reply stays where its last words were said: under the last message, heard or not.
    expect(said(timeline({ ...sources, runs: [heardOne], watched: new Set(["r1"]) }))).toEqual([
      "comment:c1",
      "run:r1",
      "comment:heard",
      "on:r1",
      "comment:other",
      "comment:later",
      "on:r1+reply",
    ]);
  });

  it("puts the reply of a run after what its agent answered as it worked", () => {
    const sources = {
      events: [10, 12, 13, 14, 15, 16].map((seq, i) =>
        ev(seq, "message.created", { entity_id: ["c1", "heard", "answer", "later", "reply", "next"][i] }),
      ),
      comments: {
        c1: comment("c1", 10),
        heard: comment("heard", 12),
        answer: comment("answer", 13, { author_id: "a1" }),
        later: comment("later", 14),
        reply: comment("reply", 15, { author_id: "a1", run_id: "r1" }),
        // Written after the run's reply, by a run of its own.
        next: comment("next", 16, { author_id: "a1" }),
      },
    };
    const heard = {
      asked_by: "u1",
      agent_id: "a1",
      cause_seq: 10,
      claimed_at: 11_000,
      heard_at: sources.comments.heard.created_at,
      ended_at: 15_000,
    };
    expect(said(timeline({ ...sources, runs: [run("r1", heard)] }))).toEqual([
      "comment:c1",
      "run:r1",
      "comment:heard",
      "on:r1",
      "comment:answer",
      "on:r1+reply",
      "comment:later",
      "on:r1",
      "comment:next",
    ]);
    // The next run, asked by what was written before that answer, follows it, the reply there yet or not.
    const between = {
      events: sources.events,
      comments: {
        ...sources.comments,
        answer: comment("answer", 14, { author_id: "a1" }),
        later: comment("later", 13, { author_id: "u2" }),
      },
    };
    between.events = [10, 12, 13, 14, 15].map((seq, i) =>
      ev(seq, "message.created", { entity_id: ["c1", "heard", "later", "answer", "reply"][i] }),
    );
    const next = run("r2", { asked_by: "u2", agent_id: "a1", cause_seq: 13, requested_at: 99_000 });
    const order = ["comment:c1", "run:r1", "comment:heard", "on:r1", "comment:later", "comment:answer"];
    const { next: _, ...replied } = between.comments;
    expect(said(timeline({ events: between.events, comments: replied, runs: [run("r1", heard), next] }))).toEqual([
      ...order,
      "on:r1+reply",
      "run:r2",
    ]);
    const { reply: __, ...working } = replied;
    expect(said(timeline({ events: between.events, comments: working, runs: [run("r1", heard), next] }))).toEqual([
      ...order,
      "on:r1",
      "run:r2",
    ]);
  });

  it("puts the next run after all of one seen at work, a message it did not hear among it", () => {
    const sources = {
      events: [10, 12, 14].map((seq, i) => ev(seq, "message.created", { entity_id: ["c1", "other", "late"][i] })),
      comments: { c1: comment("c1", 10), other: comment("other", 12, { author_id: "u2" }), late: comment("late", 14) },
      runs: [
        run("r1", { asked_by: "u1", cause_seq: 10, claimed_at: 11_000, ended_at: 15_000 }),
        run("r2", { asked_by: "u2", cause_seq: 12, requested_at: 12_000, state: "requested" }),
      ],
    };
    expect(said(timeline(sources))).toEqual([
      "comment:c1",
      "run:r1",
      "comment:other",
      "run:r2",
      "comment:late",
      "on:r1",
    ]);
    expect(said(timeline({ ...sources, watched: new Set(["r1"]) }))).toEqual([
      "comment:c1",
      "run:r1",
      "comment:other",
      "comment:late",
      "on:r1",
      "run:r2",
    ]);
  });

  it("puts a run after all its person had written when it started, and where it was asked until then", () => {
    const sources = {
      events: [10, 12, 14, 15].map((seq, i) =>
        ev(seq, "message.created", { entity_id: ["c1", "waited", "since", "reply"][i] }),
      ),
      comments: {
        c1: comment("c1", 10),
        waited: comment("waited", 12),
        since: comment("since", 14),
        reply: comment("reply", 15, { author_id: "a1", run_id: "r1" }),
      },
    };
    const started = { asked_by: "u1", cause_seq: 10, claimed_at: sources.comments.waited.created_at + 1 };
    const items = timeline({ ...sources, runs: [run("r1", started)] });
    expect(said(items)).toEqual(["comment:c1", "comment:waited", "run:r1", "comment:since", "on:r1"]);
    expect(items[2]).toMatchObject({ kind: "run", reply: { comment: sources.comments.reply } });
    const waiting = timeline({ ...sources, runs: [run("r1", { ...started, claimed_at: undefined })] });
    expect(said(waiting)).toEqual(["comment:c1", "run:r1", "comment:waited", "comment:since"]);
  });

  it("says a new session began where a run's generation is not the one before it in its session", () => {
    const items = timeline({
      runs: [
        run("r1", { requested_at: 1000, generation: 1, accepted_at: 1100 }),
        run("r2", { requested_at: 2000, generation: 1, accepted_at: 2100 }),
        // Queued, and one that never started: no session yet (generation 0), said nothing and changing nothing.
        run("queued", { requested_at: 2500, generation: 0, state: "not_started" }),
        run("r3", { requested_at: 3000, generation: 2, accepted_at: 3100 }),
        run("r4", { requested_at: 3500, generation: 2, accepted_at: 3600 }),
        run("other", { requested_at: 4000, generation: 7, session_id: "conv2", accepted_at: 4100 }),
        run("waiting", { requested_at: 5000, generation: 0, state: "requested" }),
      ],
    });
    expect(items.map((item) => item.kind === "run" && item.newSession)).toEqual([
      false,
      false,
      false,
      true,
      false,
      false,
      false,
    ]);
  });

  it("says where its agent goes on with another provider, and back, in place of a new session", () => {
    const items = timeline({
      runs: [
        run("r1", { requested_at: 1000, generation: 1, accepted_at: 1100, program: "claude" }),
        run("r2", { requested_at: 2000, generation: 2, accepted_at: 2100, program: "codex" }),
        run("r3", { requested_at: 3000, generation: 2, accepted_at: 3100, program: "codex" }),
        run("r4", { requested_at: 4000, generation: 3, accepted_at: 4100, program: "claude" }),
      ],
    });
    const runs = items.filter((item) => item.kind === "run");
    expect(runs.map((item) => item.turnedTo)).toEqual([undefined, "codex", undefined, "claude"]);
    expect(runs.some((item) => item.newSession)).toBe(false);
  });

  it("puts a retry where it was asked again, after a new session asked since, and says no new session twice", () => {
    const items = timeline({
      events: [
        ev(10, "message.created", { entity_id: "c1" }),
        ev(11, "run.created", { entity_type: "run", entity_id: "r1" }),
        ev(20, "session.fresh", {
          entity_type: "session",
          entity_id: "conv",
          data: { id: "conv", agent_id: "a1" },
        }),
        ev(30, "run.created", { entity_type: "run", entity_id: "again" }),
      ],
      comments: { c1: comment("c1", 10) },
      runs: [
        run("r1", { cause_seq: 10, generation: 1, accepted_at: 1100, state: "failed" }),
        run("again", { cause_seq: 10, retry_of: "r1", requested_at: 30_000, generation: 2, accepted_at: 30_100 }),
      ],
    });
    expect(said(items)).toEqual(["comment:c1", "run:r1", "fresh:a1", "run:again"]);
    expect(items.map((item) => item.kind === "run" && item.newSession)).toEqual([false, false, false, false]);
  });

  it("puts a new session a person asked for where they asked, and does not say it again at the run that began it", () => {
    const fresh = ev(20, "session.fresh", {
      entity_type: "session",
      entity_id: "conv",
      data: { id: "conv", agent_id: "a1" },
    });
    const items = timeline({
      events: [ev(10, "message.created", { entity_id: "c1" }), fresh, ev(30, "message.created", { entity_id: "c2" })],
      comments: { c1: comment("c1", 10), c2: comment("c2", 30) },
      runs: [
        run("r1", { cause_seq: 10, generation: 1, accepted_at: 1100 }),
        run("r2", { cause_seq: 30, requested_at: 30_000, generation: 2, accepted_at: 30_100 }),
        // Another agent's session began anew by itself: said at its run.
        run("other", {
          cause_seq: 30,
          requested_at: 31_000,
          session_id: "conv2",
          generation: 1,
          accepted_at: 31_100,
        }),
        run("other2", {
          cause_seq: 30,
          requested_at: 32_000,
          session_id: "conv2",
          generation: 2,
          accepted_at: 32_100,
        }),
      ],
    });
    expect(said(items)).toEqual([
      "comment:c1",
      "run:r1",
      "fresh:a1",
      "comment:c2",
      "run:r2",
      "run:other",
      "run:other2",
    ]);
    const fromHere = items[2];
    expect(fromHere?.kind === "fresh" && fromHere.actorId).toBe("u1");
    expect(items.map((item) => item.kind === "run" && item.newSession)).toEqual([
      false,
      false,
      false,
      false,
      false,
      false,
      true,
    ]);
  });

  it("puts a question's card where it was asked, in place of the line that asked it", () => {
    const d1 = question("d1");
    const events = [
      ev(10, "message.created", { entity_id: "c1" }),
      ev(11, "decision.opened", { entity_id: "d1", actor_id: "a1", data: { row: { ...d1 } } }),
      ev(12, "message.created", { entity_id: "c2" }),
    ];
    const items = timeline({ events, comments: { c1: comment("c1", 10), c2: comment("c2", 12) }, decisions: [d1] });
    expect(said(items)).toEqual(["comment:c1", "question:d1", "comment:c2"]);
  });

  it("keeps the line of a question that is gone, and puts one asked before the history where it was made", () => {
    const gone = question("gone");
    const early = question("early", { created_at: 10_500 });
    const events = [
      ev(10, "message.created", { entity_id: "c1" }),
      ev(11, "decision.opened", { entity_id: "gone", actor_id: "a1", data: { row: { ...gone } } }),
      ev(12, "message.created", { entity_id: "c2" }),
    ];
    const items = timeline({ events, comments: { c1: comment("c1", 10), c2: comment("c2", 12) }, decisions: [early] });
    expect(said(items)).toEqual(["comment:c1", "question:early", "asked: Q gone", "comment:c2"]);
  });

  it("does not join one actor's changes across a run's block", () => {
    const events = [
      ev(10, "task.updated", { data: { changes: { priority: { from: 0, to: 1 } } } }),
      ev(11, "task.updated", { data: { changes: { assignee_id: { from: null, to: "a1" } } } }),
      ev(12, "task.updated", { data: { changes: { priority: { from: 1, to: 2 } } } }),
    ];
    const items = timeline({ events, runs: [run("r1", { cause_seq: 11 })] });
    expect(items.map((item) => item.kind)).toEqual(["line", "run", "line"]);
  });
});
