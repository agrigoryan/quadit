// Where a run that starts or works is, as its line and its note say it:
// one stage for both, so that they never disagree. The stage its computer
// last told stands until it tells another (one not told changes nothing);
// a run whose program took the prompt and has written is working, whatever
// was told before.

import type { Transcript } from "@/data/run-items";
import type { Run } from "@/types/runs";
import type { RunStage } from "@/types/transcript";

export function stageOf(run: Run, transcript: Pick<Transcript, "stage" | "items">): RunStage | undefined {
  if (run.state !== "claimed" && run.state !== "running") return undefined;
  if (run.state === "running" && transcript.items.length > 0) return "working";
  if (run.state === "running" && transcript.stage !== "working") return undefined;
  return transcript.stage;
}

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
