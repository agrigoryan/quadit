// Where each chat stands, for the lists of chats: one mark by a fixed
// priority. "needs": it needs the reader (a question in it waits on them,
// or an item of it in their inbox is unread); "working": a run of it is at
// work; "starting": a run of it is asked for, not yet taken by a computer;
// "failed": its last run failed, or the server stopped it (no person
// did); "unread": something happened in it since the reader last had it
// open (in this browser); otherwise nothing. And the sidebar's groups: those
// that need the reader, those at work or starting, then the rest by last
// activity.

import { useMemo } from "react";
import { create } from "zustand";
import { useMe, useRows } from "@/data/selectors";
import { keep, readKept } from "@/lib/kept";
import type { Chat } from "@/types/chats";
import type { Decision, Notification } from "@/types/core";
import type { Run } from "@/types/runs";

export type ChatMark = "needs" | "working" | "starting" | "failed" | "unread" | null;

/** What the marks are worked out from, each by thread id. */
export interface MarkFacts {
  /** Threads with an open question asked of the reader. */
  asked: ReadonlySet<string>;
  /** Threads with an unread item in the reader's inbox. */
  unreadItems: ReadonlySet<string>;
  /** The newest run of each thread the copy holds. */
  lastRun: ReadonlyMap<string, Run>;
  /** The activity_seq each chat had when the reader last had it open, by chat id. */
  seen: Readonly<Record<string, number>>;
}

/** A run is at work while it is claimed or running. */
const live = (run: Run | undefined) => run?.state === "claimed" || run?.state === "running";

/** Its last run failed, or was stopped with no person asking (the server ended it). */
const failed = (run: Run | undefined) =>
  run?.state === "failed" || (run?.state === "stopped" && !run.stop_requested_by);

export function chatMark(chat: Chat, facts: MarkFacts): ChatMark {
  if (facts.asked.has(chat.thread_id) || facts.unreadItems.has(chat.thread_id)) return "needs";
  const run = facts.lastRun.get(chat.thread_id);
  if (live(run)) return "working";
  if (run?.state === "requested") return "starting";
  if (failed(run)) return "failed";
  const seen = facts.seen[chat.id];
  // A chat never opened here is not counted as unread: nothing is known of what the reader saw elsewhere.
  if (seen !== undefined && chat.activity_seq > seen) return "unread";
  return null;
}

export interface ChatGroups {
  needs: Chat[];
  working: Chat[];
  recent: Chat[];
}

/**
 * The sidebar's groups, at most `cap` chats in all: those that need the
 * reader first, then those at work or starting (each newest activity first), then the
 * rest by last activity.
 */
export function groupChats(chats: readonly Chat[], marks: ReadonlyMap<string, ChatMark>, cap: number): ChatGroups {
  const byActivity = [...chats].sort((a, b) => b.activity_seq - a.activity_seq);
  const needs = byActivity.filter((c) => marks.get(c.id) === "needs");
  const atWork = (mark: ChatMark | undefined) => mark === "working" || mark === "starting";
  const working = byActivity.filter((c) => atWork(marks.get(c.id)));
  const rest = byActivity.filter((c) => {
    const mark = marks.get(c.id);
    return mark !== "needs" && !atWork(mark);
  });
  const room = Math.max(0, cap - needs.length - working.length);
  return { needs, working, recent: rest.slice(0, room) };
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

/** Each chat's mark, from the copy: its questions, the reader's inbox, its runs, and what this browser saw of it. */
export function useChatMarks(chats: readonly Chat[], enabled = true): Map<string, ChatMark> {
  const me = useMe().user_id;
  const decisions = useRows("decisions");
  const notifications = useRows("notifications");
  const runs = useRows("runs");
  const seen = useSeenChats((s) => s.seen);
  const asked = useMemo(() => askedOf(decisions, me, enabled), [decisions, me, enabled]);
  const unreadItems = useMemo(() => unreadOf(notifications, me, enabled), [notifications, me, enabled]);
  const lastRun = useMemo(() => newestRuns(runs, enabled), [runs, enabled]);
  return useMemo(() => {
    const out = new Map<string, ChatMark>();
    if (!enabled) return out;
    const facts = { asked, unreadItems, lastRun, seen };
    for (const chat of chats) out.set(chat.id, chatMark(chat, facts));
    return out;
  }, [chats, asked, unreadItems, lastRun, seen, enabled]);
}

function askedOf(decisions: readonly Decision[], me: string, enabled: boolean): Set<string> {
  const out = new Set<string>();
  if (enabled) for (const d of decisions) if (d.state === "open" && d.asked_id === me) out.add(d.thread_id);
  return out;
}

function unreadOf(notifications: readonly Notification[], me: string, enabled: boolean): Set<string> {
  const out = new Set<string>();
  if (enabled)
    for (const n of notifications)
      if (n.user_id === me && n.thread_id && !n.read_at && !n.archived_at) out.add(n.thread_id);
  return out;
}

function newestRuns(runs: readonly Run[], enabled: boolean): Map<string, Run> {
  const out = new Map<string, Run>();
  if (!enabled) return out;
  for (const run of runs) {
    const had = out.get(run.thread_id);
    if (!had || run.requested_at > had.requested_at) out.set(run.thread_id, run);
  }
  return out;
}
