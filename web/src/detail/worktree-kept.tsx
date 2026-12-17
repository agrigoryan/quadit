// Why a closed task's worktree is kept on a computer: said once, under the
// task's code links ("Its worktree on Studio is kept: 2 files not
// committed"), as its computer said why, or, before it did, as the counts
// its run's end told say. The worktree rows are in the copy; the computer's name comes
// with the computers every member may list, read once for the page, and
// only when there is something to say.

import { useMemo } from "react";
import { useRow, useRows } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { keptWords } from "@/insights/agents/worktree-words";
import { useComputers } from "@/settings/computers/data";
import { isClosedCategory, type Task } from "@/types/core";
import type { Worktree } from "@/types/runners";

/** The worktrees of `task` kept on their computers, once it is closed; none while it is open. */
export function useKeptTrees(task: Task): Worktree[] {
  const status = useRow("statuses", task.status_id);
  const trees = useRows("worktrees");
  const closed = !!task.deleted_at || isClosedCategory(status?.category);
  return useMemo(
    // Why, as its computer said; or, before its sweep said, as the counts its run's end told say.
    () => (closed ? trees.filter((w) => w.task_id === task.id && !w.removed_at && !!keptWords(w)) : []),
    [closed, trees, task.id],
  );
}

/** A line for each kept worktree of a closed task, naming its computer and why. */
export function WorktreesKept({ trees }: { trees: Worktree[] }) {
  const computers = useComputers().data;
  return (
    <ul className="flex flex-col gap-0.5 py-1 text-xs text-wait">
      {trees.map((w) => (
        <li key={w.id}>
          {t("worktree.keptOn", {
            computer: computers?.find((c) => c.id === w.runner_id)?.name || t("agents.run.theComputer"),
            why: keptWords(w),
          })}
        </li>
      ))}
    </ul>
  );
}
