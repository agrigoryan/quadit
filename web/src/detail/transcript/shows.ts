// How much of an agent's work the person sees in a task's timeline (all,
// quiet, messages): the person's own, kept by the server (PATCH /auth/me,
// `transcript`) and taken from their account as the session loads.

import { create } from "zustand";
import { api, errorMessage } from "@/data/api";
import { toast } from "@/lib/toast";
import type { TranscriptShows } from "@/types/transcript";

const ME = "/api/v1/auth/me";

export const transcriptShows: readonly TranscriptShows[] = ["all", "quiet", "messages"];

const choiceOf = (value: unknown): TranscriptShows | undefined => transcriptShows.find((v) => v === value);

/** Everything, until the account is read. */
const useShows = create<{ value: TranscriptShows }>(() => ({ value: "all" }));

/** The person's choice, kept current where it is changed. */
export const useTranscriptShows = () => useShows((s) => s.value);

/** Shows `value` on this page, saving nothing: what the account says, as it is read. */
export const showTranscript = (value: TranscriptShows) => useShows.setState({ value });

/** Takes the account's choice as the session loads (its user's `transcript`); none is everything. */
export const takeAccountTranscript = (value: string | undefined | null) => showTranscript(choiceOf(value) ?? "all");

/** The saves sent, one after another: the last one made is the last one the server takes. */
let saving: Promise<void> = Promise.resolve();

/**
 * Changes the choice here at once and saves it to the account, as a theme
 * picked by hand is: a refusal is said, and the account's choice comes back
 * with the next load. Two changes made quickly are sent in the order made.
 */
export function setTranscriptShows(value: TranscriptShows): Promise<void> {
  showTranscript(value);
  saving = saving.then(async () => {
    try {
      await api.patch(ME, { transcript: value });
    } catch (err) {
      toast.error(errorMessage(err));
    }
  });
  return saving;
}
