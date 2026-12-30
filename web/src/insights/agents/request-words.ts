// A request to the machine that runs the agents in words (types/host-requests.ts):
// why one was refused, with what is in use as counts, never ids; and the
// refusals at asking that name no request (no machine runs agents yet,
// another server runs them). Read by the install admin's Agents page and a
// project's Source.

import { ApiError } from "@/data/api";
import { isKey, joinPhrases, t } from "@/lib/i18n";
import type { HostRequest, InUse } from "@/types/host-requests";

/** What is in use, in words: "2 agents and 1 merge or removal"; "" when nothing is counted. */
export function inUseWords(counts: Partial<InUse> | null | undefined): string {
  if (!counts) return "";
  const parts = (["runs", "operations", "quarantined", "elsewhere"] as const)
    .filter((k) => (counts[k] ?? 0) > 0)
    .map((k) => t(`request.inUse.${k}`, { n: counts[k] ?? 0 }));
  return joinPhrases(parts);
}

/** Why `request` was refused, in words; "" for one not refused. */
export function refusalWords(request: Pick<HostRequest, "state" | "reason" | "answer">): string {
  if (request.state !== "refused") return "";
  const reason = request.reason ?? "";
  if (reason === "in_use") {
    const what = inUseWords(request.answer);
    return what ? t("request.reason.in_use", { what }) : t("request.reason.unknown");
  }
  const key = `request.reason.${reason}`;
  return reason && isKey(key) ? t(key) : t("request.reason.unknown");
}

/** The words for a refusal at asking, by its code; null when the code is not one of these. */
export function askRefusalWords(err: unknown): string | null {
  if (!(err instanceof ApiError)) return null;
  if (err.code === "agents_unbound") return t("request.agents_unbound");
  if (err.code === "agents_elsewhere") return t("request.agents_elsewhere");
  return null;
}

/** The counts an `in_use` refusal carries (`error.counts`); null for any other refusal. */
export function inUseOf(err: unknown): Partial<InUse> | null {
  if (!(err instanceof ApiError) || err.code !== "in_use") return null;
  return err.counts ?? {};
}
