// What a task carries only once it is opened: its description, comments,
// links, files, watchers and agents' runs (merged into the store, which
// owns them), and its history, what mentions it, what it mentions and why
// its queued runs wait (which only the panel reads: they are the query's
// own data, and live events are added to the history as they come).
// Also the keys a task's reads are cached under (taskKeys).

import { useQuery } from "@tanstack/react-query";
import { api, workspacePath } from "@/data/api";
import { inWorkspace, queryClient, readError } from "@/data/query";
import { getState, markOpened, mergeRows, onEvents, removeRow, useStore } from "@/data/store";
import type { Attachment, Comment, FeedEvent, Task, TaskLink, Watcher } from "@/types/core";
import type { DocRef } from "@/types/docs";
import type { Run, WaitsFor } from "@/types/runs";

/** One place that names the task or one of its questions, as the server sends it (detail/mentions.tsx reads these). */
export interface MentionRef {
  from_scope_type: string;
  from_scope_id: string;
  /** "task", or "decision" when it is one of the task's questions that is named. */
  to_type: string;
  to_id: string;
  /** What the source is called: the page's or the task's title. */
  title?: string;
  /** The task's key, when the mention is in a task or one of its comments. */
  key?: string;
}

interface RawTask {
  task: Task;
  mentioned_in?: MentionRef[];
  /** What the task's text and comments name, and the pages linked to it, of what the reader may see. */
  mentions?: DocRef[];
  comments: Comment[];
  links: TaskLink[];
  watchers: Watcher[];
  attachments: Attachment[];
  /** Its newest runs, newest first. */
  runs: Run[];
  /** Why each of its requested runs waits, worked out when it was read: by run id. */
  waits_for?: Record<string, WaitsFor>;
}

export const taskKeys = {
  /** A task opened whole: its rows go to the store; its history and mentions are the data. */
  detail: (slug: string, taskId: string) => [...inWorkspace(slug), "task", taskId] as const,
  /** A task the store does not have, looked up by key or id to put it there. */
  row: (slug: string, keyOrId: string) => [...inWorkspace(slug), "task-row", keyOrId] as const,
};

interface Opened {
  /** Oldest first. */
  events: FeedEvent[];
  mentionedIn: MentionRef[];
  mentions: DocRef[];
  waitsFor: Record<string, WaitsFor>;
}

/** Fetches everything in a task, merges it into the store and answers what the store does not hold. */
async function fetchTask(slug: string, taskId: string, signal: AbortSignal): Promise<Opened> {
  const [raw, feed] = await Promise.all([
    api.get<RawTask>(workspacePath(slug, `/tasks/${taskId}?raw=1`), signal),
    api.get<{ events: FeedEvent[] }>(workspacePath(slug, `/events?task=${taskId}&limit=500`), signal),
  ]);
  const had = queryClient.getQueryData<Opened>(taskKeys.detail(slug, taskId))?.events ?? [];
  const opened = {
    events: mergeEvents(had, feed.events),
    mentionedIn: raw.mentioned_in ?? [],
    mentions: raw.mentions ?? [],
    waitsFor: raw.waits_for ?? {},
  };
  // The copy was replaced while this was on its way: the rows are for the old one.
  if (getState().slug !== slug) return opened;
  // Rows that were deleted while nobody was looking are not in the answer.
  const { comments, attachments, links } = getState().collections;
  const fresh = new Set([...raw.comments, ...raw.attachments, ...raw.links].map((r) => r.id));
  for (const [name, table] of [
    ["comments", comments],
    ["attachments", attachments],
    ["links", links],
  ] as const) {
    for (const row of Object.values(table)) {
      if (row.task_id === taskId && !fresh.has(row.id)) removeRow(name, row.id);
    }
  }
  mergeRows("tasks", [raw.task]);
  mergeRows("comments", raw.comments);
  mergeRows("links", raw.links);
  mergeRows("watchers", raw.watchers);
  mergeRows("attachments", raw.attachments);
  mergeRows("runs", raw.runs);
  markOpened(taskId);
  return opened;
}

function mergeEvents(have: FeedEvent[], more: FeedEvent[]): FeedEvent[] {
  const bySeq = new Map<number, FeedEvent>();
  for (const ev of have) bySeq.set(ev.seq, ev);
  for (const ev of more) bySeq.set(ev.seq, ev);
  return [...bySeq.values()].sort((a, b) => a.seq - b.seq);
}

/** Whether an event puts a run in the queue: made requested, or back to requested after its claim lapsed. */
const queuesRun = (ev: FeedEvent) =>
  ev.entity_type === "run" && (ev.data.row?.state === "requested" || ev.data.changes?.state?.to === "requested");

// Live events join the history of any task that has been opened. A run
// newly queued on one is read again with its task: only the server can say
// why it waits.
onEvents((events) => {
  const slug = getState().slug;
  const touched: Record<string, FeedEvent[]> = {};
  const queued = new Set<string>();
  for (const ev of events) {
    if (ev.scope_type !== "task") continue;
    (touched[ev.scope_id] ??= []).push(ev);
    if (queuesRun(ev)) queued.add(ev.scope_id);
  }
  for (const [id, more] of Object.entries(touched)) {
    queryClient.setQueryData<Opened>(
      taskKeys.detail(slug, id),
      (have) => have && { ...have, events: mergeEvents(have.events, more) },
    );
  }
  // Not awaited: a listener cannot wait, and a failed read shows on the panel.
  for (const id of queued) void queryClient.invalidateQueries({ queryKey: taskKeys.detail(slug, id), exact: true });
});

const NO_EVENTS: FeedEvent[] = [];
const NO_MENTIONS: MentionRef[] = [];
const NO_REFS: DocRef[] = [];
const NO_WAITS: Record<string, WaitsFor> = {};

/**
 * `fetch` false only reads what useTaskDetail fetched, so that the other
 * readers of the task ask nothing; `everyMs` reads it again on that beat,
 * and only on it, for what changes with no event to say so.
 */
const useTaskQuery = (taskId: string | undefined, fetch: boolean, everyMs?: number) => {
  const slug = useStore((s) => s.slug);
  return useQuery({
    queryKey: taskKeys.detail(slug, taskId ?? ""),
    queryFn: ({ signal }) => fetchTask(slug, taskId ?? "", signal),
    enabled: (fetch || !!everyMs) && !!taskId,
    refetchOnMount: fetch,
    refetchInterval: everyMs ?? false,
  });
};

/** How often a task with a queued run is read again: its computer coming online, or pausing, is no event. */
const QUEUED_EVERY_MS = 15_000;

/**
 * Loads a task's contents when it opens (and again whenever the live stream
 * comes back: anything missed while it was down is then fetched). Returns
 * "loading", "waiting" (held back until the server can be reached: data/query.ts),
 * "ready" or an error message.
 */
export function useTaskDetail(taskId: string | undefined): string {
  const query = useTaskQuery(taskId, true);
  if (query.data) return "ready";
  // A 401 has sent the person to sign in: keep showing that it loads.
  return readError(query.error) || (query.fetchStatus === "paused" ? "waiting" : "loading");
}

/** A task's history, oldest first. Empty until useTaskDetail has loaded it. */
export function useTaskEvents(taskId: string | undefined): FeedEvent[] {
  return useTaskQuery(taskId, false).data?.events ?? NO_EVENTS;
}

/** What names the task or its questions. Empty until useTaskDetail has loaded it. */
export function useTaskMentions(taskId: string | undefined): MentionRef[] {
  return useTaskQuery(taskId, false).data?.mentionedIn ?? NO_MENTIONS;
}

/** What the task names, in its text and comments, and the pages linked to it. Empty until useTaskDetail has loaded it. */
export function useMentionsByTask(taskId: string | undefined): DocRef[] {
  return useTaskQuery(taskId, false).data?.mentions ?? NO_REFS;
}

/**
 * The members each of the task's comments mentions, as the server stored
 * them when it was read (a handle renamed since still names its member),
 * and when it was read (ms; 0 before). A comment written or edited since
 * is not in it.
 */
export function useCommentMentions(taskId: string | undefined): { refs: DocRef[]; readAt: number } {
  const query = useTaskQuery(taskId, false);
  return { refs: query.data?.mentions ?? NO_REFS, readAt: query.dataUpdatedAt };
}

/**
 * Why each of the task's requested runs waits, by run id. Empty until
 * useTaskDetail has loaded it. While `queued` (a run of it is requested)
 * the task is read again on a beat, so that the reasons keep up.
 */
export function useRunWaits(taskId: string | undefined, queued: boolean): Record<string, WaitsFor> {
  return useTaskQuery(taskId, false, queued ? QUEUED_EVERY_MS : undefined).data?.waitsFor ?? NO_WAITS;
}
