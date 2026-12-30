// What an ended run did, in one line ("Ran 6 commands and edited 3 files"):
// what a chat's turn and a task's run block say while its work is folded,
// so that the line a reader opens tells what is under it.

import { useMemo } from "react";
import type { Transcript } from "@/data/run-items";
import { workWords } from "@/detail/transcript/stretches";
import type { TranscriptShows } from "@/types/transcript";

/** Empty while the run works (its rows say it as they come), until the whole transcript is read, and for a run that only wrote. */
export function useWhatItDid(ended: boolean, transcript: Transcript, shows: TranscriptShows): string {
  const { items, state, ended: whole } = transcript;
  return useMemo(
    () => (ended && state === "ready" && whole ? workWords(items, shows) : ""),
    [ended, state, whole, items, shows],
  );
}
