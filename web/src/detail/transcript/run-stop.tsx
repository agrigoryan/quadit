// Stopping a run from its block, and how a stop ended. Stop asks the
// server to stop the program in order, and shows at once, so a second
// press sends nothing; while that is under way, Force stop (asked by a
// person, after a confirm saying what it does) has the program killed at
// once. A force stop is sent once, now, never kept for later: offline, the
// confirm says it was not sent. A stopped run then says how it ended:
// first, while its program may still be there and hold up new work, that;
// then who stopped it and how. The Agents page says the same.

import { useRef, useState } from "react";
import { Square } from "lucide-react";
import { NetworkError } from "@/data/api";
import { useCan } from "@/data/access";
import { useNow } from "@/data/live";
import { send, sendOnce } from "@/data/mutate";
import { useMember } from "@/data/selectors";
import { useThreadTaskOrChat } from "@/data/threads";
import { useStore } from "@/data/store";
import { stillHeld } from "@/insights/agents/run-state";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { lengthOfMs } from "@/lib/time";
import type { Changes } from "@/types/changes.gen";
import type { Member } from "@/types/core";
import { isOpenRun, type Run } from "@/types/runs";
import { Button } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm-dialog";

/** Asks the server to stop the run in order, shown at once (the run's row says a stop was asked, and by whom). */
export const askToStop = (run: Run, me: string | undefined) =>
  send({ type: "run.stop", args: { id: run.id } }, (tx) =>
    tx.patch("runs", run.id, { stop_requested_at: Date.now(), stop_requested_by: me ?? null }),
  );

/**
 * Stop, and Force stop while a stop is under way, for whoever may write the
 * run's task's project (a task in the trash too: its agent may still be at
 * work); nothing for anyone else or for a run that ended. Stop and the
 * "Stopping…" it becomes are one button, so the cursor stays on it.
 */
export function RunStop({ run, className }: { run: Run; className?: string }) {
  const agent = useMember(run.agent_id);
  const task = useThreadTaskOrChat(run.thread_id);
  const me = useStore((s) => s.me?.user_id);
  const can = useCan();
  const [confirming, setConfirming] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  if (!isOpenRun(run) || !task || !can.edit(task.row.project_id)) return null;
  const handle = agent ? `@${agent.handle}` : t("common.agent");
  const stopping = !!run.stop_requested_at || !!run.forced;
  // A queued run stops at once; Force stop is for a program that is there to kill, and is asked once.
  const canForce = stopping && !run.forced && (run.state === "claimed" || run.state === "running");

  const stop = () => askToStop(run, me);
  const force = async () => {
    const args: Changes["run.stop"] = { id: run.id, force: true };
    try {
      await sendOnce({ type: "run.stop", args });
    } catch (err) {
      throw err instanceof NetworkError ? new Error(t("transcript.forceUnreachable")) : err;
    }
  };

  return (
    <span className={cx("flex shrink-0 items-center gap-1.5", className)}>
      <Button
        ref={button}
        size="sm"
        aria-disabled={stopping || undefined}
        aria-label={stopping ? undefined : t("agents.run.stopLabel", { agent: handle, key: task.row.key })}
        className="text-ink-2 aria-disabled:opacity-60 max-md:h-9"
        onClick={stopping ? undefined : stop}
      >
        {!stopping && <Square className="size-2.5 fill-current" aria-hidden />}
        {t(run.forced ? "transcript.forceStopping" : stopping ? "agents.run.stopping" : "agents.run.stop")}
      </Button>
      {canForce && (
        <Button size="sm" variant="danger-quiet" className="max-md:h-9" onClick={() => setConfirming(true)}>
          {t("transcript.forceStop")}
        </Button>
      )}
      <ConfirmDialog
        // Forced by someone else meanwhile, or ended: nothing left to confirm.
        open={confirming && canForce}
        onOpenChange={setConfirming}
        title={t("transcript.forceStopTitle", { agent: handle })}
        body={t("transcript.forceStopBody")}
        confirm={t("transcript.forceStop")}
        onConfirm={force}
        finalFocus={() => button.current}
      />
    </span>
  );
}

/** Nothing has come of a run for longer than it should take (run-state.ts silentMs): for how long, and what to do. */
export function SilentNote({ agent, ms }: { agent: Member | undefined; ms: number }) {
  return (
    <span>
      {t("transcript.silent", {
        agent: agent ? `@${agent.handle}` : t("common.agent"),
        duration: lengthOfMs(ms),
      })}
    </span>
  );
}

/** How a stopped run ended, and by whom: first, while it may still hold up new work, that. */
export function StoppedNote({ run }: { run: Run }) {
  const now = useNow();
  const by = useMember(run.stop_requested_by);
  if (run.state !== "stopped") return null;
  const name = by?.name ?? t("common.someone");
  return (
    <>
      {stillHeld(run, now) && <span className="text-wait">{t("transcript.stopUnconfirmed")}</span>}
      {run.stop_requested_by && (
        <span>{t(run.forced ? "transcript.forceStoppedBy" : "agents.run.stoppedBy", { name })}</span>
      )}
    </>
  );
}
