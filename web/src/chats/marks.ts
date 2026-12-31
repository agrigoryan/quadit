// Where a chat stands, for its row in the sidebar: one mark by a fixed
// priority. "needs": a question or an approval in it waits open on the
// reader, or work cut short that they may continue (an ordinary reply needs
// nobody: it is unread); "working": a run of it is at
// work, from the moment it is asked for; "held", "waiting": one waits, for
// its agent's usage limit or for something else;
// "failed": its last run failed, or the server stopped it (no person
// did); "unread": an item of it in the reader's inbox is unread, or
// something happened in it since the reader last had it open (in this
// browser); otherwise nothing.

import { create } from "zustand";
import { useMe, useRows } from "@/data/selectors";
import { useKnownWaits } from "@/data/agent-states";
import { keep, readKept } from "@/lib/kept";
import type { Chat } from "@/types/chats";
import type { Decision, Notification } from "@/types/core";
import { waitsForReader } from "@/insights/agents/needs";
import { isInterrupted, waitsNow } from "@/insights/agents/run-state";
import { isOpenRun, type Run, type WaitsFor } from "@/types/runs";

export type ChatMark = "needs" | "working" | "held" | "waiting" | "failed" | "unread" | null;

/** What the marks are worked out from, each by thread id. */
export interface MarkFacts {
  /** Threads with an open question asked of the reader, or work cut short that waits for them. */
  asked: ReadonlySet<string>;
  /** Threads with an unread item in the reader's inbox. */
  unreadItems: ReadonlySet<string>;
  /** The run that stands for each thread the copy holds: the one at work, else its newest. */
  lastRun: ReadonlyMap<string, Run>;
  /** All runs in the copy by id, so continues_run can inspect the prior run's reason. */
  runsById?: ReadonlyMap<string, Run>;
  /** Known server wait reasons by run id, for requested runs. */
  waitsByRun?: Readonly<Record<string, WaitsFor>>;
  /** The activity_seq each chat had when the reader last had it open, by chat id. */
  seen: Readonly<Record<string, number>>;
}

/** A run is at work while it is claimed or running. */
const live = (run: Run | undefined) => run?.state === "claimed" || run?.state === "running";

/** Its last run failed, or was stopped with no person asking (the server ended it). One cut short did not fail. */
const failed = (run: Run | undefined) =>
  (run?.state === "failed" && !isInterrupted(run)) || (run?.state === "stopped" && !run.stop_requested_by);

export function chatMark(chat: Chat, facts: MarkFacts): ChatMark {
  if (facts.asked.has(chat.thread_id)) return "needs";
  const run = facts.lastRun.get(chat.thread_id);
  if (run && isOpenRun(run)) {
    const told = facts.waitsByRun?.[run.id];
    const waits = waitsNow(run, told);
    if (waits) return waits.reason === "account_held" ? "held" : "waiting";
    // One that goes on from a run a limit or a sign-in stopped waits for that, known or not yet.
    if (!told && run.state === "requested" && run.continues_run) {
      const prev = facts.runsById?.get(run.continues_run);
      return prev?.reason === "usage_limit" ? "held" : "waiting";
    }
    return "working";
  }
  if (failed(run)) return "failed";
  if (facts.unreadItems.has(chat.thread_id)) return "unread";
  const seen = facts.seen[chat.id];
  // A chat never opened here is not counted as unread: nothing is known of what the reader saw elsewhere.
  if (seen !== undefined && chat.activity_seq > seen) return "unread";
  return null;
}

/** Where this browser keeps what each chat's activity was when it was last open. */
const SEEN = "quadit.chat.seen";
/** How many chats it remembers: the oldest seen go first. */
const SEEN_MOST = 300;

export const useSeenChats = create<{ seen: Record<string, number> }>(() => ({
  seen: readKept<Record<string, number>>(SEEN, {}),
}));

/** The reader has the chat open at this activity. */
export function markChatSeen(chatId: string, activity: number) {
  const { seen } = useSeenChats.getState();
  if (seen[chatId] === activity) return;
  const next = { ...seen, [chatId]: activity };
  const ids = Object.keys(next);
  if (ids.length > SEEN_MOST) for (const id of ids.slice(0, ids.length - SEEN_MOST)) delete next[id];
  useSeenChats.setState({ seen: next });
  keep(SEEN, next);
}

/**
 * Remembers the last answer of `fn`: the sidebar works a mark out for each
 * chat's row from the same tables, and each table is the same array until
 * it changes.
 */
function lastAnswer<A, R>(fn: (rows: A, me: string) => R): (rows: A, me: string) => R {
  let last: { rows: A; me: string; out: R } | undefined;
  return (rows, me) => {
    if (last?.rows !== rows || last.me !== me) last = { rows, me, out: fn(rows, me) };
    return last.out;
  };
}

/** A chat's mark, from the copy: its questions, the reader's inbox, its runs, and what this browser saw of it. */
export function useChatMark(chat: Chat | undefined): ChatMark {
  const me = useMe().user_id;
  const inbox = useRows("notifications");
  const asking = askedOf(useRows("decisions"), me);
  const cutShort = cutShortOf(inbox, me);
  const asked = cutShort.size === 0 ? asking : new Set([...asking, ...cutShort]);
  const unreadItems = unreadOf(inbox, me);
  const runs = useRows("runs");
  const lastRun = newestRuns(runs, me);
  const runsById = indexRuns(runs, me);
  const waitsByRun = useKnownWaits();
  const seen = useSeenChats((s) => s.seen);
  return chat ? chatMark(chat, { asked, unreadItems, lastRun, runsById, waitsByRun, seen }) : null;
}

const askedOf = lastAnswer((decisions: readonly Decision[], me: string) => {
  const out = new Set<string>();
  for (const d of decisions) if (d.state === "open" && d.asked_id === me) out.add(d.thread_id);
  return out;
});

const cutShortOf = lastAnswer((notifications: readonly Notification[], me: string) => {
  const out = new Set<string>();
  for (const n of notifications)
    if (waitsForReader(n) && n.user_id === me && n.thread_id && !n.archived_at)
      out.add(n.thread_id);
  return out;
});

const unreadOf = lastAnswer((notifications: readonly Notification[], me: string) => {
  const out = new Set<string>();
  for (const n of notifications)
    if (n.user_id === me && n.thread_id && !n.read_at && !n.archived_at) out.add(n.thread_id);
  return out;
});

/** Whether run `a` says more of its thread now than `b`: the one at work, while another waits for it to end; else the newest asked. */
const comesBefore = (a: Run, b: Run) => (live(a) === live(b) ? a.requested_at > b.requested_at : live(a));

/** The run that stands for a thread: the one at work, else its newest. */
export const runOfThread = (runs: readonly Run[], threadId: string): Run | undefined =>
  runs
    .filter((r) => r.thread_id === threadId)
    .reduce<Run | undefined>((a, b) => (!a || comesBefore(b, a) ? b : a), undefined);

const newestRuns = lastAnswer((runs: readonly Run[], _me: string) => {
  const out = new Map<string, Run>();
  for (const run of runs) {
    const had = out.get(run.thread_id);
    if (!had || comesBefore(run, had)) out.set(run.thread_id, run);
  }
  return out;
});

const indexRuns = lastAnswer((runs: readonly Run[], _me: string) => {
  const out = new Map<string, Run>();
  for (const run of runs) out.set(run.id, run);
  return out;
});
