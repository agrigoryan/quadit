// How much of an agent's work the person sees in a task's timeline (all,
// quiet, messages): the person's own, kept by the server (PATCH /auth/me,
// `transcript`) and taken from their account as the session loads. Before
// the server kept it this browser did (localStorage `quadit.transcript`):
// such a choice, when the account has none yet, is sent up once and then
// forgotten here; once the account has one it wins and the old one goes.

import { create } from "zustand";
import { api, errorMessage } from "@/data/api";
import { forget, readKept } from "@/lib/kept";
import { toast } from "@/lib/toast";
import type { TranscriptShows } from "@/types/transcript";

const KEY = "quadit.transcript";
const ME = "/api/v1/auth/me";

export const transcriptShows: readonly TranscriptShows[] = ["all", "quiet", "messages"];

const choiceOf = (value: unknown): TranscriptShows | undefined => transcriptShows.find((v) => v === value);

/** Until the account is read: what this browser kept before the server did, else everything. */
const useShows = create<{ value: TranscriptShows }>(() => ({ value: choiceOf(readKept<unknown>(KEY, "")) ?? "all" }));

/** The person's choice, kept current where it is changed. */
export const useTranscriptShows = () => useShows((s) => s.value);

/** Shows `value` on this page, saving nothing: what the account says, as it is read. */
export const showTranscript = (value: TranscriptShows) => useShows.setState({ value });

/**
 * Changes the choice here at once and saves it to the account, as a theme
 * picked by hand is: a refusal is said, and the account's choice comes back
 * with the next load.
 */
export async function setTranscriptShows(value: TranscriptShows) {
  showTranscript(value);
  try {
    await api.patch(ME, { transcript: value });
  } catch (err) {
    toast.error(errorMessage(err));
  }
}

/**
 * Takes the account's choice as the session loads (its user's `transcript`).
 * An account with none yet takes the one this browser kept, if any, and
 * sends it up; what this browser kept is forgotten once the account has one.
 */
export async function adoptAccountTranscript(value: string | undefined | null) {
  const account = choiceOf(value);
  const kept = choiceOf(readKept<unknown>(KEY, ""));
  if (account) {
    showTranscript(account);
    forget(KEY);
    return;
  }
  if (!kept) {
    showTranscript("all");
    forget(KEY);
    return;
  }
  showTranscript(kept);
  try {
    await api.patch(ME, { transcript: kept });
    forget(KEY);
  } catch {
    // Kept here, and sent up on the next load.
  }
}
