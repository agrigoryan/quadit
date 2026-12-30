// Where a run works, for one in its task's own worktree: the branch and its
// base, told above its work (run-block.tsx) and at the side
// (run-aside.tsx). Once it ended, the worktree now, from its row in the copy
// (what it holds, or how it ended: merged, removed, abandoned, lost; "a run
// is working in it" while another run of its task works there): told under
// its work, with the files it changed, so that a run's end puts nothing
// above what is being read. In place, nothing.

import { useRowEvenIfGone, useRows } from "@/data/selectors";
import { useThreadTask } from "@/data/threads";
import { cx } from "@/lib/cx";
import { placeWords, treeOfRun, treeWords } from "@/insights/agents/worktree-words";
import { isLive, type Worktree } from "@/types/worktrees";
import { isOpenRun, type Run } from "@/types/runs";

/** Whether a run of the task of `tree` works in it now: claimed or running. */
export function useWorkingIn(tree: Pick<Worktree, "task_id" | "end_state"> | undefined): boolean {
  const runs = useRows("runs");
  const thread = useRowEvenIfGone("tasks", tree?.task_id ?? undefined)?.thread_id;
  return (
    !!tree &&
    isLive(tree) &&
    !!thread &&
    runs.some(
      (r) => r.thread_id === thread && r.place?.mode === "worktree" && (r.state === "claimed" || r.state === "running"),
    )
  );
}

export function RunPlace({ run, className }: { run: Run; className?: string }) {
  const words = placeWords(run);
  return words ? <p className={cx("text-xs text-ink-2", className)}>{words}</p> : null;
}

/** What became of an ended run's worktree. */
export function RunTree({ run }: { run: Run }) {
  const trees = useRows("worktrees");
  const tree = treeOfRun(trees, run, useThreadTask(run.thread_id)?.id);
  const working = useWorkingIn(tree);
  if (!run.place?.branch || isOpenRun(run) || !placeWords(run)) return null;
  return <p className="text-xs text-ink-2">{treeWords(tree, working)}</p>;
}
