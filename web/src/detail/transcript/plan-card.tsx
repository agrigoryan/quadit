// A run's plan as a card at its place in the run (plan.ts): its entries in
// the program's order, each with its mark (to do, in progress, done), and
// how many are done of how many; a line that is no entry ("… and 3 more")
// as it is. Plain text: an entry is never read as Markdown or HTML. When an
// entry gets done while the card is on screen, that is said politely ("2 of
// 3 done"); a rewrite that finishes nothing is not.

import { memo, useState } from "react";
import { Circle, CircleCheck, CircleDot, ListChecks } from "lucide-react";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import type { TranscriptItem } from "@/types/transcript";
import { type PlanMark, planCount, planLines } from "@/detail/transcript/plan";

const marks: Record<PlanMark, { Icon: typeof Circle; tone: string }> = {
  pending: { Icon: Circle, tone: "text-ink-3" },
  doing: { Icon: CircleDot, tone: "text-accent-text" },
  done: { Icon: CircleCheck, tone: "text-ok" },
};

export const PlanCard = memo(function PlanCard({ item }: { item: TranscriptItem }) {
  const lines = planLines(item.body);
  const marked = lines.filter((line) => line.mark !== null);
  const count = planCount(item.title) ?? {
    done: marked.filter((line) => line.mark === "done").length,
    total: marked.length,
  };
  const words = t("transcript.plan.count", { done: count.done, total: count.total });
  const [seenDone, setSeenDone] = useState(count.done);
  const [said, setSaid] = useState("");
  if (seenDone !== count.done) {
    setSeenDone(count.done);
    // Fewer done (an entry taken back) says nothing, and clears what was said, so that the next one done is heard again.
    setSaid(count.done > seenDone ? words : "");
  }
  return (
    <section
      aria-label={t("transcript.plan.label")}
      className="flex w-full max-w-[72ch] min-w-0 flex-col gap-1 rounded-md border border-line px-2.5 py-2"
    >
      <h4 className="flex items-center gap-1.5 text-xs font-medium text-ink-2">
        <ListChecks className="size-3.5 shrink-0 text-ink-3" aria-hidden />
        {t("transcript.plan.title")}
        <span className="font-normal tnum text-ink-3">{words}</span>
      </h4>
      <ul className="flex flex-col gap-0.5 text-sm">
        {lines.map((line, i) => {
          // The same entry may stand at the same place twice: its place is its key.
          const key = `${i}`;
          if (line.mark === null)
            return (
              <li key={key} className="pl-5 text-xs text-ink-2 [overflow-wrap:anywhere] whitespace-pre-wrap">
                {line.text}
              </li>
            );
          const { Icon, tone } = marks[line.mark];
          return (
            <li key={key} className="flex min-w-0 items-start gap-1.5">
              <Icon className={cx("mt-1 size-3.5 shrink-0", tone)} aria-hidden />
              <span className="sr-only">{t(`transcript.plan.${line.mark}`)}</span>
              <span
                className={cx(
                  "min-w-0 [overflow-wrap:anywhere] whitespace-pre-wrap",
                  line.mark === "done" ? "text-ink-2" : "text-ink",
                  line.mark === "doing" && "font-medium",
                )}
              >
                {line.text}
              </span>
            </li>
          );
        })}
      </ul>
      <span aria-live="polite" className="sr-only">
        {said}
      </span>
    </section>
  );
});
