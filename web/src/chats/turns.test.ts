// A chat's conversation as turns (chats/turns.ts): a run and the reply it
// made are one turn, joined by the reply's run_id; a run with no reply yet
// is a turn of its own; a message its agent wrote outside a run is a turn
// with no run; people's messages are messages, the reader's own apart;
// replies follow in order; lines and questions stay where they are; and
// tasks handed off go under the turn whose run made them, else under the
// first reply after them, else at the end.

import { describe, expect, it } from "vitest";
import { buildTimeline, type TimelineSources } from "@/detail/timeline-model";
import { chatTurns, type ChatItem, type TurnItem } from "@/chats/turns";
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
  watched?: ReadonlySet<string>,
) {
  const comments = Object.fromEntries((sources.messages ?? []).map((m) => [m.id, m]));
  const items = buildTimeline(
    { id: "c1", thread_id: "th-c1" },
    { events: [], stored: NO_ROWS, runs: [], decisions: [], comments, watched, ...sources },
  );
  return chatTurns(items, { me: "u1", isAgent: (id) => id.startsWith("a"), handoffs, schedules });
}

const tasksOf = ({ handoffs }: Pick<TurnItem, "handoffs">) =>
  handoffs.length ? `[${handoffs.map((h) => h.id).join(",")}]` : "";

/**
 * Each item in a word: "me:m1", "them:m2", "turn:r1+m2[h1]", "turn:+m3", "line:…", "later[h2]"; a turn going on under
 * what was said meanwhile is "more:r1[h1]", "more:r1?" under a message its run did not know of.
 */
const shape = (items: ChatItem[]): string[] =>
  items.map((item) => {
    switch (item.kind) {
      case "message":
        return `${item.mine ? "me" : "them"}:${item.message.id}`;
      case "turn":
        return `turn:${item.run?.id ?? ""}${item.reply ? `+${item.reply.id}` : ""}${tasksOf(item)}`;
      case "more": {
        const part = item.turn.more[item.part - 1];
        return `more:${item.turn.run?.id}${part?.known ? "" : "?"}${part ? tasksOf(part) : ""}`;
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
  it("goes on with a run's turn under each message written to it as it worked, with the tasks made since", () => {
    const items = turns(
      {
        messages: [
          message("m1", 1),
          message("m2", 3),
          message("m3", 4),
          message("m4", 6),
          message("m5", 7, { author_id: "a1", run_id: "r1" }),
        ],
        runs: [run("r1", 1, { claimed_at: 1000, heard_at: 5000, ended_at: 7000 }), run("r2", 6)],
      },
      [handoff("h1", 2, "r1"), handoff("h2", 5, "r1")],
    );
    // m4 came after the last it took: it starts the next run.
    expect(shape(items)).toEqual([
      "me:m1",
      "turn:r1+m5[h1]",
      "me:m2",
      "more:r1",
      "me:m3",
      "more:r1[h2]",
      "me:m4",
      "more:r1?",
      "turn:r2",
    ]);
  });

  it("goes on under what its agent wrote as it worked, and not under what came before or after its work", () => {
    const working = { claimed_at: 2000, state: "running" } as const;
    const messages = [message("m1", 1), message("m2", 3), message("m3", 4, { author_id: "a1" })];
    expect(shape(turns({ messages, runs: [run("r1", 1, working)] }))).toEqual([
      "me:m1",
      "turn:r1",
      "me:m2",
      "more:r1?",
      "turn:+m3",
      "more:r1",
    ]);
    const over = run("r1", 1, { claimed_at: 2000, ended_at: 2500 });
    expect(shape(turns({ messages, runs: [over] }))).toEqual(["me:m1", "turn:r1", "me:m2", "turn:+m3"]);
  });

  it("does not go on under what another person wrote as it worked", () => {
    const messages = [message("m1", 1), message("m2", 3, { author_id: "u2" })];
    const items = turns({ messages, runs: [run("r1", 1, { claimed_at: 2000, state: "running" })] });
    expect(shape(items)).toEqual(["me:m1", "turn:r1", "them:m2"]);
  });

  it("goes on with each of two runs under what it heard, whoever wrote between them", () => {
    const items = turns({
      messages: [
        message("m1", 1),
        message("b1", 3, { author_id: "u2" }),
        message("m2", 4),
        message("m3", 5, { author_id: "a1", run_id: "r1" }),
        message("b2", 7, { author_id: "u2" }),
        message("m4", 8, { author_id: "a1", run_id: "r2" }),
      ],
      runs: [
        run("r1", 1, { claimed_at: 2000, ended_at: 5000 }),
        run("r2", 3, { asked_by: "u2", claimed_at: 6000, ended_at: 8000, heard_at: 7000, requested_at: 5000 }),
      ],
    });
    expect(shape(items)).toEqual([
      ...["me:m1", "turn:r1+m3", "them:b1", "turn:r2+m4", "me:m2", "more:r1?", "them:b2", "more:r2"],
    ]);
  });

  it("keeps a task no turn made where it is as the reply of a run comes, under what was said first after it", () => {
    const messages = [message("m1", 1), message("m2", 4), message("m3", 5, { author_id: "a1" })];
    const made = [handoff("h1", 3, "r-elsewhere")];
    const working = run("r1", 1, { claimed_at: 2000, heard_at: 4000, state: "running" });
    const order = ["me:m1", "turn:r1", "me:m2", "more:r1", "turn:+m3[h1]", "more:r1"];
    expect(shape(turns({ messages, runs: [working] }, made))).toEqual(order);
    const reply = message("m4", 8, { author_id: "a1", run_id: "r1" });
    const replied = turns(
      { messages: [...messages, reply], runs: [{ ...working, state: "done", ended_at: 8000 }] },
      made,
    );
    expect(shape(replied)).toEqual(order.map((s) => (s === "turn:r1" ? "turn:r1+m4" : s)));
  });

  it("goes on under a reply in a thread, and under a message the server has not placed yet while it works", () => {
    const thread = [message("m1", 1), message("b1", 3, { author_id: "u2" }), message("m2", 4, { parent_id: "b1" })];
    const working = run("r1", 1, { claimed_at: 2000, state: "running" });
    expect(shape(turns({ messages: thread, runs: [working] }))).toEqual([
      ...["me:m1", "turn:r1", "them:b1", "me:m2", "more:r1?"],
    ]);
    // Its time is this computer's, until the server's comes.
    const sent = { ...message("m2", 3), created_seq: undefined } as unknown as Message;
    const items = turns({ messages: [message("m1", 1), sent], runs: [working] });
    expect(shape(items)).toEqual(["me:m1", "turn:r1", "me:m2", "more:r1?"]);
  });

  it("keeps what was said in the thread of its reply after the reply, and a thread one place to go on from", () => {
    const messages = [
      message("m1", 1),
      message("m2", 3),
      message("m3", 5, { parent_id: "m2" }),
      message("m4", 7, { author_id: "a1", run_id: "r1" }),
      message("m5", 8, { parent_id: "m4" }),
    ];
    const items = turns({ messages, runs: [run("r1", 1, { claimed_at: 2000, heard_at: 5000, ended_at: 7000 })] });
    expect(shape(items)).toEqual(["me:m1", "turn:r1+m4", "me:m2", "me:m3", "more:r1", "me:m5"]);
    expect(items.flatMap((i) => (i.kind === "turn" ? i.more.map((part) => part.since) : []))).toEqual([3000]);
  });

  it("ends a turn that was watched in its last part, one opened later in the last its run knew of", () => {
    const sources = { messages: [message("m1", 1), message("m2", 3)], runs: [run("r1", 1, { claimed_at: 2000 })] };
    const ends = (items: ChatItem[]) => items.flatMap((i) => (i.kind === "turn" ? [i.ends] : []));
    expect(ends(turns(sources))).toEqual([0]);
    expect(ends(turns(sources, [], [], new Set(["r1"])))).toEqual([1]);
  });

  it("does not go on under what a schedule posted, and keeps a schedule in the part it was made in", () => {
    const made = (id: string, created_at: number) => ({ id, created_by: "a1", created_at }) as Schedule;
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
      [made("s1", 2000), made("s2", 5000)],
    );
    expect(shape(items)).toEqual(["me:m1", "turn:r1+m4", "me:m2", "more:r1", "me:m3"]);
    expect(
      items.flatMap((i) => (i.kind === "turn" ? [i, ...i.more].map((part) => part.schedules.map((s) => s.id)) : [])),
    ).toEqual([["s1"], ["s2"]]);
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

  it("puts what the check of a goal found under the report of it, not under what its agent said meanwhile", () => {
    const closed: FeedEvent = {
      seq: 2,
      at: 2000,
      actor_id: "a2",
      change_id: "ch2",
      type: "handoff.updated",
      entity_type: "handoff",
      entity_id: "h1",
      scope_type: "chat",
      scope_id: "c1",
      data: { row: handoff("h1", 1), outcome: { task: "SVA-1", title: "T", outcome: "done", goal: "e1" } },
    };
    const items = turns({
      events: [closed],
      messages: [
        message("m2", 4),
        message("m3", 5, { author_id: "a1" }),
        message("m4", 6),
        message("m5", 7, { author_id: "a1", run_id: "r1" }),
      ],
      runs: [run("r1", 2, { claimed_at: 3000, heard_at: 4000, ended_at: 7000 })],
    });
    expect(shape(items)).toEqual([
      ...["line:outcome", "turn:r1+m5", "me:m2", "more:r1", "turn:+m3", "more:r1", "goal:e1", "me:m4", "more:r1?"],
    ]);
  });
});
