// An epic in short, for the card that shows where a task names its epic
// (tasks/task-chips.tsx): its name, state, dates, how far along its tasks
// are, counted as the epics page counts them, and its lead.

import { t } from "@/lib/i18n";
import { formatDay } from "@/lib/time";
import { useMember } from "@/data/selectors";
import { useRestLoaded } from "@/data/store";
import type { Epic } from "@/types/core";
import { epicStateName, epicTones, useTallies } from "@/insights/plan/stats";
import { Progress } from "@/insights/ui/progress";
import { Avatar } from "@/ui/avatar";
import { Badge } from "@/ui/badge";
import { PriorityIcon } from "@/ui/icons";
import { EpicIcon } from "@/ui/epic-icon";
import { RestLoadingNote } from "@/ui/rest-note";

/** "Oct 20 to Dec 18", or the one date there is, or "" for none. */
export function epicDates(epic: Epic): string {
  if (epic.start_on && epic.target_on)
    return t("cycles.range", { from: formatDay(epic.start_on), to: formatDay(epic.target_on) });
  if (epic.target_on) return t("epics.target", { day: formatDay(epic.target_on) });
  if (epic.start_on) return t("epic.starts", { day: formatDay(epic.start_on) });
  return "";
}

export function EpicCard({ epic }: { epic: Epic }) {
  const lead = useMember(epic.lead_id);
  // Drawn only while the card is open, so counting every task here costs nothing the rest of the time.
  const tally = useTallies("epic_id")[epic.id];
  const done = tally?.done ?? 0;
  const total = tally?.total ?? 0;
  const restLoaded = useRestLoaded();
  const dates = epicDates(epic);
  return (
    <>
      <p className="flex items-start gap-1.5 text-sm leading-snug font-medium">
        <EpicIcon epic={epic} className="mt-0.5" />
        <span className="line-clamp-3 min-w-0">{epic.name}</span>
      </p>
      <div className="mt-2 flex items-center gap-2 text-xs text-ink-2">
        <Badge tone={epicTones[epic.state] ?? "neutral"}>{epicStateName(epic.state)}</Badge>
        {epic.priority > 0 && (
          <span className="flex shrink-0 items-center gap-1">
            <PriorityIcon priority={epic.priority} title="" />
            {t(`priority.${epic.priority}` as "priority.0")}
          </span>
        )}
        {dates && <span className="min-w-0 truncate tnum">{dates}</span>}
      </div>
      {/* Finished tasks arrive after the rest; a count without them would be wrong. */}
      {restLoaded ? (
        <div className="mt-2 flex items-center gap-2 text-xs text-ink-2">
          <span className="shrink-0 tnum">{t("ins.progress", { done, total })}</span>
          <Progress done={done} started={tally?.started} total={total} thin className="flex-1" />
        </div>
      ) : (
        <RestLoadingNote className="mt-2" />
      )}
      <div className="mt-2 flex min-w-0 items-center gap-1.5 text-xs text-ink-2">
        <Avatar member={lead} size="xs" />
        <span className="truncate">{lead?.name ?? t("epic.noLead")}</span>
      </div>
    </>
  );
}
