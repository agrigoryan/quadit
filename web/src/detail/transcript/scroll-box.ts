// A box of a run's transcript that scrolls on its own (a command's output,
// an edit's diff): the keyboard reaches it, and the keys that scroll it stay
// its own instead of moving the task queue to another task.

import type { KeyboardEvent } from "react";

/** The keys that scroll a box: kept from the page's own (the task queue's arrows) while the box has the cursor. */
const SCROLL_KEYS = new Set([
  "ArrowUp",
  "ArrowDown",
  "ArrowLeft",
  "ArrowRight",
  "PageUp",
  "PageDown",
  "Home",
  "End",
  " ",
]);

/** Props for a box that scrolls: the keyboard reaches it, and its scrolling keys stay its own. */
export const scrollBox = (label: string) => ({
  tabIndex: 0,
  "aria-label": label,
  onKeyDown: (e: KeyboardEvent) => {
    if (SCROLL_KEYS.has(e.key) && !e.metaKey && !e.ctrlKey && !e.altKey) e.stopPropagation();
  },
});
