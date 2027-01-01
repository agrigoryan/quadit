// Whether another agent reviews the task's change before it merges: what
// was said of the task itself, else its project's setting. The row says how
// that stands and why, and changes it.

import { Check, CircleSlash, Settings2 } from "lucide-react";
import { useReviewStanding } from "@/data/task-detail";
import { useMe, useMember, useRows } from "@/data/selectors";
import { who } from "@/detail/data";
import { standingWords } from "@/insights/agents/review-words";
import { t } from "@/lib/i18n";
import { setReview } from "@/tasks/actions";
import { PickerRow } from "@/tasks/properties/panel-row";
import { type PanelProps, shared, type TaskProperty } from "@/tasks/properties/property";

const WISHES = [
  { id: "default", icon: <Settings2 className="size-3.5 text-ink-3" aria-hidden /> },
  { id: "yes", icon: <Check className="size-3.5 text-ink-3" aria-hidden /> },
  { id: "no", icon: <CircleSlash className="size-3.5 text-ink-3" aria-hidden /> },
] as const;

/** Only where there is, or may come, a change to review: an agent's work on a branch of its own. */
function ReviewRow(panel: PanelProps) {
  const { task } = panel;
  const me = useMe();
  const standing = useReviewStanding(task.id);
  const agent = useMember(task.assignee_id)?.kind === "agent";
  const onBranches = useRows("project_sources").some((s) => s.project_id === task.project_id && s.mode === "worktree");
  const hasTree = useRows("worktrees").some((w) => w.task_id === task.id);
  if (!standing || !(hasTree || (agent && onBranches) || task.review)) return null;
  const { word, why } = standingWords(standing, { me: me.user_id, name: who });
  return (
    <PickerRow
      property={review}
      panel={panel}
      value={why ? `${word}. ${why}` : word}
      empty={!standing.applies && !task.review}
      after={why && <p className="basis-full pb-1 text-xs text-ink-3">{why}</p>}
    >
      <span className="truncate">{word}</span>
    </PickerRow>
  );
}

export const review = {
  name: "review",
  title: () => t("prop.review"),
  picker: {
    title: () => t("reviews.set"),
    useItems: (tasks) => ({
      items: WISHES.map((w) => ({ id: w.id, label: t(`reviews.wish.${w.id}`), icon: w.icon })),
      value: shared(tasks, (task) => task.review || "default"),
    }),
    pick: (tasks, id) => setReview(tasks, id === "default" ? null : id),
  },
  Panel: ReviewRow,
  timeline: [
    {
      field: "review",
      say: (c) =>
        t(c.to === "yes" ? "timeline.review.yes" : c.to === "no" ? "timeline.review.no" : "timeline.review.default"),
    },
  ],
} satisfies TaskProperty<"review">;
