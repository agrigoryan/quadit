// A merge approval (runners design v3.2, 2.7): a decision of its own kind,
// made by the server when a chat's agent asks to merge a task's work and
// its project's folder asks first. It shows what it merges (the task's
// branch at a head, into a base, and whether it then pushes), and to a
// person who may change the task: Merge or Don't merge; to whom it was
// asked of and the project's admins: No longer needed. Never editable,
// never reopened. Once answered, what the answer did (queued, declined,
// changed since, busy, expired, closed, the tree ended, the task gone) and
// the merge it queued, as it stands. A day after it was asked it can no
// longer be answered.

import { useState } from "react";
import { errorMessage } from "@/data/api";
import { useCan } from "@/data/access";
import { sendOnce } from "@/data/mutate";
import { useNow } from "@/data/live";
import { useMe, useRows, useTaskByKeyEvenIfGone } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { useViewer } from "@/decisions/data";
import { DecisionHeader } from "@/decisions/decision-meta";
import { rich, Who } from "@/decisions/who";
import { treeRefusalCode } from "@/detail/tree-data";
import { operationWords } from "@/insights/agents/worktree-words";
import type { Decision, MergeAsk } from "@/types/core";
import { Button } from "@/ui/button";
import { FormAlert, Note } from "@/ui/form";

/** How long a merge approval can be answered. */
const ANSWER_WITHIN = 24 * 3_600_000;

/** What the answer did, in words; "" before one. */
function answerWords(merge: MergeAsk): string {
  const answer = merge.answer ?? "";
  if (!answer) return "";
  if (answer === "tree_busy" && merge.reason === "merge_unresolved") return t("merge.answer.merge_unresolved");
  return t(`merge.answer.${answer}`);
}

export function MergeApproval({ decision, answerKey = false }: { decision: Decision; answerKey?: boolean }) {
  const merge = decision.merge;
  const me = useMe();
  const can = useCan();
  const now = useNow();
  const viewer = useViewer(decision);
  const task = useTaskByKeyEvenIfGone(merge?.task_key);
  const ops = useRows("operations");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  if (!merge) return null;
  const op = ops.find((o) => o.decision_id === decision.id || (!!merge.operation_id && o.id === merge.operation_id));
  const open = decision.state === "open";
  const expired = open && now - decision.created_at > ANSWER_WITHIN;
  const person = me.kind !== "agent";
  // A person who may change the task's project answers; the reader sees the chat already, or this would not be here.
  const mayAnswer = open && !expired && person && !!task && can.edit(task.project_id);
  const mayClose =
    open && person && decision.created_by !== me.user_id && (decision.asked_id === me.user_id || can.administer);

  async function answer(change: "yes" | "no" | "close") {
    setBusy(true);
    setError("");
    try {
      await (change === "close"
        ? sendOnce({ type: "decision.merge.close", args: { id: decision.id } })
        : sendOnce({ type: "decision.merge.pick", args: { id: decision.id, answer: change } }));
    } catch (err) {
      const code = treeRefusalCode(err);
      setError(
        code
          ? t(code === "merge_unresolved" ? "merge.answer.merge_unresolved" : "merge.answer.tree_busy")
          : errorMessage(err),
      );
    } finally {
      setBusy(false);
    }
  }

  const said = answerWords(merge);
  // A merge asked from this chat of another project's task: the server tells its readers nothing of it (no task, no
  // branch), and its question in neutral words; it is answered where that task's readers are.
  const abroad = !merge.task_key;
  const title = abroad ? t("merge.titleAbroad") : t("merge.title", { key: merge.task_key });
  return (
    <article
      id={`decision-${decision.id}`}
      aria-label={title}
      className="relative flex flex-col gap-2 pl-4 max-sm:pl-3.5"
    >
      <span
        aria-hidden
        className={`absolute inset-y-0 left-0 w-1 rounded-full ${open ? "bg-line-strong" : "bg-line"}`}
      />
      <DecisionHeader
        decision={decision}
        viewer={{ ...viewer, canEdit: false, canDelete: false }}
        onEdit={() => {}}
        onDelete={() => {}}
      />
      <p className="text-sm font-medium text-ink">{title}</p>
      {!abroad && (
        <p className="text-sm text-ink-2">
          {t("merge.what", { branch: merge.branch, head: merge.head.slice(0, 10), base: merge.base })}
          {merge.may_push && <> {t("merge.andPush", { base: merge.base })}</>}
        </p>
      )}
      {expired && <Note tone="wait">{t("merge.expired")}</Note>}
      {(mayAnswer || mayClose) && (
        <div className="flex flex-wrap gap-2">
          {mayAnswer && (
            <>
              <Button
                variant="move"
                data-answer={answerKey ? "" : undefined}
                disabled={busy}
                onClick={() => void answer("yes")}
              >
                {t("merge.yes")}
              </Button>
              <Button disabled={busy} onClick={() => void answer("no")}>
                {t("merge.no")}
              </Button>
            </>
          )}
          {mayClose && (
            <Button variant="ghost" disabled={busy} onClick={() => void answer("close")}>
              {t("merge.close")}
            </Button>
          )}
        </div>
      )}
      {open && !expired && !mayAnswer && (
        <p className="text-xs text-ink-3">
          {abroad ? t("merge.whoMayAbroad") : t("merge.whoMay", { key: merge.task_key })}
        </p>
      )}
      <FormAlert>{error}</FormAlert>
      {said && <p className="text-sm text-ink-2">{said}</p>}
      {decision.decided_by && !open && (
        <p className="text-xs text-ink-3">
          {rich(t("decision.answeredBy"), { name: <Who userId={decision.decided_by} capital /> })}
        </p>
      )}
      {op && <p className="text-xs text-ink-2">{operationWords(op, merge.base || undefined)}</p>}
    </article>
  );
}
