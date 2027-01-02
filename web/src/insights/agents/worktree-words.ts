// A task's worktree and its operations in words, the one place they are made
// (runners design v3.2, 2.5–2.6, 3.6–3.7): how a tree ended and what is on
// disk ("merged into main", "being made", "not known what is on disk"),
// what a live one holds as last seen ("3 commits · 2 files changed"), and
// how a merge or a removal stands or ended, each outcome
// and each refusal by its name. Read by a run's block and the side panel
// (detail/transcript/run-place.tsx), a waiting run's way out
// (blocked-wait.tsx), a task's worktrees (detail/task-trees.tsx) and a
// chat's tasks (chats/chat-tasks.tsx).

import { isKey, type Key, t } from "@/lib/i18n";
import type { Operation, OperationKind, Worktree } from "@/types/worktrees";
import type { Run } from "@/types/runs";

/** A worktree's base by its name, "its base branch" when none was told. */
export const baseWords = (base: string | undefined) => base || t("worktree.itsBase");

/** What a made tree holds as last seen: commits not in its base, files changed (new ones among them); "nothing new"; "not seen yet". */
export function holdsWords(tree: Worktree): string {
  if (!tree.seen_at) return t("worktree.notSeen");
  const parts: string[] = [];
  if (tree.ahead > 0) parts.push(t("worktree.commits", { n: tree.ahead }));
  if (tree.dirty > 0) parts.push(t("worktree.changed", { n: tree.dirty }));
  return parts.length > 0 ? parts.join(" · ") : t("worktree.nothingNew");
}

/**
 * A tree in words: how it ended, or, while live, what is on disk; "being
 * worked on" while a run of its task works there (`working`). One of an
 * earlier machine says so first.
 */
export function treeWords(tree: Worktree, working = false): string {
  const words = ((): string => {
    switch (tree.end_state) {
      case "merged":
        return t("worktree.merged", { base: baseWords(tree.base) });
      case "removed":
        return t("worktree.removed");
      case "abandoned":
        return tree.disk === "none" || tree.disk === "gone" ? t("worktree.abandoned") : t("worktree.abandonedOnDisk");
      case "lost":
        return tree.ended_by ? t("worktree.lostAccepted") : t("worktree.lost");
      default:
        if (working) return t("worktree.working");
        if (tree.disk === "made") return holdsWords(tree);
        return t(`worktree.disk.${tree.disk}`);
    }
  })();
  return tree.foreign ? t("worktree.foreign", { words }) : words;
}

/** A task's latest tree: the highest generation. */
export function latestTree(trees: readonly Worktree[], taskId: string | undefined): Worktree | undefined {
  if (!taskId) return undefined;
  let out: Worktree | undefined;
  for (const w of trees) if (w.task_id === taskId && (!out || w.generation > out.generation)) out = w;
  return out;
}

/** The tree of `trees` a run of task `taskId` (the owner of its thread) works in: of its task, on its branch once told, else its latest. */
export function treeOfRun(
  trees: readonly Worktree[],
  run: Pick<Run, "place">,
  taskId: string | undefined,
): Worktree | undefined {
  const branch = run.place?.branch;
  if (!taskId) return undefined;
  if (branch) return trees.find((w) => w.task_id === taskId && w.branch === branch);
  return latestTree(trees, taskId);
}

/** Whether an operation is still open: waiting, running, or interrupted until a person looks. */
export const isOpenOperation = (op: Pick<Operation, "state">) =>
  op.state === "queued" || op.state === "running" || op.state === "unresolved";

/** An outcome's or a reason's words by its name, under `prefix`; the generic words of its state when it has none. */
function named(prefix: string, name: string, fallback: Key, words?: Record<string, string>): string {
  const key = `${prefix}.${name}`;
  return name && isKey(key) ? t(key, words) : t(fallback, words);
}

/**
 * A merge that ended done, in words: how, with how many commits it brought (and that origin had them, when its push
 * carried none), and why one that merged did not push, by the server's code.
 */
function mergedWords(op: Operation, where: { base: string }): string {
  const key = `operation.done.${op.outcome}`;
  const how = t(isKey(key) ? key : "operation.done.merged", where);
  const r = op.result ?? {};
  const counts = [
    r.commits ? t("operation.commits", { n: r.commits }) : "",
    op.outcome === "merged_pushed" && r.commits && r.pushed_commits === 0 ? t("operation.originHadThem") : "",
  ].filter(Boolean);
  const said = counts.length > 0 ? `${how} (${counts.join(", ")})` : how;
  // Whether a push whose end is not known reached origin is said by the outcome's own words.
  if (op.outcome !== "merged_not_pushed" || !r.why) return said;
  const why =
    r.why === "base_ahead" && r.base_ahead
      ? t("operation.notPushed.base_aheadCount", { ...where, n: r.base_ahead })
      : named("operation.notPushed", r.why, "operation.notPushed.other", where);
  return `${said}: ${why}`;
}

/** How each kind of operation that ended done says so. */
const DONE_WORDS: Record<OperationKind, (op: Operation, where: { base: string }) => string> = {
  merge: mergedWords,
  remove: () => t("operation.done.removed"),
  measure: () => t("operation.done.measured"),
};

/**
 * How an operation stands or ended, in words: a merge into `base`, a
 * removal or a measurement. Every outcome and every refusal by its name; an interrupted one
 * says what a person does about it.
 */
export function operationWords(op: Operation, base?: string): string {
  const { kind } = op;
  const where = { base: baseWords(base ?? op.result?.base) };
  switch (op.state) {
    case "queued":
      return t(`operation.${kind}.queued`);
    case "running":
      return t(`operation.${kind}.running`);
    case "done":
      return DONE_WORDS[kind](op, where);
    case "failed": {
      // What was found says more than how it ended: which, where there are words for it, and the files it is about.
      const found = op.result?.why ?? "";
      const why = named("operation.why", isKey(`operation.why.${found}`) ? found : op.outcome, "operation.why.unknown");
      const paths = (op.result?.paths ?? []).join(", ");
      return `${t(`operation.${kind}.failed`)}: ${why}${paths && ` (${paths})`}`;
    }
    case "unresolved":
      // Stranded: an earlier machine's, which Quadit no longer hears from.
      return op.foreign || op.result?.why === "agents_moved"
        ? t(`operation.${kind}.elsewhere`)
        : t(`operation.${kind}.unresolved`);
    case "canceled":
      // One queued under an earlier machine that ran the agents reads canceled, agents_moved.
      return `${t(`operation.${kind}.canceled`)}: ${named("operation.canceled", op.result?.why === "agents_moved" ? "agents_moved" : op.outcome, "operation.canceled.by_person")}`;
    case "closed":
      return t(`operation.${kind}.closed`);
  }
}
