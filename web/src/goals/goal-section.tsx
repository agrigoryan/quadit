// An epic's promises on its page: whether anything waits for the reader,
// how far each promise is and by which tasks, what the last check of the
// whole found, and a new check when Quadit starts none by itself.

import { useState } from "react";
import { Link } from "react-router";
import { errorMessage } from "@/data/api";
import { useMe, useMember, useRow, useRows, useTaskByKeyEvenIfGone } from "@/data/selectors";
import { DecisionBlock } from "@/decisions/decision-block";
import { nameOf } from "@/decisions/data";
import { rich } from "@/decisions/who";
import { checkGoal, filesOf, type GoalStanding, provenOf, useGoal } from "@/goals/data";
import { PromiseBadge, PromiseList } from "@/goals/promise-list";
import { t } from "@/lib/i18n";
import { useTaskLink } from "@/nav/task-link";
import type { Epic, Task } from "@/types/core";
import { isOpenRun } from "@/types/runs";
import { Ago } from "@/ui/ago";
import { Button } from "@/ui/button";
import { FileGrid } from "@/ui/file-grid";
import { FormAlert } from "@/ui/form";

function LinkTo({ task }: { task: Task }) {
  const link = useTaskLink(task);
  return (
    <Link {...link} title={task.title} className="text-xs text-ink-2 tnum hover:text-ink hover:underline">
      {task.key}
    </Link>
  );
}

function TaskKey({ of }: { of: string }) {
  const task = useTaskByKeyEvenIfGone(of);
  return task ? <LinkTo task={task} /> : <span className="tnum">{of}</span>;
}

/** What goes on now, in a line: agents at work and nothing for the reader to do, or the check of the whole. */
function Now({ goal, tasks }: { goal: GoalStanding; tasks: readonly Task[] }) {
  const me = useMe().user_id;
  const threads = new Set(tasks.map((task) => task.thread_id));
  const working = useRows("runs").some((run) => isOpenRun(run) && threads.has(run.thread_id));
  const asked = useRows("decisions").some((d) => d.state === "open" && d.asked_id === me && threads.has(d.thread_id));
  const mine = asked || !!goal.asked || tasks.some((task) => task.waiting_on_id === me);
  if (!goal.checking && !working) return null;
  return (
    <p className="mb-3 rounded-lg border border-line px-3 py-2 text-sm text-ink-2">
      {goal.checking && goal.check ? (
        rich(t("goals.checking"), { task: <TaskKey of={goal.check} /> })
      ) : (
        <span className="font-medium text-ink">{t("goals.agentsWork")}</span>
      )}
      {!mine && ` ${t("goals.nothingWaits")}`}
    </p>
  );
}

export function GoalSection({ epic, tasks, readOnly }: { epic: Epic; tasks: readonly Task[]; readOnly: boolean }) {
  const goal = useGoal(epic.goal ? epic.id : undefined);
  const me = useMe();
  const by = useMember(epic.goal?.agreed_by);
  const decision = useRow("decisions", epic.goal?.asked?.decision_id);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  if (!epic.goal || !goal) return null;
  const agreedAt = epic.goal.agreed_at;
  const settled = goal.promises.every((p) => ["proven", "broken", "not_checked", "to_check"].includes(p.state));
  const imperfect = goal.promises.some((p) => p.state !== "proven");
  const mayCheck = !readOnly && !!agreedAt && !goal.checking && (goal.on_request || (settled && imperfect));

  async function check() {
    setBusy(true);
    setError("");
    try {
      await checkGoal(epic.id);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section aria-label={t("goals.promises")} className="mt-5 max-w-3xl">
      <Now goal={goal} tasks={tasks} />
      {/* Asked of a chat's reader, it is answered here as well. */}
      {goal.asked && decision && (
        <div className="mb-4">
          <DecisionBlock decision={decision} />
        </div>
      )}
      {(agreedAt || !(goal.asked && decision)) && (
        <>
          <div className="flex flex-wrap items-baseline gap-x-2">
            <h2 className="text-sm font-semibold">{t("goals.promises")}</h2>
            <p className="text-xs text-ink-3">
              {agreedAt ? (
                <>
                  {t("goals.proven", { done: provenOf(goal.promises), n: goal.promises.length })}
                  {" · "}
                  {t("goals.approvedBy", {
                    name: by?.user_id === me.user_id ? t("common.you") : nameOf(by, t("common.someone")),
                  })}
                  {", "}
                  <Ago ms={agreedAt} />
                  {goal.asked && !decision && ` · ${t("goals.changeWaits")}`}
                </>
              ) : (
                t(goal.sent_back ? "goals.sentBack" : "goals.waits")
              )}
            </p>
          </div>
          <PromiseList
            promises={goal.promises}
            leftOut={goal.left_out}
            aside={(p) => (
              <>
                {p.tasks?.map((key) => (
                  <TaskKey key={key} of={key} />
                ))}
                <PromiseBadge state={p.state} />
              </>
            )}
            under={(p) => (
              <>
                {p.note && <p className="mt-0.5 text-xs whitespace-pre-line text-ink-2">{p.note}</p>}
                <FileGrid files={filesOf(p)} small className="mt-1.5" />
              </>
            )}
          />
        </>
      )}
      {goal.on_request && <p className="mt-2 text-sm text-ink-2">{t("goals.onRequest", { n: goal.rounds ?? 0 })}</p>}
      {mayCheck && (
        <Button className="mt-2" disabled={busy} onClick={() => void check()}>
          {t(goal.check ? "goals.checkAgain" : "goals.checkNow")}
        </Button>
      )}
      <FormAlert>{error}</FormAlert>
    </section>
  );
}
