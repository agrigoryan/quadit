// How rows get into the collections: how a row is filed and how one feed
// event changes the copy (data/collections.ts says where each kind lives).

import {
  type AnyRow,
  COLLECTION_OF,
  type CollectionName,
  type Collections,
  type Dict,
  keyOf,
} from "@/data/collections";
import type { FeedEvent } from "@/types/core";
import { localPath } from "@/lib/url";

export function normalize(collection: CollectionName, row: AnyRow): AnyRow {
  if (collection !== "attachments" || !row.file) return row;
  const file = row.file as AnyRow;
  // A file inside a feed event comes without its address; it is always /f/<id>/<name>.
  const url = (file.url as string | undefined) ?? `/f/${String(file.id)}/${encodeURIComponent(String(file.name))}`;
  return {
    ...row,
    file: { ...file, url: localPath(url), preview_url: localPath(file.preview_url as string | undefined) },
  };
}

/** Copy-on-write over the collections: only tables that change are copied. */
/** The rows of a task the copy holds apart from it: they leave with it (moved out of reach, or purged). */
const TASK_ROWS = ["runs", "links", "worktrees"] as const;

/**
 * What a row hangs on, as the rows that leave with a task name it: its
 * thread (a run, a message, a file) or the task itself (a link, a
 * worktree). A thread's id is never an owner's, so one set holds both.
 */
export const hangsOn = (row: AnyRow): string | undefined =>
  typeof row.thread_id === "string" ? row.thread_id : typeof row.task_id === "string" ? row.task_id : undefined;

export class CopyOnWrite {
  private next: Partial<Record<CollectionName, Dict<AnyRow>>> = {};
  /** The tasks that left the copy in this batch (moved out of reach, purged), by id and by thread: their rows go with them at its end. */
  private leaving = new Set<string>();
  /** The rows of those tasks put after they left, in the batch's order, by "collection:key", with their task: kept. */
  private putSince = new Map<string, string>();
  constructor(private base: Collections) {}

  table(name: CollectionName): Dict<AnyRow> {
    return (this.next[name] ??= { ...(this.base[name] as Dict<AnyRow>) });
  }
  peek(name: CollectionName): Dict<AnyRow> {
    return this.next[name] ?? this.base[name];
  }
  put(name: CollectionName, row: AnyRow) {
    const key = keyOf(name, row);
    const on = hangsOn(row);
    if (on && this.leaving.has(on)) this.putSince.set(`${name}:${key}`, on);
    this.table(name)[key] = normalize(name, row);
  }
  /** Task taskID, of thread threadID, left the copy: the rows that hang on it (TASK_ROWS) go with it, once, at the batch's end. */
  leave(taskID: string, threadID: string | undefined) {
    const ids = threadID ? [taskID, threadID] : [taskID];
    for (const id of ids) this.leaving.add(id);
    // Left again: what it got since its last leaving goes too.
    for (const [key, on] of this.putSince) if (ids.includes(on)) this.putSince.delete(key);
  }
  patch(name: CollectionName, id: string, fields: AnyRow) {
    const cur = this.peek(name)[id];
    if (!cur) return;
    const row = { ...cur };
    for (const [field, value] of Object.entries(fields)) {
      if (value === null || value === undefined) delete row[field];
      else row[field] = value;
    }
    this.table(name)[id] = row;
  }
  drop(name: CollectionName, id: string) {
    if (id in this.peek(name)) delete this.table(name)[id];
  }
  done(): Collections {
    if (this.leaving.size > 0) {
      // Each collection read once for the whole batch, however many tasks left.
      for (const name of TASK_ROWS) {
        for (const [key, row] of Object.entries(this.peek(name))) {
          const on = hangsOn(row);
          if (on && this.leaving.has(on) && !this.putSince.has(`${name}:${key}`)) this.drop(name, key);
        }
      }
      this.leaving.clear();
      this.putSince.clear();
    }
    return { ...this.base, ...this.next } as Collections;
  }
}

/**
 * Applies one feed event to the draft. Applying an event twice is harmless.
 * With `only`, the event touches just the rows it names (used to replay
 * events over rows that arrived after them).
 */
export function applyEvent(
  d: CopyOnWrite,
  ev: FeedEvent,
  only?: (collection: CollectionName, key: string) => boolean,
): void {
  const name = COLLECTION_OF[ev.entity_type];
  const data = ev.data ?? {};
  if (!name) return;
  const wanted = (collection: CollectionName, key: string) => !only || only(collection, key);
  touchChat(d, ev, wanted);

  if (ev.type === "task.related") {
    applyRelated(d, ev, wanted);
    return;
  }
  // A task moved to a project the reader may not read is gone from their copy. It comes after the move: a reader
  // of both projects already holds it where it went, and keeps it.
  if (ev.type === "task.moved_out") {
    const held = d.peek("tasks")[ev.entity_id];
    if (held && held.project_id === ev.project_id && wanted("tasks", ev.entity_id)) {
      d.drop("tasks", ev.entity_id);
      dropTaskRows(d, ev.entity_id, held.thread_id);
    }
    return;
  }

  for (const att of data.attachments ?? []) {
    const row: AnyRow = att;
    if (wanted("attachments", keyOf("attachments", row))) d.put("attachments", row);
  }

  if (data.row) {
    const row = data.row;
    const key = keyOf(name, row);
    if (!wanted(name, key)) return;
    // A worktree the computer removed (or that went with its computer) is no longer one of the task's.
    if (name === "worktrees" && row.removed_at) d.drop(name, key);
    // A task opened earlier keeps nothing stale: the event row is complete.
    else d.put(name, row);
    return;
  }

  const id = name === "watchers" ? `${String(data.user_id ?? ev.audience_id)}:${ev.entity_id}` : ev.entity_id;
  if (data.gone === true) {
    if (wanted(name, id)) {
      const held = d.peek(name)[id];
      d.drop(name, id);
      // A task or a chat gone for good takes what hangs on it: the thread of the one held, else the event's
      // (taken to carry `thread_id`: needs the server).
      if (name === "tasks" || name === "chats") dropTaskRows(d, id, held?.thread_id ?? data.thread_id);
    }
    return;
  }
  if (data.changes) {
    const fields: AnyRow = {};
    for (const [field, change] of Object.entries(data.changes)) fields[field] = change.to;
    if (name === "tasks" || name === "chats") fields.updated_at = ev.at;
    // The server stamps every row it changes with the event's position; keep the copy's stamp
    // in step, so an older copy of the row arriving later (a fetch answered after the change)
    // is recognised as older, whatever kind of row it is.
    fields.updated_seq = ev.seq;
    for (const target of data.ids ?? [id]) {
      if (wanted(name, target)) d.patch(name, target, fields);
    }
  }
}

/**
 * What happens in a chat moves it up its person's list: the server sets
 * its `activity_seq` to the event's for a message, a file, a question and
 * what one of its tasks came to, with no event of the chat's own; the copy
 * does the same, keeping the larger. Each of those events is scoped to the
 * chat (`scope_type` "chat", its id).
 */
function touchChat(d: CopyOnWrite, ev: FeedEvent, wanted: (collection: CollectionName, key: string) => boolean) {
  if (ev.scope_type !== "chat" || !ev.scope_id) return;
  const touches =
    ev.type === "message.created" ||
    ev.type === "attachment.created" ||
    ev.entity_type === "decision" ||
    (ev.type === "handoff.updated" && !!ev.data?.outcome);
  if (!touches || !wanted("chats", ev.scope_id)) return;
  const chat = d.peek("chats")[ev.scope_id];
  if (chat && Number(chat.activity_seq ?? 0) < ev.seq) d.patch("chats", ev.scope_id, { activity_seq: ev.seq });
}

/** Drops the rows of task taskID, of thread threadID, that go with it (at the batch's end: CopyOnWrite.leave). */
function dropTaskRows(d: CopyOnWrite, taskID: string, threadID: unknown) {
  d.leave(taskID, typeof threadID === "string" ? threadID : undefined);
}

/**
 * `task.related` is a relation as told to the task at its `related_task_id` end. It reaches a
 * reader of that task who may not read the relation's own event (its `task_id` end is in a
 * project they cannot read), so it adds the row, or drops it when `removed`, as /list/relations
 * gives it to that reader: the far end (`other_id`) blank when the event leaves it out. A reader
 * of both ends got the whole row from the relation's own event just before, and it is kept.
 */
function applyRelated(d: CopyOnWrite, ev: FeedEvent, wanted: (collection: CollectionName, key: string) => boolean) {
  const data = ev.data;
  const id = typeof data.relation === "string" ? data.relation : "";
  if (!id || !wanted("relations", id)) return;
  if (data.removed === true) {
    d.drop("relations", id);
    return;
  }
  if (id in d.peek("relations")) return;
  d.put("relations", {
    id,
    task_id: typeof data.other_id === "string" ? data.other_id : "",
    related_task_id: ev.entity_id,
    type: data.type,
    created_by: ev.actor_id,
    created_at: ev.at,
  });
}

/** The rows an event names: the keys it would write in its own collection. */
export function targetsOf(ev: FeedEvent): { collection: CollectionName; keys: string[]; gone: boolean } | null {
  const name = COLLECTION_OF[ev.entity_type];
  if (!name) return null;
  const data = ev.data ?? {};
  if (data.row) return { collection: name, keys: [keyOf(name, data.row)], gone: false };
  const id = name === "watchers" ? `${String(data.user_id ?? ev.audience_id)}:${ev.entity_id}` : ev.entity_id;
  return { collection: name, keys: data.ids ?? [id], gone: data.gone === true };
}
