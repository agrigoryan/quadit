// Where a run works, for one in its task's own worktree: the branch and its
// base; once it ended, the worktree now, from its row in the copy (what it
// holds, or how it ended: merged, removed, abandoned, lost; "a run is
// working in it" while another run of its task works there). In place,
// nothing. Shown in a run's block
// (run-block.tsx) and at the side (run-aside.tsx).

import { useRowEvenIfGone, useRows } from "@/data/selectors";
import { useThreadTask } from "@/data/threads";
import { cx } from "@/lib/cx";
import { placeWords, treeOfRun, treeWords } from "@/insights/agents/worktree-words";
import type { Worktree } from "@/types/worktrees";
import { isOpenRun, type Run } from "@/types/runs";

/** Whether a run of the task of `tree` works in it now: claimed or running. */
export function useWorkingIn(tree: Pick<Worktree, "task_id" | "end_state"> | undefined): boolean {
  const runs = useRows("runs");
  const thread = useRowEvenIfGone("tasks", tree?.task_id ?? undefined)?.thread_id;
  return (
    !!tree &&
    tree.end_state === "" &&
    !!thread &&
    runs.some(
      (r) => r.thread_id === thread && r.place?.mode === "worktree" && (r.state === "claimed" || r.state === "running"),
    )
  );
}

export function RunPlace({ run, className }: { run: Run; className?: string }) {
  const trees = useRows("worktrees");
  const tree = treeOfRun(trees, run, useThreadTask(run.thread_id)?.id);
  const working = useWorkingIn(tree);
  const words = placeWords(run);
  if (!words) return null;
  const told = !!run.place?.branch;
  return (
    <div className={cx("flex flex-col gap-1 text-xs text-ink-2", className)}>
      <p>{words}</p>
      {told && !isOpenRun(run) && <p>{treeWords(tree, working)}</p>}
    </div>
  );
}
