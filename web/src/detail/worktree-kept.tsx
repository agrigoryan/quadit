// Why a closed task's worktree is kept: said once, under the task's code
// links ("Its worktree is kept: 2 files not committed"), as its reason
// says, or, before one was told, as the counts its run's end told say. The
// worktree rows are in the copy.

import { useMemo } from "react";
import { useRow, useRows } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { keptWords } from "@/insights/agents/worktree-words";
import { isClosedCategory, type Task } from "@/types/core";
import type { Worktree } from "@/types/worktrees";

/** The worktrees of `task` kept, once it is closed; none while it is open. */
export function useKeptTrees(task: Task): Worktree[] {
  const status = useRow("statuses", task.status_id);
  const trees = useRows("worktrees");
  const closed = !!task.deleted_at || isClosedCategory(status?.category);
  return useMemo(
    // Why, as its reason says; or, before one was told, as the counts its run's end told say.
    () => (closed ? trees.filter((w) => w.task_id === task.id && !w.removed_at && !!keptWords(w)) : []),
    [closed, trees, task.id],
  );
}

/** A line for each kept worktree of a closed task, and why. */
export function WorktreesKept({ trees }: { trees: Worktree[] }) {
  return (
    <ul className="flex flex-col gap-0.5 py-1 text-xs text-wait">
      {trees.map((w) => (
        <li key={w.id}>{t("worktree.keptOn", { why: keptWords(w) })}</li>
      ))}
    </ul>
  );
}
