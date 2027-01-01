// How an improvement ended: what it gained, measured once more beside the
// start, why it stopped, and what becomes of it. What a person stopped
// waits for their word; the rest goes the way of any finished task.

import "@/insights/viz.css";
import { useState } from "react";
import { Link } from "react-router";
import { useCan } from "@/data/access";
import { useMe, useMembers, useRows, useStatuses } from "@/data/selectors";
import { useReviewStanding } from "@/data/task-detail";
import { nameOf } from "@/decisions/data";
import { type Facts, type Improving, measureOf, wentFrom } from "@/improve/data";
import { amount, gainWords } from "@/improve/numbers";
import { standingWords } from "@/insights/agents/review-words";
import { t } from "@/lib/i18n";
import { lengthOfMs } from "@/lib/time";
import { useTaskLink } from "@/nav/task-link";
import { setStatus } from "@/tasks/actions";
import type { Measure, Try } from "@/types/improve";
import { waitsForReview } from "@/types/reviews";
import { Button, buttonLook } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm-dialog";

/** Before and after as two bars from 0. */
function BeforeAfter({ measure, was, now }: { measure: Measure; was: number; now: number }) {
  const most = Math.max(Math.abs(was), Math.abs(now)) || 1;
  const bars = [
    { label: t("improve.result.before"), v: was, color: "var(--viz-backlog)" },
    { label: t("improve.result.after"), v: now, color: "var(--viz-started)" },
  ];
  return (
    <div className="grid grid-cols-[max-content_minmax(0,1fr)_max-content] items-center gap-x-3 gap-y-2 text-sm">
      {bars.map((bar) => (
        <div key={bar.label} className="contents">
          <span className="text-ink-2">{bar.label}</span>
          <span aria-hidden className="h-4">
            <span
              className="block h-full min-w-0.5 rounded-r-sm"
              style={{ width: `${(Math.abs(bar.v) / most) * 100}%`, background: bar.color }}
            />
          </span>
          <span className="text-right font-medium tnum">{amount(bar.v, measure.unit)}</span>
        </div>
      ))}
    </div>
  );
}

export function Outcome({ of, tries, facts }: { of: Improving; tries: readonly Try[]; facts: Facts }) {
  const { imp } = of;
  const measure = measureOf(imp);
  const { was, now } = wentFrom(imp, tries);
  if (!measure) return null;
  const words = gainWords(measure, was, now);
  const ended = t("improve.result.after.n", {
    why: t(`improve.result.${imp.ended_for ?? "person"}`),
    n: tries.at(-1)?.n ?? 0,
    time: lengthOfMs(imp.worked_ms ?? 0) || "0m",
  });
  return (
    <div className="flex flex-col gap-5">
      <div className="grid items-center gap-x-12 gap-y-5 md:grid-cols-2">
        <div>
          <p className="text-4xl leading-tight font-semibold tracking-tight">
            {words || t("improve.standing.nothing")}
          </p>
          <p className="mt-1.5 text-sm text-ink-2">{ended}</p>
          {!imp.best_try_id && <p className="text-sm text-ink-2">{t("improve.result.nothing")}</p>}
        </div>
        {!!imp.best_try_id && was !== undefined && now !== undefined && (
          <div className="flex flex-col gap-2">
            <BeforeAfter measure={measure} was={was} now={now} />
            {!!imp.end_values && <p className="text-xs text-ink-2">{t("improve.result.again")}</p>}
          </div>
        )}
      </div>
      {!!imp.best_try_id && <Next of={of} facts={facts} />}
    </div>
  );
}

/** What becomes of what it gained. */
function Next({ of: { task }, facts: { standing } }: { of: Improving; facts: Facts }) {
  const link = useTaskLink(task);
  const may = useCan().editTask(task);
  const statuses = useStatuses(task.project_id);
  const [dropping, setDropping] = useState(false);
  const change = (
    <Link {...link} className={buttonLook("secondary", "md")}>
      {t("improve.seeChange")}
    </Link>
  );
  const to = (category: "done" | "canceled") => {
    const status = statuses.find((s) => s.category === category);
    if (status) setStatus([task], status.id);
  };
  if (standing === "dropped") return null;
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-3 rounded-lg border border-line px-4 py-3">
      <div className="min-w-0 flex-1 basis-64 text-sm">
        {standing === "waits" ? (
          <>
            <p className="font-medium">{t("improve.next.ask")}</p>
            <p className="text-ink-2">{t("improve.next.askHint")}</p>
          </>
        ) : (
          <Merging taskId={task.id} />
        )}
      </div>
      <div className="flex flex-wrap gap-2">
        {standing === "waits" && may && (
          <>
            <Button variant="move" onClick={() => to("done")}>
              {t("improve.next.merge")}
            </Button>
            <Button onClick={() => setDropping(true)}>{t("improve.next.drop")}</Button>
          </>
        )}
        {change}
      </div>
      <ConfirmDialog
        open={dropping}
        onOpenChange={setDropping}
        title={t("improve.next.dropTitle")}
        body={t("improve.next.dropBody")}
        confirm={t("improve.next.drop")}
        onConfirm={() => to("canceled")}
      />
    </div>
  );
}

/** How far the merge of a finished improvement is. */
function Merging({ taskId }: { taskId: string }) {
  const tree = useRows("worktrees").find((one) => one.task_id === taskId && one.end_state === "merged");
  const review = useReviewStanding(taskId);
  const members = useMembers();
  const me = useMe();
  if (tree)
    return <p className="font-medium">{t("improve.next.merged", { base: tree.base || t("worktree.itsBase") })}</p>;
  if (waitsForReview(review) && review) {
    const { word, why } = standingWords(review, {
      me: me.user_id,
      name: (id) =>
        nameOf(
          members.find((m) => m.user_id === id),
          t("common.someone"),
        ),
    });
    return (
      <>
        <p className="font-medium">{word}</p>
        <p className="text-ink-2">{why}</p>
      </>
    );
  }
  return <p className="font-medium">{t("improve.next.done")}</p>;
}
