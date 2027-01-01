// A chat's conversation as turns (chats/turns.ts): a run and the reply it
// made are one turn, joined by the reply's run_id; a run with no reply yet
// is a turn of its own; a message its agent wrote outside a run is a turn
// with no run; people's messages are messages, the reader's own apart;
// replies follow in order; lines and questions stay where they are; and
// tasks handed off go under the turn whose run made them, else under the
// first reply after them, else at the end.

import { describe, expect, it } from "vitest";
import { buildTimeline, type TimelineSources } from "@/detail/timeline-model";
import { chatTurns, type ChatItem } from "@/chats/turns";
import type { Handoff, Schedule } from "@/types/chats";
import type { FeedEvent, Message } from "@/types/core";
import type { Run } from "@/types/runs";

const NO_ROWS = { comments: {}, attachments: {}, links: {}, relations: {}, decisions: {} };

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

const run = (id: string, seq: number, over: Partial<Run> = {}): Run => ({
  id,
  session_id: "s",
  agent_id: "a1",
  asked_by: "u1",
  thread_id: "th-c1",
  project_id: "p1",
  state: "done",
  reason: "",
  by_agent: false,
  generation: 1,
  attempt: 1,
  changes: 0,
  requested_at: seq * 1000,
  cause_seq: seq,
  updated_seq: seq,
  ...over,
});

const handoff = (id: string, at: number, runId?: string): Handoff => ({
  id,
  thread_id: "th-c1",
  task_id: `t-${id}`,
  run_id: runId,
  how: "created",
  created_at: at * 1000,
  updated_seq: at,
});

function turns(
  sources: Partial<TimelineSources> & { messages?: Message[] },
  handoffs: Handoff[] = [],
  schedules: Schedule[] = [],
) {
  const comments = Object.fromEntries((sources.messages ?? []).map((m) => [m.id, m]));
  const items = buildTimeline(
    { id: "c1", thread_id: "th-c1" },
    { events: [], stored: NO_ROWS, runs: [], decisions: [], comments, ...sources },
  );
  return chatTurns(items, { me: "u1", isAgent: (id) => id.startsWith("a"), handoffs, schedules });
}

/** Each item in a word: "me:m1", "them:m2", "turn:r1+m2[h1]", "turn:r1 (below)" (its reply is further down), "turn:+m3", "line:…", "later[h2]". */
const shape = (items: ChatItem[]) =>
  items.map((item) => {
    switch (item.kind) {
      case "message":
        return `${item.mine ? "me" : "them"}:${item.message.id}`;
      case "turn": {
        const tasks = item.handoffs.length ? `[${item.handoffs.map((h) => h.id).join(",")}]` : "";
        if (item.replyBelow) return `turn:${item.run?.id} (below)${tasks}`;
        return `turn:${item.run?.id ?? ""}${item.reply ? `+${item.reply.id}` : ""}${tasks}`;
      }
      case "question":
        return `question:${item.decision.id}`;
      case "handoffs":
        return `later[${item.handoffs.map((h) => h.id).join(",")}]`;
      case "line":
        return `line:${item.line.kind}`;
      case "goal":
        return `goal:${item.epicId}`;
    }
  });

describe("a chat's turns", () => {
  it("says the reply of a run after the messages it heard as it worked, with the tasks it made", () => {
    const items = turns(
      {
        messages: [
          message("m1", 1),
          message("m2", 3),
          message("m3", 4),
          message("m4", 6),
          message("m5", 7, { author_id: "a1", run_id: "r1" }),
        ],
        runs: [run("r1", 1, { heard_at: 5000 }), run("r2", 6)],
      },
      [handoff("h1", 2, "r1")],
    );
    // m4 came after the last it took: it starts the next run.
    expect(shape(items)).toEqual(["me:m1", "turn:r1 (below)", "me:m2", "me:m3", "turn:+m5[h1]", "me:m4", "turn:r2"]);
  });

  it("does not count what a schedule posted as heard, and keeps a schedule made with the reply", () => {
    const made = { id: "s1", created_by: "a1", created_at: 2000 } as Schedule;
    const items = turns(
      {
        messages: [
          message("m1", 1),
          message("m2", 3),
          message("m3", 4, { schedule_id: "s0" }),
          message("m4", 6, { author_id: "a1", run_id: "r1" }),
        ],
        runs: [run("r1", 1, { heard_at: 5000, claimed_at: 1000, ended_at: 6000 })],
      },
      [],
      [made],
    );
    expect(shape(items)).toEqual(["me:m1", "turn:r1 (below)", "me:m2", "turn:+m4", "me:m3"]);
    expect(items.flatMap((i) => (i.kind === "turn" ? [i.schedules.length] : []))).toEqual([0, 1]);
  });

  it("keeps the reply of a run with its work when it heard nothing written since", () => {
    const items = turns({
      messages: [message("m1", 1), message("m2", 4), message("m3", 5, { author_id: "a1", run_id: "r1" })],
      runs: [run("r1", 1, { heard_at: 2000 })],
    });
    expect(shape(items)).toEqual(["me:m1", "turn:r1+m3", "me:m2"]);
  });

  it("joins a run and the reply it made into one turn, after the message that asked it", () => {
    const items = turns({
      messages: [message("m1", 1), message("m2", 3, { author_id: "a1", run_id: "r1" })],
      runs: [run("r1", 1)],
    });
    expect(shape(items)).toEqual(["me:m1", "turn:r1+m2"]);
  });

  it("makes a run with no reply yet a turn of its own, the live one", () => {
    const items = turns({ messages: [message("m1", 1)], runs: [run("r1", 1, { state: "running" })] });
    expect(shape(items)).toEqual(["me:m1", "turn:r1"]);
  });

  it("keeps turns apart, each with its own reply, in the order they were asked", () => {
    const items = turns({
      messages: [
        message("m1", 1),
        message("m2", 3, { author_id: "a1", run_id: "r1" }),
        message("m3", 4),
        message("m4", 6, { author_id: "a1", run_id: "r2" }),
      ],
      runs: [run("r1", 1), run("r2", 4)],
    });
    expect(shape(items)).toEqual(["me:m1", "turn:r1+m2", "me:m3", "turn:r2+m4"]);
  });

  it("makes a message its agent wrote outside a run a turn with no run, and another person's message not mine", () => {
    const items = turns({
      messages: [message("m1", 1, { author_id: "u2" }), message("m2", 2, { author_id: "a1" })],
    });
    expect(shape(items)).toEqual(["them:m1", "turn:+m2"]);
  });

  it("says whose a turn is when another agent answers than before it", () => {
    const items = turns({
      messages: [message("m1", 1), message("m2", 3, { author_id: "a1", run_id: "r1" }), message("m3", 4)],
      runs: [run("r1", 1), run("r2", 4, { agent_id: "a2" }), run("r3", 6, { agent_id: "a2" })],
    });
    expect(items.flatMap((i) => (i.kind === "turn" ? [[i.run?.id, i.named]] : []))).toEqual([
      ["r1", false],
      ["r2", true],
      ["r3", false],
    ]);
  });

  it("puts a schedule its agent made under the turn at work then, and one a person made under none", () => {
    const schedule = (id: string, by: string, at: number) =>
      ({ id, chat_id: "c1", person_id: "u1", created_by: by, created_at: at * 1000 }) as Schedule;
    const items = turns(
      {
        messages: [message("m1", 1), message("m2", 4)],
        runs: [
          run("r1", 1, { claimed_at: 1500, ended_at: 3000 }),
          run("r2", 4, { claimed_at: 4500, state: "running" }),
        ],
      },
      [],
      [schedule("s1", "a1", 2), schedule("s2", "a1", 9), schedule("s3", "u1", 2)],
    );
    expect(items.flatMap((i) => (i.kind === "turn" ? [[i.run?.id, i.schedules.map((s) => s.id)]] : []))).toEqual([
      ["r1", ["s1"]],
      ["r2", ["s2"]],
    ]);
  });

  it("lets the replies in a thread follow it in order, a reply to a run's reply after its turn", () => {
    const items = turns({
      messages: [
        message("m1", 1),
        message("m2", 3, { author_id: "a1", run_id: "r1" }),
        message("m3", 4, { parent_id: "m2" }),
        message("m4", 5, { parent_id: "m1" }),
      ],
      runs: [run("r1", 1)],
    });
    expect(shape(items)).toEqual(["me:m1", "me:m4", "turn:r1+m2", "me:m3"]);
  });

  it("puts a task under the turn whose run made it, else under the first reply after it, else at the end", () => {
    const items = turns(
      {
        messages: [
          message("m1", 1),
          message("m2", 3, { author_id: "a1", run_id: "r1" }),
          message("m3", 4),
          message("m4", 8, { author_id: "a1", run_id: "r2" }),
        ],
        runs: [run("r1", 1), run("r2", 4)],
      },
      [
        // Made by the second run, whatever its time.
        handoff("h1", 2, "r2"),
        // Made by a run that is not one of the chat's turns: under the first reply at or after it.
        handoff("h2", 5, "r-elsewhere"),
        // No run told: the same.
        handoff("h3", 2),
        // After every reply: at the end, until one comes.
        handoff("h4", 9, "r-elsewhere"),
      ],
    );
    expect(shape(items)).toEqual(["me:m1", "turn:r1+m2[h3]", "me:m3", "turn:r2+m4[h1,h2]", "later[h4]"]);
  });

  it("puts a task under a live run that made it, before its reply comes", () => {
    const items = turns({ messages: [message("m1", 1)], runs: [run("r1", 1, { state: "running" })] }, [
      handoff("h1", 2, "r1"),
    ]);
    expect(shape(items)).toEqual(["me:m1", "turn:r1[h1]"]);
  });

  it("keeps what a task came to and the context reset as lines where they happened", () => {
    const events: FeedEvent[] = [
      {
        seq: 5,
        at: 5000,
        actor_id: "u1",
        change_id: "ch5",
        type: "handoff.updated",
        entity_type: "handoff",
        entity_id: "h1",
        scope_type: "chat",
        scope_id: "c1",
        data: { row: handoff("h1", 2), outcome: { task: "SVA-1", title: "T", outcome: "done" } },
      },
      {
        seq: 6,
        at: 6000,
        actor_id: "u1",
        change_id: "ch6",
        type: "chat.updated",
        entity_type: "chat",
        entity_id: "c1",
        scope_type: "chat",
        scope_id: "c1",
        data: { changes: { context_from_seq: { from: null, to: 6 } } },
      },
    ];
    const items = turns({
      events,
      messages: [message("m1", 1), message("m2", 3, { author_id: "a1", run_id: "r1" }), message("m3", 7)],
      runs: [run("r1", 1)],
    });
    expect(shape(items)).toEqual(["me:m1", "turn:r1+m2", "line:outcome", "line:fresh", "me:m3"]);
  });

  it("shows what the check of a goal found once, under the first reply after it, though its task closed twice", () => {
    const closed = (seq: number): FeedEvent => ({
      seq,
      at: seq * 1000,
      actor_id: "a2",
      change_id: `ch${seq}`,
      type: "handoff.updated",
      entity_type: "handoff",
      entity_id: "h1",
      scope_type: "chat",
      scope_id: "c1",
      data: { row: handoff("h1", 2), outcome: { task: "SVA-1", title: "T", outcome: "done", goal: "e1" } },
    });
    const items = turns({
      events: [closed(2), closed(4)],
      messages: [
        message("m1", 3, { author_id: "a1", run_id: "r1" }),
        message("m2", 5, { author_id: "a1", run_id: "r2" }),
      ],
      runs: [run("r1", 2), run("r2", 4)],
    });
    expect(shape(items).filter((s) => !s.startsWith("line"))).toEqual(["turn:r1+m1", "goal:e1", "turn:r2+m2"]);
  });
});
