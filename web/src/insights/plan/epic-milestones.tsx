// An epic's tasks, grouped by milestone: each milestone with its date, its
// description and its own progress, its tasks as ordinary task rows (driven from the keys
// the epic's page binds, tasks/row-keys.ts), and a last group for tasks in
// no milestone. Milestones can be added, renamed, described, dated, moved
// up or down and deleted; a task changes milestone from the mark at its right.

import { type FormEvent, type KeyboardEvent, useMemo, useState } from "react";
import { AlignLeft, ArrowDown, ArrowUp, Diamond, Ellipsis, Pencil, Plus, Trash2 } from "lucide-react";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { getTaskByKey, sortByRank, useLookup, useLookupEvenIfGone, useRows } from "@/data/selectors";
import type { Epic, Milestone, Task } from "@/types/core";
import { count } from "@/lib/amounts";
import { createMilestone, deleteMilestone, moveMilestone, updateMilestone } from "@/insights/plan/actions";
import { Description } from "@/insights/plan/description";
import { tallyOf } from "@/insights/plan/stats";
import { ProgressCount } from "@/insights/ui/progress";
import { createTask, setMilestone } from "@/tasks/actions";
import { milestone as milestoneProperty } from "@/tasks/properties/milestone";
import { TaskPropertyPicker } from "@/tasks/property-picker";
import type { useTaskRowKeys } from "@/tasks/row-keys";
import { keyColumn, TaskRow } from "@/tasks/task-row";
import { Badge } from "@/ui/badge";
import { Button, IconButton } from "@/ui/button";
import { DateField } from "@/ui/date-picker";
import { Input } from "@/ui/input";
import { Menu, MenuContent, MenuItem, MenuSeparator, MenuTrigger } from "@/ui/menu";

/** Creates a task in the epic and, when given, puts it in the milestone. */
async function addTask(epic: Epic, milestone: Milestone | undefined, title: string) {
  try {
    const key = await createTask({ projectId: epic.project_id, title, epicId: epic.id });
    const task = getTaskByKey(key);
    if (task && milestone) setMilestone([task], milestone.id);
  } catch {
    // The server's reason is already shown.
  }
}

function QuickAdd({ epic, milestone, onDone }: { epic: Epic; milestone?: Milestone; onDone: () => void }) {
  const [title, setTitle] = useState("");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const trimmed = title.trim();
    if (!trimmed) return onDone();
    void addTask(epic, milestone, trimmed);
    setTitle("");
  };
  const closeOnEscape = (e: KeyboardEvent) => {
    if (e.key !== "Escape") return;
    e.stopPropagation();
    onDone();
  };
  return (
    <form onSubmit={submit} className="flex h-9 items-center gap-2 border-b border-line/70 pr-3 pl-9">
      <Input
        autoFocus
        value={title}
        onChange={(e) => setTitle(e.target.value)}
        onKeyDown={closeOnEscape}
        onBlur={() => !title.trim() && onDone()}
        placeholder={t("epic.taskPlaceholder")}
        aria-label={t("epic.taskPlaceholder")}
        className="h-7 flex-1"
      />
      <Button type="submit" variant="primary" disabled={!title.trim()}>
        {t("common.add")}
      </Button>
    </form>
  );
}

/** What each task row shows of the page's keys. */
type RowProps = ReturnType<typeof useTaskRowKeys>["rowProps"];

interface GroupProps {
  epic: Epic;
  milestone?: Milestone;
  ordered: Milestone[];
  tasks: Task[];
  /** It is the milestone to reach next (stats.ts nextMilestone). */
  next: boolean;
  /** Shown, not changed: the member may not change this project. */
  readOnly: boolean;
  rowProps: RowProps;
}

function Group({ epic, milestone, ordered, tasks, next, readOnly, rowProps }: GroupProps) {
  const statuses = useLookup("statuses");
  const projects = useLookupEvenIfGone("projects");
  const [adding, setAdding] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const [describing, setDescribing] = useState(false);
  const tally = tallyOf(tasks, statuses, projects);
  const name = milestone?.name ?? t("epic.noMilestone");
  const at = milestone ? ordered.indexOf(milestone) : -1;

  function rename(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const typed = new FormData(e.currentTarget).get("name");
    const next = typeof typed === "string" ? typed.trim() : undefined;
    if (milestone && next && next !== milestone.name) updateMilestone(milestone, { name: next });
    setRenaming(false);
  }

  function stopRenamingOnEscape(e: KeyboardEvent) {
    if (e.key !== "Escape") return;
    e.stopPropagation();
    setRenaming(false);
  }

  return (
    <section aria-label={name} style={keyColumn(tasks.map((task) => task.key))}>
      <div className="sticky top-0 z-[2] flex min-h-9 flex-wrap items-center gap-x-2 border-b border-line bg-sunken py-1 pr-2 pl-3">
        <div className={cx("flex min-w-0 flex-1 items-center gap-2", milestone && "max-sm:min-h-7 max-sm:basis-full")}>
          <Diamond className={cx("size-3.5 shrink-0", next ? "fill-accent text-accent" : "text-ink-3")} aria-hidden />
          {milestone && renaming ? (
            <form onSubmit={rename} className="flex min-w-0 flex-1 items-center gap-2">
              <Input
                name="name"
                autoFocus
                defaultValue={milestone.name}
                maxLength={120}
                aria-label={t("epic.milestoneName")}
                className="h-7 max-w-80"
                onBlur={(e) => e.currentTarget.form?.requestSubmit()}
                onKeyDown={stopRenamingOnEscape}
              />
            </form>
          ) : (
            <h3 className="min-w-0 flex-1 truncate text-sm font-medium">
              {name}
              <span className="ml-2 text-xs font-normal text-ink-3 tnum">{count(tasks.length)}</span>
              {next && (
                <Badge tone="accent" className="ml-2 align-middle">
                  {t("epic.nextMilestone")}
                </Badge>
              )}
            </h3>
          )}
        </div>
        {milestone && (
          <span className="flex shrink-0 items-center gap-1.5 text-xs text-ink-3 max-sm:pl-5.5">
            <span aria-hidden className="max-sm:hidden">
              {t("epic.milestoneDate")}
            </span>
            <DateField
              label={t("epic.milestoneDate")}
              value={milestone.target_on}
              clearable
              disabled={readOnly}
              onChange={(day) => updateMilestone(milestone, { target_on: day })}
              size="sm"
              className="w-[7.75rem] px-1.5"
            />
          </span>
        )}
        <span className="flex-1 sm:hidden" />
        <ProgressCount done={tally.done} started={tally.started} total={tally.total} />
        {milestone && !milestone.description && !readOnly && (
          <IconButton size="sm" label={t("epic.describeMilestone", { name })} onClick={() => setDescribing(true)}>
            <AlignLeft className="size-3.5" />
          </IconButton>
        )}
        {!readOnly && (
          <IconButton size="sm" label={t("list.addTo", { name })} onClick={() => setAdding(true)}>
            <Plus className="size-3.5" />
          </IconButton>
        )}
        {milestone && !readOnly && (
          <Menu>
            <MenuTrigger asChild>
              <IconButton size="sm" label={t("epic.milestoneActions", { name })}>
                <Ellipsis className="size-4" />
              </IconButton>
            </MenuTrigger>
            <MenuContent align="end">
              <MenuItem icon={<Pencil />} onSelect={() => setRenaming(true)}>
                {t("epic.rename")}
              </MenuItem>
              <MenuItem icon={<AlignLeft />} onSelect={() => setDescribing(true)}>
                {t("epic.editMilestoneDescription")}
              </MenuItem>
              <MenuItem icon={<ArrowUp />} disabled={at <= 0} onSelect={() => moveMilestone(ordered, milestone, -1)}>
                {t("epic.moveUp")}
              </MenuItem>
              <MenuItem
                icon={<ArrowDown />}
                disabled={at >= ordered.length - 1}
                onSelect={() => moveMilestone(ordered, milestone, 1)}
              >
                {t("epic.moveDown")}
              </MenuItem>
              <MenuSeparator />
              <MenuItem icon={<Trash2 />} danger onSelect={() => deleteMilestone(milestone)}>
                {t("epic.deleteMilestone")}
              </MenuItem>
            </MenuContent>
          </Menu>
        )}
      </div>
      {milestone && (describing || milestone.description) && (
        <div className="border-b border-line/70 py-2 pr-3 pl-9">
          <Description
            text={milestone.description ?? ""}
            projectId={epic.project_id}
            onSave={(description) => updateMilestone(milestone, { description })}
            readOnly={readOnly}
            editing={describing}
            onEditingChange={setDescribing}
            words={{
              label: t("epic.milestoneDescription", { name }),
              placeholder: t("epic.milestoneDescriptionPlaceholder"),
              edit: t("epic.editMilestoneDescriptionOf", { name }),
            }}
            small
          />
        </div>
      )}
      {tasks.length === 0 && !adding && (
        <p className="border-b border-line/70 py-2 pr-3 pl-9 text-xs text-ink-3">
          {t(milestone ? "epic.milestoneEmpty" : "epic.allInMilestones")}
        </p>
      )}
      {tasks.map((task) => (
        <div key={task.id} className="flex items-stretch">
          <div className="min-w-0 flex-1">
            <TaskRow task={task} hide={{ epic: true }} {...rowProps(task)} />
          </div>
          {ordered.length > 0 && !readOnly && (
            <div className="flex items-center border-b border-line/70 pr-2">
              <TaskPropertyPicker property={milestoneProperty} tasks={[task]} align="end">
                <IconButton size="sm" label={t("epic.moveTask", { key: task.key })}>
                  <Diamond className="size-3.5" />
                </IconButton>
              </TaskPropertyPicker>
            </div>
          )}
        </div>
      ))}
      {adding && <QuickAdd epic={epic} milestone={milestone} onDone={() => setAdding(false)} />}
    </section>
  );
}

function NewMilestone({ epic, last }: { epic: Epic; last: Milestone | undefined }) {
  const [name, setName] = useState("");
  const [day, setDay] = useState("");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!name.trim()) return;
    createMilestone(epic, name, day, last);
    setName("");
    setDay("");
  };
  return (
    <form onSubmit={submit} className="flex flex-wrap items-center gap-2 px-3 py-2">
      <Diamond className="size-3.5 shrink-0 text-ink-3" aria-hidden />
      <Input
        value={name}
        onChange={(e) => setName(e.target.value)}
        maxLength={120}
        placeholder={t("epic.milestonePlaceholder")}
        aria-label={t("epic.milestonePlaceholder")}
        className="h-7 min-w-40 flex-1 basis-40 sm:max-w-72"
      />
      <DateField
        label={t("epic.milestoneDate")}
        value={day || undefined}
        clearable
        onChange={(picked) => setDay(picked ?? "")}
        className="w-36"
      />
      <Button type="submit" disabled={!name.trim()}>
        <Plus className="size-4" aria-hidden />
        {t("epic.addMilestone")}
      </Button>
    </form>
  );
}

/** An epic's milestones in their order, and its tasks under them: those in none, or in one gone, last. */
export interface ByMilestone {
  ordered: Milestone[];
  groups: { milestone?: Milestone; tasks: Task[] }[];
}

/** The epic's tasks by milestone, as the page lists them. The group of tasks in no milestone is there while it has any, or while there are no milestones. */
export function useByMilestone(epic: Epic, tasks: Task[]): ByMilestone {
  const milestones = useRows("milestones");
  return useMemo(() => {
    const ordered = sortByRank(milestones.filter((m) => m.epic_id === epic.id));
    const known = new Set(ordered.map((m) => m.id));
    const loose = tasks.filter((task) => !task.milestone_id || !known.has(task.milestone_id));
    const groups = ordered.map((milestone) => ({
      milestone,
      tasks: tasks.filter((task) => task.milestone_id === milestone.id),
    }));
    return { ordered, groups: loose.length > 0 || ordered.length === 0 ? [...groups, { tasks: loose }] : groups };
  }, [milestones, epic.id, tasks]);
}

interface Props {
  epic: Epic;
  byMilestone: ByMilestone;
  /** The id of the milestone to reach next, marked as such. */
  next?: string;
  readOnly: boolean;
  rowProps: RowProps;
}

export function EpicMilestones({ epic, byMilestone: { ordered, groups }, next, readOnly, rowProps }: Props) {
  return (
    <div>
      {groups.map(({ milestone, tasks }) => (
        <Group
          key={milestone?.id ?? "none"}
          epic={epic}
          milestone={milestone}
          ordered={ordered}
          tasks={tasks}
          next={!!milestone && milestone.id === next}
          readOnly={readOnly}
          rowProps={rowProps}
        />
      ))}
      {!readOnly && <NewMilestone epic={epic} last={ordered[ordered.length - 1]} />}
    </div>
  );
}
