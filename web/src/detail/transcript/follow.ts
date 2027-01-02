// Following the bottom of a task's timeline. While the reader is at the
// bottom of the task's scroll, new activity (a message, a run's block or
// state, the rows a working agent of this task adds) keeps it there; once
// they have scrolled up, however little, it does not move under them, and
// says there is something new instead, until they are back at the bottom.
// What the page opened on is not activity, nor the reader's own message. Following holds
// still while the reader holds the pointer down or a selection in the
// timeline, and after they open a row, until they scroll back to the bottom.
// A task that is a conversation (it has a run) opens at its newest, the
// bottom, following from the start (unless the reader scrolled or typed
// before it arrived); any other at its top, as does one opened at an
// anchor (#decision-…), which goes there.

import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { onTranscriptGrew } from "@/data/run-items";
import { scrollBehavior } from "@/lib/motion";
import type { TranscriptItem, TranscriptShows } from "@/types/transcript";
import { shownIn } from "@/detail/transcript/stretches";

/** How near the end counts as at the bottom, in pixels: a line's worth of slack. */
const SLACK = 48;

const atBottom = (scroller: HTMLElement) => scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight <= SLACK;

/** The task's scroll that `inside` is in (detail/task-body.tsx marks it). */
const scrollerOf = (inside: HTMLElement | null) => inside?.closest<HTMLElement>("[data-task-scroll]") ?? null;

/** Whether the reader has words selected in `box`. */
function selecting(box: HTMLElement): boolean {
  const selection = document.getSelection();
  return !!selection && !selection.isCollapsed && !!selection.anchorNode && box.contains(selection.anchorNode);
}

interface Follow {
  /** Goes on an element of the timeline that is there from the first paint. */
  attach: (element: HTMLElement | null) => void;
  /** There is activity below the reader. */
  behind: boolean;
  /** The reader is away from the bottom, news or not. */
  away: boolean;
  toBottom: () => void;
}

interface FollowOptions {
  /**
   * The scroll itself changes size (a box under it that grows as it is
   * written in): followed too, as the timeline growing is.
   */
  scrollerResizes?: boolean;
}

/**
 * Follows the bottom for a timeline. `ready`: what the page opened on has
 * arrived, and what comes after is activity. `news` changes with each piece
 * of activity the timeline itself holds (timeline-announce.ts counts it);
 * `runs` are the task's runs, whose streams' rows count too, as `shows`
 * shows them. `atEnd`: open at the bottom once what the page opened on has
 * arrived.
 */
export function useFollowBottom(
  ready: boolean,
  news: number,
  runs: readonly string[],
  shows: TranscriptShows,
  atEnd = false,
  { scrollerResizes = false }: FollowOptions = {},
): Follow {
  const [box, setBox] = useState<HTMLElement | null>(null);
  const [behind, setBehind] = useState(false);
  const [away, setAway] = useState(false);
  const following = useRef(false);
  /** On the way to the bottom, at the reader's word (toBottom). */
  const returning = useRef(false);
  const paused = useRef(false);
  const holding = useRef(false);
  const touched = useRef(false);
  const latest = useRef({ ready, runs, shows });
  useLayoutEffect(() => {
    latest.current = { ready, runs, shows };
  });

  /** Activity came, or the timeline grew: kept at the bottom when following, else said when it is news. */
  const keep = useRef((_isNews: boolean) => {});

  useEffect(() => {
    const scroller = scrollerOf(box);
    if (!box || !scroller) return;
    keep.current = (isNews) => {
      if (!latest.current.ready) return;
      if (following.current && !paused.current && !holding.current && !selecting(box))
        scroller.scrollTop = scroller.scrollHeight;
      else if (!following.current || paused.current) {
        setAway(!atBottom(scroller));
        if (isNews) setBehind(true);
      }
    };
    let top = scroller.scrollTop;
    const look = () => {
      const up = scroller.scrollTop < top;
      top = scroller.scrollTop;
      if (!latest.current.ready) return;
      const there = atBottom(scroller);
      // Going up leaves the bottom at once, not a line's worth later; a list that got shorter leaves them at its end.
      const atEnd = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight <= 1;
      if (up) returning.current = false;
      // Once they left, only the end itself, or the way back they asked for, takes them along again.
      following.current = atEnd || (there && !up && (following.current || returning.current));
      if (following.current) returning.current = false;
      setAway(!there);
      if (there) {
        paused.current = false;
        setBehind(false);
      }
    };
    // The reader acting before what the page opened on has arrived (a wheel, a touch, a key, words typed into
    // its composer): the page does not then take them to its end under their hands.
    const page = scroller.closest<HTMLElement>("[data-task-page]") ?? scroller;
    const acted = () => {
      if (!latest.current.ready) touched.current = true;
    };
    const acts = ["wheel", "touchmove", "keydown", "input"] as const;
    for (const type of acts) page.addEventListener(type, acted, { passive: true });
    const down = () => void (holding.current = true);
    const up = () => void (holding.current = false);
    // Opening a row moves what is under the reader's eye: it stays there until they go back to the bottom.
    const opened = (e: Event) => {
      if (e.target instanceof Element && e.target.closest("[aria-expanded]")) paused.current = true;
    };
    scroller.addEventListener("scroll", look, { passive: true });
    box.addEventListener("pointerdown", down);
    window.addEventListener("pointerup", up);
    window.addEventListener("pointercancel", up);
    box.addEventListener("click", opened);
    let frame = 0;
    const off = onTranscriptGrew((runId, items) => {
      const { runs: mine, shows: now } = latest.current;
      if (!mine.includes(runId)) return;
      const isNews = items.some((item: TranscriptItem) => shownIn(item, now));
      cancelAnimationFrame(frame);
      // The rows are drawn by the next frame.
      frame = requestAnimationFrame(() => keep.current(isNews));
    });
    // Whatever makes the timeline taller (a block's rows, a picture that loads) is followed, never said.
    const resized = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(() => keep.current(false));
    resized?.observe(box);
    if (scrollerResizes) resized?.observe(scroller);
    return () => {
      scroller.removeEventListener("scroll", look);
      for (const type of acts) page.removeEventListener(type, acted);
      box.removeEventListener("pointerdown", down);
      window.removeEventListener("pointerup", up);
      window.removeEventListener("pointercancel", up);
      box.removeEventListener("click", opened);
      cancelAnimationFrame(frame);
      resized?.disconnect();
      off();
      keep.current = () => {};
    };
  }, [box, scrollerResizes]);

  // What the page opened on has arrived: following starts where the reader is, or at the bottom, taken there.
  const opened = useRef(false);
  useLayoutEffect(() => {
    const scroller = scrollerOf(box);
    if (!ready || !scroller) return;
    if (atEnd && !opened.current && !touched.current) scroller.scrollTop = scroller.scrollHeight;
    opened.current = true;
    following.current = atBottom(scroller);
  }, [ready, box, atEnd]);

  const seen = useRef(news);
  useLayoutEffect(() => {
    if (seen.current === news) return;
    seen.current = news;
    keep.current(true);
  }, [news]);

  const toBottom = () => {
    const scroller = scrollerOf(box);
    following.current = true;
    returning.current = true;
    paused.current = false;
    setBehind(false);
    setAway(false);
    scroller?.scrollTo({ top: scroller.scrollHeight, behavior: scrollBehavior() });
  };
  return { attach: setBox, behind, away, toBottom };
}
