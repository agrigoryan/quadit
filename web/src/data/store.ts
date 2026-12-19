// The browser's copy of one workspace: every row, in collections keyed by
// id. data/sync.ts fills it from /bootstrap (the open work first, the finished
// work a moment later) and then keeps it current from the event feed;
// data/mutate.ts puts the person's own edits in. Pages read from here and never ask
// the server for a list.
//
// The data folder: everything the app knows from the server and how it stays
// current. The workspace copy is this file with collections.ts (its shape),
// apply.ts (how a row or a feed event changes it), sync.ts with
// event-stream.ts and tab-share.ts (the starting copy and the live stream,
// shared by the tabs), mutate.ts with outbox.ts (the person's own edits, kept
// on the device until sent), and selectors.ts and access.ts (how the app
// reads it, and what the member may do). Beside it: api.ts, the one place
// that talks HTTP; query.ts, live.ts, task-detail.ts, agent-states.ts and
// change-catalog.ts, the reads the copy does not hold; find-task.ts, a task
// the copy lacks fetched into it; and files.ts, uploads. Nothing here knows
// the router or the interface.

import { create } from "zustand";
import { applyEvent, CopyOnWrite, hangsOn, normalize, targetsOf } from "@/data/apply";
import {
  type AnyRow,
  type CollectionName,
  type Collections,
  type Dict,
  emptyCollections,
  keyOf,
} from "@/data/collections";
import { ownerIn } from "@/data/thread-owners";
import type { FeedEvent, Member, User, Workspace } from "@/types/core";

// The collections' types are declared in data/collections.ts; the app reads them from the store.
export type { CollectionName, Collections, Dict };

export type StreamState = "connecting" | "live" | "down";

export interface StoreState {
  slug: string;
  ready: boolean;
  /** The last feed position applied from the live stream, in order. */
  seq: number;
  me: Member | null;
  user: User | null;
  workspace: Workspace | null;
  collections: Collections;
  /** Tasks whose description, comments and files have been fetched. */
  opened: Dict<true>;
  stream: StreamState;
  /** Edits made but not yet confirmed by the server. */
  unsent: number;
  /** True after a send failed for lack of a connection, until one succeeds. */
  offline: boolean;
  /**
   * False while the finished work (done, canceled and archived tasks, and
   * what hangs on them) is still on its way. Until it is true, a list of
   * done work is not complete: say "Loading finished work…" instead of "none".
   */
  restLoaded: boolean;
  /**
   * Rows made here that the server has not confirmed yet, by id (the value
   * is the collection). A task in here is a draft: it has no number yet.
   */
  drafts: Dict<CollectionName>;
  /**
   * Keys of projects the person could see until their access was narrowed
   * while the app was open. A page or task of one of them says so instead
   * of "there is nothing at this address".
   */
  lostProjects: string[];
}

export const useStore = create<StoreState>(() => ({
  slug: "",
  ready: false,
  seq: 0,
  me: null,
  user: null,
  workspace: null,
  collections: emptyCollections(),
  opened: {},
  stream: "connecting",
  unsent: 0,
  offline: false,
  restLoaded: false,
  drafts: {},
  lostProjects: [],
}));

export const getState = useStore.getState;

/** True while a row made here waits for the server: a new task before it has its number. */
export const isDraft = (id: string | undefined): boolean => !!id && id in getState().drafts;

/** isDraft for components: re-renders when the row is confirmed. */
export const useIsDraft = (id: string | undefined): boolean => useStore((s) => !!id && id in s.drafts);

/** How a draft task's key reads until the server numbers it: "SVA-…". */
export const draftKey = (projectKey: string) => `${projectKey}-…`;

// A mark for the server's picture-taking browser: the page has all its
// data. It follows the store, whichever way the data arrived (in one part,
// or open work first and the rest after).
if (typeof document !== "undefined") {
  useStore.subscribe((s) => {
    const mark = s.restLoaded ? "1" : "";
    if (document.documentElement.dataset.loaded !== mark) document.documentElement.dataset.loaded = mark;
  });
}

/** False until the finished work has arrived (see StoreState.restLoaded). */
export const useRestLoaded = (): boolean => useStore((s) => s.restLoaded);

type EventListener = (events: FeedEvent[]) => void;
const listeners = new Set<EventListener>();

/**
 * Hear the events the store applies (a task's timeline follows along this
 * way). The listener is called after each batch is in the store, with the
 * events of it that were past the store's position.
 *
 * An event can be heard twice: one that a change made in this browser came
 * back with is applied early (in the tab that made it and, passed on, in
 * the person's other tabs) and again when the live stream delivers it in
 * its place. A listener must come to the same result either way.
 *
 * Returns the function that stops the listening.
 */
export function onEvents(listener: EventListener): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/**
 * The positions of events applied early, until the stream delivers each in
 * its place. Written by applyEvents; emptied with the copy (loadBootstrap,
 * clearStore).
 */
const appliedEarly = new Set<number>();

/**
 * The tasks and chats that left the copy (moved out of the reader's reach, purged),
 * by id and by thread id, each with the event's position, until one comes back by the feed (its row
 * put again). A row of one fetched or read with a part of the starting copy
 * before it left would put it back: it is not taken (mergeRows, mergeRest),
 * and what hangs on one is dropped once the starting copy is whole. Written
 * by applyEvents; a whole new copy keeps those after its own position.
 */
const left = new Map<string, number>();

/** The rows that hang on a task, kept apart from it: none of a task that left is put back. */
const HANGING = new Set<CollectionName>(["runs", "links", "worktrees", "operations", "messages", "attachments"]);

/** Whether `row` of `name` is, or hangs on, a task that left the copy. */
const ofLeft = (name: CollectionName, row: AnyRow): boolean => {
  if (name === "tasks" || name === "chats") return left.has(String(row.id));
  const on = HANGING.has(name) ? hangsOn(row) : undefined;
  return !!on && left.has(on);
};

/** Notes the tasks and chats of `events` that left the copy (`prev` before them, `next` after) and those that came back. */
function noteLeft(events: FeedEvent[], prev: Collections, next: Collections) {
  for (const ev of events) {
    if (ev.entity_type !== "task" && ev.entity_type !== "chat") continue;
    const id = ev.entity_id;
    const held = next.tasks[id] ?? next.chats[id];
    if (ev.type === "task.moved_out" || ev.data?.gone === true) {
      // A reader of both projects keeps it where it went.
      if (held) continue;
      left.set(id, ev.seq);
      // One never held names its thread in the event's `thread_id`.
      const thread = (prev.tasks[id] ?? prev.chats[id])?.thread_id ?? ev.data?.thread_id;
      if (typeof thread === "string") left.set(thread, ev.seq);
    } else if (ev.data?.row && held) {
      left.delete(id);
      left.delete(held.thread_id);
    }
  }
}

/**
 * The events applied lately, oldest first, with when each was applied. A
 * row fetched while some of them were on their way is older than they are,
 * and if it was not in the copy when they came they changed nothing:
 * mergeRows brings such a row up to them. Kept by applyEvents; emptied with
 * the copy (loadBootstrap, clearStore).
 */
let recent: { at: number; ev: FeedEvent }[] = [];
/** How long an applied event is kept for rows fetched before it: far longer than a fetch takes. */
const RECENT_MS = 5 * 60_000;

function keepRecent(events: FeedEvent[]) {
  const now = Date.now();
  recent = recent.filter((r) => now - r.at < RECENT_MS);
  for (const ev of events) recent.push({ at: now, ev });
}

/**
 * Applies feed events. Events from the live stream arrive in order and move
 * `seq`; events returned by a write are applied early and do not, because
 * the stream will deliver them again in their place. When it does, the
 * event is not put in the rows a second time: by then newer ones may have
 * been applied over it, and the row would go back to it until they arrive
 * again too. Listeners still hear it (see onEvents).
 */
export function applyEvents(events: FeedEvent[], fromStream: boolean) {
  const { seq, collections: c, drafts } = getState();
  const fresh = events.filter((ev) => ev.seq > seq);
  if (fresh.length === 0) return;
  const d = new CopyOnWrite(c);
  let last = seq;
  let confirmed: Dict<CollectionName> | null = null;
  const toApply = fromStream ? fresh.filter((ev) => !appliedEarly.delete(ev.seq)) : fresh;
  if (!fromStream) for (const ev of fresh) appliedEarly.add(ev.seq);
  for (const ev of fresh) last = Math.max(last, ev.seq);
  keepRecent(toApply);
  for (const ev of toApply) {
    if (ev.entity_type === "workspace" && ev.data?.changes) continue;
    applyEvent(d, ev);
    // The server's own row for something made here: it is no longer a draft.
    const id = ev.data?.row ? String(ev.data.row.id) : "";
    if (id && id in drafts) {
      confirmed ??= { ...drafts };
      delete confirmed[id];
    }
  }
  const workspacePatch = workspaceChanges(toApply);
  const next = d.done();
  noteLeft(toApply, c, next);
  useStore.setState((s) => ({
    collections: next,
    // The signed-in member is a row like any other: follow its role, name and avatar.
    me: (s.me && next.members[s.me.user_id]) || s.me,
    seq: fromStream ? last : s.seq,
    workspace: s.workspace && workspacePatch ? { ...s.workspace, ...workspacePatch } : s.workspace,
    drafts: confirmed ?? s.drafts,
  }));
  for (const listener of listeners) listener(fresh);
}

type OwnListener = (events: FeedEvent[], slug: string) => void;
const ownListeners = new Set<OwnListener>();

/** Hear the events this tab's own accepted changes came back with (data/sync.ts passes them to the other tabs). */
export function onOwnEvents(listener: OwnListener): () => void {
  ownListeners.add(listener);
  return () => ownListeners.delete(listener);
}

/**
 * Applies the events a write of this tab was answered with, ahead of the
 * stream, and hands them on so the person's other tabs show them at once.
 */
export function applyOwnEvents(slug: string, events: FeedEvent[]) {
  if (events.length === 0) return;
  if (getState().slug === slug) applyEvents(events, false);
  for (const listener of ownListeners) listener(events, slug);
}

function workspaceChanges(events: FeedEvent[]): Partial<Workspace> | null {
  let out: AnyRow | null = null;
  for (const ev of events) {
    if (ev.entity_type !== "workspace" || !ev.data?.changes) continue;
    out ??= {};
    for (const [field, change] of Object.entries(ev.data.changes)) out[field] = change.to;
  }
  return out;
}

export interface BootstrapData extends Partial<Record<CollectionName, AnyRow[]>> {
  seq: number;
  me: Member;
  user: User;
  workspace: Workspace;
  /** "open" when the answer holds only the open work; `rest` then counts the tasks left out. */
  part?: string;
  rest?: number;
}

/** The second part of the starting copy: the finished tasks and what hangs on them. */
export interface RestData {
  seq: number;
  tasks?: AnyRow[];
  decisions?: AnyRow[];
  attachments?: AnyRow[];
  relations?: AnyRow[];
}

type ReplacedListener = () => void;
const replacedListeners = new Set<ReplacedListener>();

/**
 * Hear when the copy is thrown away: at sign-out, on leaving a workspace,
 * and when the person's access changed. Whatever was fetched outside the
 * store for the old copy (a task's history) must go with it.
 */
export function onReplaced(listener: ReplacedListener): () => void {
  replacedListeners.add(listener);
  return () => replacedListeners.delete(listener);
}

export interface LoadOptions {
  /**
   * Start from nothing: keep no row of the copy before. Used when the
   * person's access changed, so that what they may no longer see is gone.
   */
  fresh?: boolean;
}

/** Replaces the whole copy with a fresh one from the server. */
export function loadBootstrap(slug: string, data: BootstrapData, opts: LoadOptions = {}) {
  const prev = getState();
  appliedEarly.clear();
  recent = [];
  const keep = prev.slug === slug && !opts.fresh ? prev : null;
  // The new copy is the server's as of its position: what left before it is not in it.
  for (const [id, at] of left) if (!keep || at <= data.seq) left.delete(id);
  const c = emptyCollections();
  for (const name of Object.keys(c) as CollectionName[]) {
    const table = c[name] as Dict<AnyRow>;
    for (const row of data[name] ?? []) table[keyOf(name, row)] = normalize(name, row);
  }
  if (keep) {
    // The starting copy leaves out what a task carries once opened; keep it.
    for (const id of Object.keys(keep.opened)) {
      const old = keep.collections.tasks[id];
      const task = c.tasks[id];
      if (old?.description && task) c.tasks[id] = { ...task, description: old.description };
    }
    // Nor what an opened task or page brought: its comments, files and links, a database's properties and views.
    // What hangs on a task is judged by the new copy: kept while it holds the task, in whichever project; a task
    // it does not hold is lost to the reader, unless this is the open part of the copy (a closed task comes
    // with the rest) and its project is still readable.
    const projectIDs = new Set(Object.keys(c.projects));
    const partial = data.part === "open" && (data.rest ?? 0) > 0;
    const lost = (row: AnyRow) => {
      // What it hangs on: a task or a chat by its thread (a message, a file), or a task by its id (a link).
      let old;
      if (typeof row.thread_id === "string") {
        if (ownerIn(c, row.thread_id)) return false;
        const owner = ownerIn(keep.collections, row.thread_id);
        old = owner?.kind === "task" || owner?.kind === "chat" ? owner.row : undefined;
      } else if (typeof row.task_id === "string" && row.task_id) {
        if (c.tasks[row.task_id]) return false;
        old = keep.collections.tasks[row.task_id];
      }
      if (!old) return false;
      return !partial || (old.project_id !== "" && !projectIDs.has(old.project_id)) || left.has(old.id);
    };
    for (const name of ["messages", "attachments", "links", "properties", "dbviews"] as const) {
      const table = c[name] as Dict<AnyRow>;
      for (const [key, row] of Object.entries(keep.collections[name] as Dict<AnyRow>)) {
        if (!lost(row)) table[key] = row;
      }
    }
    // Watchers of opened tasks other than me, and deleted tasks and questions shown in the trash.
    c.watchers = { ...keep.collections.watchers, ...c.watchers };
    for (const task of Object.values(keep.collections.tasks)) {
      if (task.deleted_at && !c.tasks[task.id]) c.tasks[task.id] = task;
    }
    // So are chats opened that the copy leaves out (archived, trashed): their pages show them as they are.
    for (const chat of Object.values(keep.collections.chats)) {
      if ((chat.deleted_at || chat.archived_at) && !c.chats[chat.id]) c.chats[chat.id] = chat;
    }
    for (const decision of Object.values(keep.collections.decisions)) {
      if (decision.deleted_at && !c.decisions[decision.id]) c.decisions[decision.id] = decision;
    }
    // Rows made here and not yet confirmed are in no answer from the server; they stay on screen.
    for (const [id, name] of Object.entries(keep.drafts)) {
      const table = c[name] as Dict<AnyRow>;
      const row = (keep.collections[name] as Dict<AnyRow>)[id];
      if (row && !table[id]) table[id] = row;
    }
  }
  // The copy read again because the person's access changed: the projects that were here and are not now are lost to them.
  const keys = new Set(Object.values(c.projects).map((p) => p.key));
  const lostProjects = prev.slug === slug ? prev.lostProjects.filter((key) => !keys.has(key)) : [];
  if (opts.fresh && prev.slug === slug) {
    for (const p of Object.values(prev.collections.projects)) {
      if (!p.deleted_at && !keys.has(p.key) && !lostProjects.includes(p.key)) lostProjects.push(p.key);
    }
  }
  useStore.setState({
    slug,
    ready: true,
    seq: data.seq,
    me: data.me,
    user: data.user,
    workspace: data.workspace,
    collections: c,
    opened: keep?.opened ?? {},
    restLoaded: !(data.part === "open" && (data.rest ?? 0) > 0),
    drafts: keep?.drafts ?? {},
    lostProjects,
  });
  if (!keep) for (const listener of replacedListeners) listener();
}

const REST_PARTS = ["tasks", "decisions", "attachments", "relations"] as const;

/**
 * Adds the second part of the starting copy. A row the store already has is
 * left alone unless the arriving one is newer (by `updated_seq`): the feed
 * may have changed it since. `meanwhile` is every event applied since the
 * first part was loaded: those that came after this part was read on the
 * server are applied again, over the rows it brings.
 *
 * Returns the ids of tasks that those events named and that are in neither
 * part (closed when the first was read, open again by the second); the
 * caller fetches those one by one.
 */
export function mergeRest(slug: string, data: RestData, meanwhile: FeedEvent[]): string[] {
  const s = getState();
  if (s.slug !== slug || s.restLoaded) return [];
  const d = new CopyOnWrite(s.collections);
  const added = new Set<string>();
  for (const name of REST_PARTS) {
    for (const row of data[name] ?? []) {
      // Read before it left: not put back.
      if (ofLeft(name, row)) continue;
      const key = keyOf(name, row);
      const cur = d.peek(name)[key];
      if (cur) {
        const mine = cur.updated_seq;
        const theirs = row.updated_seq;
        if (!(typeof mine === "number" && typeof theirs === "number" && mine < theirs)) continue;
        // A task opened earlier keeps the description the lists do not carry.
        d.put(name, cur.description && !row.description ? { ...row, description: cur.description } : row);
      } else {
        d.put(name, row);
      }
      added.add(`${name}:${key}`);
    }
  }
  for (const ev of meanwhile) {
    if (ev.seq > data.seq) applyEvent(d, ev, (name, key) => added.has(`${name}:${key}`));
  }
  // The copy is whole: what hangs on a task that left, and that it does not hold, goes (it came with the open part).
  const held = new Set<string>();
  for (const task of Object.values(d.peek("tasks"))) held.add(String(task.id)).add(String(task.thread_id));
  for (const name of HANGING) {
    for (const [key, row] of Object.entries(d.peek(name))) {
      const on = hangsOn(row);
      if (on && left.has(on) && !held.has(on)) d.drop(name, key);
    }
  }
  const next = d.done();
  const missing = new Set<string>();
  for (const ev of meanwhile) {
    const target = targetsOf(ev);
    if (target?.collection !== "tasks" || target.gone) continue;
    for (const id of target.keys) if (!next.tasks[id]) missing.add(id);
  }
  useStore.setState({ collections: next, restLoaded: true });
  for (const name of REST_PARTS) {
    const prefix = `${name}:`;
    tellFetched(
      name,
      [...added].filter((k) => k.startsWith(prefix)).map((k) => k.slice(prefix.length)),
    );
  }
  return [...missing];
}

/** Marks rows made here as waiting for the server (data/mutate.ts does this for every row an edit inserts). */
export function markDrafts(collection: CollectionName, ids: string[]) {
  if (ids.length === 0) return;
  useStore.setState((s) => {
    const drafts = { ...s.drafts };
    for (const id of ids) drafts[id] = collection;
    return { drafts };
  });
}

/** The server answered (either way) for these rows: they are drafts no longer. */
export function clearDrafts(ids: string[]) {
  const { drafts } = getState();
  if (!ids.some((id) => id in drafts)) return;
  const next = { ...drafts };
  for (const id of ids) delete next[id];
  useStore.setState({ drafts: next });
}

/**
 * Adds or replaces rows fetched outside the feed (an opened task, the trash).
 * A row the feed has moved on since it was read (a change arrived while the
 * fetch was on its way) keeps what the feed gave it; the fetched copy only
 * fills in what the held one does not carry, like a task's description.
 */
type FetchedListener = (collection: CollectionName, keys: string[]) => void;
const fetchedListeners = new Set<FetchedListener>();

/**
 * Hear rows put in the copy from a fetch as the server had them
 * (mergeRows, mergeRest): what was shown over them here, such as an edit
 * still waiting to be sent (data/mutate.ts), is not on them any more.
 * Returns the function that stops the listening.
 */
export function onRowsFetched(listener: FetchedListener): () => void {
  fetchedListeners.add(listener);
  return () => fetchedListeners.delete(listener);
}

function tellFetched(collection: CollectionName, keys: string[]) {
  if (keys.length === 0) return;
  for (const listener of fetchedListeners) listener(collection, keys);
}

export function mergeRows<K extends CollectionName>(name: K, rows: Collections[K][string][]) {
  if (rows.length === 0) return;
  const d = new CopyOnWrite(getState().collections);
  const taken: string[] = [];
  for (const row of rows) {
    const fetched: AnyRow = row;
    // A fetch begun before its task left: what it brings is not put back.
    if (ofLeft(name, fetched)) continue;
    const key = keyOf(name, fetched);
    const held = d.peek(name)[key];
    const heldIsNewer =
      typeof held?.updated_seq === "number" &&
      typeof fetched.updated_seq === "number" &&
      held.updated_seq > fetched.updated_seq;
    if (heldIsNewer) {
      d.put(name, { ...fetched, ...held });
      continue;
    }
    d.put(name, fetched);
    taken.push(key);
    // Events applied since the row was read, which it does not show yet.
    const readAt = fetched.updated_seq;
    if (typeof readAt !== "number") continue;
    for (const { ev } of recent) {
      if (ev.seq > readAt) applyEvent(d, ev, (n, k) => n === name && k === key);
    }
  }
  useStore.setState({ collections: d.done() });
  tellFetched(name, taken);
}

export function patchRow(name: CollectionName, id: string, fields: AnyRow) {
  const d = new CopyOnWrite(getState().collections);
  d.patch(name, id, fields);
  useStore.setState({ collections: d.done() });
}

export function removeRow(name: CollectionName, id: string) {
  const d = new CopyOnWrite(getState().collections);
  d.drop(name, id);
  useStore.setState({ collections: d.done() });
}

export function markOpened(taskId: string) {
  useStore.setState((s) => (s.opened[taskId] ? s : { opened: { ...s.opened, [taskId]: true } }));
}

/** Empties the copy: at sign-out, and when the person may no longer see this workspace. */
export function clearStore() {
  appliedEarly.clear();
  left.clear();
  recent = [];
  useStore.setState({
    slug: "",
    ready: false,
    seq: 0,
    me: null,
    user: null,
    workspace: null,
    collections: emptyCollections(),
    opened: {},
    stream: "connecting",
    restLoaded: false,
    drafts: {},
    lostProjects: [],
  });
  for (const listener of replacedListeners) listener();
}

export { keyOf };

// The copy lives in this module; hot-swapping it in development would leave
// two copies, one fed by the stream and one read by the pages. Reload instead.
if (import.meta.hot) import.meta.hot.accept(() => window.location.reload());
