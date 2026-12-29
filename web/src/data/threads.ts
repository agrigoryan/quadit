// A thread's owner as the store holds it now: data/thread-owners.ts, the
// one place that maps a `thread_id` to its owner, read from the store's copy.

import { getState, useStore } from "@/data/store";
import { chatIn, isChat, ownerIn, taskIn, taskOrChatIn, type TaskOrChat, type ThreadOwner } from "@/data/thread-owners";
import type { Chat } from "@/types/chats";
import type { Task } from "@/types/core";

export {
  chatAmong,
  chatIn,
  docIn,
  epicIn,
  chatOwner,
  isChat,
  isTrashed,
  ownerIn,
  taskAmong,
  taskIn,
  taskOrChatAmong,
  taskOrChatIn,
  taskOwner,
  type TaskOrChat,
  type TaskOwner,
  type ThreadKind,
  type ThreadOwner,
} from "@/data/thread-owners";

/** A thread's owner, whatever became of it. */
export function useThreadOwner(threadId: string | undefined): ThreadOwner | undefined {
  return useStore((s) => ownerIn(s.collections, threadId));
}

/** useThreadOwner outside a component. */
export const getThreadOwner = (threadId: string | undefined): ThreadOwner | undefined =>
  ownerIn(getState().collections, threadId);

/** The task whose thread this is, whatever became of it. */
export function useThreadTask(threadId: string | undefined): Task | undefined {
  return useStore((s) => taskIn(s.collections, threadId));
}

/** useThreadTask outside a component. */
export const getThreadTask = (threadId: string | undefined): Task | undefined =>
  taskIn(getState().collections, threadId);

/** The chat whose thread this is, whatever became of it. */
export function useThreadChat(threadId: string | undefined): Chat | undefined {
  return useStore((s) => chatIn(s.collections, threadId));
}

/** The task or the chat whose thread this is, whatever became of it. */
export function useThreadTaskOrChat(threadId: string | undefined): TaskOrChat | undefined {
  return useStore((s) => taskOrChatIn(s.collections, threadId));
}

/** useThreadTaskOrChat outside a component. */
export const getThreadTaskOrChat = (threadId: string | undefined): TaskOrChat | undefined =>
  taskOrChatIn(getState().collections, threadId);

/** Not trashed or archived (selectors.isLive, which this file does not import: the store reads it). */
const isLive = (owner: TaskOrChat) => isChat(owner) || (!owner.row.deleted_at && !owner.row.archived_at);

/** useThreadTaskOrChat, live only: not trashed or archived. */
export function useLiveThreadTaskOrChat(threadId: string | undefined): TaskOrChat | undefined {
  const owner = useThreadTaskOrChat(threadId);
  return owner && isLive(owner) ? owner : undefined;
}

/** getThreadTaskOrChat, live only: not trashed or archived. */
export function getLiveThreadTaskOrChat(threadId: string | undefined): TaskOrChat | undefined {
  const owner = getThreadTaskOrChat(threadId);
  return owner && isLive(owner) ? owner : undefined;
}
