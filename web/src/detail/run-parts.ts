// Where a run's work and its reply go when something was said as it worked:
// on under each such message, in a part of its own, so that what the agent
// does next shows under what it was told, and its reply too. What was drawn
// above stays as it was. Both the task's timeline and a chat's conversation
// (chats/turns.ts) are made of these.

import type { MessageAsk } from "@/data/task-detail";
import type { RunBlockItem, TimelineItem } from "@/detail/timeline-model";
import type { Message } from "@/types/core";
import { isOpenRun, type Run } from "@/types/runs";

/** A run going on under a message that came while it worked. */
export interface RunPart {
  /** The message. */
  under: Message;
  /** When the message was written: what the run began from then on is this part's. */
  since: number;
  /** The run knew of the message: it took it, or its agent wrote it. */
  known: boolean;
}

/** A run going on here: its part `part`, from 1 (`of.more[part - 1]`). */
export interface RunGoesOnItem {
  kind: "more";
  id: string;
  at: number;
  of: RunBlockItem;
  part: number;
}

/** A message just written here has the time of this computer until the server has placed it. */
const isPlaced = (message: Message) => (message as { created_seq?: number }).created_seq !== undefined;

/**
 * Whether a message was said to a run, or by its agent, while it worked:
 * what the run does after it goes under it. Not what a schedule posted in
 * the person's name, nor another person's words: those wait for a run of
 * their own.
 */
export function saidMeanwhile(message: Message, run: Run): boolean {
  const { author_id, created_at, run_id, schedule_id } = message;
  if (!run.claimed_at) return false;
  const meanwhile = isPlaced(message)
    ? created_at > run.claimed_at && created_at <= (run.ended_at ?? Infinity)
    : isOpenRun(run);
  return meanwhile && (author_id === run.asked_by ? !schedule_id : author_id === run.agent_id && !run_id);
}

/** Whether a message said as a run worked is one it knew of: it took it, or its agent wrote it. */
export const knewOf = (message: Message, run: Run): boolean =>
  saidMeanwhile(message, run) && (message.author_id === run.agent_id || message.created_at <= (run.heard_at ?? 0));

/**
 * A timeline with each run going on under what was said as it worked. Its
 * reply is in the last part there is when the reader saw it at work
 * (`watched`), else under the last message it knew of.
 */
export function goingOn(items: readonly TimelineItem[], watched?: ReadonlySet<string>): TimelineItem[] {
  const out: TimelineItem[] = [];
  const runs: RunBlockItem[] = [];
  /** The runs above that may go on further down. */
  let working: RunBlockItem[] = [];
  for (const item of items) {
    if (item.kind === "run") {
      const run = { ...item, more: [], ends: 0 };
      out.push(run);
      runs.push(run);
      working.push(run);
      continue;
    }
    out.push(item);
    if (item.kind !== "comment") continue;
    const { comment, replies } = item;
    working = working.filter(({ run }) => !isPlaced(comment) || comment.created_at <= (run.ended_at ?? Infinity));
    for (const of of working) {
      const said = [comment, ...replies].filter((one) => saidMeanwhile(one, of.run));
      const [under] = said;
      if (!under) continue;
      const known = said.some((one) => knewOf(one, of.run));
      const part = of.more.push({ under, since: under.created_at, known });
      out.push({ kind: "more", id: `${of.id}-${under.id}`, at: under.created_at, of, part });
    }
  }
  for (const item of runs)
    item.ends = watched?.has(item.run.id) ? item.more.length : item.more.findLastIndex((part) => part.known) + 1;
  return out;
}

/**
 * How far each message to a run seen at work got, by what the run's row
 * says: there from the moment it is sent, where the server's own word of it
 * (useAsks) comes later and would push down what the agent said meanwhile.
 * `asks`: whether a message is for the run's agent at all. Of one edited
 * since, only the server knows what the agent was told.
 */
export function asksAtOnce(
  items: readonly TimelineItem[],
  watched: ReadonlySet<string>,
  handleOf: (userId: string) => string,
  asks: (message: Message, agentId: string) => boolean = () => true,
): Record<string, MessageAsk[]> {
  const out: Record<string, MessageAsk[]> = {};
  for (const item of items) {
    if (item.kind !== "run" || !watched.has(item.run.id)) continue;
    const { run } = item;
    for (const { under, known } of item.more) {
      if (
        under.author_id === run.agent_id ||
        under.edited_at ||
        (!known && !isOpenRun(run)) ||
        !asks(under, run.agent_id)
      )
        continue;
      const state = known ? "received" : run.stop_requested_at ? "next_run" : "waiting";
      (out[under.id] ??= []).push({ agent: handleOf(run.agent_id), state });
    }
  }
  return out;
}
