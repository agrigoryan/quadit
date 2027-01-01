// A run's transcript cut where something was said to it as it worked: what
// began before stays above, what began after goes below. What an item is
// part of never changes, so nothing drawn changes sides.

import type { TranscriptItem } from "@/types/transcript";

/**
 * The items in parts, one more than there are `times` (oldest first): each
 * item in the part its beginning falls in, those inside a subagent with it.
 * The order they began in counts before their times: an item never goes
 * above one that began before it.
 */
export function splitAt(items: readonly TranscriptItem[], times: readonly number[]): TranscriptItem[][] {
  const parts: TranscriptItem[][] = [[], ...times.map(() => [])];
  /** The part of each item, by its ordinal. */
  const partOf = new Map<number, number>();
  let current = 0;
  for (const item of items) {
    const inside = item.parent == null ? undefined : partOf.get(item.parent);
    if (inside === undefined)
      while (current < times.length && (item.started_at ?? 0) >= (times[current] ?? Infinity)) current++;
    const part = inside ?? current;
    partOf.set(item.ordinal, part);
    parts[part]?.push(item);
  }
  return parts;
}
