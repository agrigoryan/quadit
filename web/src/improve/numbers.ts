// The numbers of an improvement as they are read and compared, as the
// server does (internal/improve): the value a version is said to have, how
// an amount is written, how much better one is than another.

import { t } from "@/lib/i18n";
import type { Measure } from "@/types/improve";

/** The value a version is said to have: the middle one measured; undefined for none (improve.Middle). */
export function middle(values: readonly number[] | undefined): number | undefined {
  if (!values || values.length === 0) return undefined;
  const sorted = values.toSorted((a, b) => a - b);
  const half = Math.floor(sorted.length / 2);
  const upper = sorted[half] ?? 0;
  const lower = sorted[half - 1] ?? upper;
  return sorted.length % 2 === 1 ? upper : lower + (upper - lower) / 2;
}

/** Writes a number with so many digits after the point. */
const writes = Array.from(
  { length: 9 },
  (_, digits) => new Intl.NumberFormat(undefined, { minimumFractionDigits: digits, maximumFractionDigits: digits }),
);

/** A number as it is read: what lies between two whole numbers keeps three digits (improve.Amount). */
export function figure(v: number): string {
  const size = Math.abs(v);
  const digits =
    size < 1000 && !Number.isInteger(size) ? 2 - Math.min(Math.floor(Math.log10(Math.max(size, 1e-6))), 2) : 0;
  return writes[digits]?.format(v) ?? String(v);
}

/** A number with its unit: "840 ms", "82%". */
export function amount(v: number, unit: string | undefined): string {
  if (!unit) return figure(v);
  return unit === "%" ? `${figure(v)}%` : `${figure(v)} ${unit}`;
}

/** How much better `now` is than `was`, below 0 for worse. */
export const gain = (better: Measure["better"], was: number, now: number) =>
  better === "higher" ? now - was : was - now;

/** How far a number went from where it began, in words: "52% lower", "11 points higher"; "" while it did not get better. */
export function gainWords(measure: Measure, was: number | undefined, now: number | undefined): string {
  if (was === undefined || now === undefined || gain(measure.better, was, now) <= 0) return "";
  const by = Math.abs(now - was);
  if (measure.unit === "%") return t(`improve.gain.${measure.better}.points`, { n: figure(by) });
  if (was === 0) return t(`improve.gain.${measure.better}.by`, { amount: amount(by, measure.unit) });
  const percent = (by / Math.abs(was)) * 100;
  return t(`improve.gain.${measure.better}.percent`, { n: figure(percentRead(percent)) });
}

/** A percentage as it is read: whole, but two digits where little was gained, or hardly anything is left. */
function percentRead(percent: number): number {
  if (percent < 10) return Number(percent.toPrecision(2));
  return percent > 99 && percent < 100 ? Math.min(99.9, percent) : Math.round(percent);
}

/** Values for an axis whose every step is so many times the one before: 1, 2, 5, 10, and only the tens where those are many. */
export function marksByTimes(low: number, high: number): number[] {
  const out: number[] = [];
  const tens = Math.log10(high / low) > 2;
  for (let e = Math.floor(Math.log10(low)); 10 ** e <= high; e++)
    for (const m of tens ? [1] : [1, 2, 5]) {
      const mark = Number((m * 10 ** e).toPrecision(3));
      if (mark >= low && mark <= high) out.push(mark);
    }
  return out;
}

/** Round values for an axis that need not start at 0, all between `low` and `high`. */
export function marksBetween(low: number, high: number, about = 4): number[] {
  const rough = (high - low) / about;
  if (!(rough > 0)) return [];
  const pow = 10 ** Math.floor(Math.log10(rough));
  const step = [1, 2, 5, 10].map((m) => m * pow).find((s) => s >= rough) ?? 10 * pow;
  const out: number[] = [];
  for (let i = Math.ceil(low / step); i * step <= high; i++) out.push(Number((i * step).toPrecision(12)));
  return out;
}
