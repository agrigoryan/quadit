// What every try of an improvement measured, in order, with the best so far
// as a line, the start and the target. A try that was kept is a filled dot,
// one that was undone a hollow one, one that broke something a cross. The
// pointer or the arrow keys read each; a click or Enter opens it in the
// list under the chart, which has the same numbers as text.

import "@/insights/viz.css";
import { type KeyboardEvent, type PointerEvent, useState } from "react";
import { pointsOf, type Point } from "@/improve/best-line";
import { amount, figure, gain, marksBetween, marksByTimes } from "@/improve/numbers";
import { ChartTip, numberWidth, useWidth } from "@/insights/charts/base";
import { t } from "@/lib/i18n";
import type { Improvement, Measure, Try } from "@/types/improve";

const H = 250;
const TOP = 22;
const AXIS = 24;
const RIGHT = 16;
/** So many tries have room at least, so that the first ones do not fill the whole width. */
const ROOM = 10;
/** How far past the start a try that made it worse is drawn, as a share of the chart; worse ones stay at that edge. */
const WORSE = 0.18;

interface Props {
  imp: Improvement;
  measure: Measure;
  tries: readonly Try[];
  /** A try is under way: it has its place at the end of the line. */
  working: boolean;
  onOpen: (n: number) => void;
}

/** How many times the smallest value the largest is for the axis to go by times: what follows a large gain is else one flat line. */
const BY_TIMES = 10;

const asIs = { to: (v: number) => v, from: (v: number) => v };
const byTimes = { to: Math.log10, from: (v: number) => 10 ** v };

/** From where to where the axis runs, and how: the start, every best and the target, with air around them. */
function axis(points: Point[], measure: Measure, target: number | undefined) {
  const inside = [...points.map((p) => p.best), ...(target === undefined ? [] : [target])];
  const least = Math.min(...inside);
  const scale = least > 0 && Math.max(...inside) / least >= BY_TIMES ? byTimes : asIs;
  const low = scale.to(least);
  const high = scale.to(Math.max(...inside));
  const room = high - low || Math.abs(high) * 0.2 || 1;
  const far = room * WORSE;
  const near = room * 0.1;
  const ends =
    measure.better === "lower" ? { low: low - near, high: high + far } : { low: low - far, high: high + near };
  const marks = (scale === asIs ? marksBetween : marksByTimes)(scale.from(ends.low), scale.from(ends.high));
  // What lies past an end is drawn at it.
  const up = (v: number) =>
    (Math.min(ends.high, Math.max(ends.low, v <= 0 && scale === byTimes ? ends.low : scale.to(v))) - ends.low) /
    (ends.high - ends.low);
  return { marks, up };
}

function Mark({ point, x, y, r }: { point: Point; x: number; y: number; r: number }) {
  switch (point.row?.state) {
    case "kept":
      return <circle cx={x} cy={y} r={r} fill="var(--viz-started)" stroke="var(--surface)" strokeWidth={2} />;
    case "undone":
      return <circle cx={x} cy={y} r={r - 1} fill="var(--surface)" stroke="var(--viz-todo)" strokeWidth={1.8} />;
    case "broken":
      return (
        <path
          d={`M${x - r + 1} ${y - r + 1}l${2 * r - 2} ${2 * r - 2}m0 ${2 - 2 * r}l${2 - 2 * r} ${2 * r - 2}`}
          stroke="var(--viz-over)"
          strokeWidth={2.2}
          strokeLinecap="round"
        />
      );
    default:
      return null;
  }
}

export function TriesChart({ imp, measure, tries, working, onOpen }: Props) {
  const [box, width] = useWidth<HTMLDivElement>();
  /** Which point is read: its place in `points`. */
  const [at, setAt] = useState<number | null>(null);
  const points = pointsOf(imp, tries);
  const first = points[0];
  const last = points.at(-1);
  if (!first || !last) return null;

  const target = imp.limits.endless ? undefined : imp.limits.target;
  const { marks, up } = axis(points, measure, target);
  const gutter = Math.max(30, 10 + Math.max(...marks.map((m) => numberWidth(figure(m)))));
  const plotW = Math.max(1, width - gutter - RIGHT);
  const plotH = H - TOP - AXIS;
  const n = Math.max(ROOM, last.n + (working ? 1 : 0));
  const x = (i: number) => gutter + (i / n) * plotW;
  const y = (v: number) => TOP + (1 - up(v)) * plotH;
  const place = (p: Point) => y(p.value ?? p.best);
  // Hundreds of tries stand closer than a dot is wide: they are drawn smaller.
  const r = Math.min(5.5, Math.max(2.5, plotW / n / 2.4));
  const line = points.slice(1).reduce((d, p) => `${d}H${x(p.n)}V${y(p.best)}`, `M${x(0)} ${y(first.best)}`);
  const every = Math.max(1, marksBetween(0, n, Math.max(2, Math.floor(plotW / 60)))[1] ?? 1);
  const shown = at === null ? undefined : points[at];
  // The start's own words stand on the side the line leaves free.
  const below = measure.better === "higher";

  const near = (e: PointerEvent<HTMLDivElement>) => {
    const left = e.clientX - e.currentTarget.getBoundingClientRect().left;
    const to = points.reduce((a, p, i) => {
      const was = points[a];
      return was && Math.abs(x(was.n) - left) <= Math.abs(x(p.n) - left) ? a : i;
    }, 0);
    setAt(to);
  };
  const open = (point: Point | undefined) => point?.row && onOpen(point.n);

  function key(e: KeyboardEvent) {
    const end = points.length - 1;
    const to: Record<string, number> = { ArrowLeft: (at ?? end) - 1, ArrowRight: (at ?? end) + 1, Home: 0, End: end };
    if (e.key === "Enter") open(shown);
    else if (e.key in to) setAt(Math.min(end, Math.max(0, to[e.key] ?? 0)));
    else return;
    e.preventDefault();
  }

  return (
    // oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions -- the chart takes the focus, and the arrows step through its tries
    <div
      ref={box}
      // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- as above
      tabIndex={0}
      // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- a chart's tries, not form fields: <fieldset> is for those
      role="group"
      aria-label={t("improve.chart", {
        what: measure.what,
        best: amount(last.best, measure.unit),
        start: amount(first.best, measure.unit),
        n: last.n,
      })}
      className="relative rounded-sm outline-offset-2"
      onPointerMove={near}
      onPointerLeave={() => setAt(null)}
      onClick={() => open(shown)}
      onKeyDown={key}
      onFocus={() => setAt((was) => was ?? points.length - 1)}
      onBlur={() => setAt(null)}
    >
      {width > 0 && (
        <svg width={width} height={H} className="block" aria-hidden>
          {marks.map((m) => (
            <g key={m}>
              <line x1={gutter} x2={width - RIGHT} y1={y(m)} y2={y(m)} stroke="var(--viz-grid)" />
              <text x={gutter - 8} y={y(m) + 3.5} textAnchor="end" className="fill-ink-3 text-[10px] tnum">
                {figure(m)}
              </text>
            </g>
          ))}
          {Array.from({ length: Math.floor(n / every) }, (_, i) => (i + 1) * every).map((i) => (
            <text key={i} x={x(i)} y={H - 6} textAnchor="middle" className="fill-ink-3 text-[10px] tnum">
              {i === every ? t("improve.try", { n: i }) : i}
            </text>
          ))}
          {target !== undefined && (
            <g>
              <line
                x1={gutter}
                x2={width - RIGHT}
                y1={y(target)}
                y2={y(target)}
                stroke="var(--ink-2)"
                strokeWidth={1.5}
                strokeDasharray="5 5"
              />
              <text
                x={gutter + 4}
                y={y(target) + (below ? -6 : 14)}
                strokeWidth={4}
                className="fill-ink-2 stroke-surface text-[11px] font-medium [paint-order:stroke]"
              >
                {t("improve.chart.target", { amount: amount(target, measure.unit) })}
              </text>
            </g>
          )}
          <path d={line} fill="none" stroke="var(--viz-started)" strokeWidth={2.2} strokeLinejoin="round" />
          {working && (
            <g>
              <line
                x1={x(last.n)}
                x2={x(last.n + 1)}
                y1={y(last.best)}
                y2={y(last.best)}
                stroke="var(--viz-started)"
                strokeWidth={2}
                strokeDasharray="2 5"
                strokeLinecap="round"
              />
              <circle
                cx={x(last.n + 1)}
                cy={y(last.best)}
                r={4}
                fill="var(--viz-started)"
                className="animate-pulse motion-reduce:animate-none"
              />
            </g>
          )}
          <circle cx={x(0)} cy={y(first.best)} r={4.5} fill="var(--ink)" />
          {points.map((p) => (
            <Mark key={p.n} point={p} x={x(p.n)} y={place(p)} r={p === shown ? r + 1.5 : r} />
          ))}
          <text
            x={x(0) + 9}
            y={y(first.best) + (below ? 15 : -7)}
            strokeWidth={4}
            className="fill-ink-2 stroke-surface text-[11px] [paint-order:stroke]"
          >
            {t("improve.chart.start", { amount: amount(first.best, measure.unit) })}
          </text>
        </svg>
      )}
      {shown?.row && (
        <ChartTip
          x={x(shown.n)}
          width={width}
          title={t("improve.try.named", { n: shown.n, idea: shown.row.idea ?? "" })}
          rows={[
            {
              name: t(`improve.state.${shown.row.state}`),
              value: shown.value === undefined ? t("improve.broken") : amount(shown.value, measure.unit),
            },
          ]}
        />
      )}
    </div>
  );
}

/** What each mark stands for. */
export function MarksKey() {
  const marks = ["kept", "undone", "broken"] as const;
  return (
    <ul className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-ink-2">
      {marks.map((state) => (
        <li key={state} className="flex items-center gap-1.5">
          <svg width={12} height={12} aria-hidden>
            <Mark point={{ n: 0, best: 0, row: { state } as Try }} x={6} y={6} r={5} />
          </svg>
          {t(`improve.chart.${state}`)}
        </li>
      ))}
    </ul>
  );
}

/** How much better or worse a try was than the best before it, signed as the number moved. */
export const changed = (measure: Measure, was: number, now: number) => ({
  words: `${now > was ? "+" : now < was ? "−" : ""}${figure(Math.abs(now - was))}`,
  better: gain(measure.better, was, now) > 0,
});
