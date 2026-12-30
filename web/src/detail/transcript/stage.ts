// Where a run that starts or works is, as its line and its note say it:
// one stage for both, so that they never disagree. The stage last told
// stands until another is told (one not told changes nothing);
// a run whose program took the prompt and has written is working, whatever
// was told before.

import type { Transcript } from "@/data/run-items";
import { doingNow, planOf } from "@/detail/transcript/plan";
import type { Run } from "@/types/runs";
import type { RunStage } from "@/types/transcript";

export function stageOf(run: Run, transcript: Pick<Transcript, "stage" | "items">): RunStage | undefined {
  if (run.state !== "claimed" && run.state !== "running") return undefined;
  if (run.state === "running" && transcript.items.length > 0) return "working";
  if (run.state === "running" && transcript.stage !== "working") return undefined;
  return transcript.stage;
}

/**
 * A run's stage as a chat says it: only starting, until it works. Whether
 * its folder is prepared or its session resumed is nothing to a person
 * waiting for a reply; a task's timeline says which.
 */
export const plainStage = (stage: RunStage | undefined): RunStage | undefined =>
  stage === "preparing" || stage === "resuming" ? "starting" : stage;

/**
 * Whether a working run is thinking now: its only item still running (its
 * plan apart) is a thinking, so that its line does not read as idle while
 * the program thinks with nothing else to show. A transcript that has
 * ended thinks no more, whatever its run's row still says.
 */
export function thinkingNow(run: Run, transcript: Pick<Transcript, "items" | "ended">): boolean {
  if (run.state !== "running" || transcript.ended) return false;
  let thinking = false;
  for (const item of transcript.items) {
    if (item.state !== "running" || item.kind === "plan") continue;
    if (item.kind !== "thinking" || thinking) return false;
    thinking = true;
  }
  return thinking;
}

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
