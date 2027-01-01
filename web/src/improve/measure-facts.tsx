// How an improvement is measured, in words: which way is better, what stays
// true whatever is tried, and that its agent cannot change the measuring;
// and the measurements of the start, drawn on one line.

import { Check, Lock, TrendingDown, TrendingUp } from "lucide-react";
import type { ReactNode } from "react";
import { amount } from "@/improve/numbers";
import { t } from "@/lib/i18n";
import type { Measure } from "@/types/improve";

function Fact({ icon, children }: { icon: ReactNode; children: ReactNode }) {
  return (
    <li className="flex items-start gap-2 text-sm [&>svg]:mt-0.5 [&>svg]:size-4 [&>svg]:shrink-0">
      {icon}
      <span className="min-w-0 [overflow-wrap:anywhere]">{children}</span>
    </li>
  );
}

/** What stays true whatever is tried. */
export function AlwaysTrue({ measure }: { measure: Measure }) {
  return (
    <ul className="flex flex-col gap-1.5">
      {measure.always?.map((what) => (
        <Fact key={what} icon={<Check className="text-ok" aria-hidden />}>
          {what}
        </Fact>
      ))}
      <Fact icon={<Lock className="text-ink-3" aria-hidden />}>{t("improve.locked")}</Fact>
    </ul>
  );
}

export function WhichWay({ measure }: { measure: Measure }) {
  const Icon = measure.better === "lower" ? TrendingDown : TrendingUp;
  return (
    <p className="flex items-center gap-2 text-sm">
      <Icon className="size-4 shrink-0 text-ink-3" aria-hidden />
      {t(`improve.better.${measure.better}`)}
    </p>
  );
}

/** The script, for who wants to read it. */
export function Script({ measure }: { measure: Measure }) {
  return (
    <details className="text-sm">
      <summary className="w-fit cursor-pointer text-ink-2 hover:text-ink">{t("improve.script")}</summary>
      <pre className="mt-1.5 max-h-72 overflow-auto rounded-md bg-sunken p-3 font-mono text-xs">{measure.script}</pre>
    </details>
  );
}

const W = 220;

/** What was measured at the start, each a dot on one line, and how much it varies by itself. */
export function Readings({ values, unit }: { values: number[]; unit: string | undefined }) {
  const low = Math.min(...values);
  const high = Math.max(...values);
  const said = { n: values.length, low: amount(low, unit), high: amount(high, unit) };
  const words = values.length > 1 && low === high ? t("improve.readingsSame", said) : t("improve.readings", said);
  return (
    <div className="min-w-0">
      {high > low && (
        <svg viewBox={`0 0 ${W} 22`} className="mb-0.5 block h-5.5 w-full max-w-55" aria-hidden>
          <path d={`M4 11H${W - 4}`} stroke="var(--viz-axis)" strokeWidth={2} strokeLinecap="round" />
          {values.map((v, i) => (
            <circle
              // oxlint-disable-next-line react/no-array-index-key -- the same value may be measured twice, and none ever moves
              key={i}
              cx={10 + ((v - low) / (high - low)) * (W - 20)}
              cy={11}
              r={5}
              fill="var(--viz-started)"
              stroke="var(--surface)"
              strokeWidth={2}
            />
          ))}
        </svg>
      )}
      <p className="text-xs text-ink-2 tnum">{words}</p>
    </div>
  );
}
