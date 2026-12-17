// D answers: on a task, the first open question asked of me takes it
// (decisions/decision-block.tsx, `answerKey`); with none, a short note says
// so.

import { useCan } from "@/data/access";
import { useMe, useRowEvenIfGone } from "@/data/selectors";
import { useHotkeys } from "@/hooks/hotkeys";
import { t } from "@/lib/i18n";
import { toast } from "@/lib/toast";
import type { Decision } from "@/types/core";

/**
 * The id of the task's question that D answers, given its questions in the
 * order they are drawn; undefined, and D says none waits, when none does.
 */
export function useAnswerKey(taskId: string, decisions: Decision[]): string | undefined {
  // A trashed task's questions are shown too, but answering is a change to the task.
  const task = useRowEvenIfGone("tasks", taskId);
  const can = useCan();
  const me = useMe();
  // Answering is a change to the task: none from one who may not change it, nor of a question one asked (decisions/data.ts useViewer).
  const asked =
    task && can.editTask(task)
      ? decisions.find((d) => d.state === "open" && d.asked_id === me.user_id && d.created_by !== me.user_id)
      : undefined;
  useHotkeys({ d: () => toast.info(t("decision.noneAsked")) }, { layer: "panel", enabled: !asked });
  return asked?.id;
}
