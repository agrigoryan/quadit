// A computer's folder as its owner and admins see it, on Settings →
// Computers and in "Agents on this computer": how agents work in it, the
// branch its new worktrees are made from, and under a worktree folder its
// worktrees, each with its task (a link), its branch and the base it was
// made from (which may differ from the folder's: the folder's may have
// changed since, or be empty, origin's default branch), what it holds in
// the words a run's block uses (insights/agents/worktree-words.ts), its
// size, why it is kept, and when its computer last told, when that is long
// ago. "Agents on this computer" adds Remove to each.

import { Link } from "react-router";
import { useNow } from "@/data/live";
import { fileSize } from "@/data/files";
import { t } from "@/lib/i18n";
import { ago, dayAndMonth } from "@/lib/time";
import { baseWords, keptReason, worktreeState } from "@/insights/agents/worktree-words";
import { useTaskLink } from "@/nav/task-link";
import type { ComputerFolder, ComputerWorktree } from "@/types/runners";
import { Button } from "@/ui/button";

/** Past this, when its computer last told of a worktree is said: its look runs every 10 minutes while it serves. */
const TOLD_LONG_AGO_MS = 30 * 60_000;
const WEEK_MS = 7 * 24 * 3_600_000;

/** How agents work in a folder, and for a worktree folder the branch its worktrees are made from. */
export function folderModeWords(folder: Pick<ComputerFolder, "mode" | "base">): string {
  const mode = t(`computers.mode.${folder.mode}`);
  if (folder.mode !== "worktree") return mode;
  return `${mode}, ${folder.base ? t("computers.fromBase", { base: folder.base }) : t("computers.fromDefault")}`;
}

/** When a worktree's computer last told what it holds, when that is long ago; "" otherwise. */
function toldWords(toldAt: number | undefined, now: number): string {
  if (!toldAt || now - toldAt < TOLD_LONG_AGO_MS) return "";
  return now - toldAt < WEEK_MS
    ? t("computers.toldAgo", { time: ago(toldAt, now) })
    : t("computers.toldOn", { date: dayAndMonth(toldAt) });
}

function TaskKey({ taskKey }: { taskKey: string }) {
  const link = useTaskLink({ key: taskKey });
  return (
    <Link {...link} className="shrink-0 font-medium text-ink underline-offset-2 hover:underline">
      {taskKey}
    </Link>
  );
}

function WorktreeRow({
  tree,
  now,
  onRemove,
}: {
  tree: ComputerWorktree;
  now: number;
  onRemove?: (tree: ComputerWorktree) => void;
}) {
  const facts = [
    worktreeState(tree),
    tree.bytes !== undefined ? fileSize(tree.bytes) : "",
    tree.kept ? t("computers.kept", { why: keptReason(tree) }) : "",
    toldWords(tree.told_at, now),
  ].filter(Boolean);
  return (
    <li className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5">
      <TaskKey taskKey={tree.task_key} />
      <span className="min-w-0 truncate font-mono text-ink-2" title={tree.branch}>
        {t("computers.treeFrom", { branch: tree.branch, base: baseWords(tree.base) })}
      </span>
      <span className="text-ink-3">{facts.join(" · ")}</span>
      {onRemove && (
        <Button
          variant="ghost"
          size="sm"
          aria-label={t("thisComputer.removeWorktreeFor", { key: tree.task_key })}
          onClick={() => onRemove(tree)}
        >
          {t("thisComputer.removeWorktree")}
        </Button>
      )}
    </li>
  );
}

/** A folder's worktrees, each with Remove when `onRemove` is given; nothing for a folder with none. */
export function FolderWorktrees({
  folder,
  onRemove,
}: {
  folder: ComputerFolder;
  onRemove?: (tree: ComputerWorktree) => void;
}) {
  const now = useNow();
  const trees = folder.worktrees ?? [];
  if (trees.length === 0) return null;
  return (
    <ul aria-label={t("computers.worktreesOf", { project: folder.project_key })} className="flex flex-col gap-0.5 pl-4">
      {trees.map((tree) => (
        <WorktreeRow key={tree.id} tree={tree} now={now} onRemove={onRemove} />
      ))}
    </ul>
  );
}
