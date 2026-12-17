// Following the bottom of a task's timeline. While the reader is at the
// bottom of the task's scroll, new activity (a message, a run's block, the
// rows a working agent adds) keeps it there; once they have scrolled up it
// does not move under them, and says there is something new instead, until
// they are back at the bottom. What the reader opens themselves is never
// followed: only activity counts.

import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { onTranscriptGrew } from "@/data/run-items";
import { scrollBehavior } from "@/lib/motion";

/** How near the end counts as at the bottom, in pixels: a line's worth of slack. */
const SLACK = 48;

const atBottom = (scroller: HTMLElement) => scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight <= SLACK;

/** The task's scroll that `inside` is in (detail/task-body.tsx marks it). */
const scrollerOf = (inside: HTMLElement | null) => inside?.closest<HTMLElement>("[data-task-scroll]") ?? null;

/**
 * Follows the bottom for the timeline drawn in `inside`. `size` is how many
 * things the timeline holds: a change to it after the first is activity, as
 * is a working run's stream bringing rows. `behind` is true while there is
 * activity below the reader; `toBottom` takes them there.
 */
export function useFollowBottom(inside: React.RefObject<HTMLElement | null>, size: number) {
  const [behind, setBehind] = useState(false);
  const following = useRef(false);
  const seen = useRef(size);

  useEffect(() => {
    const scroller = scrollerOf(inside.current);
    if (!scroller) return;
    const look = () => {
      following.current = atBottom(scroller);
      if (following.current) setBehind(false);
    };
    look();
    scroller.addEventListener("scroll", look, { passive: true });
    // The rows arrive with the store's update; drawn by the next frame.
    let frame = 0;
    const off = onTranscriptGrew(() => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => {
        if (following.current) scroller.scrollTop = scroller.scrollHeight;
        else setBehind(true);
      });
    });
    return () => {
      scroller.removeEventListener("scroll", look);
      cancelAnimationFrame(frame);
      off();
    };
  }, [inside]);

  useLayoutEffect(() => {
    const before = seen.current;
    seen.current = size;
    // The timeline's first contents are what the page opened on, not activity.
    if (before === 0 || before === size) return;
    const scroller = scrollerOf(inside.current);
    if (!scroller) return;
    if (following.current) scroller.scrollTop = scroller.scrollHeight;
    else setBehind(true);
  }, [inside, size]);

  const toBottom = () => {
    const scroller = scrollerOf(inside.current);
    following.current = true;
    setBehind(false);
    scroller?.scrollTo({ top: scroller.scrollHeight, behavior: scrollBehavior() });
  };
  return { behind, toBottom };
}
