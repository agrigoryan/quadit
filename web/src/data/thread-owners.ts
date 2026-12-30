// What a thread is: the one place that maps a `thread_id` to its owner.
//
// A task, a chat, an epic and a page each own exactly one thread; the rows
// on a timeline (messages, decisions, runs, files, inbox items, hand-offs)
// carry the thread's id and no id of its owner. The owner is found here,
// from the owner rows the copy already holds, and nowhere else: a thread id
// is never an owner's id, and never typed by anyone.
//
// The index is built once per change of each owner table (the store copies
// a table only when one of its rows changes), so a lookup is a map read and
// the same owner object comes back while its table is unchanged. These read
// a copy given to them (the store's own reads use them); data/threads.ts
// reads the store's.

import type { Collections, Dict } from "@/data/collections";
import type { Chat } from "@/types/chats";
import type { Epic, Task } from "@/types/core";
import type { Doc } from "@/types/docs";

/** A thread's owner, with which kind it is. */
export type ThreadOwner =
  { kind: "task"; row: Task } | { kind: "chat"; row: Chat } | { kind: "epic"; row: Epic } | { kind: "doc"; row: Doc };

export type ThreadKind = ThreadOwner["kind"];

type OwnerOf<K extends ThreadKind> = Extract<ThreadOwner, { kind: K }>;

/**
 * A task or a chat, tagged with which (by the table it came from): what holds
 * decisions and runs, and what the inbox and the work views name by key.
 */
export type TaskOrChat = OwnerOf<"task"> | OwnerOf<"chat">;

/** A task, tagged as one: what a task's page and its timeline hold. */
export type TaskOwner = OwnerOf<"task">;

/** By thread id, each owner of one table, built once per table. */
function indexer<K extends ThreadKind>(kind: K) {
  const memo = new WeakMap<Dict<OwnerOf<K>["row"]>, Map<string, OwnerOf<K>>>();
  return (table: Dict<OwnerOf<K>["row"]>): Map<string, OwnerOf<K>> => {
    let index = memo.get(table);
    if (!index) {
      index = new Map();
      for (const row of Object.values(table)) {
        if (row.thread_id) index.set(row.thread_id, { kind, row } as OwnerOf<K>);
      }
      memo.set(table, index);
    }
    return index;
  };
}

const tasksByThread = indexer("task");
const chatsByThread = indexer("chat");
const epicsByThread = indexer("epic");
const docsByThread = indexer("doc");

/** The owner of a thread in the copy `c`, whatever became of it (trashed, archived): undefined when the copy holds none. */
export function ownerIn(c: Collections, threadId: string | undefined): ThreadOwner | undefined {
  if (!threadId) return undefined;
  return (
    tasksByThread(c.tasks).get(threadId) ??
    chatsByThread(c.chats).get(threadId) ??
    docsByThread(c.docs).get(threadId) ??
    epicsByThread(c.epics).get(threadId)
  );
}

/** The task of `tasks` whose thread this is; undefined for another kind's thread. */
export const taskAmong = (tasks: Dict<Task>, threadId: string | undefined): Task | undefined =>
  threadId ? tasksByThread(tasks).get(threadId)?.row : undefined;

/** The chat of `chats` whose thread this is. */
export const chatAmong = (chats: Dict<Chat>, threadId: string | undefined): Chat | undefined =>
  threadId ? chatsByThread(chats).get(threadId)?.row : undefined;

/** The task whose thread this is, in the copy `c`; undefined for another kind's thread. */
export const taskIn = (c: Collections, threadId: string | undefined): Task | undefined => taskAmong(c.tasks, threadId);

/** The chat whose thread this is, in the copy `c`. */
export const chatIn = (c: Collections, threadId: string | undefined): Chat | undefined => chatAmong(c.chats, threadId);

/** The page whose thread this is, in the copy `c`. */
export const docIn = (c: Collections, threadId: string | undefined): Doc | undefined =>
  threadId ? docsByThread(c.docs).get(threadId)?.row : undefined;

/** The epic whose thread this is, in the copy `c`. */
export const epicIn = (c: Collections, threadId: string | undefined): Epic | undefined =>
  threadId ? epicsByThread(c.epics).get(threadId)?.row : undefined;

/** The task or the chat whose thread this is, in the copy `c`: what a decision, a run or an inbox item is on. */
export const taskOrChatIn = (c: Collections, threadId: string | undefined): TaskOrChat | undefined =>
  taskOrChatAmong(c.tasks, c.chats, threadId);

/** taskOrChatIn over tables of tasks and chats of one's own choosing (the live ones: selectors.useLookup). */
export const taskOrChatAmong = (
  tasks: Dict<Task>,
  chats: Dict<Chat>,
  threadId: string | undefined,
): TaskOrChat | undefined =>
  threadId ? (tasksByThread(tasks).get(threadId) ?? chatsByThread(chats).get(threadId)) : undefined;

/** Whether a task-or-chat is a chat: by its tag. */
export const isChat = (owner: TaskOrChat): owner is OwnerOf<"chat"> => owner.kind === "chat";

/** Whether it is in the trash: a chat never is, it goes with its project or person. */
export const isTrashed = (owner: TaskOrChat): boolean => !isChat(owner) && !!owner.row.deleted_at;

/** By row, the tagged owner made for it: the same object while the row is unchanged. */
const tagged = new WeakMap<Task | Chat, TaskOrChat>();

/** A task row, from the tasks, tagged as a task (a task's page holds one). */
export function taskOwner(row: Task): TaskOwner {
  let owner = tagged.get(row) as TaskOwner | undefined;
  if (!owner) tagged.set(row, (owner = { kind: "task", row }));
  return owner;
}

/** A chat row, from the chats, tagged as a chat (a chat's page holds one). */
export function chatOwner(row: Chat): TaskOrChat {
  let owner = tagged.get(row);
  if (!owner) tagged.set(row, (owner = { kind: "chat", row }));
  return owner;
}
