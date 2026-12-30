// A chat's conversation, from its timeline (detail/timeline-model.ts): what
// people wrote as messages (the reader's own apart), each turn of an agent
// as one (a run, the reply it made, joined by the reply's run_id; or a
// message an agent wrote outside a run), what its tasks came to, another
// agent chosen and the context reset as thin lines, and its questions as cards. Replies in
// a thread follow it in the order they were written: a conversation has
// no threads. A run that heard messages as it worked says its reply after
// them, not above them with its work. The tasks its agent handed off go under the turn whose run
// made them (the hand-off's run_id); one whose run is not a turn here (a
// task made by a task the chat handed off, a run older than what is read)
// under the first reply made at or after it, and one made after every
// reply at the end, until a reply comes. A schedule its agent made goes
// under the turn at work when it was made.

import type { FreshItem, LineItem, OutcomeItem, TimelineItem } from "@/detail/timeline-model";
import type { Handoff, Schedule } from "@/types/chats";
import type { Decision, Message } from "@/types/core";
import type { Run } from "@/types/runs";

/** A thin line in the conversation: something that happened around it. */
export type ChatLine = LineItem | FreshItem | OutcomeItem;

/** A person's message: the reader's own (`mine`) or someone else's. */
export interface MessageItem {
  kind: "message";
  id: string;
  message: Message;
  mine: boolean;
}

/** One turn of an agent: a run and its reply, a run with none yet, or a message it wrote outside a run. */
export interface TurnItem {
  kind: "turn";
  id: string;
  run?: Run;
  reply?: Message;
  /** The reply is said further down, after what the run heard: here is its work alone. */
  replyBelow?: boolean;
  /** The run began a new session of its agent's program. */
  newSession: boolean;
  /** Another agent than the turn before it: the turn says whose it is. */
  named: boolean;
  /** The tasks handed off in this turn, oldest first. */
  handoffs: Handoff[];
  /** The schedules its agent made in this turn. */
  schedules: Schedule[];
}

export type ChatItem =
  | MessageItem
  | TurnItem
  | { kind: "line"; id: string; line: ChatLine }
  | { kind: "question"; id: string; decision: Decision }
  /** Tasks handed off after the last reply: shown at the end until a reply comes. */
  | { kind: "handoffs"; id: string; handoffs: Handoff[] };

interface Whose {
  /** The reader. */
  me: string;
  /** Whether a member is an agent: the one that answers in a chat may have changed. */
  isAgent: (userId: string) => boolean;
  /** The chat's hand-offs. */
  handoffs: readonly Handoff[];
  /** The chat's schedules. */
  schedules: readonly Schedule[];
}

/**
 * Moves the reply of each run that heard messages as it worked after the
 * last of them (heard_at is when that one was written), as a turn of its own.
 * What a schedule posts is never heard so: it waits for a run of its own.
 */
function repliesAfterWhatWasHeard(items: ChatItem[]) {
  for (let i = items.length - 1; i >= 0; i--) {
    const turn = items[i];
    if (turn?.kind !== "turn" || !turn.run?.heard_at || !turn.reply) continue;
    const { heard_at: heardAt } = turn.run;
    const heard = items.findLastIndex(
      (item, at) =>
        at > i && item.kind === "message" && !item.message.schedule_id && item.message.created_at <= heardAt,
    );
    if (heard < 0) continue;
    turn.replyBelow = true;
    items.splice(heard + 1, 0, {
      kind: "turn",
      id: `message-${turn.reply.id}`,
      reply: turn.reply,
      newSession: false,
      named: false,
      handoffs: [],
      schedules: [],
    });
  }
}

export function chatTurns(items: readonly TimelineItem[], { me, isAgent, handoffs, schedules }: Whose): ChatItem[] {
  const out: ChatItem[] = [];
  const said = (message: Message) =>
    out.push(
      isAgent(message.author_id)
        ? {
            kind: "turn",
            id: `message-${message.id}`,
            reply: message,
            newSession: false,
            named: false,
            handoffs: [],
            schedules: [],
          }
        : { kind: "message", id: message.id, message, mine: message.author_id === me },
    );
  for (const item of items) {
    switch (item.kind) {
      case "comment":
        said(item.comment);
        item.replies.forEach(said);
        break;
      case "run":
        out.push({
          kind: "turn",
          id: item.id,
          run: item.run,
          reply: item.reply?.comment,
          newSession: item.newSession,
          named: false,
          handoffs: [],
          schedules: [],
        });
        item.reply?.replies.forEach(said);
        break;
      case "question":
        out.push({ kind: "question", id: item.id, decision: item.decision });
        break;
      default:
        out.push({ kind: "line", id: item.id, line: item });
    }
  }

  repliesAfterWhatWasHeard(out);
  const turns = out.filter((item): item is TurnItem => item.kind === "turn");
  let last: string | undefined;
  for (const turn of turns) {
    const agent = turn.run?.agent_id ?? turn.reply?.author_id;
    turn.named = last !== undefined && agent !== last;
    last = agent;
  }
  // By the reply's run too, and the later one counts: the tasks a run made go under its reply.
  const byRun = new Map(
    turns.flatMap((turn) => {
      const run = turn.run?.id ?? turn.reply?.run_id;
      return run ? [[run, turn] as const] : [];
    }),
  );
  for (const schedule of schedules) {
    const made = turns.find(
      ({ run }) =>
        run?.agent_id === schedule.created_by &&
        (run.claimed_at ?? Infinity) <= schedule.created_at &&
        schedule.created_at <= (run.ended_at ?? Infinity),
    );
    if (made?.run) byRun.get(made.run.id)?.schedules.push(schedule);
  }
  const later: Handoff[] = [];
  const sorted = [...handoffs].sort((a, b) => a.created_at - b.created_at || a.id.localeCompare(b.id));
  for (const handoff of sorted) {
    const turn =
      (handoff.run_id ? byRun.get(handoff.run_id) : undefined) ??
      turns.find((t) => !!t.reply && t.reply.created_at >= handoff.created_at);
    if (turn) turn.handoffs.push(handoff);
    else later.push(handoff);
  }
  if (later.length > 0) out.push({ kind: "handoffs", id: "handoffs-later", handoffs: later });
  return out;
}
