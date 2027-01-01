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
import { isOpenRun, type Run } from "@/types/runs";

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
  /** The message's id. */
  under: string;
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
  /** The runs the reader saw at work: what they did stays under the messages it was drawn under. */
  watched?: ReadonlySet<string>;
}

/** A message just written here has the time of this computer until the server has placed it. */
const isPlaced = (message: Message) => (message as { created_seq?: number }).created_seq !== undefined;

/**
 * Whether a message was said to a run, or by its agent, while it worked:
 * what the run does after it goes under it. Not what a schedule posted in
 * the person's name, nor another person's words: those wait for a run of
 * their own.
 */
function saidMeanwhile(message: Message, run: Run): boolean {
  const { author_id, created_at, run_id, schedule_id } = message;
  if (!run.claimed_at) return false;
  const meanwhile = isPlaced(message)
    ? created_at > run.claimed_at && created_at <= (run.ended_at ?? Infinity)
    : isOpenRun(run);
  return meanwhile && (author_id === run.asked_by ? !schedule_id : author_id === run.agent_id && !run_id);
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

/** The timeline's items as the chat's, each run going on under what was said to it. */
function inTurns(
  items: readonly TimelineItem[],
  { me, isAgent, watched }: Pick<Whose, "me" | "isAgent" | "watched">,
): ChatItem[] {
  const out: ChatItem[] = [];
  /** The turns of runs above that may go on further down. */
  let working: (TurnItem & { run: Run })[] = [];
  const asItem = (message: Message): ChatItem =>
    isAgent(message.author_id)
      ? newTurn({ id: `message-${message.id}`, reply: message })
      : { kind: "message", id: message.id, message, mine: message.author_id === me };
  /** What was said in the thread of a run's reply, by its turn: it follows the reply. */
  const followUps = new Map<TurnItem, ChatItem[]>();
  for (const item of items) {
    switch (item.kind) {
      case "comment": {
        const thread = [item.comment, ...item.replies];
        out.push(...thread.map(asItem));
        working = working.filter(
          ({ run }) => !isPlaced(item.comment) || item.comment.created_at <= (run.ended_at ?? Infinity),
        );
        for (const turn of working) {
          const heard = thread.filter((one) => saidMeanwhile(one, turn.run));
          const [message] = heard;
          if (!message) continue;
          const part = turn.more.push({
            under: message.id,
            since: message.created_at,
            known: heard.some(
              (one) => one.author_id === turn.run.agent_id || one.created_at <= (turn.run.heard_at ?? 0),
            ),
            handoffs: [],
            schedules: [],
          });
          out.push({ kind: "more", id: `${turn.id}-${message.id}`, turn, part });
        }
        break;
      }
      case "run": {
        const { id, run, repliedOn, newSession } = item;
        const turn = { ...newTurn({ id, reply: item.reply?.comment, repliedOn, newSession }), run };
        out.push(turn);
        working.push(turn);
        followUps.set(turn, item.reply?.replies.map(asItem) ?? []);
        break;
      }
      case "question":
        out.push({ kind: "question", id: item.id, decision: item.decision });
        break;
      default:
        out.push({ kind: "line", id: item.id, line: item });
    }
  }
  for (const turn of followUps.keys())
    turn.ends = watched?.has(turn.run?.id ?? "") ? turn.more.length : turn.more.findLastIndex((part) => part.known) + 1;
  return out.flatMap((item) => {
    const turn = endOf(item);
    return turn ? [item, ...(followUps.get(turn) ?? [])] : [item];
  });
}

export function chatTurns(timeline: readonly TimelineItem[], { handoffs, schedules, ...whose }: Whose): ChatItem[] {
  // A reply the timeline puts further down is its turn's here, which goes on to there.
  const below = new Set(
    timeline.flatMap((item) => (item.kind === "run" && item.replyBelow && item.reply ? [item.reply.comment.id] : [])),
  );
  const out = inTurns(
    timeline.filter((item) => item.kind !== "comment" || !below.has(item.comment.id)),
    whose,
  );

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
