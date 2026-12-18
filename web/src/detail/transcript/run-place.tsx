// Where a run works, for one in its task's own worktree: the computer, the
// branch and its base; once it ended, what the worktree holds now, from its
// row in the copy ("removed" once it is gone, "a run is working in it"
// while another run of its task works there). At the side of a task's page
// (run-aside.tsx), to the owner of the computer alone, the line that goes
// on with the run's own session in a terminal there: only once the run
// ended, while its worktree is in the copy, and for the session of its
// generation and program (the path and the session come only with GET
// /runners, read once for the page). In place, nothing: the run's line
// names its computer. Shown in a run's block (run-block.tsx) and at the
// side (run-aside.tsx).

import { useMe, useRowEvenIfGone, useRows } from "@/data/selectors";
import { useThreadTask } from "@/data/threads";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { placeWords, resumeLine, treeOfRun, worktreeState } from "@/insights/agents/worktree-words";
import { useComputers } from "@/settings/computers/data";
import type { Worktree } from "@/types/runners";
import { isOpenRun, type Run } from "@/types/runs";
import { CopyField } from "@/ui/reveal-dialog";

/** Whether a run of the task of `tree` works in it now: claimed or running on its computer. */
export function useWorkingIn(tree: Pick<Worktree, "task_id" | "runner_id"> | undefined): boolean {
  const runs = useRows("runs");
  const thread = useRowEvenIfGone("tasks", tree?.task_id)?.thread_id;
  return (
    !!tree &&
    !!thread &&
    runs.some(
      (r) =>
        r.thread_id === thread && r.runner_id === tree.runner_id && (r.state === "claimed" || r.state === "running"),
    )
  );
}

export function RunPlace({ run, className, resume = false }: { run: Run; className?: string; resume?: boolean }) {
  const trees = useRows("worktrees");
  const tree = treeOfRun(trees, run, useThreadTask(run.thread_id)?.id);
  const working = useWorkingIn(tree);
  const resumable = useRunResume(resume ? run : undefined);
  const words = placeWords(run);
  if (!words) return null;
  const told = !!run.place?.branch;
  return (
    <div className={cx("flex flex-col gap-1 text-xs text-ink-2", className)}>
      <p>{words}</p>
      {told && !isOpenRun(run) && <p>{worktreeState(tree, working)}</p>}
      {resumable && <ResumeCopy label={t("worktree.resume")} {...resumable} />}
    </div>
  );
}

/** Where and how a run's own session goes on by hand: its worktree's path, its program and its session's id. */
export type Resumable = { path: string; program: string; session: string };

/**
 * How `run`'s own session goes on in a terminal, for the owner of its
 * computer alone; null otherwise. Only once it ended, while its worktree is
 * in the copy (not removed), and for the session of its generation and
 * program (not one begun since, by "New session" or another program).
 */
export function useRunResume(run: Run | undefined): Resumable | null {
  const me = useMe();
  const trees = useRows("worktrees");
  // A run goes to the computers of the person it is for: only they may own its computer, and only they read them for it.
  const asks = !!run && run.asked_by === me.user_id && !!run.place?.branch && !isOpenRun(run);
  const computers = useComputers(asks).data;
  const taskId = useThreadTask(run?.thread_id)?.id;
  if (!run || !asks) return null;
  const tree = treeOfRun(trees, run, taskId);
  const computer = computers?.find((c) => c.id === run.runner_id);
  if (!tree || !computer || computer.owner_id !== me.user_id) return null;
  const there = computer.folders?.flatMap((f) => f.worktrees ?? []).find((w) => w.id === tree.id);
  const session = there?.sessions?.find(
    (s) => s.agent_id === run.agent_id && s.generation === run.generation && s.program === run.program,
  );
  return there && session ? { path: there.path, program: session.program, session: session.session } : null;
}

/**
 * The line to copy that goes on with a session in a terminal; where no line
 * may be made for that path (a Windows one), the path and the session
 * apart, each to copy.
 */
export function ResumeCopy({
  label,
  path,
  program,
  session,
}: {
  label: string;
  path: string;
  program: string;
  session: string;
}) {
  const line = resumeLine(path, program, session);
  if (line !== null) return <CopyField label={label} value={line} className="max-w-xl" />;
  return (
    <div className="flex max-w-xl flex-col gap-1">
      <span>{label}</span>
      <CopyField label={t("worktree.folder")} value={path} />
      <CopyField label={t("worktree.session")} value={session} />
    </div>
  );
}
