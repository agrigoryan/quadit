// What a run at work is doing, read from its transcript: whether anything
// came of it yet, whether it only thinks, and what it is at in a line.

import type { Transcript } from "@/data/run-items";
import { doingNow, planOf } from "@/detail/transcript/plan";
import type { Run } from "@/types/runs";

/**
 * Whether a working run is thinking now: its only item still running (its
 * plan apart) is a thinking, so that its line does not read as idle while
 * the program thinks with nothing else to show. A transcript that has
 * ended thinks no more, whatever its run's row still says.
 */
export function thinkingNow(run: Run, transcript: Pick<Transcript, "items" | "ended">): boolean {
  if ((run.state !== "claimed" && run.state !== "running") || transcript.ended) return false;
  let thinking = false;
  for (const item of transcript.items) {
    if (item.state !== "running" || item.kind === "plan") continue;
    if (item.kind !== "thinking" || thinking) return false;
    thinking = true;
  }
  return thinking;
}

/**
 * Whether anything came of a run's agent; true too while a started run's
 * transcript is not read, since nothing is known then. A notice is Quadit's
 * own word (setting up the project), not the agent's.
 */
export const heardFrom = (run: Run, { items, caughtUp }: Pick<Transcript, "items" | "caughtUp">): boolean =>
  items.some((item) => item.kind !== "notice") || (run.state === "running" && !caughtUp);

/**
 * What a working run is at, in a line: the entry of its plan in progress,
 * else the call it is in, else the last line it said; "" before any.
 */
export function activityOf(items: Transcript["items"]): string {
  const doing = doingNow(planOf(items));
  if (doing) return doing;
  const top = items.filter((item) => item.parent == null);
  const call = top.findLast((item) => (item.kind === "tool" || item.kind === "subagent") && item.state === "running");
  if (call) return call.title || call.meta?.path || call.tool || "";
  const said = top.findLast((item) => item.kind === "text")?.body ?? "";
  return said.trim().split("\n").at(-1) ?? "";
}
