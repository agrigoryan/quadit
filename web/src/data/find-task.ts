// Looking up a task the store does not hold. The starting copy leaves out
// what is in the trash, and the finished work (done, canceled, archived)
// arrives a while after the rest; a task's page, a relation's row or a
// mention in a text that names one of those asks the server for it here, and
// the answer goes into the store, where the feed keeps it current. The server
// also knows the keys a task had before it moved to another project, so a key
// written before the move still finds the task, under its new key.

import { useQueries, useQuery } from "@tanstack/react-query";
import { api, workspacePath } from "@/data/api";
import { inWorkspace, isNotFound, readError } from "@/data/query";
import {
  useChatByKeyEvenIfGone,
  useLookupEvenIfGone,
  useRowEvenIfGone,
  useSlug,
  useTaskByKeyEvenIfGone,
} from "@/data/selectors";
import { getState, mergeRows, useStore } from "@/data/store";
import { ownerIn } from "@/data/thread-owners";
import { taskKeys } from "@/data/task-detail";
import type { Chat } from "@/types/chats";
import type { Epic, Task } from "@/types/core";
import type { Doc } from "@/types/docs";

/** The task a key names, and where the look for it stands when the store does not have it. */
export interface FindTask {
  /** The task, trashed and archived ones too. Its key differs from the one asked for when it has moved since. */
  task: Task | undefined;
  /** The key is a chat's (C-N): its row, which is never a task (its page is the chat's). */
  chat?: Chat;
  /** True while the answer is on its way. */
  looking: boolean;
  /** Why the server could not answer, or "". A task that is not there is not an error. */
  error: string;
  retry: () => void;
}

/** A chat's key: "C-" and its number (a project's key has two letters or more, so no task's key is one). */
export const isChatKey = (key: string) => /^C-\d+$/i.test(key);

/**
 * Fetches a task (by key, a former key, or id), or a chat by key, into the store and gives its
 * id; null when the server says there is no such task, or none for this
 * person.
 */
async function fetchTaskRow(slug: string, keyOrId: string, signal: AbortSignal): Promise<string | null> {
  try {
    if (isChatKey(keyOrId)) {
      // A chat's row as stored: GET /chats/{key}?raw=1's `chat`.
      const raw = await api.get<{ chat: Chat }>(
        workspacePath(slug, `/chats/${encodeURIComponent(keyOrId)}?raw=1`),
        signal,
      );
      mergeRows("chats", [raw.chat]);
      return raw.chat.id;
    }
    const raw = await api.get<{ task: Task }>(
      workspacePath(slug, `/tasks/${encodeURIComponent(keyOrId)}?raw=1`),
      signal,
    );
    mergeRows("tasks", [raw.task]);
    return raw.task.id;
  } catch (err) {
    if (isNotFound(err)) return null;
    throw err;
  }
}

/**
 * The task with this key: from the store, or else asked of the server
 * (unless `ask` is false: a mention waits for the finished work to arrive
 * before it asks). A failed look is tried again when the live stream comes
 * back.
 */
export function useFindTask(taskKey: string, ask = true): FindTask {
  const slug = useSlug();
  const here = useTaskByKeyEvenIfGone(taskKey);
  const chatHere = useChatByKeyEvenIfGone(taskKey);
  const found = useQuery({
    queryKey: taskKeys.row(slug, taskKey),
    queryFn: ({ signal }) => fetchTaskRow(slug, taskKey, signal),
    enabled: ask && !here && !chatHere,
  });
  // Found under a former key, the task is in the store by its id; a chat's row is in the chats.
  const moved = useRowEvenIfGone("tasks", here ? undefined : (found.data ?? undefined));
  const chatFound = useRowEvenIfGone("chats", here || chatHere ? undefined : (found.data ?? undefined));
  const task = here ?? moved;
  const chat = task ? undefined : (chatHere ?? chatFound);
  const error = task || chat || !ask ? "" : readError(found.error);
  // A 401 is no answer: the person is on the way to sign in.
  const looking = !task && !chat && ask && (found.isPending || (!!found.error && !error));
  return { task, chat, looking, error, retry: () => void found.refetch() };
}

/**
 * Fetches tasks the store does not hold yet, by id, so a row that names one
 * can be drawn. Each is asked for once; one that failed is asked again when
 * the stream comes back, or when a row that names it is drawn again.
 */
export function useEnsureTasks(ids: string[]) {
  const slug = useSlug();
  const tasks = useLookupEvenIfGone("tasks");
  useQueries({
    queries: ids
      .filter((id) => !tasks[id])
      .map((id) => ({
        queryKey: taskKeys.row(slug, id),
        queryFn: ({ signal }: { signal: AbortSignal }) => fetchTaskRow(slug, id, signal),
        // Once there, the task is in the store and the feed keeps it current.
        staleTime: Infinity,
      })),
  });
}

/** GET /threads/{id}: the owner of a thread, with which kind it is; 404 where the owner's own read would be. */
interface ThreadRead {
  kind: "task" | "chat" | "doc" | "epic";
  task?: Task;
  chat?: Chat;
  doc?: Doc;
  epic?: Epic;
}

const threadKey = (slug: string, threadId: string) => [...inWorkspace(slug), "thread-owner", threadId] as const;

/**
 * Reads the owner of a thread the copy does not hold (an inbox item names
 * only its thread) into the store; nothing when the server says there is
 * none for this person.
 */
export async function fetchThreadOwner(slug: string, threadId: string, signal?: AbortSignal): Promise<true> {
  try {
    const read = await api.get<ThreadRead>(workspacePath(slug, `/threads/${encodeURIComponent(threadId)}`), signal);
    if (getState().slug !== slug) return true;
    if (read.kind === "task" && read.task) mergeRows("tasks", [read.task]);
    else if (read.kind === "chat" && read.chat) mergeRows("chats", [read.chat]);
    else if (read.kind === "doc" && read.doc) mergeRows("docs", [read.doc]);
    else if (read.kind === "epic" && read.epic) mergeRows("epics", [read.epic]);
  } catch (err) {
    if (!isNotFound(err)) throw err;
  }
  return true;
}

/**
 * Fetches the owners of threads the store does not hold, so a row that
 * names only its thread can be drawn. Each is asked for once; one that
 * failed is asked again when the stream comes back, or when a row that
 * names it is drawn again.
 */
export function useEnsureThreads(threadIds: string[]) {
  const slug = useSlug();
  const held = useStore((s) => s.collections);
  useQueries({
    queries: threadIds
      .filter((id) => !ownerIn(held, id))
      .map((id) => ({
        queryKey: threadKey(slug, id),
        queryFn: ({ signal }: { signal: AbortSignal }) => fetchThreadOwner(slug, id, signal),
        // Once there, the owner is in the store and the feed keeps it current.
        staleTime: Infinity,
      })),
  });
}
