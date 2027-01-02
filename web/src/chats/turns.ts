// A chat's conversation, from its timeline (detail/timeline-model.ts): what
// people wrote as messages (the reader's own apart), each turn of an agent
// as one (a run, the reply it made, joined by the reply's run_id; or a
// message an agent wrote outside a run), what its tasks came to, another
// agent chosen and the context reset as thin lines, and its questions as cards. Replies in
// a thread follow it in the order they were written: a conversation has
// no threads. What its person wrote to a run at work, and what its agent
// answered meanwhile, stand where they came, and the run's turn goes on
// under each (detail/run-parts.ts): what it did since, and in the end its reply. The
// tasks its agent handed off go under the turn whose run made them (the
// hand-off's run_id), in the part they were made in; one whose run is not a turn here (a
// task made by a task the chat handed off, a run older than what is read)
// under the first reply made at or after it, and one made after every
// reply at the end, until a reply comes. A schedule its agent made goes
// under the turn at work when it was made.

import type { RunPart } from "@/detail/run-parts";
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

/** What was made in a turn, or in a part of one, oldest first. */
export interface Made {
  /** The tasks handed off. */
  handoffs: Handoff[];
  /** The schedules its agent made. */
  schedules: Schedule[];
}

/** A turn going on under a message that came while its run worked. */
export type TurnPart = RunPart & Made;

/** One turn of an agent: a run and its reply, a run with none yet, or a message it wrote outside a run. */
export interface TurnItem extends Made {
  kind: "turn";
  id: string;
  run?: Run;
  reply?: Message;
  /** Its reply is on a question it asked: the question's card says it. */
  repliedOn?: RunBlockItem["repliedOn"];
  /** The run began a new session of its agent's program. */
  newSession: boolean;
  /** The run is made with another provider than the one before it: this one. */
  turnedTo?: string;
  /** Another agent than the turn before it: the turn says whose it is. */
  named: boolean;
  /** The parts it goes on in, under what was said as its run worked: each an item of its own there. */
  more: TurnPart[];
  /** The part its reply is in, 0 for where it begins: the last there is when it was watched, else the last its run knew of. */
  ends: number;
}

export type ChatItem =
  | MessageItem
  | TurnItem
  /** A turn going on here: its part `part`, from 1 (`turn.more[part - 1]`). */
  | { kind: "more"; id: string; turn: TurnItem; part: number }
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

/** The turn whose reply an item of the chat holds, if it does. */
const endOf = (item: ChatItem): TurnItem | undefined =>
  item.kind === "turn" && item.ends === 0
    ? item
    : item.kind === "more" && item.turn.ends === item.part
      ? item.turn
      : undefined;

/** The part of a turn that was under way at a time. */
const partAt = (turn: TurnItem, at: number): Made => turn.more.findLast((part) => part.since <= at) ?? turn;

const newTurn = (item: Pick<TurnItem, "id"> & Partial<TurnItem>): TurnItem => ({
  kind: "turn",
  newSession: false,
  named: false,
  more: [],
  ends: 0,
  handoffs: [],
  schedules: [],
  ...item,
});

/** The timeline's items as the chat's. */
function inTurns(items: readonly TimelineItem[], { me, isAgent }: Pick<Whose, "me" | "isAgent">): ChatItem[] {
  const turnOf = new Map<Run, TurnItem>();
  /** What was said in the thread of a run's reply, by its turn: it follows the reply. */
  const followUps = new Map<TurnItem, ChatItem[]>();
  const asItem = (message: Message): ChatItem =>
    isAgent(message.author_id)
      ? newTurn({ id: `message-${message.id}`, reply: message })
      : { kind: "message", id: message.id, message, mine: message.author_id === me };
  const out = items.flatMap((item): ChatItem[] => {
    switch (item.kind) {
      case "comment":
        return [item.comment, ...item.replies].map(asItem);
      case "run": {
        const { id, run, repliedOn, newSession, turnedTo, ends } = item;
        const more = item.more.map((part) => ({ ...part, handoffs: [], schedules: [] }));
        const turn = newTurn({ id, run, reply: item.reply?.comment, repliedOn, newSession, turnedTo, more, ends });
        turnOf.set(run, turn);
        followUps.set(turn, item.reply?.replies.map(asItem) ?? []);
        return [turn];
      }
      case "more": {
        const turn = turnOf.get(item.of.run);
        return turn ? [{ kind: "more", id: item.id, turn, part: item.part }] : [];
      }
      case "question":
        return [{ kind: "question", id: item.id, decision: item.decision }];
      default:
        return [{ kind: "line", id: item.id, line: item }];
    }
  });
  return out.flatMap((item) => {
    const turn = endOf(item);
    return turn ? [item, ...(followUps.get(turn) ?? [])] : [item];
  });
}

export function chatTurns(timeline: readonly TimelineItem[], { handoffs, schedules, ...whose }: Whose): ChatItem[] {
  const out = inTurns(timeline, whose);

  const turns = out.filter((item): item is TurnItem => item.kind === "turn");
  let last: string | undefined;
  for (const turn of turns) {
    const agent = turn.run?.agent_id ?? turn.reply?.author_id;
    turn.named = last !== undefined && agent !== last;
    last = agent;
  }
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
    if (made) partAt(made, schedule.created_at).schedules.push(schedule);
  }
  const later: Handoff[] = [];
  const sorted = [...handoffs].sort((a, b) => a.created_at - b.created_at || a.id.localeCompare(b.id));
  const replied = turns
    .flatMap((turn) => (turn.reply ? [{ turn, at: turn.reply.created_at }] : []))
    .sort((a, b) => a.at - b.at);
  for (const handoff of sorted) {
    const made = handoff.run_id ? byRun.get(handoff.run_id) : undefined;
    const next = made ? undefined : replied.find(({ at }) => at >= handoff.created_at)?.turn;
    if (made) partAt(made, handoff.created_at).handoffs.push(handoff);
    else if (next) (next.more[next.ends - 1] ?? next).handoffs.push(handoff);
    else later.push(handoff);
  }
  if (later.length > 0) out.push({ kind: "handoffs", id: "handoffs-later", handoffs: later });
  return withGoals(out);
}

/**
 * Puts what each check of a goal found after the turn that reports it, in
 * the part with its reply: the first run after the chat heard of the check,
 * not what its agent says meanwhile. A check closed twice is shown once.
 */
function withGoals(items: ChatItem[]): ChatItem[] {
  let heard: ChatItem[] = [];
  const shown = new Set<string>();
  /** What goes after the reply of a turn. */
  const reported = new Map<TurnItem, ChatItem[]>();
  const out = items.flatMap((item) => {
    if (item.kind === "line" && item.line.kind === "outcome" && item.line.outcome.goal) {
      const { taskId, outcome } = item.line;
      if (!shown.has(taskId))
        heard.push({ kind: "goal", id: `goal-${item.id}`, epicId: outcome.goal as string, taskId });
      shown.add(taskId);
    } else if (item.kind === "turn" && heard.length > 0 && (item.run || item.reply?.run_id)) {
      reported.set(item, heard);
      heard = [];
    }
    const turn = endOf(item);
    return turn ? [item, ...(reported.get(turn) ?? [])] : [item];
  });
  return [...out, ...heard];
}
