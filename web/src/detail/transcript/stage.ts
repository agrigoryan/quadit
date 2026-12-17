// Where a run that starts or works is, as its line and its note say it:
// one stage for both, so that they never disagree. The stage its computer
// last told stands until it tells another (one not told changes nothing);
// a run whose program took the prompt and has written is working, whatever
// was told before.

import type { Transcript } from "@/data/run-items";
import type { RunStage, TranscriptRun } from "@/types/transcript";

export function stageOf(run: TranscriptRun, transcript: Pick<Transcript, "stage" | "items">): RunStage | undefined {
  if (run.state !== "claimed" && run.state !== "running") return undefined;
  if (run.state === "running" && transcript.items.length > 0) return "working";
  if (run.state === "running" && transcript.stage !== "working") return undefined;
  return transcript.stage;
}
