// How much of an agent's work the person sees in a task's timeline (all,
// quiet, messages). Kept in this browser for now; the server keeps it for
// the person from batch 2.4 (PATCH /auth/me, `transcript`), and only this
// file changes then.

import { create } from "zustand";
import { keep, readKept } from "@/lib/kept";
import type { TranscriptShows } from "@/types/transcript";

const KEY = "quadit.transcript";

export const transcriptShows: readonly TranscriptShows[] = ["all", "quiet", "messages"];

const read = (): TranscriptShows => {
  const kept = readKept<unknown>(KEY, "all");
  return transcriptShows.find((value) => value === kept) ?? "all";
};

const useShows = create<{ value: TranscriptShows }>(() => ({ value: read() }));

/** The person's choice, kept current where it is changed. */
export const useTranscriptShows = () => useShows((s) => s.value);

export function setTranscriptShows(value: TranscriptShows) {
  keep(KEY, value);
  useShows.setState({ value });
}
