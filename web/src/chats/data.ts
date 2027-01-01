// What the chat pages read from the copy: a project's main chat and the
// reader's own, a chat's tasks (its hand-offs joined to the tasks the
// reader has), and the chat a task came from.

import { useMemo } from "react";
import { mayBeGivenWork } from "@/data/access";
import { useLookupEvenIfGone, useMe, useMembers, useRows } from "@/data/selectors";
import { chatAmong } from "@/data/threads";
import type { Chat, Handoff } from "@/types/chats";
import type { Task } from "@/types/core";
import type { Review } from "@/types/reviews";
import type { Run } from "@/types/runs";
import type { Worktree } from "@/types/worktrees";
import { useEnsureTasks } from "@/data/find-task";

/**
 * The main chat of a project; with no project, the reader's own, the
 * workspace chat (the copy holds no one else's). The one place that says
 * which of an owner's chats that is.
 */
export function useMainChat(projectId?: string): Chat | undefined {
  return useRows("chats").find((c) => c.main && (projectId ? c.project_id === projectId : !c.project_id));
}

/** Whether people beside the reader may read the chat: its project's; the reader's own is theirs alone. */
export function useSharedChat(chat: Chat): boolean {
  const me = useMe().user_id;
  const members = useMembers();
  return (
    !!chat.project_id &&
    members.some(
      (m) =>
        m.kind !== "agent" &&
        m.user_id !== me &&
        !m.removed_at &&
        !m.suspended_at &&
        mayBeGivenWork(m, chat.project_id),
    )
  );
}

/** One task of a chat, as its side lists it. */
export interface ChatTask {
  handoff: Handoff;
  task: Task;
  /** Its newest run: what the run's state says in a word. */
  run: Run | undefined;
  /** Its worktree the copy holds, the newest told: what its branch holds. */
  tree: Worktree | undefined;
  /** The latest review of its change, when it had one. */
  review?: Review;
}

/** By what `by` gives (a task's id, a thread's), the newest of the rows `newer` prefers. */
function newestBy<T>(rows: T[], by: (row: T) => string, newer: (a: T, b: T) => boolean): Map<string, T> {
  const out = new Map<string, T>();
  for (const row of rows) {
    const had = out.get(by(row));
    if (!had || newer(row, had)) out.set(by(row), row);
  }
  return out;
}

/**
 * The tasks a chat handed off that the reader has, oldest first: a task the
 * reader may not read, or that is not in the copy, is left out (no blank
 * row); one the copy does not hold yet (closed, read later) is asked for. A
 * hand-off deleted is gone from the copy with its row. Runs and worktrees
 * are indexed by task once per change of their table.
 */
export function useChatTasks(chat: Chat): ChatTask[] {
  const all = useRows("handoffs");
  const threadId = chat.thread_id;
  const handoffs = useMemo(() => all.filter((h) => h.thread_id === threadId), [all, threadId]);
  useEnsureTasks(useMemo(() => handoffs.map((h) => h.task_id), [handoffs]));
  const tasks = useLookupEvenIfGone("tasks");
  const runs = useRows("runs");
  const trees = useRows("worktrees");
  const lastRun = useMemo(
    () =>
      newestBy(
        runs,
        (r) => r.thread_id,
        (a, b) => a.requested_at > b.requested_at,
      ),
    [runs],
  );
  // A task's latest tree: its highest generation.
  const lastTree = useMemo(
    () =>
      newestBy(
        trees.filter((w) => !!w.task_id),
        (w) => w.task_id ?? "",
        (a, b) => a.generation > b.generation,
      ),
    [trees],
  );
  const reviews = useRows("reviews");
  const lastReview = useMemo(
    () =>
      newestBy(
        reviews,
        (r) => r.task_id,
        (a, b) => a.created_at > b.created_at || (a.created_at === b.created_at && a.id > b.id),
      ),
    [reviews],
  );
  return useMemo(() => {
    const out: ChatTask[] = [];
    for (const handoff of handoffs) {
      const task = tasks[handoff.task_id];
      if (!task || task.deleted_at) continue;
      out.push({
        handoff,
        task,
        run: lastRun.get(task.thread_id),
        tree: lastTree.get(task.id),
        review: lastReview.get(task.id),
      });
    }
    return out.sort((a, b) => a.handoff.created_at - b.handoff.created_at || a.task.number - b.task.number);
  }, [handoffs, tasks, lastRun, lastTree, lastReview]);
}

/** The chat a task came from, when the reader has it: the first chat that handed it off. */
export function useChatOfTask(taskId: string): Chat | undefined {
  const handoffs = useRows("handoffs");
  const chats = useLookupEvenIfGone("chats");
  return useMemo(
    () =>
      handoffs
        .filter((h) => h.task_id === taskId && !!chatAmong(chats, h.thread_id))
        .sort((a, b) => a.created_at - b.created_at)
        .map((h) => chatAmong(chats, h.thread_id))
        .find((chat) => !!chat),
    [handoffs, chats, taskId],
  );
}
