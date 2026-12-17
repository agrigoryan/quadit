// The button that asks a new question on a task, and its dialog. It sits
// with the task's other "add" buttons; the questions themselves are cards in
// the task's timeline, where they were asked.

import { type DragEvent, useState } from "react";
import { MessageCircleQuestion } from "lucide-react";
import { useCan } from "@/data/access";
import { t } from "@/lib/i18n";
import type { Task } from "@/types/core";
import { Button } from "@/ui/button";
import { NewDecisionDialog } from "@/decisions/new-decision-dialog";

/** Files dragged over the dialog belong to its options, not to whatever is behind it. */
const keepDrags = {
  onDragEnter: (e: DragEvent) => e.stopPropagation(),
  onDragLeave: (e: DragEvent) => e.stopPropagation(),
  onDragOver: (e: DragEvent) => {
    e.stopPropagation();
    if (e.defaultPrevented) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "none";
  },
  onDrop: (e: DragEvent) => {
    e.stopPropagation();
    e.preventDefault();
  },
};

/** "Ask a question", for whoever may change the task; nothing for anyone else or on a trashed task. */
export function AskQuestion({ task }: { task: Task }) {
  const can = useCan();
  const [asking, setAsking] = useState(false);
  if (!can.editTask(task)) return null;
  return (
    <>
      <Button variant="ghost" size="sm" className="max-md:h-9 max-md:px-2.5" onClick={() => setAsking(true)}>
        <MessageCircleQuestion className="size-3.5" aria-hidden />
        {t("decision.ask")}
      </Button>
      {asking && (
        <div className="contents" {...keepDrags}>
          <NewDecisionDialog taskId={task.id} onClose={() => setAsking(false)} />
        </div>
      )}
    </>
  );
}
