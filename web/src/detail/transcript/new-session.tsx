// Starting an agent's session on a task or in a chat afresh (session.fresh):
// its next run starts a new session of its program, which knows nothing of
// what the earlier ones said there. Offered, in a run block's menu and the
// comment box's, for an agent whose conversation on the task has a run and
// none open (the server's rule), to whoever may write the task; a confirm
// says what it does before it does it.

import { useMemo } from "react";
import { useCan } from "@/data/access";
import { sendOnce } from "@/data/mutate";
import { useLookup, useMe, useMember, useRows } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { isChat, type TaskOrChat } from "@/data/threads";
import { isOpenRun, type Run } from "@/types/runs";
import { ConfirmDialog } from "@/ui/confirm-dialog";

/**
 * The agents whose conversation on the task may start afresh now, by user
 * id, oldest conversation first: each has a run there and none open.
 */
export function freshAgents(runs: readonly Run[]): string[] {
  const bySession = new Map<string, { agent: string; open: boolean; first: number }>();
  for (const run of runs) {
    const had = bySession.get(run.session_id);
    bySession.set(run.session_id, {
      agent: run.agent_id,
      open: (had?.open ?? false) || isOpenRun(run),
      first: Math.min(had?.first ?? run.requested_at, run.requested_at),
    });
  }
  return [...bySession.values()]
    .filter((c) => !c.open)
    .sort((a, b) => a.first - b.first)
    .map((c) => c.agent);
}

/**
 * freshAgents of a task's runs as the copy holds them, of agents still in
 * the workspace and not suspended, for whoever may write the task; none for
 * anyone else.
 */
export function useFreshAgents(task: TaskOrChat): string[] {
  const all = useRows("runs");
  const members = useLookup("members");
  const can = useCan();
  const me = useMe();
  // A person who may write it: an agent starts no session afresh (the server refuses it).
  const mayWrite = can.editTask(task.row) && me.kind !== "agent";
  return useMemo(
    () =>
      mayWrite
        ? freshAgents(all.filter((run) => run.thread_id === task.row.thread_id)).filter((agent) => {
            const m = members[agent];
            return !!m && !m.removed_at && !m.suspended_at;
          })
        : [],
    [all, members, task.row.thread_id, mayWrite],
  );
}

interface Props {
  task: TaskOrChat;
  /** The agent's user id; null while nothing is being confirmed. */
  agentId: string | null;
  onClose: () => void;
  finalFocus?: () => HTMLElement | null | undefined;
}

/**
 * The confirm before a new session: what it does, then session.fresh,
 * sent now or not at all (never kept for later, when it could give up a
 * session begun since); a refusal, or no server, is said in the dialog.
 */
export function NewSessionDialog({ task, agentId, onClose, finalFocus }: Props) {
  const agent = useMember(agentId ?? undefined);
  const handle = agent ? `@${agent.handle}` : t("common.agent");
  return (
    <ConfirmDialog
      open={!!agentId}
      onOpenChange={(open) => !open && onClose()}
      title={t("transcript.freshTitle", { agent: handle })}
      body={
        isChat(task)
          ? t("transcript.freshBodyChat", { agent: handle })
          : t("transcript.freshBody", { agent: handle, key: task.row.key })
      }
      confirm={t("transcript.fresh")}
      safe
      onConfirm={() =>
        agentId
          ? sendOnce({
              type: "session.fresh",
              args: isChat(task) ? { chat: task.row.id } : { task: task.row.id, agent: agentId },
            })
          : undefined
      }
      finalFocus={finalFocus}
    />
  );
}
