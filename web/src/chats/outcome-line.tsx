// What a chat was told of a task it handed off, as a line in its timeline:
// one plain sentence of the facts the server sent (handoff.updated), the
// task a link. A fact the event does not carry is left out, never made up:
// "SVA-12 was closed" when it does not say by whom. Drawn only for a task
// the reader has now, under its key now.

import { memo, type ReactNode, useMemo } from "react";
import { Flag } from "lucide-react";
import { Link } from "react-router";
import { getRowEvenIfGone, useRowEvenIfGone } from "@/data/selectors";
import { isKey, t } from "@/lib/i18n";
import { useEnsureTasks } from "@/data/find-task";
import { When } from "@/detail/comment-card";
import { useTaskLink } from "@/nav/task-link";
import type { HandoffOutcome } from "@/types/chats";
import type { Task } from "@/types/core";

/** Where the task's key goes in a sentence: the sentence is split there and the link put in. */
const KEY = "\u0000";

/** The sentence for an outcome, with KEY where the task's key goes. */
export function outcomeSentence(o: HandoffOutcome): string {
  const task = KEY;
  const name = nameOf(o.by);
  switch (o.outcome) {
    case "done":
      return name ? t("chats.outcome.doneBy", { task, name }) : t("chats.outcome.done", { task });
    case "cancelled":
      return name ? t("chats.outcome.cancelledBy", { task, name }) : t("chats.outcome.cancelled", { task });
    case "waiting_on_person": {
      const on = nameOf(o.on);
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

/** A member's name, or nothing when the copy does not know them: never a bare "@". */
const nameOf = (userId: string | undefined) => (userId && getRowEvenIfGone("members", userId)?.name) || "";

/**
 * Why the last of the runs failed, in words that count nothing (two runs
 * failing says nothing of how often a program was tried); the reason as
 * the server wrote it where the app has no words for it.
 */
export function failedReason(o: HandoffOutcome): string {
  if (o.outcome !== "failed_twice" || !o.reason) return "";
  const key = `chats.outcome.reason.${o.reason}`;
  return isKey(key) ? t(key) : o.reason;
}

function TaskKeyLink({ task }: { task: Task }) {
  const link = useTaskLink(task);
  return (
    <Link {...link} title={task.title} className="font-medium text-ink tnum underline-offset-2 hover:underline">
      {task.key}
    </Link>
  );
}

interface Props {
  taskId: string;
  outcome: HandoffOutcome;
  at: number;
}

/** The sentence with the task's key a link; null for a task the reader does not have now. */
function useOutcomeParts(taskId: string, outcome: HandoffOutcome): ReactNode[] | null {
  // Only of a task the reader has now, by its key now: one moved out of their reach takes its line with it.
  useEnsureTasks(useMemo(() => [taskId], [taskId]));
  const task = useRowEvenIfGone("tasks", taskId);
  if (!task) return null;
  const [before, after = ""] = outcomeSentence(outcome).split(KEY);
  return [before, <TaskKeyLink key="task" task={task} />, after];
}

/** One outcome told to the chat, with when. */
export const OutcomeLine = memo(function OutcomeLine({ taskId, outcome, at }: Props) {
  const parts = useOutcomeParts(taskId, outcome);
  if (!parts) return null;
  const reason = failedReason(outcome);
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

/** One outcome told to the chat, as a thin centred line of its conversation (chats/conversation.tsx), with when. */
export const OutcomeThinLine = memo(function OutcomeThinLine({ taskId, outcome, at }: Props) {
  const parts = useOutcomeParts(taskId, outcome);
  if (!parts) return null;
  const reason = failedReason(outcome);
  return (
    <li
      data-outcome={outcome.outcome}
      className="px-6 text-center text-xs leading-5 text-ink-3 [overflow-wrap:anywhere]"
    >
      {parts}
      {reason && ` ${reason}`} <When at={at} />
    </li>
  );
});
