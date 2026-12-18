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
 * "removed" once it is gone (no row), "a run is working in it" while a run
 * of its task works there (`working`), "not told yet" before its computer
 * said.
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
 * computer's reason (`kept`), with the count it told when it told one;
 * before its computer said why (the sweep comes later), what the counts it
 * told say: files not committed, commits on no remote and not in its base.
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
 * Where a run works, for one in its task's worktree: "In its own worktree on
 * Studio · quadit/SVA-12-fix-login from main"; for a chat's in a worktree
 * folder's main checkout, that; "" in place.
 */
export function placeWords(run: Pick<Run, "place" | "machine_name">): string {
  const place = run.place;
  const computer = run.machine_name || t("agents.run.theComputer");
  if (place?.mode === "main") return t("worktree.placeMain", { computer });
  if (place?.mode !== "worktree") return "";
  return place.branch
    ? t("worktree.placeBranch", { computer, branch: place.branch, base: baseWords(place.base) })
    : t("worktree.place", { computer });
}

/** The live worktree of `trees` a run of task `taskId` (the owner of its thread) works in: its computer's, of its task, on its branch once told. */
export function treeOfRun(
  trees: readonly Worktree[],
  run: Pick<Run, "runner_id" | "place">,
  taskId: string | undefined,
): Worktree | undefined {
  const branch = run.place?.branch;
  if (!taskId) return undefined;
  return trees.find(
    (w) => !w.removed_at && w.runner_id === run.runner_id && w.task_id === taskId && (!branch || w.branch === branch),
  );
}

/** A program session's id as the server makes it (a lower-case UUID): nothing else goes into a line to run. */
const SESSION_ID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

/** Control characters, which a single-line field would hide and a shell would read. */
// oxlint-disable-next-line eslint/no-control-regex -- finding them is the point
const CONTROLS = /[\u0000-\u001f\u007f-\u009f]/;

/** Whether `path` is a POSIX path a line to run may name: absolute, or in the home folder (~/), with no control characters. */
export function posixPath(path: string): boolean {
  return (path.startsWith("/") || path.startsWith("~/")) && !CONTROLS.test(path);
}

/** A POSIX path for a shell, quoted: a leading ~/ left out of the quotes, so the shell still reads it as home. */
export function shellPath(path: string): string {
  const home = path.startsWith("~/") ? "~/" : "";
  return `${home}'${path.slice(home.length).replaceAll("'", `'\\''`)}'`;
}

/** What each program takes to go on with a session by its id, in its own folder; none for a program that takes none. */
const RESUMES: Record<string, (session: string) => string> = {
  claude: (session) => `claude --resume ${session}`,
  codex: (session) => `codex resume ${session}`,
};

/**
 * The line that goes on with a session in a terminal (a POSIX shell): into
 * the worktree, and the program resumed there by its session's id; only
 * the `cd` for a program with no resume by id, or a session id that is not
 * one the server makes. Null for a path no such line may name (a Windows
 * one, one with control characters): the path and the session are shown
 * apart then.
 */
export function resumeLine(path: string, program: string | undefined, session: string | undefined): string | null {
  if (!posixPath(path)) return null;
  const cd = `cd -- ${shellPath(path)}`;
  const resume = program ? RESUMES[program] : undefined;
  if (!resume || !session || !SESSION_ID.test(session)) return cd;
  return `${cd} && ${resume(session)}`;
}

/** A task's key as the server makes one (its project's key, a dash, its number): the only key a line to run names. */
export const TASK_KEY = /^[A-Z][A-Z0-9]{1,9}-[1-9][0-9]{0,9}$/;
