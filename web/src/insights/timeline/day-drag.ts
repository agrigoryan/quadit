// A change of dates on the timeline while it is under way: by the pointer,
// snapping to whole days, or by the arrow keys on the focused element. It
// holds the dates as they would be and hands them over once, when the
// pointer or the key is let go (or the keys pause); Escape drops it. A bar
// (bar.tsx) and a milestone's diamond (rows.tsx) both change their dates
// this way.

import { type KeyboardEvent, type PointerEvent, useRef, useState } from "react";
import { usePausedWrite } from "@/hooks/paused-write";

/** What a gesture moves: both dates together, or only the start or the end. */
export type Mode = "move" | "start" | "end";
/** Day numbers, start and end; one day has s === e. */
export type Range = { s: number; e: number };
/** A change under way: the dates as they stand, and which of them it has touched. */
export type Gesture = { range: Range; start: boolean; end: boolean };

/** A held arrow key is sent this long after the last step, if the key-up never comes. */
const SETTLE_MS = 700;

function apply(mode: Mode, from: Range, by: number): Range {
  if (mode === "start") return { s: Math.min(from.s + by, from.e), e: from.e };
  if (mode === "end") return { s: from.s, e: Math.max(from.e + by, from.s) };
  return { s: from.s + by, e: from.e + by };
}

interface Options {
  /** The dates as they stand. */
  base: Range;
  /** Which of the two dates are set: moving changes only those, it does not invent the other. */
  has: { start: boolean; end: boolean };
  /** How many pixels a day is. */
  dayW: number;
  readOnly?: boolean;
  /** What a gesture asked for really changes: a task's due date has only its end to change. */
  modeFor?: (asked: Mode) => Mode;
  /** The gesture let go, with what it changed. */
  onDone: (gesture: Gesture) => void;
}

export function useDayDrag({ base, has, dayW, readOnly, modeFor = (m) => m, onDone }: Options) {
  const [draft, setDraft] = useState<Gesture | null>(null);
  // The gesture under way, also kept outside state so handlers always see the latest.
  const live = useRef<Gesture | null>(null);
  const drag = useRef<{ mode: Mode; x: number; from: Range } | null>(null);
  // Steps made with the keys are saved once they pause.
  const settle = usePausedWrite(SETTLE_MS);

  function step(mode: Mode, range: Range) {
    const was = live.current;
    live.current = {
      range,
      start: (was?.start ?? false) || mode === "start" || (mode === "move" && has.start),
      end: (was?.end ?? false) || mode === "end" || (mode === "move" && has.end),
    };
    setDraft(live.current);
  }

  function finish(commit: boolean) {
    settle.cancel();
    const done = live.current;
    live.current = null;
    drag.current = null;
    setDraft(null);
    if (commit && done) onDone(done);
  }

  /** Starts a drag from a pointer press on an element inside the one marked data-drag; its slider takes the focus. */
  function down(e: PointerEvent, asked: Mode) {
    if (readOnly || e.button !== 0) return;
    e.preventDefault();
    try {
      e.currentTarget.setPointerCapture(e.pointerId);
    } catch {
      // The pointer is already gone: the drag ends with the next event.
    }
    (e.currentTarget.closest("[data-drag]")?.querySelector("[role=slider]") as HTMLElement | null)?.focus({
      preventScroll: true,
    });
    drag.current = { mode: modeFor(asked), x: e.clientX, from: base };
  }

  function move(e: PointerEvent) {
    const d = drag.current;
    if (!d) return;
    const by = Math.round((e.clientX - d.x) / dayW);
    // Nothing is touched until the pointer has gone a day's width: a click changes nothing.
    if (by === 0 && !live.current) return;
    step(d.mode, apply(d.mode, d.from, by));
  }

  function key(e: KeyboardEvent) {
    if (readOnly) return;
    if (e.key === "Escape" && live.current) {
      e.stopPropagation();
      finish(false);
      return;
    }
    const by =
      e.key === "ArrowLeft" ? -1 : e.key === "ArrowRight" ? 1 : e.key === "PageUp" ? -7 : e.key === "PageDown" ? 7 : 0;
    if (by === 0 || e.metaKey || e.ctrlKey) return;
    e.preventDefault();
    const mode = modeFor(e.shiftKey ? (e.altKey ? "start" : "end") : "move");
    step(mode, apply(mode, live.current?.range ?? base, by));
    settle.hold(() => finish(true));
  }

  return {
    /** The gesture under way, or null. */
    draft,
    down,
    /** For every element a drag starts on. */
    pointer: { onPointerMove: move, onPointerUp: () => finish(true), onPointerCancel: () => finish(false) },
    /** For the focusable slider. */
    keys: {
      onKeyDown: key,
      onKeyUp: (e: KeyboardEvent) => e.key.startsWith("Arrow") && live.current && !drag.current && finish(true),
      onBlur: () => live.current && !drag.current && finish(true),
    },
  };
}
