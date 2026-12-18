// What the chat pages read from the copy: the reader's own chats for the
// sidebar, a chat's tasks (its hand-offs joined to the tasks the reader
// has), the chat a task came from, and what this browser remembers of the
// last chat started (its project, and its agent in each project).

import { useMemo } from "react";
import { useCan } from "@/data/access";
import { useLookupEvenIfGone, useMe, useRows } from "@/data/selectors";
import { chatAmong } from "@/data/threads";
import { readKept, keep } from "@/lib/kept";
import type { Chat, Handoff } from "@/types/chats";
import type { Task } from "@/types/core";
import { isOpenRun, type Run } from "@/types/runs";
import type { Worktree } from "@/types/worktrees";
import { useEnsureTasks } from "@/data/find-task";

/** How many of the reader's chats the sidebar lists. */
export const SIDEBAR_CHATS = 8;

/** Newest activity first. */
const byActivity = (a: Chat, b: Chat) => b.activity_seq - a.activity_seq;

/** The reader's own chats, not archived or trashed, newest activity first. */
export function useMyChats(): Chat[] {
  const chats = useRows("chats");
  const me = useMe().user_id;
  return useMemo(() => chats.filter((c) => c.created_by === me && !c.archived_at).sort(byActivity), [chats, me]);
}

/** One task of a chat, as its side lists it. */
export interface ChatTask {
  handoff: Handoff;
  task: Task;
  /** Its newest run: what the run's state says in a word. */
  run: Run | undefined;
  /** Its worktree the copy holds, the newest told: what its branch holds. */
  tree: Worktree | undefined;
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
  return useMemo(() => {
    const out: ChatTask[] = [];
    for (const handoff of handoffs) {
      const task = tasks[handoff.task_id];
      if (!task || task.deleted_at) continue;
      out.push({ handoff, task, run: lastRun.get(task.thread_id), tree: lastTree.get(task.id) });
    }
    return out.sort((a, b) => a.handoff.created_at - b.handoff.created_at || a.task.number - b.task.number);
  }, [handoffs, tasks, lastRun, lastTree]);
}

/** The chat a task came from, when the reader has it: the first chat that handed it off. */
export function useChatOfTask(taskId: string): Chat | undefined {
  const handoffs = useRows("handoffs");
  const chats = useLookupEvenIfGone("chats");
  return useMemo(
    () =>
      handoffs
        .filter((h) => h.task_id === taskId && !chatAmong(chats, h.thread_id)?.deleted_at)
        .sort((a, b) => a.created_at - b.created_at)
        .map((h) => chatAmong(chats, h.thread_id))
        .find((chat) => !!chat),
    [handoffs, chats, taskId],
  );
}

/** Whether a run of the chat is open (asked for, starting or working). */
export function useChatRunOpen(chat: Chat): boolean {
  const runs = useRows("runs");
  return runs.some((r) => r.thread_id === chat.thread_id && isOpenRun(r));
}

/** Whether the reader may start a chat: a person (an agent starts none) who may write some project. */
export function useMayStartChat(): boolean {
  const me = useMe();
  const can = useCan();
  const projects = useRows("projects");
  return me.kind !== "agent" && projects.some((p) => can.edit(p.id));
}

const LAST = "quadit.chat.last";

/** The project and agent of the last chat started here: the next one starts with them. */
interface LastChat {
  project?: string;
  /** The agent last picked in each project, by project id. */
  agents?: Record<string, string>;
}

export const readLastChat = (): LastChat => readKept<LastChat>(LAST, {});

/** Remembers the project and the agent of a chat just started. */
export function keepLastChat(projectId: string, agentId: string) {
  const last = readLastChat();
  keep(LAST, { project: projectId, agents: { ...last.agents, [projectId]: agentId } });
}
