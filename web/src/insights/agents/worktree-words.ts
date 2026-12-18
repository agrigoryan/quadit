// A task's worktree in words, the one place they are made: what it holds as
// last told ("3 commits · 2 files not committed · not pushed"), why it is
// kept, and where a run works. Read by a run's block and the side panel
// (detail/transcript/run-place.tsx), a waiting run's way out
// (blocked-wait.tsx) and the task's links (detail/worktree-kept.tsx).

import { t } from "@/lib/i18n";
import type { Worktree } from "@/types/worktrees";
import type { Run } from "@/types/runs";

/** A worktree's base by its name, "its base branch" when none was told. */
export const baseWords = (base: string | undefined) => base || t("worktree.itsBase");

/**
 * What a worktree holds, as last told: its commits not in its base, its
 * files not committed, and whether it is pushed or merged; "removed" once
 * it is gone (no row), "a run is working in it" while a run of its task
 * works there (`working`), "not told yet" before it was.
 */
export function worktreeState(tree: Worktree | undefined, working = false): string {
  if (!tree || tree.removed_at) return t("worktree.removed");
  if (working) return t("worktree.working");
  if (!tree.told_at) return t("worktree.notTold");
  const parts: string[] = [];
  if (tree.ahead > 0 && !tree.merged) parts.push(t("worktree.commits", { n: tree.ahead }));
  if (tree.dirty > 0) parts.push(t("worktree.notCommitted", { n: tree.dirty }));
  if (tree.merged) parts.push(t("worktree.merged", { base: baseWords(tree.base) }));
  else if (tree.ahead > 0) parts.push(t(tree.pushed ? "worktree.pushed" : "worktree.notPushed"));
  return parts.length > 0 ? parts.join(" · ") : t("worktree.nothingNew");
}

/**
 * Why a closed task's worktree is kept, in words; "" when it is not. Its
 * reason (`kept`), with the count told when there is one; before a reason
 * was told, what the counts say: files not committed, commits on no remote
 * and not in its base.
 */
export function keptWords(tree: Worktree): string {
  switch (tree.kept) {
    case "not_committed":
      return tree.dirty > 0 ? t("worktree.notCommitted", { n: tree.dirty }) : t("worktree.kept.not_committed");
    case "not_pushed":
      return tree.ahead > 0 && !tree.merged
        ? t("worktree.commitsNotPushed", { n: tree.ahead })
        : t("worktree.kept.not_pushed");
    case "in_use":
    case "stuck":
      return t(`worktree.kept.${tree.kept}`);
    default:
      if (!tree.told_at || tree.removed_at) return "";
      if (tree.dirty > 0) return t("worktree.notCommitted", { n: tree.dirty });
      if (tree.ahead > 0 && !tree.merged && !tree.pushed) return t("worktree.commitsNotPushed", { n: tree.ahead });
      return "";
  }
}

/**
 * Where a run works, for one in its task's worktree: "In its own worktree ·
 * quadit/SVA-12-fix-login from main"; for a chat's in a worktree source's
 * main checkout, that; "" in place.
 */
export function placeWords(run: Pick<Run, "place">): string {
  const place = run.place;
  if (place?.mode === "main") return t("worktree.placeMain");
  if (place?.mode !== "worktree") return "";
  return place.branch
    ? t("worktree.placeBranch", { branch: place.branch, base: baseWords(place.base) })
    : t("worktree.place");
}

/** The live worktree of `trees` a run of task `taskId` (the owner of its thread) works in: of its task, on its branch once told. */
export function treeOfRun(
  trees: readonly Worktree[],
  run: Pick<Run, "place">,
  taskId: string | undefined,
): Worktree | undefined {
  const branch = run.place?.branch;
  if (!taskId) return undefined;
  return trees.find((w) => !w.removed_at && w.task_id === taskId && (!branch || w.branch === branch));
}
