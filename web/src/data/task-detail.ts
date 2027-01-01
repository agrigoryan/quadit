// What a task carries only once it is opened: its description, comments,
// links, files, watchers and agents' runs (merged into the store, which
// owns them), and its history, what mentions it, what it mentions, why its
// queued runs wait, which comments wait for an agent's run to take them and
// which runs the reader may ask again (which only the panel reads: they are
// the query's own data, worked out by the server as it is read, and live
// events are added to the history as they come). Also the keys a task's
// reads are cached under (taskKeys).

import { useQuery } from "@tanstack/react-query";
import { api, workspacePath } from "@/data/api";
import { inWorkspace, queryClient, readError } from "@/data/query";
import { getState, markOpened, mergeRows, onEvents, removeRow, useStore } from "@/data/store";
import type { Attachment, Message, FeedEvent, Task, TaskLink, Watcher } from "@/types/core";
import type { Chat } from "@/types/chats";
import type { DocRef } from "@/types/docs";
import type { ReviewStanding } from "@/types/reviews";
import { isOpenRun, type Run, type WaitsFor } from "@/types/runs";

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
  /** The chat's key, when the mention is in a chat (then there is no `key`). */
  chat?: string;
}

/**
 * How far a message that asks an agent got with it (engine.Ask): waiting
 * until a run takes it, received by the agent as it works, or left for the
 * next run, by the one going on.
 */
export interface MessageAsk {
  /** By @handle. */
  agent: string;
  state: "waiting" | "received" | "next_run";
}

interface RawTask {
  /** A task's read; a chat's has `chat` in its place. */
  task?: Task;
  chat?: Chat;
  /** A chat's messages come a page at a time, the latest first asked for: older ones remain before these. */
  older?: boolean;
  mentioned_in?: MentionRef[];
  /** What the task's text and comments name, and the pages linked to it, of what the reader may see. */
  mentions?: DocRef[];
  /** Each with how far it got with the agents it asks. */
  messages: (Message & { asks?: MessageAsk[] })[];
  /** None in a chat's read. */
  links?: TaskLink[];
  watchers?: Watcher[];
  attachments: Attachment[];
  /** Its newest runs, newest first. */
  runs: Run[];
  /** Why each of its requested runs waits, worked out when it was read: by run id. */
  waits_for?: Record<string, WaitsFor>;
  /** The runs the reader may ask again (run.retry), by id. */
  retryable?: string[];
  /** Whether its change is reviewed before it merges, and how far that is. None in a chat's read. */
  review?: ReviewStanding;
}

export const taskKeys = {
  /** A task opened whole: its rows go to the store; its history and mentions are the data. */
  details: (slug: string) => [...inWorkspace(slug), "task"] as const,
  detail: (slug: string, taskId: string) => [...inWorkspace(slug), "task", taskId] as const,
  /** A task the store does not have, looked up by key or id to put it there. */
  row: (slug: string, keyOrId: string) => [...inWorkspace(slug), "task-row", keyOrId] as const,
};

interface Opened {
  /** Oldest first: the newest of the task's history, and as much earlier as was asked for (readEarlier). */
  events: FeedEvent[];
  /** Earlier events remain before the first of `events`. */
  earlier: boolean;
  /** The feed position from which every message is held: 0 for all of them (a task's always are). */
  messagesFrom: number;
  mentionedIn: MentionRef[];
  mentions: DocRef[];
  waitsFor: Record<string, WaitsFor>;
  /** How far each message got with the agents it asks, by message id: only those that ask. */
  asks: Record<string, MessageAsk[]>;
  retryable: ReadonlySet<string>;
  review?: ReviewStanding;
}

/** How many of a task's events one read gives: its newest, then as many earlier each time more are asked for. */
export const HISTORY_PAGE = 500;

interface HistoryPage {
  /** Oldest first. */
  events: FeedEvent[];
  /** Earlier ones remain. */
  more: boolean;
}

/**
 * Whether the id opened is a chat's: the copy holds the chat before its page
 * reads it (data/find-task.ts). A chat's reads are under /chats, and its
 * history is asked for with `chat=` as a task's is with `task=`.
 */
const isChatId = (id: string) => id in getState().collections.chats;

/** Where a task's (or a chat's) own reads are: /tasks/{id}, or /chats/{key}. */
const readPath = (id: string) => {
  const chat = getState().collections.chats[id];
  return chat ? `/chats/${chat.key}` : `/tasks/${id}`;
};

/** The newest events of a task's (or a chat's) history before a place in the feed (0: the end), read back from it. */
const readHistory = (slug: string, taskId: string, before: number, signal?: AbortSignal) =>
  api.get<HistoryPage>(
    workspacePath(
      slug,
      `/events?${isChatId(taskId) ? "chat" : "task"}=${taskId}&before=${before}&limit=${HISTORY_PAGE}`,
    ),
    signal,
  );

/** How many runs one read of a task's runs by id gives (the server's limit). */
const RUNS_BY_ID = 100;

/**
 * Reads the runs a page of the task's history names (run.created) that the
 * copy does not hold: the task's read gives only its newest ended runs, so
 * an older run's block (and its reply, which would else stand as a plain
 * comment) comes with the page that made it.
 */
async function readRunsNamed(slug: string, taskId: string, events: FeedEvent[], signal?: AbortSignal) {
  const held = getState().collections.runs;
  const ids = [
    ...new Set(events.filter((ev) => ev.type === "run.created" && !held[ev.entity_id]).map((ev) => ev.entity_id)),
  ];
  for (let at = 0; at < ids.length; at += RUNS_BY_ID) {
    const some = ids.slice(at, at + RUNS_BY_ID).join(",");
    const { runs } = await api.get<{ runs: Run[] }>(
      workspacePath(slug, `${readPath(taskId)}/runs?ids=${some}`),
      signal,
    );
    if (getState().slug !== slug) return;
    mergeRows("runs", runs);
  }
}

/** From which feed position a read's messages are all there. */
const reachOf = (raw: Pick<RawTask, "messages" | "older">) => (raw.older ? (raw.messages[0]?.created_seq ?? 0) : 0);

/**
 * Reads a chat's messages back, a page at a time, from `from` (all after it
 * are held) to where its history starts, so that no message said in the
 * history shown is missing. Returns how far back they are held then.
 */
async function readMessagesBack(
  slug: string,
  taskId: string,
  from: number,
  { events, earlier }: Pick<Opened, "events" | "earlier">,
  signal?: AbortSignal,
): Promise<number> {
  const start = earlier ? (events[0]?.seq ?? 0) : 0;
  while (from > start) {
    const page = await api.get<RawTask>(workspacePath(slug, `${readPath(taskId)}?raw=1&before=${from}`), signal);
    if (getState().slug !== slug) return from;
    mergeMessages(page.messages);
    from = reachOf(page);
  }
  return from;
}

/** Puts messages read into the store: how far one got is the read's, not the row's, which stays as the feed has it. */
function mergeMessages(rows: RawTask["messages"]) {
  mergeRows(
    "messages",
    rows.map((row) => {
      const message = { ...row };
      delete message.asks;
      return message;
    }),
  );
}

/**
 * The history held joined with its newest page, read again. Where they
 * meet, the earlier events held stay, with whether more remain before
 * them; with a gap between them (more happened while the page was away
 * than a page holds), the newest page alone, so no stretch is missing.
 */
function joinNewest(had: Opened | undefined, page: HistoryPage): Pick<Opened, "events" | "earlier"> {
  const held = had?.events ?? [];
  const first = page.events[0]?.seq ?? Infinity;
  const oldest = held[0]?.seq;
  const last = held[held.length - 1]?.seq ?? -Infinity;
  if (oldest === undefined || (page.more && first > last)) return { events: page.events, earlier: page.more };
  return { events: mergeEvents(held, page.events), earlier: oldest < first ? !!had?.earlier : page.more };
}

/**
 * Fetches everything in a task (or a chat), merges it into the store and
 * answers what the store does not hold. A chat's read, GET
 * /chats/{key}?raw=1, has the keys of a task's, `chat` for `task`.
 */
async function fetchTask(slug: string, taskId: string, signal: AbortSignal): Promise<Opened> {
  // What was here before it was asked: a row that comes meanwhile may be missing from the answer.
  const before = getState().collections;
  const [raw, page] = await Promise.all([
    api.get<RawTask>(workspacePath(slug, `${readPath(taskId)}?raw=1`), signal),
    readHistory(slug, taskId, 0, signal),
  ]);
  const links = raw.links ?? [];
  const reach = reachOf(raw);
  const opened: Opened = {
    events: page.events,
    earlier: page.more,
    messagesFrom: reach,
    mentionedIn: raw.mentioned_in ?? [],
    mentions: raw.mentions ?? [],
    waitsFor: raw.waits_for ?? {},
    asks: Object.fromEntries(raw.messages.flatMap(({ id, asks }) => (asks?.length ? [[id, asks]] : []))),
    retryable: new Set(raw.retryable ?? []),
    review: raw.review,
  };
  // The copy was replaced while this was on its way: the rows are for the old one.
  if (getState().slug !== slug) return opened;
  // Rows that were deleted while nobody was looking are not in the answer.
  const { messages, attachments } = before;
  const fresh = new Set([...raw.messages, ...raw.attachments, ...links].map((r) => r.id));
  const thread = (raw.task ?? raw.chat)?.thread_id;
  for (const [name, table] of [
    ["messages", messages],
    ["attachments", attachments],
  ] as const) {
    for (const row of Object.values(table)) {
      // A message from before those read is only further back.
      const read = name === "attachments" || !("created_seq" in row) || row.created_seq >= reach;
      if (row.thread_id === thread && read && !fresh.has(row.id)) removeRow(name, row.id);
    }
  }
  for (const row of Object.values(before.links)) {
    if (row.task_id === taskId && !fresh.has(row.id)) removeRow("links", row.id);
  }
  if (raw.task) mergeRows("tasks", [raw.task]);
  if (raw.chat) mergeRows("chats", [raw.chat]);
  mergeMessages(raw.messages);
  mergeRows("links", links);
  mergeRows("watchers", raw.watchers ?? []);
  mergeRows("attachments", raw.attachments);
  mergeRows("runs", raw.runs);
  await readRunsNamed(slug, taskId, page.events, signal);
  // Joined with the history held now, not as it was when this was asked: earlier pages and live events join it
  // meanwhile, so it is joined again until it stands still.
  for (;;) {
    const had = queryClient.getQueryData<Opened>(taskKeys.detail(slug, taskId));
    Object.assign(opened, joinNewest(had, page));
    // The messages held from before go on to these when none can be missing between the two.
    const goesOn = !!had && reach <= (had.events.at(-1)?.seq ?? 0);
    const from = goesOn ? Math.min(had.messagesFrom, opened.messagesFrom) : opened.messagesFrom;
    opened.messagesFrom = await readMessagesBack(slug, taskId, from, opened, signal);
    if (getState().slug !== slug || queryClient.getQueryData<Opened>(taskKeys.detail(slug, taskId)) === had) break;
  }
  markOpened(taskId);
  return opened;
}

function mergeEvents(have: FeedEvent[], more: FeedEvent[]): FeedEvent[] {
  const bySeq = new Map<number, FeedEvent>();
  for (const ev of have) bySeq.set(ev.seq, ev);
  for (const ev of more) bySeq.set(ev.seq, ev);
  return [...bySeq.values()].sort((a, b) => a.seq - b.seq);
}

/**
 * Whether an event changes what only the server can say of the task's runs
 * and comments: a run made or moved from one state to another (why a queued
 * run waits; a claim takes the comments that waited for it; which runs may
 * be asked again), a message the agent took as it works, or a comment written, edited or deleted while one of the
 * task's runs is open or a comment of it waits for an agent (it may wait
 * for that run, or stop waiting). And how the task's review stands: a
 * review, the branch it is of, or what was said of it changed.
 */
function readAgain(ev: FeedEvent, waits: (taskId: string) => boolean): boolean {
  if (ev.entity_type === "run")
    return (
      !!ev.data.row || !!ev.data.changes?.state || !!ev.data.changes?.heard_at || !!ev.data.changes?.stop_requested_at
    );
  if (ev.entity_type === "review" || ev.entity_type === "worktree") return true;
  if (ev.entity_type === "task") return !!ev.data.changes?.review || !!ev.data.changes?.review_by;
  return ev.entity_type === "message" && waits(ev.scope_id);
}

/** Whether something of the task (or the chat) waits for an agent: a run open, or a comment the server said waits. */
const somethingWaits = (taskId: string) => {
  const c = getState().collections;
  const thread = (c.tasks[taskId] ?? c.chats[taskId])?.thread_id;
  return (
    Object.values(c.runs).some((run) => run.thread_id === thread && isOpenRun(run)) ||
    Object.keys(queryClient.getQueryData<Opened>(taskKeys.detail(getState().slug, taskId))?.asks ?? {}).length > 0
  );
};

/**
 * Reads the page of a task's history before what is held, with the runs it
 * names and, in a chat, the messages said in it, and adds it at the start.
 * The answer joins the history only if the history still starts where it
 * did when it was asked (a read of the task again meanwhile may have started
 * it over, past a gap): a late answer is dropped, and says so (false).
 */
export async function readEarlier(taskId: string): Promise<boolean> {
  const slug = getState().slug;
  const key = taskKeys.detail(slug, taskId);
  const held = queryClient.getQueryData<Opened>(key);
  const first = held?.events[0];
  if (!held || !first) return false;
  const page = await readHistory(slug, taskId, first.seq);
  const still = () => getState().slug === slug && queryClient.getQueryData<Opened>(key)?.events[0]?.seq === first.seq;
  if (!still()) return false;
  await readRunsNamed(slug, taskId, page.events);
  if (!still()) return false;
  const earlier = { events: mergeEvents(page.events, held.events), earlier: page.more };
  const messagesFrom = await readMessagesBack(slug, taskId, held.messagesFrom, earlier);
  if (!still()) return false;
  queryClient.setQueryData<Opened>(
    key,
    (have) =>
      have && {
        ...have,
        events: mergeEvents(page.events, have.events),
        earlier: page.more,
        messagesFrom,
      },
  );
  return true;
}

/** The history of a task held now, and whether earlier events remain: undefined until the task was read. */
export function heldHistory(taskId: string): Pick<Opened, "events" | "earlier"> | undefined {
  return queryClient.getQueryData<Opened>(taskKeys.detail(getState().slug, taskId));
}

/** Reads the task again, with what only the server can say of it (a run refused to be asked again: why). */
export function readTaskAgain(taskId: string) {
  return queryClient.invalidateQueries({ queryKey: taskKeys.detail(getState().slug, taskId), exact: true });
}

// Live events join the history of any task that has been opened. What only
// the server can say of it (readAgain) is read again with the task.
onEvents((events) => {
  const slug = getState().slug;
  const touched: Record<string, FeedEvent[]> = {};
  const queued = new Set<string>();
  // How a project reviews changes is in how each of its tasks stands.
  if (events.some((ev) => ev.type === "project.updated"))
    void queryClient.invalidateQueries({ queryKey: taskKeys.details(slug) });
  for (const ev of events) {
    if (ev.scope_type !== "task" && ev.scope_type !== "chat") continue;
    (touched[ev.scope_id] ??= []).push(ev);
    if (readAgain(ev, somethingWaits)) queued.add(ev.scope_id);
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
const NO_ASKS: Record<string, MessageAsk[]> = {};
const NO_RETRIES: ReadonlySet<string> = new Set();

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

/** How often a task with a queued run is read again: a place coming free, or agents resuming, is no event. */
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

/** Whether a task's history held has earlier events before it, to be read (readEarlier). */
export function useEarlierHistory(taskId: string | undefined): boolean {
  return useTaskQuery(taskId, false).data?.earlier ?? false;
}

/** A task's history, oldest first: its newest events, and those earlier ones read. Empty until useTaskDetail has loaded it. */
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

/**
 * How far each of the task's messages got with the agents it asks, by
 * message id: as the server worked it out when the task was last read.
 * Empty until useTaskDetail has loaded it.
 */
export function useAsks(taskId: string | undefined): Record<string, MessageAsk[]> {
  return useTaskQuery(taskId, false).data?.asks ?? NO_ASKS;
}

/** The task's runs the reader may ask again (run.retry), as the server said when the task was last read. */
export function useRetryable(taskId: string | undefined): ReadonlySet<string> {
  return useTaskQuery(taskId, false).data?.retryable ?? NO_RETRIES;
}

/** How the task's change stands with its review, as the server said when the task was last read. */
export function useReviewStanding(taskId: string | undefined): ReviewStanding | undefined {
  return useTaskQuery(taskId, false).data?.review;
}
