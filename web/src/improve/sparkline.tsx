// How an improvement went, small: the best so far, try by try.

import "@/insights/viz.css";
import { pointsOf } from "@/improve/best-line";
import type { Improvement, Try } from "@/types/improve";

const W = 120;
const H = 28;
const EDGE = 5;

export function Sparkline({ imp, tries, quiet }: { imp: Improvement; tries: readonly Try[]; quiet: boolean }) {
  const points = pointsOf(imp, tries);
  const first = points[0];
  const last = points.at(-1);
  if (!first || !last || points.length < 2) return <span style={{ width: W }} aria-hidden />;
  const bests = points.map((p) => p.best);
  const low = Math.min(...bests);
  const spread = Math.max(...bests) - low || 1;
  const x = (i: number) => 1 + (i / (points.length - 1)) * (W - 1 - EDGE);
  const y = (v: number) => H - EDGE - ((v - low) / spread) * (H - 2 * EDGE);
  const line = points.slice(1).reduce((d, p, i) => `${d}H${x(i + 1)}V${y(p.best)}`, `M${x(0)} ${y(first.best)}`);
  const color = quiet ? "var(--viz-todo)" : "var(--viz-started)";
  return (
    <svg width={W} height={H} aria-hidden className="shrink-0">
      <path d={line} fill="none" stroke={color} strokeWidth={2} strokeLinejoin="round" />
      <circle cx={x(points.length - 1)} cy={y(last.best)} r={3.5} fill={color} />
    </svg>
  );
}
