// One cycle in full: its dates, the burn-up of scope against done, its
// tasks by status, driven from the keyboard as a task list is
// (tasks/row-keys.ts), and a way to carry what is not finished into the
// next cycle.

import { useMemo, useRef } from "react";
import { ArrowRight, ChevronLeft } from "lucide-react";
import { Link, useParams } from "react-router";
import { t } from "@/lib/i18n";
import { useCan } from "@/data/access";
import { statusesOf, useCycles, useLookup, useProjectByKey, useRow, useSlug } from "@/data/selectors";
import { daysUntil, formatDay, serverDay } from "@/lib/time";
import { type Cycle, isOpenCategory, type Project, type Task } from "@/types/core";
import { usePageTitle } from "@/lib/ui-state";
import { useEscapeBack } from "@/nav/escape-back";
import { BurnPanel } from "@/insights/charts/burn-panel";
import { count } from "@/lib/amounts";
import { moveToCycle, updateCycle } from "@/insights/plan/actions";
import { emptyTally, useTallies } from "@/insights/plan/stats";
import { PageBar } from "@/insights/ui/panel";
import { Progress } from "@/insights/ui/progress";
import { useTasksBy } from "@/insights/plan/tasks-by";
import { BulkBar } from "@/tasks/bulk-bar";
import { useTaskRowKeys } from "@/tasks/row-keys";
import { NotFoundPage } from "@/ui/not-found";
import { keyColumn, TaskRow } from "@/tasks/task-row";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { StatusIcon } from "@/ui/icons";
import { DateField } from "@/ui/date-picker";

export const cycleName = (cycle: Cycle) => cycle.name || t("prop.cycleName", { n: String(cycle.number) });

/** Where a cycle stands against today. */
export function cyclePhase(cycle: Cycle, now = serverDay()): "current" | "upcoming" | "past" {
  return cycle.ends_on < now ? "past" : cycle.starts_on > now ? "upcoming" : "current";
}

export function CyclePage() {
  const { key, id } = useParams();
  const project = useProjectByKey(key);
  const cycle = useRow("cycles", id);
  if (!project || !cycle || cycle.project_id !== project.id) return <NotFoundPage />;
  return <CycleView project={project} cycle={cycle} />;
}

const NO_TASKS: Task[] = [];

function CycleView({ project, cycle }: { project: Project; cycle: Cycle }) {
  const name = cycleName(cycle);
  usePageTitle(name);
  const slug = useSlug();
  const statuses = useLookup("statuses");
  const readOnly = !useCan().edit(project.id);
  const cycles = useCycles(project.id);
  const tasks = useTasksBy(project.id, "cycle_id")[cycle.id] ?? NO_TASKS;
  const tally = useTallies("cycle_id")[cycle.id] ?? emptyTally();
  const phase = cyclePhase(cycle);
  // Points are shown where the project estimates; elsewhere every task is one, and the counts say it.
  const estimates = !!project.settings?.estimates;
  const next = cycles.find((c) => c.starts_on > cycle.ends_on);
  const unfinished = tasks.filter((task) => isOpenCategory(statuses[task.status_id]?.category));
  const groups = useMemo(
    () =>
      statusesOf(statuses, project.id)
        .map((status) => ({ status, tasks: tasks.filter((task) => task.status_id === status.id) }))
        .filter((g) => g.tasks.length > 0),
    [statuses, project.id, tasks],
  );
  const left = daysUntil(cycle.ends_on, serverDay()); // a cycle's days are the server's
  const list = `/${slug}/p/${project.key}/cycles`;
  const scroller = useRef<HTMLDivElement>(null);
  const rows = useTaskRowKeys(
    useMemo(() => groups.flatMap((g) => g.tasks), [groups]),
    scroller,
  );
  // Escape lets go of a selection first.
  useEscapeBack(list, rows.selected.length === 0);

  return (
    <div className="relative flex h-full flex-col">
      <PageBar>
        <Link
          to={list}
          className="flex h-7 items-center gap-1 rounded-md pr-2 pl-1 text-sm text-ink-2 hover:bg-hover hover:text-ink"
        >
          <ChevronLeft className="size-4" aria-hidden />
          {t("nav.cycles")}
        </Link>
        <span className="flex-1" />
        {!readOnly && (
          <Button
            disabled={!next || unfinished.length === 0}
            title={!next ? t("cycle.noNext") : undefined}
            onClick={() => next && moveToCycle(unfinished, next, cycleName(next))}
          >
            <ArrowRight className="size-4" aria-hidden />
            {next && unfinished.length > 0
              ? t("cycle.moveUnfinished", { n: unfinished.length, name: cycleName(next) })
              : t("cycle.moveUnfinishedNone")}
          </Button>
        )}
      </PageBar>

      <div ref={scroller} className="min-h-0 flex-1 overflow-y-auto pb-10">
        <div className="px-4 pt-4 pb-3 md:px-6">
          <div className="flex flex-wrap items-center gap-2">
            <h1 className="text-lg font-semibold">{name}</h1>
            <Badge tone={phase === "current" ? "accent" : "neutral"}>{t(`cycle.phase.${phase}`)}</Badge>
            {phase === "current" && (
              <span className="text-xs text-ink-3 tnum">{t("cycle.daysLeft", { n: left + 1 })}</span>
            )}
          </div>
          <div className="mt-3 flex flex-wrap items-end gap-x-5 gap-y-3">
            <div className="flex flex-col gap-1 text-xs font-medium text-ink-3">
              <span aria-hidden>{t("cycles.starts")}</span>
              <DateField
                label={t("cycles.starts")}
                value={cycle.starts_on}
                max={cycle.ends_on}
                stretch={{ from: cycle.starts_on, to: cycle.ends_on }}
                disabled={readOnly}
                onChange={(day) => day && day <= cycle.ends_on && updateCycle(cycle, { starts_on: day })}
                className="h-8 w-[9rem]"
              />
            </div>
            <div className="flex flex-col gap-1 text-xs font-medium text-ink-3">
              <span aria-hidden>{t("cycles.ends")}</span>
              <DateField
                label={t("cycles.ends")}
                value={cycle.ends_on}
                min={cycle.starts_on}
                stretch={{ from: cycle.starts_on, to: cycle.ends_on }}
                disabled={readOnly}
                onChange={(day) => day && day >= cycle.starts_on && updateCycle(cycle, { ends_on: day })}
                className="h-8 w-[9rem]"
              />
            </div>
            <div className="min-w-56 flex-1 pb-1 sm:max-w-md">
              <div className="mb-1 flex flex-wrap items-baseline gap-x-3 text-xs text-ink-2 tnum">
                <span>
                  {t("ins.progress.withStarted", { done: tally.done, started: tally.started, total: tally.total })}
                </span>
                {estimates && (
                  <span className="text-ink-3">{t("ins.points", { done: tally.pointsDone, total: tally.points })}</span>
                )}
              </div>
              <Progress done={tally.done} started={tally.started} total={tally.total} />
            </div>
          </div>
        </div>

        <BurnPanel
          title={t("cycle.chart")}
          path={`/cycles/${cycle.id}/chart`}
          // The project's settings decide what a task counts for.
          only={["task", "cycle", "project"]}
          hasPoints={estimates}
          className="border-t border-line"
        />

        <div className="border-t border-line" style={keyColumn(groups.flatMap((g) => g.tasks.map((task) => task.key)))}>
          {groups.length === 0 && (
            <p className="px-4 py-3 text-sm text-ink-2 md:px-6">
              {t("cycles.noTasks")} <span className="text-ink-3">{formatDay(cycle.starts_on)}</span>
            </p>
          )}
          {groups.map(({ status, tasks: list }) => (
            <section key={status.id} aria-label={status.name}>
              <h2 className="sticky top-0 z-[2] flex h-8 items-center gap-2 border-b border-line bg-sunken px-3 text-sm font-medium">
                <StatusIcon category={status.category} />
                {status.name}
                <span className="text-xs font-normal text-ink-3 tnum">{count(list.length)}</span>
              </h2>
              {list.map((task) => (
                <TaskRow key={task.id} task={task} {...rows.rowProps(task)} />
              ))}
            </section>
          ))}
        </div>
      </div>
      {rows.picker}
      <BulkBar tasks={rows.selected} onClear={rows.clear} />
    </div>
  );
}
