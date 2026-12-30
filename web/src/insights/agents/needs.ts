// What each agent needs of the reader: what the yellow mark of an agent
// counts and what its page puts first, one and the same, so that the mark
// never points at nothing. It is the open questions it asks of them, its
// tasks that wait on them, handed back for a look at the result, and its
// work that was cut short and does not go on by itself, which the server
// says by an inbox item and takes back once the agent works there again.
// Only on live tasks and chats: one in the trash or the archive waits on no
// one.

import { useMemo } from "react";
import { useLookup, useMe, useOpenDecisionsByThread, useRows } from "@/data/selectors";
import type { Dict } from "@/data/store";
import { isChat, taskOrChatAmong, type TaskOrChat } from "@/data/threads";
import type { Chat } from "@/types/chats";
import { type Decision, isOpenCategory, type Notification, type Task } from "@/types/core";
import type { Run } from "@/types/runs";

export interface Needs {
  /** The questions it asks, oldest first, each with the task or the chat it was asked on. */
  questions: { decision: Decision; parent: TaskOrChat }[];
  /** Its tasks handed back, oldest first; one with a question of the reader's open is told by that question. */
  reviews: Task[];
  /** Its work cut short, oldest first, each with the inbox item that says it. */
  interrupted: { run: Run; parent: TaskOrChat; item: Notification }[];
}

export const NO_NEEDS: Needs = { questions: [], reviews: [], interrupted: [] };

/** How many things wait on the reader. */
export const needsCount = (needs: Needs): number =>
  needs.questions.length + needs.reviews.length + needs.interrupted.length;

/** What waits on `me`, by the agent it is for. `open` is by thread; `tasks` and `chats` are the live ones. */
export function needsOf(
  me: string,
  open: Dict<Decision[]>,
  tasks: Dict<Task>,
  chats: Dict<Chat>,
  inbox: readonly Notification[],
  runs: Dict<Run>,
  isOpen: (task: Task) => boolean,
): ReadonlyMap<string, Needs> {
  const out = new Map<string, Needs>();
  const of = (agentId: string) => {
    const needs = out.get(agentId) ?? { questions: [], reviews: [], interrupted: [] };
    out.set(agentId, needs);
    return needs;
  };
  const asking = new Set<string>();
  for (const [threadId, decisions] of Object.entries(open)) {
    const mine = decisions.filter((d) => d.asked_id === me);
    const parent = mine.length > 0 ? taskOrChatAmong(tasks, chats, threadId) : undefined;
    if (!parent) continue;
    asking.add(threadId);
    for (const decision of mine) of(decision.created_by).questions.push({ decision, parent });
  }
  for (const task of Object.values(tasks))
    if (task.waiting_on_id === me && !task.waiting_outside && task.assignee_id && !asking.has(task.thread_id))
      of(task.assignee_id).reviews.push(task);
  for (const item of inbox) {
    if (item.type !== "interrupted" || item.archived_at || item.user_id !== me) continue;
    const run = runs[item.entity_id ?? ""];
    const parent = run && taskOrChatAmong(tasks, chats, run.thread_id);
    if (parent && (isChat(parent) || isOpen(parent.row))) of(run.agent_id).interrupted.push({ run, parent, item });
  }
  for (const needs of out.values()) {
    needs.questions.sort((a, b) => a.decision.created_at - b.decision.created_at);
    needs.reviews.sort((a, b) => a.created_at - b.created_at);
    needs.interrupted.sort((a, b) => a.item.created_at - b.item.created_at);
  }
  return out;
}

/** What waits on the reader, by the member it is for. */
export function useNeeds(): ReadonlyMap<string, Needs> {
  const me = useMe().user_id;
  const open = useOpenDecisionsByThread();
  const tasks = useLookup("tasks");
  const chats = useLookup("chats");
  const inbox = useRows("notifications");
  const runs = useLookup("runs");
  const statuses = useLookup("statuses");
  return useMemo(
    () => needsOf(me, open, tasks, chats, inbox, runs, (task) => isOpenCategory(statuses[task.status_id]?.category)),
    [me, open, tasks, chats, inbox, runs, statuses],
  );
}
