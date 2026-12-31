// A goal's promises as a numbered list, each with what stands beside it (its
// proof, or how far it is), and what the goal leaves out under them.

import type { ReactNode } from "react";
import { t } from "@/lib/i18n";
import type { GoalPromise, PromiseState } from "@/types/rows.gen";
import { Badge } from "@/ui/badge";

type Tone = React.ComponentProps<typeof Badge>["tone"];

const TONES: Partial<Record<PromiseState, Tone>> = {
  building: "accent",
  in_review: "accent",
  being_fixed: "wait",
  proven: "ok",
  broken: "danger",
  not_checked: "wait",
};

export function PromiseBadge({ state }: { state: PromiseState }) {
  return <Badge tone={TONES[state]}>{t(`goals.state.${state}`)}</Badge>;
}

interface Props<P extends GoalPromise> {
  promises: readonly P[];
  leftOut?: string;
  /** What stands before a promise, in place of its number. */
  mark?: (promise: P) => ReactNode;
  /** What stands at the end of its line. */
  aside: (promise: P) => ReactNode;
  /** What stands under it. */
  under?: (promise: P) => ReactNode;
}

export function PromiseList<P extends GoalPromise>({ promises, leftOut, mark, aside, under }: Props<P>) {
  return (
    <>
      <ol aria-label={t("goals.promises")} className="flex flex-col divide-y divide-line">
        {promises.map((p) => (
          <li key={p.n} className="flex items-start gap-3 py-2 text-sm">
            <span className="flex h-5 w-4 shrink-0 items-center text-ink-3 tnum">{mark?.(p) ?? p.n}</span>
            <div className="flex min-w-0 flex-1 flex-wrap items-start justify-between gap-x-4 gap-y-1">
              <div className="min-w-0 flex-1 basis-60 [overflow-wrap:anywhere]">
                {p.text}
                {under?.(p)}
              </div>
              <div className="flex min-h-5 max-w-full flex-wrap items-center gap-1.5 text-xs text-ink-3">
                {aside(p)}
              </div>
            </div>
          </li>
        ))}
      </ol>
      {leftOut && (
        <p className="mt-1 text-sm text-ink-2 [overflow-wrap:anywhere]">
          <span className="font-medium">{t("goals.leftOut")}</span> {leftOut}
        </p>
      )}
    </>
  );
}
