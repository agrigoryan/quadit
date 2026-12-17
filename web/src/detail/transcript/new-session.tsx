// Starting an agent's conversation on a task afresh (conversation.fresh):
// its next run starts a new session of its program, which knows nothing of
// what the earlier ones said there. Offered, in a run block's menu and the
// comment box's, for an agent whose conversation on the task has a run and
// none open (the server's rule), to whoever may write the task; a confirm
// says what it does before it does it.

import { useMemo } from "react";
import { useCan } from "@/data/access";
import { mutate } from "@/data/mutate";
import { useMember, useRows } from "@/data/selectors";
import { t } from "@/lib/i18n";
import type { Task } from "@/types/core";
import { isOpenRun, type Run } from "@/types/runs";
import { ConfirmDialog } from "@/ui/confirm-dialog";

/**
 * The agents whose conversation on the task may start afresh now, by user
 * id, oldest conversation first: each has a run there and none open.
 */
export function freshAgents(runs: readonly Run[]): string[] {
  const byConversation = new Map<string, { agent: string; open: boolean; first: number }>();
  for (const run of runs) {
    const had = byConversation.get(run.conversation_id);
    byConversation.set(run.conversation_id, {
      agent: run.agent_id,
      open: (had?.open ?? false) || isOpenRun(run),
      first: Math.min(had?.first ?? run.requested_at, run.requested_at),
    });
  }
  return [...byConversation.values()]
    .filter((c) => !c.open)
    .sort((a, b) => a.first - b.first)
    .map((c) => c.agent);
}

/** freshAgents of a task's runs as the copy holds them, for whoever may write the task; none for anyone else. */
export function useFreshAgents(task: Task): string[] {
  const all = useRows("runs");
  const can = useCan();
  const mayWrite = can.editTask(task);
  return useMemo(
    () => (mayWrite ? freshAgents(all.filter((run) => run.task_id === task.id)) : []),
    [all, task.id, mayWrite],
  );
}

interface Props {
  task: Pick<Task, "id" | "key">;
  /** The agent's user id; null while nothing is being confirmed. */
  agentId: string | null;
  onClose: () => void;
  finalFocus?: () => HTMLElement | null | undefined;
}

/** The confirm before a new session: what it does, then conversation.fresh. */
export function NewSessionDialog({ task, agentId, onClose, finalFocus }: Props) {
  const agent = useMember(agentId ?? undefined);
  const handle = agent ? `@${agent.handle}` : t("common.agent");
  return (
    <ConfirmDialog
      open={!!agentId}
      onOpenChange={(open) => !open && onClose()}
      title={t("transcript.freshTitle", { agent: handle })}
      body={t("transcript.freshBody", { agent: handle, key: task.key })}
      confirm={t("transcript.fresh")}
      safe
      onConfirm={() =>
        agentId ? mutate({ type: "conversation.fresh", args: { task: task.id, agent: agentId } }) : undefined
      }
      finalFocus={finalFocus}
    />
  );
}
