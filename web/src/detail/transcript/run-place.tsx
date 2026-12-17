// Where a run works, for one in its task's own worktree: the computer, the
// branch and its base; once it ended, what the worktree holds now, from its
// row in the copy ("removed" once it is gone); and, to the owner of the
// computer alone, the line that goes on with its session in a terminal
// there (the path and the session come only with GET /runners, read once
// for the page). In place, nothing: the run's line names its computer.
// Shown in a run's block (run-block.tsx) and at the side of a task's page
// (run-aside.tsx).

import { useMe, useRows } from "@/data/selectors";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { placeWords, resumeLine, treeOfRun, worktreeState } from "@/insights/agents/worktree-words";
import { useComputers } from "@/settings/computers/data";
import { isOpenRun, type Run } from "@/types/runs";
import { CopyField } from "@/ui/reveal-dialog";

export function RunPlace({ run, className }: { run: Run; className?: string }) {
  const me = useMe();
  const trees = useRows("worktrees");
  const words = placeWords(run);
  if (!words) return null;
  const told = !!run.place?.branch;
  return (
    <div className={cx("flex flex-col gap-1 text-xs text-ink-2", className)}>
      <p>{words}</p>
      {told && !isOpenRun(run) && <p>{worktreeState(treeOfRun(trees, run))}</p>}
      {/* A run goes to the computers of the person it is for: only they may own its computer. */}
      {told && run.asked_by === me.user_id && <ResumeLine run={run} />}
    </div>
  );
}

/** The line to go on with the run's session in its worktree, for the computer's owner, while the worktree is there. */
function ResumeLine({ run }: { run: Run }) {
  const me = useMe();
  const computer = useComputers().data?.find((c) => c.id === run.runner_id);
  if (!computer || computer.owner_id !== me.user_id) return null;
  const tree = computer.folders
    ?.flatMap((f) => f.worktrees ?? [])
    .find((w) => w.task_id === run.task_id && w.branch === run.place?.branch);
  if (!tree) return null;
  const session = tree.sessions?.find((s) => s.agent_id === run.agent_id);
  return (
    <CopyField
      label={t("worktree.resume")}
      value={resumeLine(tree.path, session?.program ?? run.program, session?.session)}
      className="max-w-xl"
    />
  );
}
