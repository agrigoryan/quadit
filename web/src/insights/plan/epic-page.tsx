// One epic in full: what it is for, its state, priority, lead and dates,
// its resources, how far along it is and how that went day by day, its
// tasks by milestone, driven from the keyboard as a task list is
// (tasks/row-keys.ts), and its activity and comments.

import { useMemo, useRef, useState } from "react";
import {
  ChevronLeft,
  Diamond,
  Ellipsis,
  Eye,
  EyeOff,
  ListChecks,
  Pencil,
  Plus,
  Trash2,
  TriangleAlert,
} from "lucide-react";
import { Link, useNavigate, useParams } from "react-router";
import { t } from "@/lib/i18n";
import { useCan } from "@/data/access";
import { useMe, useMembers, useProjectByKey, useRow, useSlug } from "@/data/selectors";
import type { Epic, Project, Task } from "@/types/core";
import { ui, usePageTitle } from "@/lib/ui-state";
import { useEscapeBack } from "@/nav/escape-back";
import { setWatchingEpic, updateEpic } from "@/insights/plan/actions";
import { GoalDialog } from "@/goals/goal-dialog";
import { GoalSection } from "@/goals/goal-section";
import { EpicActivity } from "@/insights/plan/epic-activity";
import { EpicDescription } from "@/insights/plan/epic-description";
import { EpicResources } from "@/insights/plan/epic-resources";
import { EpicDialog } from "@/insights/plan/epic-dialog";
import { EpicLookPicker } from "@/insights/plan/epic-look";
import { EpicMilestones, useByMilestone } from "@/insights/plan/epic-milestones";
import {
  EPIC_STATES,
  emptyTally,
  epicStateName,
  nextMilestone,
  riskLabel,
  riskOf,
  useTallies,
} from "@/insights/plan/stats";
import { formatDay, today } from "@/lib/time";
import { BurnPanel } from "@/insights/charts/burn-panel";
import { PageBar } from "@/insights/ui/panel";
import { Progress } from "@/insights/ui/progress";
import { DeleteEpic } from "@/insights/plan/delete-epic";
import { useTasksBy } from "@/insights/plan/tasks-by";
import { BulkBar } from "@/tasks/bulk-bar";
import { priorityItems } from "@/tasks/properties/priority";
import { useTaskRowKeys } from "@/tasks/row-keys";
import { NotFoundPage } from "@/ui/not-found";
import { Avatar } from "@/ui/avatar";
import { EpicIcon } from "@/ui/epic-icon";
import { Button, IconButton } from "@/ui/button";
import { DateField } from "@/ui/date-picker";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/ui/menu";
import { Select } from "@/ui/picker";

const NOBODY = "none";
const NO_TASKS: Task[] = [];

export function EpicPage() {
  const { key, id } = useParams();
  const project = useProjectByKey(key);
  const epic = useRow("epics", id);
  if (!project || !epic || epic.project_id !== project.id) return <NotFoundPage />;
  return <EpicView project={project} epic={epic} />;
}

function EpicView({ project, epic }: { project: Project; epic: Epic }) {
  usePageTitle(epic.name);
  const slug = useSlug();
  const me = useMe();
  const navigate = useNavigate();
  const members = useMembers();
  const tasks = useTasksBy(project.id, "epic_id")[epic.id] ?? NO_TASKS;
  const tally = useTallies("epic_id")[epic.id] ?? emptyTally();
  const watching = !!useRow("watchers", `${me.user_id}:${epic.id}`);
  const can = useCan();
  const readOnly = !can.edit(project.id);
  const [editing, setEditing] = useState(false);
  const [promising, setPromising] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const risk = riskOf(epic, tally);
  const list = `/${slug}/p/${project.key}/epics`;
  const scroller = useRef<HTMLDivElement>(null);
  const byMilestone = useByMilestone(epic, tasks);
  const next = nextMilestone(byMilestone.ordered, useTallies("milestone_id"), today());
  const rows = useTaskRowKeys(
    useMemo(() => byMilestone.groups.flatMap((g) => g.tasks), [byMilestone]),
    scroller,
  );
  // Escape lets go of a selection first.
  useEscapeBack(list, rows.selected.length === 0);
  const backwards = (start: string, target: string) => !!start && !!target && target < start;
  // Each of the two dates' months shows the days the epic runs between.
  const span = epic.start_on && epic.target_on ? { from: epic.start_on, to: epic.target_on } : undefined;

  return (
    <div className="relative flex h-full flex-col">
      <PageBar>
        <Link
          to={list}
          className="flex h-7 items-center gap-1 rounded-md pr-2 pl-1 text-sm text-ink-2 hover:bg-hover hover:text-ink"
        >
          <ChevronLeft className="size-4" aria-hidden />
          {t("nav.epics")}
        </Link>
        <span className="flex-1" />
        {can.write && (
          <Button variant="ghost" aria-pressed={watching} onClick={() => setWatchingEpic(epic, me.user_id, !watching)}>
            {watching ? <EyeOff className="size-4" aria-hidden /> : <Eye className="size-4" aria-hidden />}
            <span className="max-sm:sr-only">{watching ? t("epic.unwatch") : t("epic.watch")}</span>
          </Button>
        )}
        {!readOnly && (
          <Button onClick={() => ui.newTask({ projectId: project.id, epicId: epic.id })}>
            <Plus className="size-4" aria-hidden />
            {t("epic.addTask")}
          </Button>
        )}
        {!readOnly && (
          <Menu>
            <MenuTrigger asChild>
              <IconButton label={t("epic.actions", { name: epic.name })}>
                <Ellipsis className="size-4" />
              </IconButton>
            </MenuTrigger>
            <MenuContent align="end">
              <MenuItem icon={<Pencil />} onSelect={() => setEditing(true)}>
                {t("common.edit")}
              </MenuItem>
              {me.kind !== "agent" && (
                <MenuItem icon={<ListChecks />} onSelect={() => setPromising(true)}>
                  {t(epic.goal ? "goals.edit" : "goals.set")}
                </MenuItem>
              )}
              <MenuItem icon={<Trash2 />} danger onSelect={() => setDeleting(true)}>
                {t("epic.delete")}
              </MenuItem>
            </MenuContent>
          </Menu>
        )}
      </PageBar>

      <div ref={scroller} className="min-h-0 flex-1 overflow-y-auto pb-10">
        <div className="px-4 pt-4 pb-4 md:px-6">
          <div className="flex items-center gap-2">
            {readOnly ? (
              <EpicIcon epic={epic} size="lg" />
            ) : (
              <EpicLookPicker look={epic} onChange={(patch) => updateEpic(epic, patch)}>
                <button
                  type="button"
                  aria-label={t("epic.look")}
                  className="-ml-1 flex size-9 shrink-0 items-center justify-center rounded-md hover:bg-hover data-[state=open]:bg-hover"
                >
                  <EpicIcon epic={epic} size="lg" />
                </button>
              </EpicLookPicker>
            )}
            <h1 className="min-w-0 text-lg font-semibold">{epic.name}</h1>
          </div>
          <EpicDescription epic={epic} readOnly={readOnly} />

          <div className="mt-4 flex flex-wrap items-end gap-x-5 gap-y-3">
            <Labelled label={t("epic.state")}>
              <Select
                items={EPIC_STATES.map((s) => ({ id: s, label: epicStateName(s) }))}
                value={epic.state}
                onPick={(state) => updateEpic(epic, { state })}
                label={t("epic.state")}
                buttonProps={{ className: "h-8 min-w-28", disabled: readOnly }}
              />
            </Labelled>
            <Labelled label={t("epic.priority")}>
              <Select
                items={priorityItems()}
                value={String(epic.priority)}
                onPick={(id) => updateEpic(epic, { priority: Number(id) })}
                label={t("epic.priority")}
                buttonProps={{ className: "h-8 min-w-32", disabled: readOnly }}
              />
            </Labelled>
            <Labelled label={t("epic.lead")}>
              <Select
                items={[
                  { id: NOBODY, label: t("epic.noLead"), icon: <Avatar member={undefined} size="xs" /> },
                  ...members.map((m) => ({
                    id: m.user_id,
                    label: m.name,
                    icon: <Avatar member={m} size="xs" />,
                    keywords: m.handle,
                  })),
                ]}
                value={epic.lead_id ?? NOBODY}
                onPick={(id) => updateEpic(epic, { lead: id === NOBODY ? null : id })}
                label={t("epic.lead")}
                buttonProps={{ className: "h-8 min-w-36", disabled: readOnly }}
              />
            </Labelled>
            <Labelled label={t("epic.start")}>
              <DateField
                label={t("epic.start")}
                value={epic.start_on}
                max={epic.target_on}
                stretch={span}
                clearable
                disabled={readOnly}
                onChange={(day) => !backwards(day ?? "", epic.target_on ?? "") && updateEpic(epic, { start_on: day })}
                className="h-8 w-[9rem]"
              />
            </Labelled>
            <Labelled label={t("epic.target")}>
              <DateField
                label={t("epic.target")}
                value={epic.target_on}
                min={epic.start_on}
                stretch={span}
                clearable
                disabled={readOnly}
                onChange={(day) => !backwards(epic.start_on ?? "", day ?? "") && updateEpic(epic, { target_on: day })}
                className="h-8 w-[9rem]"
              />
            </Labelled>
          </div>

          <GoalSection epic={epic} tasks={tasks} readOnly={readOnly} />

          <EpicResources epic={epic} readOnly={readOnly} />

          <div className="mt-4 max-w-xl">
            <div className="mb-1 flex flex-wrap items-baseline gap-x-3 text-xs text-ink-2 tnum">
              <span>
                {tally.started > 0
                  ? t("ins.progress.withStarted", { done: tally.done, started: tally.started, total: tally.total })
                  : t("ins.progress", { done: tally.done, total: tally.total })}
              </span>
              {tally.estimated && (
                <span className="text-ink-3">{t("ins.points", { done: tally.pointsDone, total: tally.points })}</span>
              )}
            </div>
            <Progress done={tally.done} started={tally.started} total={tally.total} />
            {next?.target_on && (
              <p className="mt-2 flex items-center gap-1 text-xs text-ink-2">
                <Diamond className="size-3 shrink-0 fill-accent text-accent" aria-hidden />
                {t("epic.nextMilestoneOn", { name: next.name, day: formatDay(next.target_on) })}
              </p>
            )}
            {risk && (
              <p className="mt-2 flex items-center gap-1 text-xs font-medium text-wait">
                <TriangleAlert className="size-3 shrink-0" aria-hidden />
                {t("dash.epics.atRisk", { why: riskLabel(risk) })}
              </p>
            )}
          </div>
        </div>

        <BurnPanel
          title={t("epic.chart")}
          path={`/epics/${epic.id}/chart`}
          // Its milestones and the project's settings decide what a task counts for, besides the tasks.
          only={["task", "epic", "milestone", "project"]}
          hasPoints={tally.estimated}
          className="border-t border-line"
        />

        <div className="border-t border-line">
          <EpicMilestones
            epic={epic}
            byMilestone={byMilestone}
            next={next?.id}
            readOnly={readOnly}
            rowProps={rows.rowProps}
          />
        </div>

        <EpicActivity epic={epic} readOnly={readOnly} />
      </div>
      {rows.picker}
      <BulkBar tasks={rows.selected} onClear={rows.clear} />

      {editing && <EpicDialog projectId={project.id} epic={epic} onClose={() => setEditing(false)} />}
      {promising && <GoalDialog epic={epic} onClose={() => setPromising(false)} />}
      {deleting && <DeleteEpic epic={epic} onClose={() => setDeleting(false)} onDeleted={() => navigate(list)} />}
    </div>
  );
}

function Labelled({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <label className="flex flex-col gap-1 text-xs font-medium text-ink-3">
      {label}
      {children}
    </label>
  );
}
