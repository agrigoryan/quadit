// A project's cycle under way: its dates, the days left and how far along
// its tasks are; or, without one, where to start one.

import { Link } from "react-router";
import { useCan } from "@/data/access";
import { useCycles, useSlug } from "@/data/selectors";
import { useRestLoaded } from "@/data/store";
import { t } from "@/lib/i18n";
import { daysUntil, formatDay, serverDay } from "@/lib/time";
import { projectPath } from "@/insights/paths";
import { cycleName, cyclePhase } from "@/insights/plan/cycle-page";
import { emptyTally, useTallies } from "@/insights/plan/stats";
import { Panel } from "@/insights/ui/panel";
import { Progress } from "@/insights/ui/progress";
import type { Project } from "@/types/core";
import { Badge } from "@/ui/badge";
import { RestLoadingNote } from "@/ui/rest-note";

const linkLook = "text-xs font-medium text-accent-text underline-offset-2 hover:underline";

export function CyclePanel({ project, className }: { project: Project; className?: string }) {
  const slug = useSlug();
  const can = useCan();
  const now = serverDay(); // a cycle's days are the server's
  const current = useCycles(project.id).find((c) => cyclePhase(c, now) === "current");
  const tally = useTallies("cycle_id")[current?.id ?? ""] ?? emptyTally();
  // Finished tasks arrive after the rest; a count without them would be wrong.
  const restLoaded = useRestLoaded();
  const cycles = `/${slug}/p/${project.key}/cycles`;
  const on = !!project.settings?.cycles;

  return (
    <Panel
      title={t("project.home.cycle")}
      action={
        on ? (
          <Link to={cycles} className={linkLook}>
            {t("project.home.allCycles")}
          </Link>
        ) : undefined
      }
      className={className}
    >
      {!on ? (
        <p className="text-sm text-ink-2">
          {t("project.home.cyclesOff")}{" "}
          {can.administer && (
            <Link to={`${projectPath(slug, project)}/settings/general`} className={linkLook}>
              {t("project.home.turnOnCycles")}
            </Link>
          )}
        </p>
      ) : !current ? (
        <p className="text-sm text-ink-2">{t("project.home.noCycle")}</p>
      ) : (
        <div className="flex flex-col gap-2">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <Link
              to={`${cycles}/${current.id}`}
              className="min-w-0 truncate text-sm font-medium underline-offset-2 hover:underline"
            >
              {cycleName(current)}
            </Link>
            <Badge tone="accent">{t("cycle.daysLeft", { n: daysUntil(current.ends_on, now) + 1 })}</Badge>
            <span className="flex-1" />
            <span className="text-xs text-ink-3 tnum">
              {t("cycles.range", { from: formatDay(current.starts_on), to: formatDay(current.ends_on) })}
            </span>
          </div>
          {restLoaded ? (
            <div className="flex items-center gap-3">
              <Progress done={tally.done} started={tally.started} total={tally.total} className="min-w-0 flex-1" />
              <span className="shrink-0 text-xs text-ink-2 tnum">
                {t("dash.epics.count", { done: tally.done, total: tally.total })}
                {project.settings?.estimates && (
                  <span className="text-ink-3">
                    {t("dash.epics.points", { done: tally.pointsDone, total: tally.points })}
                  </span>
                )}
              </span>
            </div>
          ) : (
            <RestLoadingNote />
          )}
        </div>
      )}
    </Panel>
  );
}
