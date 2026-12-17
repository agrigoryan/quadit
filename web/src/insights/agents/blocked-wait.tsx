// A run that waits for a task that blocks its own: the sentence, with the
// blocker's key a link, and, for a blocker closed with its work not yet in
// its base, what moves it: merging its branch, removing the relation (asked
// first), or, for the owner of the computer that holds its worktree,
// removing that worktree. Everything it reads is in the copy (the blocker,
// its worktrees, the relation, its branch link when the task was opened);
// only the way that names the computer's owner reads the computers once,
// shared by the page. Used under a run's line on the Agents page and in its
// block in the task's timeline (run-row.tsx Waits), and, words only, under
// a comment box that would start it (detail/run-outlook.tsx).

import { Fragment, type ReactNode, useState } from "react";
import { Link } from "react-router";
import { useCan } from "@/data/access";
import { useMe, useRows, useRow, useTaskByKey } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { removeRelation } from "@/detail/relations";
import { baseWords } from "@/insights/agents/worktree-words";
import { useTaskLink } from "@/nav/task-link";
import { useSettingsBase } from "@/settings/base";
import { useComputers } from "@/settings/computers/data";
import { inDesktopApp } from "@/settings/computers/this-computer-data";
import type { Task } from "@/types/core";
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

/** The blocker's worktree its run waits on: a live one not merged, of the computer the wait names when it is among them. */
function waitedTree(trees: readonly Worktree[], blocker: Task | undefined): Worktree | undefined {
  if (!blocker) return undefined;
  const live = trees.filter((w) => w.task_id === blocker.id && !w.removed_at);
  return live.find((w) => !w.told_at || !w.merged || w.dirty > 0) ?? live[0];
}

/**
 * Why the run of task `taskId` waits on a task that blocks it, as `waits`
 * says; with `wayOut`, what moves it, for a blocker closed with its work
 * not merged.
 */
export function BlockedWait({ taskId, waits, wayOut = true }: { taskId: string; waits: WaitsFor; wayOut?: boolean }) {
  const key = waits.task ?? "";
  const blocker = useTaskByKey(key || undefined);
  const trees = useRows("worktrees");
  const tree = waitedTree(trees, blocker);
  if (!key) return <span className="text-ink-2">{t("agents.waits.blocked.hidden")}</span>;
  const keyLink = <KeyLink task={blocker} taskKey={key} />;
  const merged = waits.cause === "not_merged";
  const sentence = merged
    ? fill(
        t("agents.waits.blocked.not_merged"),
        { key: keyLink, computer: waits.computer || t("agents.run.theComputer"), base: baseWords(tree?.base) },
        { key },
      )
    : fill(t("agents.waits.blocked.open"), { key: keyLink }, { key });
  return (
    <>
      <span className="text-ink-2">{sentence}</span>
      {wayOut && merged && blocker && <WayOut taskId={taskId} blocker={blocker} tree={tree} />}
    </>
  );
}

/** What moves a wait on a closed blocker's work: its branch merged, the relation removed, or its worktree removed by its computer's owner. */
function WayOut({ taskId, blocker, tree }: { taskId: string; blocker: Task; tree: Worktree | undefined }) {
  const can = useCan();
  const task = useRow("tasks", taskId);
  const relation = useRows("relations").find(
    (r) => r.type === "blocks" && r.task_id === blocker.id && r.related_task_id === taskId,
  );
  const link = useRows("links").find(
    (l) => l.task_id === blocker.id && l.kind === "branch" && !!tree && l.ref === tree.branch,
  );
  const [asking, setAsking] = useState(false);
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
  const removable = relation && task && can.editTask(task) ? { relation, task } : null;
  return (
    <>
      <span>
        {branch ? fill(t("agents.waits.mergeBranch"), { branch, base }) : fill(t("agents.waits.mergeIt"), { base })}
      </span>
      {removable && (
        <span>
          <Button size="sm" className="mt-1 max-md:h-9" onClick={() => setAsking(true)}>
            {t("agents.waits.removeRelation")}
          </Button>
        </span>
      )}
      {tree && <RemoveTree tree={tree} blockerKey={blocker.key} />}
      {removable && (
        <ConfirmDialog
          open={asking}
          onOpenChange={setAsking}
          title={t("agents.waits.removeRelationTitle", { key: blocker.key })}
          body={t("agents.waits.removeRelationBody", { key: blocker.key, task: removable.task.key })}
          confirm={t("agents.waits.removeRelation")}
          onConfirm={() => {
            removeRelation(removable.relation, blocker);
          }}
        />
      )}
    </>
  );
}

/** For the owner of the computer that holds the blocker's worktree alone: how to remove it there. */
function RemoveTree({ tree, blockerKey }: { tree: Worktree; blockerKey: string }) {
  const me = useMe();
  const settings = useSettingsBase();
  const computer = useComputers().data?.find((c) => c.id === tree.runner_id);
  if (!computer || computer.owner_id !== me.user_id) return null;
  if (inDesktopApp())
    return (
      <Link to={`${settings}/computers`} className="w-fit text-accent-text underline-offset-2 hover:underline">
        {t("agents.waits.removeWorktreeHere")}
      </Link>
    );
  return (
    <CopyField
      label={t("agents.waits.removeWorktree", { computer: computer.name })}
      value={`quadit runner worktree remove ${blockerKey}`}
      className="mt-1 max-w-md"
    />
  );
}
