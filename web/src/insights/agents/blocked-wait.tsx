// A run that waits for a task that blocks its own: the sentence, with the
// blocker's key a link, by the cause the server tells (open; closed with a
// run of it at work, its work not merged, or not known to be merged yet),
// and, for a closed blocker, what moves it: merging its branch, removing
// the relation (asked first; the run is then tried again), or, for the
// owner of the computer the wait names, removing that computer's worktree
// of it. Everything it reads is in the copy (the blocker, its worktrees,
// the relation, its branch link when the task was opened); only the way
// that names the computer's owner reads the computers once, shared by the
// page. Used in a run's block in the task's timeline (run-row.tsx Waits);
// the sentence alone under a run's line on the Agents page and under a
// comment box that would start it (detail/run-outlook.tsx).

import { Fragment, type ReactNode, useRef, useState } from "react";
import { Link } from "react-router";
import { useCan } from "@/data/access";
import { useMe, useRows, useRow, useTaskByKey } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { removeRelation } from "@/detail/relations";
import { baseWords, TASK_KEY } from "@/insights/agents/worktree-words";
import { useTaskLink } from "@/nav/task-link";
import { useSettingsBase } from "@/settings/base";
import { useComputers } from "@/settings/computers/data";
import { inDesktopApp, useThisComputerId } from "@/settings/computers/this-computer-data";
import type { Relation, Task } from "@/types/core";
import type { Worktree } from "@/types/runners";
import type { WaitsFor } from "@/types/runs";
import { Button } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm-dialog";
import { CopyField } from "@/ui/reveal-dialog";

/**
 * `template` (a dictionary entry, unfilled) with each {name} of `parts` put
 * in: text or a node; a name met again takes `again`'s, when it has one (a
 * key that is a link once, then plain).
 */
export function fill(
  template: string,
  parts: Record<string, ReactNode>,
  again: Record<string, ReactNode> = {},
): ReactNode[] {
  const met = new Set<string>();
  return template.split(/(\{\w+\})/).map((piece, i) => {
    const name = /^\{(\w+)\}$/.exec(piece)?.[1];
    let shown: ReactNode = piece;
    if (name !== undefined && name in parts) {
      shown = met.has(name) && name in again ? again[name] : parts[name];
      met.add(name);
    }
    // oxlint-disable-next-line react/no-array-index-key -- the pieces of one sentence, in order, never moved
    return <Fragment key={i}>{shown}</Fragment>;
  });
}

/** The blocker's key as a link to it: the server names it only to a reader of its project, the copy holding it or not yet (a closed task comes a moment later). */
function KeyLink({ task, taskKey }: { task: Task | undefined; taskKey: string }) {
  const link = useTaskLink({ key: taskKey });
  return (
    <Link {...link} title={task?.title} className="text-accent-text underline-offset-2 hover:underline">
      {taskKey}
    </Link>
  );
}

/** The blocker's worktree the wait names: a live one on the computer it names (by id), holding work not in its base or not told yet. */
function waitedTree(
  trees: readonly Worktree[],
  blocker: Task | undefined,
  computerId: string | undefined,
): Worktree | undefined {
  if (!blocker || !computerId) return undefined;
  return trees.find(
    (w) =>
      w.task_id === blocker.id &&
      w.runner_id === computerId &&
      !w.removed_at &&
      (!w.told_at || (w.ahead > 0 && !w.merged)),
  );
}

/** The causes of a closed blocker whose work is waited for, and of them those where its worktree is. */
const CLOSED = new Set(["working", "not_merged", "not_known"]);
const IN_TREE = new Set(["not_merged", "not_known"]);

/**
 * Why the run of task `taskId` waits on a task that blocks it, as `waits`
 * says; with `wayOut`, what moves it, for a closed blocker.
 */
export function BlockedWait({ taskId, waits, wayOut = true }: { taskId: string; waits: WaitsFor; wayOut?: boolean }) {
  const key = waits.task ?? "";
  const blocker = useTaskByKey(key || undefined);
  const trees = useRows("worktrees");
  const tree = waitedTree(trees, blocker, waits.computer_id);
  const back = useRef<HTMLSpanElement>(null);
  if (!key) return <span className="text-ink-2">{t("agents.waits.blocked.hidden")}</span>;
  const keyLink = <KeyLink task={blocker} taskKey={key} />;
  const cause = waits.cause && CLOSED.has(waits.cause) ? waits.cause : "open";
  const computer = waits.computer || t("agents.run.theComputer");
  const sentence = fill(
    t(`agents.waits.blocked.${cause}`),
    { key: keyLink, computer, base: baseWords(tree?.base) },
    { key },
  );
  return (
    <>
      {/* Where the cursor goes back to once the relation is removed, and the way out with it. */}
      <span ref={back} tabIndex={-1} className="text-ink-2 outline-none">
        {sentence}
      </span>
      {wayOut && cause !== "open" && blocker && (
        <WayOut
          taskId={taskId}
          blocker={blocker}
          tree={IN_TREE.has(cause) ? tree : undefined}
          inTree={IN_TREE.has(cause)}
          computer={{ id: waits.computer_id, name: computer }}
          back={() => back.current}
        />
      )}
    </>
  );
}

/** What moves a wait on a closed blocker's work: its branch merged, the relation removed, or its worktree removed by its computer's owner. */
function WayOut({
  taskId,
  blocker,
  tree,
  inTree,
  computer,
  back,
}: {
  taskId: string;
  blocker: Task;
  /** The worktree the wait names, when the copy has it. */
  tree: Worktree | undefined;
  /** Whether what is waited for is in a worktree (not a run at work). */
  inTree: boolean;
  computer: { id: string | undefined; name: string };
  back: () => HTMLElement | null;
}) {
  const can = useCan();
  const task = useRow("tasks", taskId);
  const relation = useRows("relations").find(
    (r) => r.type === "blocks" && r.task_id === blocker.id && r.related_task_id === taskId,
  );
  const link = useRows("links").find(
    (l) => l.task_id === blocker.id && l.kind === "branch" && !!tree && l.ref === tree.branch,
  );
  // The relation as it was when asked: a confirm never removes another one that took its place.
  const [asking, setAsking] = useState<Relation | null>(null);
  if (asking && asking.id !== relation?.id) setAsking(null);
  const base = baseWords(tree?.base);
  const branch = tree?.branch ? (
    link?.url && /^https?:\/\//i.test(link.url) ? (
      <a
        href={link.url}
        target="_blank"
        rel="noreferrer noopener"
        className="font-mono text-accent-text underline-offset-2 hover:underline"
      >
        {tree.branch}
      </a>
    ) : (
      <code className="font-mono">{tree.branch}</code>
    )
  ) : null;
  const removable = relation && task && can.editTask(task) && can.editTask(blocker) ? { relation, task } : null;
  return (
    <>
      {inTree && (
        <span>
          {branch ? fill(t("agents.waits.mergeBranch"), { branch, base }) : fill(t("agents.waits.mergeIt"), { base })}
        </span>
      )}
      {removable && (
        <span>
          <Button size="sm" className="mt-1 max-md:h-9" onClick={() => setAsking(removable.relation)}>
            {t("agents.waits.removeRelation")}
          </Button>
        </span>
      )}
      {tree && <RemoveTree computer={computer} blockerKey={blocker.key} />}
      {removable && (
        <ConfirmDialog
          open={!!asking}
          onOpenChange={(open) => !open && setAsking(null)}
          title={t("agents.waits.removeRelationTitle", { key: blocker.key })}
          body={t("agents.waits.removeRelationBody", { key: blocker.key, task: removable.task.key })}
          confirm={t("agents.waits.removeRelation")}
          finalFocus={back}
          onConfirm={() => {
            if (asking) removeRelation(asking, blocker);
          }}
        />
      )}
    </>
  );
}

/**
 * For the owner of the computer the wait names alone: how to remove its
 * worktree of the blocker. In the app on that very computer, the way to
 * Settings, Computers, where it is removed; else the command to run on it.
 */
function RemoveTree({
  computer,
  blockerKey,
}: {
  computer: { id: string | undefined; name: string };
  blockerKey: string;
}) {
  const me = useMe();
  const settings = useSettingsBase();
  const here = useThisComputerId();
  const named = useComputers().data?.find((c) => c.id === computer.id);
  if (!named || named.owner_id !== me.user_id) return null;
  if (inDesktopApp() && here === named.id)
    return (
      <Link to={`${settings}/computers`} className="w-fit text-accent-text underline-offset-2 hover:underline">
        {t("agents.waits.removeWorktreeHere")}
      </Link>
    );
  // Only a key of the server's own form goes into a line to run.
  if (!TASK_KEY.test(blockerKey)) return null;
  return (
    <CopyField
      label={t("agents.waits.removeWorktree", { computer: named.name || computer.name })}
      value={`quadit runner worktree remove ${blockerKey}`}
      className="mt-1 max-w-md"
    />
  );
}
