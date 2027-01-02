// What the check of a whole goal found, as a card under the agent's report
// in the chat: each promise with whether it holds and what shows it. Only of
// the goal's last check: an earlier one's results are gone from it.

import { Check, Minus, X } from "lucide-react";
import { Link } from "react-router";
import { useRow, useLookupEvenIfGone, useSlug } from "@/data/selectors";
import { filesOf, provenOf, type PromiseStanding, useGoal } from "@/goals/data";
import { PromiseBadge, PromiseList } from "@/goals/promise-list";
import { t } from "@/lib/i18n";
import { Badge } from "@/ui/badge";
import { FileGrid } from "@/ui/file-grid";

function Mark({ state }: { state: PromiseStanding["state"] }) {
  if (state === "proven") return <Check className="size-4 text-ok" aria-label={t("goals.state.proven")} />;
  if (state === "broken") return <X className="size-4 text-danger" aria-label={t("goals.state.broken")} />;
  return <Minus className="size-4 text-ink-3" aria-hidden />;
}

export function GoalReport({ epicId, taskId }: { epicId: string; taskId: string }) {
  const slug = useSlug();
  const epic = useRow("epics", epicId);
  const project = useLookupEvenIfGone("projects")[epic?.project_id ?? ""];
  const last = epic?.goal?.check?.task_id === taskId;
  const goal = useGoal(last ? epicId : undefined);
  if (!last || !epic || !goal || !project || goal.checking) return null;
  // The report stays what the check found while what broke is being fixed.
  const promises = goal.promises.map((p) => ({ ...p, ...p.last }));
  const proven = provenOf(promises);
  const all = proven === promises.length;
  return (
    <section aria-label={epic.name} className="rounded-lg border border-line px-3 pt-2.5 pb-3">
      <div className="mb-1 flex items-center justify-between gap-3 border-b border-line pb-2">
        <Link
          to={`/${slug}/p/${project.key}/epics/${epic.id}`}
          className="min-w-0 truncate font-medium hover:underline"
        >
          {epic.name}
        </Link>
        <Badge tone={all ? "ok" : "neutral"}>{t("goals.proven", { done: proven, n: promises.length })}</Badge>
      </div>
      <PromiseList
        promises={promises}
        leftOut={goal.left_out}
        mark={(p) => <Mark state={p.state} />}
        aside={(p) => (p.state === "proven" ? p.proof : <PromiseBadge state={p.state} />)}
        under={(p) => p.state !== "proven" && p.note && <p className="mt-0.5 text-xs text-ink-2">{p.note}</p>}
      />
      <FileGrid files={promises.flatMap(filesOf)} className="mt-3" />
    </section>
  );
}
