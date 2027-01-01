// A chat's conversation, from its timeline (detail/timeline-model.ts): what
// people wrote as messages (the reader's own apart), each turn of an agent
// as one (a run, the reply it made, joined by the reply's run_id; or a
// message an agent wrote outside a run), what its tasks came to, another
// agent chosen and the context reset as thin lines, and its questions as cards. Replies in
// a thread follow it in the order they were written: a conversation has
// no threads. What its person wrote to a run at work, and what its agent
// answered meanwhile, stand where they came, and the run's turn goes on
// under each (TurnPart): what it did since, and in the end its reply. The
// tasks its agent handed off go under the turn whose run made them (the
// hand-off's run_id), in the part they were made in; one whose run is not a turn here (a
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

/** What was made in a turn, or in a part of one, oldest first. */
export interface Made {
  /** The tasks handed off. */
  handoffs: Handoff[];
  /** The schedules its agent made. */
  schedules: Schedule[];
}

/** A turn going on under a message that came while its run worked. */
export interface TurnPart extends Made {
  /** What came since the part before, that message last. */
  after: ChatItem[];
  /** When the message was written: what the run began from then on is this part's. */
  since: number;
  /** The run knew of the message: it took it, or its agent wrote it. */
  known: boolean;
}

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
  /** Another agent than the turn before it: the turn says whose it is. */
  named: boolean;
  /** Where it goes on under what was said as its run worked. */
  more: TurnPart[];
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

/**
 * Whether an item was said to a run, or by its agent, while it worked: what
 * the run does after it goes under it. Not what a schedule posted in the
 * person's name, nor another person's words: those wait for a run of their own.
 */
function saidMeanwhile(item: TimelineItem, run: Run): item is Extract<TimelineItem, { kind: "comment" }> {
  if (item.kind !== "comment" || !run.claimed_at) return false;
  const { author_id, created_at, run_id, schedule_id } = item.comment;
  if (created_at <= run.claimed_at || created_at > (run.ended_at ?? Infinity)) return false;
  return author_id === run.asked_by ? !schedule_id : author_id === run.agent_id && !run_id;
}

/** The timeline's items as the chat's, each run with the parts it goes on in. */
function inTurns(items: readonly TimelineItem[], { me, isAgent }: Pick<Whose, "me" | "isAgent">): ChatItem[] {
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
            more: [],
            handoffs: [],
            schedules: [],
          }
        : { kind: "message", id: message.id, message, mine: message.author_id === me },
    );
  for (let i = 0; i < items.length; i++) {
    const item = items[i] as TimelineItem;
    switch (item.kind) {
      case "comment":
        said(item.comment);
        item.replies.forEach(said);
        break;
      case "run": {
        const { run } = item;
        const more: TurnPart[] = [];
        for (let j = i + 1; j < items.length; j++) {
          const later = items[j] as TimelineItem;
          if (!saidMeanwhile(later, run)) continue;
          const { author_id, created_at } = later.comment;
          more.push({
            after: inTurns(items.slice(i + 1, j + 1), { me, isAgent }),
            since: created_at,
            known: author_id === run.agent_id || created_at <= (run.heard_at ?? 0),
            handoffs: [],
            schedules: [],
          });
          i = j;
        }
        out.push({
          kind: "turn",
          id: item.id,
          run,
          reply: item.reply?.comment,
          repliedOn: item.repliedOn,
          newSession: item.newSession,
          named: false,
          more,
          handoffs: [],
          schedules: [],
        });
        item.reply?.replies.forEach(said);
        break;
      }
      case "question":
        out.push({ kind: "question", id: item.id, decision: item.decision });
        break;
      default:
        out.push({ kind: "line", id: item.id, line: item });
    }
  }
  return out;
}

/** Every turn, in order, those said inside another's among them. */
const turnsIn = (items: readonly ChatItem[]): TurnItem[] =>
  items.flatMap((item) => (item.kind === "turn" ? [item, ...item.more.flatMap((part) => turnsIn(part.after))] : []));

/** The part of a turn that was under way at a time. */
const partAt = (turn: TurnItem, at: number): Made => turn.more.findLast((part) => part.since <= at) ?? turn;

export function chatTurns(timeline: readonly TimelineItem[], { handoffs, schedules, ...whose }: Whose): ChatItem[] {
  // A reply the timeline puts further down is its turn's here, which goes on to there.
  const below = new Set(
    timeline.flatMap((item) => (item.kind === "run" && item.replyBelow && item.reply ? [item.reply.comment.id] : [])),
  );
  const out = inTurns(
    timeline.filter((item) => item.kind !== "comment" || !below.has(item.comment.id)),
    whose,
  );

  const turns = turnsIn(out);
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
  for (const handoff of sorted) {
    const turn =
      (handoff.run_id ? byRun.get(handoff.run_id) : undefined) ??
      turns.find((t) => !!t.reply && t.reply.created_at >= handoff.created_at);
    if (turn) partAt(turn, handoff.created_at).handoffs.push(handoff);
    else later.push(handoff);
  }
  if (later.length > 0) out.push({ kind: "handoffs", id: "handoffs-later", handoffs: later });
  return withGoals(out);
}

/** Puts what each check of a goal found after the turn that reports it: the first after the chat heard of the check. A check closed twice is shown once. */
function withGoals(items: ChatItem[]): ChatItem[] {
  let heard: ChatItem[] = [];
  const shown = new Set<string>();
  const put = (list: ChatItem[]): ChatItem[] =>
    list.flatMap((item) => {
      if (item.kind === "line" && item.line.kind === "outcome" && item.line.outcome.goal) {
        const { taskId, outcome } = item.line;
        if (!shown.has(taskId))
          heard.push({ kind: "goal", id: `goal-${item.id}`, epicId: outcome.goal as string, taskId });
        shown.add(taskId);
        return [item];
      }
      if (item.kind !== "turn") return [item];
      const turn = { ...item, more: item.more.map((part) => ({ ...part, after: put(part.after) })) };
      const reported = heard;
      heard = [];
      return [turn, ...reported];
    });
  return [...put(items), ...heard];
}
