// An inbox item is read once what it is about has been looked at: a task,
// a chat or a page, loaded and shown for a moment marks the unread items about it
// read. Quietly: it follows from looking, is not a step to undo, and when
// the server refuses it (a task in the trash) nothing is said and nothing
// changes on screen; the feed brings the items read when it is accepted.

import { useEffect } from "react";
import { useCan } from "@/data/access";
import { mutate } from "@/data/mutate";
import { getState, type StoreState, useStore } from "@/data/store";
import type { Notification } from "@/types/core";

/** How long a task or page stays shown before its items count as seen: flipping through a list reads nothing. */
export const SEEN_AFTER_MS = 1000;

/**
 * What was opened: a task, a chat or a page, by id, with its thread (what
 * its items are about); `ready` once it has loaded, without error, and can
 * be read.
 */
type Opened = {
  taskId?: string;
  chatId?: string;
  docId?: string;
  threadId: string | undefined;
  ready: boolean;
  /**
   * Items that come while it is open and shown are read too, after the same
   * moment: a chat being read, whose agent's replies would otherwise fill the
   * inbox under the reader's eyes.
   */
  live?: boolean;
};

/**
 * Marks my unread inbox items about what is open read once it has been
 * loaded and shown for a moment: a task opened in a background tab waits
 * until it is looked at, and the moment starts over each time the page is
 * shown again. Those unread when the moment began, not ones that came
 * during it; with `live`, each that comes starts a moment of its own. A
 * member who may change nothing marks nothing.
 */
export function useReadWhenSeen({ taskId, chatId, docId, threadId, ready, live = false }: Opened) {
  const { write } = useCan();
  // Which of my items about it are unread, while they are followed: each that comes starts the moment again.
  const arrived = useStore((s) => (live && threadId ? unreadIn(s, threadId) : ""));
  useEffect(() => {
    if (!write || !ready || !threadId || (!taskId && !chatId && !docId)) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const count = () => {
      clearTimeout(timer);
      timer = undefined;
      if (document.visibilityState !== "visible") return;
      const unread = unreadAbout(threadId);
      if (unread.length > 0) timer = setTimeout(() => read(unread, { taskId }), SEEN_AFTER_MS);
    };
    count();
    document.addEventListener("visibilitychange", count);
    return () => {
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", count);
    };
  }, [write, ready, taskId, chatId, docId, threadId, arrived]);
}

/** My unread, live items about a thread: a task's, a chat's or a page's. */
function unreadAbout(threadId: string, state: StoreState = getState()): Notification[] {
  const { collections, me } = state;
  return Object.values(collections.notifications).filter(
    (n) => n.user_id === me?.user_id && !n.read_at && !n.archived_at && n.thread_id === threadId,
  );
}

/** Those items' ids, as one string: the same while no item comes or goes. */
const unreadIn = (state: StoreState, threadId: string) =>
  unreadAbout(threadId, state)
    .map((n) => n.id)
    .join(",");

/**
 * Marks the items read: a task's by the task, up to the newest of them; a
 * chat's or a page's by their ids (the change names neither a chat nor a page).
 * Nothing is shown ahead of the server and nothing is said if it refuses.
 */
function read(items: Notification[], { taskId }: { taskId?: string }) {
  const upTo = Math.max(...items.map((n) => n.seq));
  const args = taskId ? { task: taskId, up_to: upTo } : { ids: items.map((n) => n.id) };
  // A refusal is nobody's to hear about: the person only looked.
  mutate({ type: "notification.read", args }, undefined, { quiet: true }).catch(() => {});
}
