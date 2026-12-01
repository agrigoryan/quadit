// One bar on the timeline, and how its dates are changed: drag an end to
// change one date or the middle to move both, snapping to whole days; or
// focus it and use the arrow keys. While a change is under way the bar
// shows it and writes the dates beside itself; the change is sent once, when
// the pointer or the key is let go.

import type { ReactNode } from "react";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { formatDay } from "@/lib/time";
import { dayFromNumber } from "@/lib/days";
import { type Mode, type Range, useDayDrag } from "@/insights/timeline/day-drag";
import { type Scale, xOf } from "@/insights/timeline/scale";

/** How long a bar with only one date is drawn, fading out towards the date it lacks. */
const OPEN_DAYS = 14;

interface Props {
  /** What the bar is, for screen readers: "Boss fight, epic". */
  name: string;
  scale: Scale;
  /** Day numbers; leave one out when that date is not set. */
  start?: number;
  end?: number;
  /** Which dates may change: both (an epic), or only the end (a task's due date). */
  edit: "both" | "end";
  color: string;
  /** The share of the bar to fill solid, 0 to 1. Leave out for a solid bar. */
  share?: number;
  tall?: boolean;
  /** The end date has passed and the work is not done. */
  late?: boolean;
  /** The id of the element that explains the keys. */
  describedBy?: string;
  /** Written after the bar when nothing is being changed: usually the end date. */
  label?: ReactNode;
  onChange: (next: { start?: number; end?: number }) => void;
  /** Shown, not changed: the member may not change it. */
  readOnly?: boolean;
}

const day = (n: number) => formatDay(dayFromNumber(n));

export function Bar({
  name,
  scale,
  start,
  end,
  edit,
  color,
  share,
  tall,
  late,
  describedBy,
  label,
  onChange,
  readOnly,
}: Props) {
  const hasStart = start !== undefined;
  const hasEnd = end !== undefined;
  const base: Range = { s: start ?? (end ?? 0) - OPEN_DAYS + 1, e: end ?? (start ?? 0) + OPEN_DAYS - 1 };
  const { draft, down, pointer, keys } = useDayDrag({
    base,
    has: { start: hasStart, end: hasEnd },
    dayW: scale.dayW,
    readOnly,
    // A task has one date to change, so every gesture on it changes that one.
    modeFor: (asked: Mode) => (edit === "end" ? "end" : asked),
    onDone: (done) => {
      const next: { start?: number; end?: number } = {};
      if (done.start && edit === "both" && done.range.s !== start) next.start = done.range.s;
      if (done.end && done.range.e !== end) next.end = done.range.e;
      if (next.start !== undefined || next.end !== undefined) onChange(next);
    },
  });
  const shown = draft?.range ?? base;

  const changing = draft !== null;
  // A date that is not set yet counts once the gesture has reached for it.
  const startSet = hasStart || !!draft?.start;
  const endSet = hasEnd || !!draft?.end;
  const text =
    edit === "end"
      ? t("timeline.bar.due", { day: day(shown.e) })
      : startSet && endSet
        ? t("timeline.range", { from: day(shown.s), to: day(shown.e) })
        : startSet
          ? t("timeline.from", { day: day(shown.s) })
          : t("timeline.until", { day: day(shown.e) });
  const fade = !endSet
    ? "linear-gradient(to right, #000 35%, transparent)"
    : !startSet
      ? "linear-gradient(to left, #000 35%, transparent)"
      : undefined;
  const handle =
    "absolute -inset-y-2 z-[1] w-3 cursor-ew-resize touch-none [@media(pointer:coarse)]:w-6 after:absolute after:inset-y-2 after:w-0.5 after:rounded-full after:bg-ink/0 hover:after:bg-ink/60";

  return (
    <div
      data-drag
      className={cx("group/bar absolute top-1/2 -translate-y-1/2", tall ? "h-4" : "h-2.5", changing && "z-[2]")}
      style={{ left: xOf(scale, shown.s), width: (shown.e - shown.s + 1) * scale.dayW }}
    >
      <div
        // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- the bar itself is dragged to change its dates, with its own keys; an <input type=range> cannot be
        role="slider"
        tabIndex={0}
        aria-label={name}
        aria-orientation="horizontal"
        aria-valuemin={scale.start}
        aria-valuemax={scale.end}
        aria-valuenow={shown.e}
        aria-valuetext={text}
        aria-readonly={readOnly || undefined}
        aria-describedby={describedBy}
        title={text}
        {...keys}
        // A finger on the middle of a bar scrolls the timeline; only the ends drag.
        onPointerDown={(e) => e.pointerType !== "touch" && down(e, "move")}
        {...pointer}
        className={cx(
          "absolute inset-0 overflow-hidden rounded-[4px] outline-offset-2",
          readOnly ? "" : edit === "both" ? "cursor-grab active:cursor-grabbing" : "cursor-ew-resize",
          changing && "ring-2 ring-accent/40",
        )}
        style={{
          background: share === undefined ? color : `color-mix(in srgb, ${color} 34%, var(--surface))`,
          maskImage: fade,
          WebkitMaskImage: fade,
          boxShadow: late ? "inset -3px 0 0 var(--viz-over)" : undefined,
        }}
      >
        {share !== undefined && share > 0 && (
          <div className="h-full" style={{ width: `${Math.min(1, share) * 100}%`, background: color }} />
        )}
      </div>
      {!readOnly && edit === "both" && (
        <span
          aria-hidden
          className={cx(handle, "-left-2 after:left-2")}
          onPointerDown={(e) => down(e, "start")}
          {...pointer}
        />
      )}
      {!readOnly && (
        <span
          aria-hidden
          className={cx(handle, "-right-2 after:right-2")}
          onPointerDown={(e) => down(e, "end")}
          {...pointer}
        />
      )}
      <span
        className={cx(
          "pointer-events-none absolute top-1/2 left-full ml-2.5 -translate-y-1/2 text-2xs whitespace-nowrap tnum",
          changing
            ? "rounded-xs bg-inverse px-1.5 py-0.5 font-medium text-inverse-ink"
            : late
              ? "text-danger"
              : "text-ink-3",
        )}
      >
        {changing ? text : label}
      </span>
    </div>
  );
}
