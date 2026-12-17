// Stopping a run from its block, and how a stop ended. Stop asks the
// computer to stop the program in order; while that is under way, Force
// stop (asked by a person, after a confirm saying what it does) has the
// program killed at once. A stopped run then says who stopped it and how,
// and, when the server had to end it because the computer never answered,
// that the program may still be running there.

import { useState } from "react";
import { Square } from "lucide-react";
import { useCan } from "@/data/access";
import { mutate, send } from "@/data/mutate";
import { useMember, useRowEvenIfGone } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { isOpenRun } from "@/types/runs";
import type { RunStopArgs, TranscriptRun } from "@/types/transcript";
import { Button } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm-dialog";

/**
 * Stop, and Force stop while a stop is under way, for whoever may write the
 * run's task's project (a task in the trash too: its agent may still be at
 * work); nothing for anyone else or for a run that ended.
 */
export function RunStop({ run }: { run: TranscriptRun }) {
  const agent = useMember(run.agent_id);
  const task = useRowEvenIfGone("tasks", run.task_id);
  const can = useCan();
  const [confirming, setConfirming] = useState(false);
  if (!isOpenRun(run) || !task || !can.edit(task.project_id)) return null;
  const handle = agent ? `@${agent.handle}` : t("common.agent");
  const computer = run.machine_name || t("agents.run.theComputer");

  if (!run.stop_requested_at && !run.forced)
    return (
      <Button
        size="sm"
        aria-label={t("agents.run.stopLabel", { agent: handle, key: task.key })}
        className="text-ink-2 max-md:h-9"
        onClick={() => send({ type: "run.stop", args: { id: run.id } })}
      >
        <Square className="size-2.5 fill-current" aria-hidden />
        {t("agents.run.stop")}
      </Button>
    );

  // A queued run stops at once; Force stop is for a program that is there to kill.
  const canForce = !run.forced && (run.state === "claimed" || run.state === "running");
  const force: RunStopArgs = { id: run.id, force: true };
  return (
    <span className="flex shrink-0 items-center gap-1.5">
      <Button size="sm" disabled className="text-ink-2 max-md:h-9">
        {t(run.forced ? "transcript.forceStopping" : "agents.run.stopping")}
      </Button>
      {canForce && (
        <Button size="sm" variant="danger-quiet" className="max-md:h-9" onClick={() => setConfirming(true)}>
          {t("transcript.forceStop")}
        </Button>
      )}
      <ConfirmDialog
        open={confirming}
        onOpenChange={setConfirming}
        title={t("transcript.forceStopTitle", { agent: handle })}
        body={t("transcript.forceStopBody", { computer })}
        confirm={t("transcript.forceStop")}
        onConfirm={() => mutate({ type: "run.stop", args: force }, undefined, { quiet: true })}
      />
    </span>
  );
}

/** How a stopped run was stopped, and by whom; for one the server ended, that its program may still run. */
export function StoppedNote({ run }: { run: TranscriptRun }) {
  const by = useMember(run.stop_requested_by);
  if (run.state !== "stopped" || !run.stop_requested_by) return null;
  const name = by?.name ?? t("common.someone");
  return (
    <>
      <span>{t(run.forced ? "transcript.forceStoppedBy" : "agents.run.stoppedBy", { name })}</span>
      {run.stop_confirmed === false && <span className="text-wait">{t("transcript.stopUnconfirmed")}</span>}
    </>
  );
}
