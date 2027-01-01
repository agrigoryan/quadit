// The line an improvement's charts draw: the best so far, a step down (or
// up) at each try that was kept.

import { middle } from "@/improve/numbers";
import type { Improvement, Try } from "@/types/improve";

/** One point of the chart: the start (n 0), or a try that ended. */
export interface Point {
  n: number;
  /** The best version once it ended. */
  best: number;
  /** What the try measured; undefined for the start and for one that gave no number. */
  value?: number;
  row?: Try;
}

/** The start and every try that ended, in order; none before the start was measured, or while the first tries are not read yet. */
export function pointsOf(imp: Improvement, tries: readonly Try[]): Point[] {
  const start = middle(imp.start_values);
  if (start === undefined || (tries[0]?.n ?? 1) > 1) return [];
  let best = start;
  const points: Point[] = [{ n: 0, best }];
  for (const row of tries) {
    if (row.state === "changing" || row.state === "measuring") continue;
    const value = middle(row.measured);
    if (row.state === "kept" && value !== undefined) best = value;
    points.push({ n: row.n, best, value, row });
  }
  return points;
}

/** The best before try `n`. */
export const bestBefore = (imp: Improvement, tries: readonly Try[], n: number): number | undefined =>
  middle(tries.findLast((one) => one.n < n && one.state === "kept")?.measured) ?? middle(imp.start_values);
