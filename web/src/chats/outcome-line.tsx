// What a chat was told of a task it handed off, as a line in its timeline:
// one plain sentence of the facts the server sent (handoff.updated), the
// task a link. A fact the event does not carry is left out, never made up:
// "SVA-12 was closed" when it does not say by whom.

import { memo, type ReactNode } from "react";
import { Flag } from "lucide-react";
import { Link } from "react-router";
import { getRowEvenIfGone, useRowEvenIfGone } from "@/data/selectors";
import { isKey, t } from "@/lib/i18n";
import { who } from "@/detail/data";
import { When } from "@/detail/comment-card";
import { useTaskLink } from "@/nav/task-link";
import type { HandoffOutcome } from "@/types/chats";

/** Where the task's key goes in a sentence: the sentence is split there and the link put in. */
const KEY = "\u0000";

/** The sentence for an outcome, with KEY where the task's key goes. */
export function outcomeSentence(o: HandoffOutcome): string {
  const task = KEY;
  const name = o.by ? who(o.by) : "";
  switch (o.outcome) {
    case "done":
      return name ? t("chats.outcome.doneBy", { task, name }) : t("chats.outcome.done", { task });
    case "cancelled":
      return name ? t("chats.outcome.cancelledBy", { task, name }) : t("chats.outcome.cancelled", { task });
    case "waiting_on_person": {
      const on = o.on ? who(o.on) : "";
      if (o.decision)
        return on
          ? t("chats.outcome.asksOf", { task, name: on, question: o.decision })
          : t("chats.outcome.asks", { task, question: o.decision });
      return on ? t("chats.outcome.waitingOn", { task, name: on }) : t("chats.outcome.waiting", { task });
    }
    case "failed_twice":
      return t("chats.outcome.failed", { task });
    case "left_open":
      return o.result ? t("chats.outcome.leftOpenResult", { task }) : t("chats.outcome.leftOpen", { task });
    default:
      return t("chats.outcome.other", { task, outcome: o.outcome });
  }
}

/** Why the last run failed, in words where the app has them; the reason as the server wrote it otherwise. */
export function failedReason(o: HandoffOutcome): string {
  if (o.outcome !== "failed_twice" || !o.reason) return "";
  const key = `agents.run.reason.${o.reason}`;
  if (!isKey(key)) return o.reason;
  const agent = o.by ? `@${getRowEvenIfGone("members", o.by)?.handle ?? ""}` : t("common.agent");
  return t(key, { agent, program: t("agents.run.itsProgram"), computer: t("agents.run.theComputer"), time: "", n: 2 });
}

function TaskKeyLink({ taskId, taskKey }: { taskId: string; taskKey: string }) {
  // The task's key now: it may have moved since the chat was told.
  const task = useRowEvenIfGone("tasks", taskId);
  const key = task?.key ?? taskKey;
  const link = useTaskLink({ key });
  return (
    <Link {...link} title={task?.title} className="font-medium text-ink tnum underline-offset-2 hover:underline">
      {key}
    </Link>
  );
}

/** One outcome told to the chat, with when. */
export const OutcomeLine = memo(function OutcomeLine({
  taskId,
  outcome,
  at,
}: {
  taskId: string;
  outcome: HandoffOutcome;
  at: number;
}) {
  const [before, after = ""] = outcomeSentence(outcome).split(KEY);
  const reason = failedReason(outcome);
  const parts: ReactNode[] = [before, <TaskKeyLink key="task" taskId={taskId} taskKey={outcome.task} />, after];
  return (
    <li data-outcome={outcome.outcome} className="flex items-start gap-2 px-3 text-xs leading-5 text-ink-2">
      <span className="flex h-5 w-5 shrink-0 items-center justify-center text-ink-3">
        <Flag className="size-3.5" aria-hidden />
      </span>
      <div className="min-w-0 flex-1 [overflow-wrap:anywhere]">
        <p>
          {parts} <When at={at} />
        </p>
        {reason && <p className="mt-0.5 border-l-2 border-line pl-2 text-ink-2">{reason}</p>}
      </div>
    </li>
  );
});
