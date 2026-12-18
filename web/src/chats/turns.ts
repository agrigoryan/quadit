// A chat's conversation, from its timeline (detail/timeline-model.ts): what
// people wrote as messages (the reader's own apart), each turn of its agent
// as one (a run, the reply it made, joined by the reply's run_id; or a
// message its agent wrote outside a run), what its tasks came to and a
// session made fresh as thin lines, and its questions as cards. Replies in
// a thread follow it in the order they were written: a conversation has
// no threads. The tasks its agent handed off go under the turn whose run
// made them (the hand-off's run_id); one whose run is not a turn here (a
// task made by a task the chat handed off, a run older than what is read)
// under the first reply made at or after it, and one made after every
// reply at the end, until a reply comes.

import type { FreshItem, LineItem, OutcomeItem, TimelineItem } from "@/detail/timeline-model";
import type { Handoff } from "@/types/chats";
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

/** One turn of the chat's agent: a run and its reply, a run with none yet, or a message it wrote outside a run. */
export interface TurnItem {
  kind: "turn";
  id: string;
  run?: Run;
  reply?: Message;
  /** The run began a new session of its agent's program. */
  newSession: boolean;
  /** The tasks handed off in this turn, oldest first. */
  handoffs: Handoff[];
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
  /** The chat's agent. */
  agentId: string;
  /** The chat's hand-offs. */
  handoffs: readonly Handoff[];
}

export function chatTurns(items: readonly TimelineItem[], { me, agentId, handoffs }: Whose): ChatItem[] {
  const out: ChatItem[] = [];
  const said = (message: Message) =>
    out.push(
      message.author_id === agentId
        ? { kind: "turn", id: `message-${message.id}`, reply: message, newSession: false, handoffs: [] }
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
          handoffs: [],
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

  const turns = out.filter((item): item is TurnItem => item.kind === "turn");
  const byRun = new Map(turns.flatMap((turn) => (turn.run ? [[turn.run.id, turn] as const] : [])));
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
