// What the chat pages read from the copy: the reader's own chats for the
// sidebar, a chat's tasks (its hand-offs joined to the tasks the reader
// has), the chat a task came from, and what this browser remembers of the
// last chat started (its project, and its agent in each project).

import { useMemo } from "react";
import { useLookupEvenIfGone, useMe, useRows } from "@/data/selectors";
import { readKept, keep } from "@/lib/kept";
import type { Handoff } from "@/types/chats";
import type { Task } from "@/types/core";
import { isOpenRun, type Run } from "@/types/runs";

/** How many of the reader's chats the sidebar lists. */
export const SIDEBAR_CHATS = 8;

/** Newest activity first. */
const byActivity = (a: Task, b: Task) => b.activity_seq - a.activity_seq;

/** The reader's own chats, not archived or trashed, newest activity first. */
export function useMyChats(): Task[] {
  const chats = useRows("chats");
  const me = useMe().user_id;
  return useMemo(() => chats.filter((c) => c.created_by === me && !c.archived_at).sort(byActivity), [chats, me]);
}

/**
 * Whether a chat wants a look: its agent is working in it (a run claimed or
 * running), or its agent's last message to the reader is unread (an inbox
 * item of the reader's, on the chat, by its agent, not read).
 */
export function useChatsWithNews(chats: Task[]): Set<string> {
  const runs = useRows("runs");
  const notifications = useRows("notifications");
  const me = useMe().user_id;
  return useMemo(() => {
    const ids = new Set(chats.map((c) => c.id));
    const agentOf = new Map(chats.map((c) => [c.id, c.assignee_id]));
    const out = new Set<string>();
    for (const run of runs) {
      if (ids.has(run.task_id) && (run.state === "claimed" || run.state === "running")) out.add(run.task_id);
    }
    for (const n of notifications) {
      if (!n.task_id || !ids.has(n.task_id) || n.user_id !== me || n.read_at) continue;
      if (n.actor_id === agentOf.get(n.task_id)) out.add(n.task_id);
    }
    return out;
  }, [chats, runs, notifications, me]);
}

/** One task of a chat, as its side lists it. */
export interface ChatTask {
  handoff: Handoff;
  task: Task;
  /** Its newest run: what the run's state says in a word. */
  run: Run | undefined;
}

/** The newest of runs, by when each was asked for. */
const newest = (runs: Run[]) =>
  runs.reduce<Run | undefined>((a, b) => (!a || b.requested_at > a.requested_at ? b : a), undefined);

/**
 * The tasks a chat handed off that the reader has, oldest first: a task the
 * reader may not read, or that is not in the copy, is left out (no blank
 * row); a hand-off deleted is gone from the copy with its row.
 */
export function useChatTasks(chatId: string): ChatTask[] {
  const handoffs = useRows("handoffs");
  const tasks = useLookupEvenIfGone("tasks");
  const runs = useRows("runs");
  return useMemo(() => {
    const out: ChatTask[] = [];
    for (const handoff of handoffs) {
      if (handoff.chat_id !== chatId) continue;
      const task = tasks[handoff.task_id];
      if (!task || task.deleted_at) continue;
      out.push({ handoff, task, run: newest(runs.filter((r) => r.task_id === task.id)) });
    }
    return out.sort((a, b) => a.handoff.created_at - b.handoff.created_at || a.task.number - b.task.number);
  }, [handoffs, tasks, runs, chatId]);
}

/** The chat a task came from, when the reader has it: the first chat that handed it off. */
export function useChatOfTask(taskId: string): Task | undefined {
  const handoffs = useRows("handoffs");
  const chats = useLookupEvenIfGone("chats");
  return useMemo(
    () =>
      handoffs
        .filter((h) => h.task_id === taskId && chats[h.chat_id] && !chats[h.chat_id]?.deleted_at)
        .sort((a, b) => a.created_at - b.created_at)
        .map((h) => chats[h.chat_id])[0],
    [handoffs, chats, taskId],
  );
}

/** Whether a run of the chat is open (asked for, starting or working). */
export function useChatRunOpen(chatId: string): boolean {
  const runs = useRows("runs");
  return runs.some((r) => r.task_id === chatId && isOpenRun(r));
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
