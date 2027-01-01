// Where a task a chat handed off is, in a word or two, for its card in the
// conversation (chats/task-card.tsx) and its row at the side
// (chats/chat-tasks.tsx): at work or waiting while its agent is on it,
// in review while another agent checks its change, being fixed after one that
// found something, merged once its branch is in its base, done or canceled once closed, how
// its agent's last work ended when that was not well, else its status.

import type { ChatTask } from "@/chats/data";
import { t } from "@/lib/i18n";
import { shownState } from "@/insights/agents/run-state";
import { stateWord } from "@/insights/agents/run-words";
import type { Status } from "@/types/core";
import { isOpenRun, type WaitsFor } from "@/types/runs";

export interface Standing {
  word: string;
  /** Its agent is on it now. */
  working: boolean;
}

export function standingOf(
  { run, tree, review }: Pick<ChatTask, "run" | "tree" | "review">,
  status: Pick<Status, "category" | "name"> | undefined,
  waits: WaitsFor | undefined,
): Standing {
  const still = (word: string) => ({ word, working: false });
  if (run && isOpenRun(run)) {
    const shown = shownState(run, waits);
    if (shown === "working" && run.review_id) return { word: t("reviews.card.asked"), working: true };
    if (shown === "working" && review?.state === "needs_fix") return { word: t("reviews.card.fixing"), working: true };
    return { word: stateWord(shown), working: shown === "working" };
  }
  if (tree?.end_state === "merged") return still(t("chats.task.merged"));
  if (status?.category === "done") return still(t("chats.task.done"));
  if (status?.category === "canceled") return still(t("chats.task.canceled"));
  if (run && run.state !== "done") return still(stateWord(shownState(run, waits)));
  return still(status?.name ?? "");
}
