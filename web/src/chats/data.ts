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
import type { Notification, Task } from "@/types/core";
import { isOpenRun, type Run } from "@/types/runs";
import type { Worktree } from "@/types/runners";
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

/** Why a chat in the sidebar wants a look: its agent is at work in it, or its newest message is the agent's and unread. */
export type ChatNews = "working" | "reply";

/**
 * What is new in each of `chats` (none when `enabled` is false: the
 * sidebar folded to icons shows no chats). "working": the chat's agent has
 * a run claimed or running on it. "reply": the newest message in it is the
 * agent's, and the reader's inbox item for it is unread (a question, or an
 * older reply followed by a newer message of a person's, is not one).
 * Runs, items and messages are each read once per change of their table.
 */
export function useChatNews(chats: Chat[], enabled = true): Map<string, ChatNews> {
  const runs = useRows("runs");
  const notifications = useRows("notifications");
  const comments = useRows("messages");
  const me = useMe().user_id;
  // The agents at work, by the thread they work on.
  const working = useMemo(() => {
    const out = new Map<string, Set<string>>();
    if (!enabled) return out;
    for (const run of runs) {
      if (run.state !== "claimed" && run.state !== "running") continue;
      let agents = out.get(run.thread_id);
      if (!agents) out.set(run.thread_id, (agents = new Set()));
      agents.add(run.agent_id);
    }
    return out;
  }, [runs, enabled]);
  // The newest message the copy holds, by thread.
  const newestMessage = useMemo(() => {
    const out = new Map<string, { seq: number; author: string }>();
    if (!enabled) return out;
    for (const c of comments) {
      const had = out.get(c.thread_id);
      if (!had || c.created_seq > had.seq) out.set(c.thread_id, { seq: c.created_seq, author: c.author_id });
    }
    return out;
  }, [comments, enabled]);
  // The reader's newest item about a message, by thread.
  const newestItem = useMemo(() => {
    const out = new Map<string, Notification>();
    if (!enabled) return out;
    for (const n of notifications) {
      if (!n.thread_id || n.user_id !== me || n.entity_type !== "message") continue;
      const had = out.get(n.thread_id);
      if (!had || n.seq > had.seq) out.set(n.thread_id, n);
    }
    return out;
  }, [notifications, me, enabled]);
  return useMemo(() => {
    const out = new Map<string, ChatNews>();
    if (!enabled) return out;
    for (const chat of chats) {
      if (working.get(chat.thread_id)?.has(chat.agent_id)) {
        out.set(chat.id, "working");
        continue;
      }
      const item = newestItem.get(chat.thread_id);
      if (!item || item.read_at || item.actor_id !== chat.agent_id) continue;
      const message = newestMessage.get(chat.thread_id);
      if (message && message.seq > item.seq && message.author !== chat.agent_id) continue;
      out.set(chat.id, "reply");
    }
    return out;
  }, [chats, working, newestItem, newestMessage, enabled]);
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
  const lastTree = useMemo(
    () =>
      newestBy(
        trees.filter((w) => !w.removed_at),
        (w) => w.task_id,
        (a, b) => (a.told_at ?? 0) > (b.told_at ?? 0),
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
