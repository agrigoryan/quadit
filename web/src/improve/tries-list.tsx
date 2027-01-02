// The tries of an improvement, the latest first: what each was, what it
// taught and how it came out. One opens to show the rest.

import { Ban, CircleCheck, CircleMinus, X } from "lucide-react";
import { type ReactNode, useState } from "react";
import { bestBefore } from "@/improve/best-line";
import { amount, middle } from "@/improve/numbers";
import { changed } from "@/improve/tries-chart";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import type { Improvement, Measure, Try, TryState } from "@/types/improve";
import { Button } from "@/ui/button";

type Ended = Exclude<TryState, "changing" | "measuring">;

const MARKS: Record<Ended, ReactNode> = {
  kept: <CircleCheck className="size-4 fill-accent text-surface" aria-hidden />,
  undone: <CircleMinus className="size-4 text-ink-3" aria-hidden />,
  broken: <X className="size-4 text-danger" strokeWidth={2.5} aria-hidden />,
  cut_off: <Ban className="size-4 text-ink-3" aria-hidden />,
};

const ended = (one: Try): one is Try & { state: Ended } => one.state in MARKS;

interface Props {
  imp: Improvement;
  measure: Measure;
  tries: readonly Try[];
  open: number | null;
  onOpen: (n: number | null) => void;
}

/** So many of the latest tries are shown before all are asked for. */
const FEW = 20;

export const tryRowId = (n: number) => `try-${n}`;

export function TriesList({ imp, measure, tries, open, onOpen }: Props) {
  const [all, setAll] = useState(false);
  const ends = tries.filter(ended).toReversed();
  const few = !all && ends.length > FEW;
  // The one opened from the chart is shown wherever it stands.
  const rows = few ? ends.filter((one, i) => i < FEW || one.n === open) : ends;
  if (rows.length === 0) return <p className="text-sm text-ink-2">{t("improve.tries.none")}</p>;
  return (
    <>
      <ol className="flex flex-col divide-y divide-line/70">
        {rows.map((one) => {
          const value = middle(one.measured);
          // Measured beside it, at the same time, where it was.
          const best = middle(one.best_measured) ?? bestBefore(imp, tries, one.n);
          const by = value !== undefined && best !== undefined ? changed(measure, best, value) : undefined;
          const shown = open === one.n;
          return (
            <li key={one.id} id={tryRowId(one.n)}>
              <button
                type="button"
                aria-expanded={shown}
                onClick={() => onOpen(shown ? null : one.n)}
                className="grid w-full grid-cols-[1rem_1.5rem_minmax(0,1fr)_auto] items-start gap-x-2 rounded-sm py-2 text-left text-sm hover:bg-hover"
              >
                <span className="flex h-5 items-center">{MARKS[one.state]}</span>
                <span className="text-right text-ink-3 tnum">{one.n}</span>
                <span className={cx("min-w-0 [overflow-wrap:anywhere]", !shown && "line-clamp-2")}>
                  {one.idea || t("improve.noIdea")}
                  {one.lesson && !shown && <span className="block truncate text-xs text-ink-2">{one.lesson}</span>}
                </span>
                <span className="text-right tnum">
                  {value === undefined
                    ? t(one.state === "cut_off" ? "improve.state.cut_off" : "improve.broken")
                    : amount(value, measure.unit)}
                  {by?.words && (
                    <span className={cx("block text-xs", by.better && one.state === "kept" ? "text-ok" : "text-ink-3")}>
                      {by.words}
                    </span>
                  )}
                </span>
              </button>
              {shown && <Detail one={one} measure={measure} value={value} best={best} />}
            </li>
          );
        })}
      </ol>
      {few && (
        <Button className="mt-2" onClick={() => setAll(true)}>
          {t("improve.tries.all", { n: ends.length })}
        </Button>
      )}
    </>
  );
}

function Detail({
  one,
  measure,
  value,
  best,
}: {
  one: Try;
  measure: Measure;
  value: number | undefined;
  best: number | undefined;
}) {
  const lines: [string, string | undefined][] = [
    [t("improve.detail.result"), t(`improve.state.${one.state}`)],
    [
      t("improve.detail.measured"),
      value !== undefined && best !== undefined
        ? t("improve.detail.beside", { amount: amount(value, measure.unit), best: amount(best, measure.unit) })
        : undefined,
    ],
    [t("improve.detail.learned"), one.lesson],
    [t("improve.detail.broke"), one.note],
  ];
  return (
    <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-4 gap-y-1 pb-3 pl-13 text-sm">
      {lines.map(
        ([name, what]) =>
          what && (
            <div key={name} className="contents">
              <dt className="text-ink-2">{name}</dt>
              <dd className="max-w-prose whitespace-pre-line [overflow-wrap:anywhere]">{what}</dd>
            </div>
          ),
      )}
    </dl>
  );
}
