// A task opened at one of its questions or comments:
// /games/task/SVA-12#decision-<id>, #comment-<id>. A click on such a link
// inside the app scrolls there itself; this does the same for an address
// that was typed, pasted or reloaded, and marks it for a moment so the eye
// finds it. A long task's history is read from its newest (data/
// task-detail.ts): one older than what was read is read back to first,
// a page at a time, REVEAL_PAGES pages at most.

import { useEffect } from "react";
import { heldHistory, readEarlier } from "@/data/task-detail";
import { reveal } from "@/insights/decisions/reveal";

const PATTERN = /^#((?:decision|comment)-([0-9a-f-]{8,}))$/i;

/** How many earlier pages of a task's history are read to reach what an address names: 10, 5,000 events. */
export const REVEAL_PAGES = 10;

/** How long the task's history is waited for before reading back gives up, in milliseconds. */
const HISTORY_WAIT_MS = 10_000;

/**
 * Reads the task's history back until it holds the event that made what
 * `entityId` names (its comment.created, its decision.opened), or none
 * earlier remains, or REVEAL_PAGES pages were read.
 */
export async function readBackTo(taskId: string, entityId: string, stillWanted: () => boolean): Promise<void> {
  const since = Date.now();
  while (!heldHistory(taskId) && Date.now() - since < HISTORY_WAIT_MS) {
    await new Promise((r) => setTimeout(r, 100));
    if (!stillWanted()) return;
  }
  for (let page = 0; page < REVEAL_PAGES; page++) {
    const held = heldHistory(taskId);
    if (!held?.earlier || held.events.some((ev) => ev.entity_id === entityId)) return;
    if (!stillWanted() || !(await readEarlier(taskId))) return;
  }
}

/** Runs once the tab is being looked at: a link opened in a background tab is read later. */
function whenSeen(run: () => void) {
  if (document.visibilityState === "visible") return run();
  const onShow = () => {
    if (document.visibilityState !== "visible") return;
    document.removeEventListener("visibilitychange", onShow);
    run();
  };
  document.addEventListener("visibilitychange", onShow);
}

/** Lights the question or comment up briefly. It is found by its id inside the task, in the panel or on its page. */
function highlight(elementId: string, tries = 40) {
  const el = document.getElementById(elementId);
  if (!el?.closest("[data-task-panel], [data-task-page]")) {
    if (tries > 0) setTimeout(() => highlight(elementId, tries - 1), 100);
    return;
  }
  whenSeen(() =>
    el.animate(
      [
        { backgroundColor: "var(--move-soft)" },
        { backgroundColor: "var(--move-soft)", offset: 0.6 },
        { backgroundColor: "transparent" },
      ],
      {
        duration: 2200,
        easing: "ease-out",
      },
    ),
  );
}

/**
 * Scrolls the open task (in the panel or on its page) to the question or
 * comment named in the address, when it opens and whenever the address
 * names another, reading its history back to it first. `taskId` is
 * undefined until the task is known, so the search starts when there is a
 * body to search.
 */
export function useRevealFromHash(taskId: string | undefined) {
  // The browser's own address: the router's may be the page under the panel.
  const hash = typeof window === "undefined" ? "" : window.location.hash;
  useEffect(() => {
    const [, elementId, entityId] = PATTERN.exec(hash) ?? [];
    if (!taskId || !elementId || !entityId) return;
    let wanted = true;
    void readBackTo(taskId, entityId, () => wanted).then(() => {
      if (!wanted) return;
      reveal(elementId);
      highlight(elementId);
    });
    return () => {
      wanted = false;
    };
  }, [taskId, hash]);
}
