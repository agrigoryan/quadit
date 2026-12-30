// What a run of a task left behind on the task's branch, told under its
// work once it ended, with the files it changed: how much is there and not
// merged, or how the branch ended (merged, removed, abandoned, lost), from
// its row in the copy. Where a run works is told in its details
// (run-facts.tsx), not here.

import { useRowEvenIfGone, useRows } from "@/data/selectors";
import { useThreadTask } from "@/data/threads";
import { treeOfRun, treeWords } from "@/insights/agents/worktree-words";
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

/** What an ended run left on its branch, or what became of it since; nothing when it left nothing there. */
export function RunTree({ run }: { run: Run }) {
  const trees = useRows("worktrees");
  const tree = treeOfRun(trees, run, useThreadTask(run.thread_id)?.id);
  const working = useWorkingIn(tree);
  if (!tree || !run.place?.branch || isOpenRun(run) || working) return null;
  if (isLive(tree) && tree.ahead === 0 && tree.dirty === 0) return null;
  return <p className="text-xs text-ink-2">{treeWords(tree)}</p>;
}
