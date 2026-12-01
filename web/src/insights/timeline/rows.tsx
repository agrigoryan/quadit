// The rows of the timeline. Each row is a name cell that stays at the left
// while the scale scrolls, and a track the bars sit on. An epic row opens
// to show its tasks underneath.

import "@/insights/viz.css";
import { ChevronRight, Plus } from "lucide-react";
import { Link } from "react-router";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { useCan } from "@/data/access";
import { useSlug } from "@/data/selectors";
import { daysUntil, formatDay } from "@/lib/time";
import { type Category, type Epic, isClosedCategory, type Milestone } from "@/types/core";
import { count } from "@/lib/amounts";
import { dayFromNumber } from "@/lib/days";
import { epicPath } from "@/insights/paths";
import { updateMilestone } from "@/insights/plan/actions";
import { Bar } from "@/insights/timeline/bar";
import { type EpicLine, setEpicDates, type TaskLine } from "@/insights/timeline/data";
import { useDayDrag } from "@/insights/timeline/day-drag";
import { type Scale, widthOf, xOf } from "@/insights/timeline/scale";
import { setDue } from "@/tasks/actions";
import { useTaskLink } from "@/nav/task-link";
import { Badge } from "@/ui/badge";
import { EpicIcon } from "@/ui/epic-icon";
import { StatusIcon } from "@/ui/icons";
import { Tooltip } from "@/ui/tooltip";

/** How wide a milestone's diamond takes a press, in pixels, where the days leave room. */
const DIAMOND_TARGET = 20;

/** The id of the hidden text that explains the keys; every bar points at it. */
export const KEYS_HINT_ID = "timeline-keys";

const row = "flex h-9 border-b border-line/70";
const nameCell =
  "sticky left-0 z-[3] flex w-[var(--tl-left)] shrink-0 items-center gap-1.5 border-r border-line bg-surface pr-2.5 text-sm";

const epicColor: Record<Epic["state"], string> = {
  planned: "var(--viz-todo)",
  active: "var(--viz-started)",
  paused: "var(--viz-waiting)",
  done: "var(--viz-done)",
  canceled: "var(--viz-backlog)",
};
const epicTone = { planned: "neutral", active: "accent", paused: "wait", done: "ok", canceled: "neutral" } as const;

const taskColor: Record<Category, string> = {
  backlog: "var(--viz-backlog)",
  unstarted: "var(--viz-todo)",
  started: "var(--viz-started)",
  done: "var(--viz-done)",
  canceled: "var(--viz-backlog)",
};

const lateBy = (day: number | undefined) => (day === undefined ? 0 : Math.max(0, -daysUntil(dayFromNumber(day))));

/** A note that stays at the left edge of the track however far the scale is scrolled. */
function TrackNote({ children }: { children: React.ReactNode }) {
  return (
    <span className="sticky left-[calc(var(--tl-left)+0.75rem)] z-[1] flex h-full w-max items-center gap-2 text-xs text-ink-3">
      {children}
    </span>
  );
}

const ghostButton =
  "inline-flex h-6 items-center gap-1 rounded-md border border-dashed border-line-strong bg-surface px-2 text-xs font-medium text-ink-2 hover:border-ink-3 hover:text-ink";

interface EpicProps {
  line: EpicLine;
  projectKey: string;
  scale: Scale;
  today: number;
  open: boolean;
  onToggle: () => void;
  /** Dates are shown, not changed: the member may not change this project. */
  readOnly: boolean;
}

export function EpicRow({ line, projectKey, scale, today, open, onToggle, readOnly }: EpicProps) {
  const slug = useSlug();
  const { epic } = line;
  const closed = epic.state === "done" || epic.state === "canceled";
  const late = closed ? 0 : lateBy(line.target);
  const dated = line.start !== undefined || line.target !== undefined;
  const state = t(`epics.state.${epic.state}` as "epics.state.planned");

  return (
    <div className={row} style={{ width: `calc(var(--tl-left) + ${widthOf(scale)}px)` }}>
      <div className={cx(nameCell, "pl-1")}>
        <button
          type="button"
          aria-expanded={open}
          aria-label={t(open ? "list.collapse" : "list.expand", { name: epic.name })}
          onClick={onToggle}
          className="flex size-7 shrink-0 items-center justify-center rounded-sm text-ink-3 hover:bg-hover hover:text-ink max-md:size-8"
        >
          <ChevronRight className={cx("size-4", open && "rotate-90")} aria-hidden />
        </button>
        <EpicIcon epic={epic} />
        <Link
          to={epicPath(slug, projectKey, epic.id)}
          title={epic.name}
          className={cx(
            "min-w-0 flex-1 truncate font-medium underline-offset-2 hover:underline",
            epic.state === "canceled" && "text-ink-3 line-through",
          )}
        >
          {epic.name}
        </Link>
        {late > 0 && (
          <span className="shrink-0 text-xs font-medium text-danger tnum max-sm:hidden">
            {t("due.late", { n: late })}
          </span>
        )}
        <Badge tone={epicTone[epic.state] ?? "neutral"} className="max-sm:hidden">
          {state}
        </Badge>
        <span
          className="w-8 shrink-0 text-right text-xs text-ink-3 tnum max-lg:hidden"
          title={t("ins.progress", { done: line.done, total: line.total })}
        >
          {count(line.done)}/{count(line.total)}
        </span>
      </div>
      <div className="relative" style={{ width: widthOf(scale) }}>
        {dated ? (
          <Bar
            name={t("timeline.bar.epic", { name: epic.name, state })}
            scale={scale}
            start={line.start}
            end={line.target}
            edit="both"
            tall
            color={epic.color || (epicColor[epic.state] ?? epicColor.planned)}
            share={epic.state === "done" ? 1 : line.total > 0 ? line.done / line.total : 0}
            late={late > 0}
            describedBy={KEYS_HINT_ID}
            label={
              <>
                {line.target !== undefined && formatDay(dayFromNumber(line.target))}
                {/* On a phone the names column has no room for the state, so it is written here. */}
                <span className="sm:hidden">
                  {line.target !== undefined && ", "}
                  {late > 0 ? t("timeline.stateLate", { state, late: t("due.late", { n: late }) }) : state}
                </span>
              </>
            }
            onChange={(next) => setEpicDates(epic, next)}
            readOnly={readOnly}
          />
        ) : (
          <TrackNote>
            {t("timeline.noDates")}
            {!readOnly && (
              <button
                type="button"
                className={ghostButton}
                onClick={() => setEpicDates(epic, { start: today, end: today + 13 })}
              >
                <Plus className="size-3" aria-hidden />
                {t("timeline.setDates")}
              </button>
            )}
          </TrackNote>
        )}
        {line.milestones.map(({ milestone, day }) => (
          <Diamond
            key={milestone.id}
            milestone={milestone}
            day={day}
            scale={scale}
            next={milestone.id === line.next}
            readOnly={readOnly}
          />
        ))}
      </div>
    </div>
  );
}

/**
 * A milestone: a diamond on its day, named on hover and focus. It is
 * dragged, or moved with the arrow keys, to change its date, as a bar is.
 */
function Diamond({
  milestone,
  day,
  scale,
  next,
  readOnly,
}: {
  milestone: Milestone;
  day: number;
  scale: Scale;
  next: boolean;
  readOnly: boolean;
}) {
  const { draft, down, pointer, keys } = useDayDrag({
    base: { s: day, e: day },
    has: { start: true, end: true },
    dayW: scale.dayW,
    readOnly,
    // A milestone has one date: every gesture moves it.
    modeFor: () => "move",
    onDone: ({ range }) => range.s !== day && updateMilestone(milestone, { target_on: dayFromNumber(range.s) }),
  });
  const shown = draft?.range.s ?? day;
  const when = formatDay(dayFromNumber(shown));
  const label = t(next ? "timeline.nextMilestoneMark" : "timeline.milestoneMark", { name: milestone.name, day: when });
  return (
    <span
      data-drag
      className={cx("absolute top-1/2 -translate-x-1/2 -translate-y-1/2", draft ? "z-[3]" : "z-[1]")}
      style={{ left: xOf(scale, shown) + scale.dayW / 2 }}
    >
      <Tooltip label={label} side="top">
        <span
          // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- a diamond dragged along the days, with its own keys; an <input type=range> cannot be
          role="slider"
          tabIndex={0}
          aria-label={label}
          aria-orientation="horizontal"
          aria-valuemin={scale.start}
          aria-valuemax={scale.end}
          aria-valuenow={shown}
          aria-valuetext={when}
          aria-readonly={readOnly || undefined}
          aria-describedby={KEYS_HINT_ID}
          {...keys}
          onPointerDown={(e) => down(e, "move")}
          {...pointer}
          className={cx(
            "flex h-5 items-center justify-center rounded-full outline-offset-1",
            !readOnly && "cursor-grab touch-none active:cursor-grabbing",
          )}
          // No wider than a day: zoomed out to months, the diamonds of milestones a day apart overlap, and each
          // press goes to the one whose day it is on.
          style={{ width: Math.min(DIAMOND_TARGET, scale.dayW) }}
        >
          <span
            className={cx(
              "pointer-events-none shrink-0 rotate-45 rounded-[2px] ring-2 ring-surface",
              next ? "size-3 bg-accent" : "size-2.5 bg-ink",
              draft && "ring-accent/40",
            )}
          />
        </span>
      </Tooltip>
      {draft && (
        <span className="pointer-events-none absolute top-1/2 left-full ml-1 -translate-y-1/2 rounded-xs bg-inverse px-1.5 py-0.5 text-2xs font-medium whitespace-nowrap text-inverse-ink tnum">
          {when}
        </span>
      )}
    </span>
  );
}

interface TaskProps {
  line: TaskLine;
  scale: Scale;
  today: number;
}

export function TaskLineRow({ line, scale, today }: TaskProps) {
  const { task, category } = line;
  const link = useTaskLink(task);
  const readOnly = !useCan().editTask(task);
  const closed = isClosedCategory(category);
  const late = closed ? 0 : lateBy(line.due);

  return (
    <div className={cx(row, "group/row")} style={{ width: `calc(var(--tl-left) + ${widthOf(scale)}px)` }}>
      <div className={cx(nameCell, "pl-9 max-sm:pl-3")}>
        <StatusIcon category={category} title={t(`category.${category}` as "category.done")} />
        <span className="min-w-14 shrink-0 whitespace-nowrap text-xs text-ink-3 tnum max-lg:hidden">{task.key}</span>
        <Link
          {...link}
          title={`${task.key} ${task.title}`}
          className={cx("min-w-0 flex-1 truncate underline-offset-2 hover:underline", closed && "text-ink-2")}
        >
          {task.title}
        </Link>
        {late > 0 && (
          <span className="shrink-0 text-xs font-medium text-danger tnum max-sm:hidden">
            {t("due.late", { n: late })}
          </span>
        )}
      </div>
      <div className="relative" style={{ width: widthOf(scale) }}>
        {line.due !== undefined ? (
          <Bar
            name={t("timeline.bar.task", { key: task.key, title: task.title })}
            scale={scale}
            start={line.start}
            end={line.due}
            edit="end"
            color={taskColor[category]}
            late={late > 0}
            describedBy={KEYS_HINT_ID}
            label={
              <>
                {formatDay(dayFromNumber(line.due))}
                {late > 0 && <span className="sm:hidden">, {t("due.late", { n: late })}</span>}
              </>
            }
            onChange={(next) => next.end !== undefined && setDue([task], dayFromNumber(next.end))}
            readOnly={readOnly}
          />
        ) : (
          <TrackNote>
            {t("timeline.noDue")}
            {!closed && !readOnly && (
              <button
                type="button"
                className={cx(
                  ghostButton,
                  "opacity-0 group-hover/row:opacity-100 focus-visible:opacity-100 [@media(pointer:coarse)]:opacity-100",
                )}
                onClick={() => setDue([task], dayFromNumber(today + 7))}
              >
                <Plus className="size-3" aria-hidden />
                {t("timeline.setDue")}
              </button>
            )}
          </TrackNote>
        )}
      </div>
    </div>
  );
}

/** The line under an open epic that has no tasks, and the heading over the tasks that have no epic. */
export function NoteRow({ scale, children, strong }: { scale: Scale; children: React.ReactNode; strong?: boolean }) {
  return (
    <div className={row} style={{ width: `calc(var(--tl-left) + ${widthOf(scale)}px)` }}>
      <div className={cx(nameCell, strong ? "pl-1 font-medium" : "pl-9 text-xs text-ink-3 max-sm:pl-3")}>
        {children}
      </div>
      <div style={{ width: widthOf(scale) }} />
    </div>
  );
}
