// A task's worktree on a computer in words, the one place they are made:
// what it holds as the computer last told ("3 commits · 2 files not
// committed · not pushed"), why it is kept, where a run works, and the line
// that goes on with a run's session in a terminal. Read by a run's block and
// the side panel (detail/transcript/run-place.tsx), a waiting run's way out
// (blocked-wait.tsx), the task's links (detail/worktree-kept.tsx) and the
// computers' folders (settings/computers/worktrees.tsx).

import { t } from "@/lib/i18n";
import type { Worktree } from "@/types/runners";
import type { Run } from "@/types/runs";

/** A worktree's base by its name, "its base branch" when none was told. */
export const baseWords = (base: string | undefined) => base || t("worktree.itsBase");

/**
 * What a worktree holds, as its computer last told: its commits not in its
 * base, its files not committed, and whether it is pushed or merged;
 * "removed" once it is gone (no row), "not told yet" before its computer
 * said (a run at work since its start).
 */
export function worktreeState(tree: Worktree | undefined): string {
  if (!tree || tree.removed_at) return t("worktree.removed");
  if (!tree.told_at) return t("worktree.notTold");
  const parts: string[] = [];
  if (tree.ahead > 0 && !tree.merged) parts.push(t("worktree.commits", { n: tree.ahead }));
  if (tree.dirty > 0) parts.push(t("worktree.notCommitted", { n: tree.dirty }));
  if (tree.merged) parts.push(t("worktree.merged", { base: baseWords(tree.base) }));
  else if (tree.ahead > 0) parts.push(t(tree.pushed ? "worktree.pushed" : "worktree.notPushed"));
  return parts.length > 0 ? parts.join(" · ") : t("worktree.nothingNew");
}

/** Why a closed task's worktree is kept, in words; "" when it is not. */
export function keptWords(tree: Worktree): string {
  switch (tree.kept) {
    case "not_committed":
      return t("worktree.notCommitted", { n: Math.max(tree.dirty, 1) });
    case "not_pushed":
      return t("worktree.commitsNotPushed", { n: Math.max(tree.ahead, 1) });
    case "in_use":
    case "stuck":
      return t(`worktree.kept.${tree.kept}`);
    default:
      return "";
  }
}

/** Why a worktree is kept, in a word or two ("files not committed", "in use"); "" when it is not. */
export const keptReason = (tree: Pick<Worktree, "kept">): string => (tree.kept ? t(`worktree.kept.${tree.kept}`) : "");

/** Where a run works, for one in its task's worktree: "In its own worktree on Studio · quadit/SVA-12-fix-login from main"; "" in place. */
export function placeWords(run: Pick<Run, "place" | "machine_name">): string {
  const place = run.place;
  if (place?.mode !== "worktree") return "";
  const computer = run.machine_name || t("agents.run.theComputer");
  return place.branch
    ? t("worktree.placeBranch", { computer, branch: place.branch, base: baseWords(place.base) })
    : t("worktree.place", { computer });
}

/** The live worktree of `trees` a run works in: its computer's, of its task, on its branch once told. */
export function treeOfRun(
  trees: readonly Worktree[],
  run: Pick<Run, "runner_id" | "task_id" | "place">,
): Worktree | undefined {
  const branch = run.place?.branch;
  return trees.find(
    (w) =>
      !w.removed_at && w.runner_id === run.runner_id && w.task_id === run.task_id && (!branch || w.branch === branch),
  );
}

/** A path for a shell: as it is when nothing in it needs quoting; else quoted, a leading ~/ left out of the quotes so the shell still reads it as home. */
export function shellPath(path: string): string {
  if (/^[\w./~+-]+$/.test(path) && !path.startsWith("-")) return path;
  const home = path.startsWith("~/") ? "~/" : "";
  return `${home}'${path.slice(home.length).replaceAll("'", `'\\''`)}'`;
}

/** What each program takes to go on with a session by its id, in its own folder; none for a program that takes none. */
const RESUMES: Record<string, (session: string) => string> = {
  claude: (session) => `claude --resume ${session}`,
  codex: (session) => `codex resume ${session}`,
};

/**
 * The line that goes on with a run's session in a terminal: into the
 * worktree, and the program resumed there by its session's id; only the
 * `cd` for a program with no resume by id, or a session id that is not
 * plainly one.
 */
export function resumeLine(path: string, program: string | undefined, session: string | undefined): string {
  const cd = `cd ${shellPath(path)}`;
  const resume = program ? RESUMES[program] : undefined;
  if (!resume || !session || !/^[\w-]+$/.test(session)) return cd;
  return `${cd} && ${resume(session)}`;
}
