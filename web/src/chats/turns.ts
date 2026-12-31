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

import type { FreshItem, LineItem, OutcomeItem, RunBlockItem, TimelineItem } from "@/detail/timeline-model";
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
  /** Its reply is on a question it asked: the question's card says it. */
  repliedOn?: RunBlockItem["repliedOn"];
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
  /** What the check of a whole goal found, under the agent's report of it. */
  | { kind: "goal"; id: string; epicId: string; taskId: string }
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
          repliedOn: item.repliedOn,
          replyBelow: item.replyBelow,
          newSession: item.newSession,
          named: false,
          handoffs: [],
          schedules: [],
        });
        if (!item.replyBelow) item.reply?.replies.forEach(said);
        break;
      case "question":
        out.push({ kind: "question", id: item.id, decision: item.decision });
        break;
      default:
        out.push({ kind: "line", id: item.id, line: item });
    }
  }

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
  return withGoals(out);
}

/** Puts what each check of a goal found after the turn that reports it: the first after the chat heard of the check. A check closed twice is shown once. */
function withGoals(items: ChatItem[]): ChatItem[] {
  const out: ChatItem[] = [];
  let heard: ChatItem[] = [];
  const shown = new Set<string>();
  for (const item of items) {
    out.push(item);
    if (item.kind === "line" && item.line.kind === "outcome" && item.line.outcome.goal) {
      const { taskId, outcome } = item.line;
      if (shown.has(taskId)) continue;
      shown.add(taskId);
      heard.push({ kind: "goal", id: `goal-${item.id}`, epicId: outcome.goal as string, taskId });
    } else if (item.kind === "turn" && !item.replyBelow) {
      out.push(...heard);
      heard = [];
    }
  }
  return [...out, ...heard];
}
