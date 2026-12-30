// The open questions agents ask of the reader: what the yellow mark of an
// agent counts and what its page puts first, one and the same, so that the
// mark never points at nothing. Only those on a live task or chat: one on a
// task in the trash or the archive waits on no one.

import { useMemo } from "react";
import { useLookup, useMe, useOpenDecisionsByThread } from "@/data/selectors";
import type { Dict } from "@/data/store";
import { taskOrChatAmong, type TaskOrChat } from "@/data/threads";
import type { Chat } from "@/types/chats";
import type { Decision, Task } from "@/types/core";

export interface Question {
  decision: Decision;
  /** The task, or the chat, it was asked on. */
  parent: TaskOrChat;
}

/** The questions open on `me`, by who asked, oldest first. `open` is by thread; `tasks` and `chats` are the live ones. */
export function questionsOf(
  me: string,
  open: Dict<Decision[]>,
  tasks: Dict<Task>,
  chats: Dict<Chat>,
): ReadonlyMap<string, Question[]> {
  const out = new Map<string, Question[]>();
  for (const [threadId, decisions] of Object.entries(open)) {
    const mine = decisions.filter((d) => d.asked_id === me);
    const parent = mine.length > 0 ? taskOrChatAmong(tasks, chats, threadId) : undefined;
    if (!parent) continue;
    for (const decision of mine) {
      const asked = out.get(decision.created_by) ?? [];
      asked.push({ decision, parent });
      out.set(decision.created_by, asked);
    }
  }
  for (const asked of out.values()) asked.sort((a, b) => a.decision.created_at - b.decision.created_at);
  return out;
}

/** The questions open on the reader, by who asked, oldest first. */
export function useQuestions(): ReadonlyMap<string, Question[]> {
  const me = useMe().user_id;
  const open = useOpenDecisionsByThread();
  const tasks = useLookup("tasks");
  const chats = useLookup("chats");
  return useMemo(() => questionsOf(me, open, tasks, chats), [me, open, tasks, chats]);
}
