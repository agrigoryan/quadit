// A project's improvements: what gets better, how it went so far, and what
// is going on with each. Starting one begins here.

import { useState } from "react";
import { Plus, TrendingUp } from "lucide-react";
import { Link, useParams } from "react-router";
import { useCan } from "@/data/access";
import { useProjectByKey, useSlug } from "@/data/selectors";
import {
  type Facts,
  type Improving,
  measureOf,
  useImprovements,
  useStanding,
  useTriesHeld,
  wentFrom,
} from "@/improve/data";
import { amount, gainWords } from "@/improve/numbers";
import { Sparkline } from "@/improve/sparkline";
import { StandingBadge } from "@/improve/standing-badge";
import { StartDialog } from "@/improve/start-dialog";
import { improvementPath } from "@/insights/paths";
import { t } from "@/lib/i18n";
import { usePageTitle } from "@/lib/ui-state";
import { useAgentsFor } from "@/tasks/prompt-task";
import type { Project } from "@/types/core";
import type { Try } from "@/types/improve";
import { Button } from "@/ui/button";
import { EmptyState } from "@/ui/empty";
import { NotFoundPage } from "@/ui/not-found";

export function ImprovementsPage() {
  const project = useProjectByKey(useParams().key);
  return project ? <Improvements project={project} /> : <NotFoundPage />;
}

const NO_TRIES: Try[] = [];

function Improvements({ project }: { project: Project }) {
  usePageTitle(t("improve.pageTitle", { project: project.name }));
  const all = useImprovements(project.id);
  const tries = useTriesHeld();
  const standing = useStanding();
  const agents = useAgentsFor(project.id);
  const may = useCan().edit(project.id) && agents.length > 0;
  const [starting, setStarting] = useState(false);
  const start = (variant: "primary" | "secondary") =>
    may && (
      <Button variant={variant} onClick={() => setStarting(true)}>
        <Plus className="size-4" aria-hidden />
        {t("improve.new")}
      </Button>
    );

  return (
    <div className="flex h-full flex-col">
      {all.length > 0 && (
        <header className="flex h-11 shrink-0 items-center gap-3 border-b border-line pr-2 pl-4">
          <p className="flex-1 text-xs text-ink-2 tnum">{t("improve.count", { n: all.length })}</p>
          {start("secondary")}
        </header>
      )}
      {all.length === 0 ? (
        <EmptyState
          icon={<TrendingUp />}
          title={t("improve.empty")}
          hint={agents.length > 0 ? t("improve.emptyHint") : t("improve.noAgents")}
          action={start("primary")}
        />
      ) : (
        <ul className="min-h-0 flex-1 divide-y divide-line/70 overflow-y-auto border-line/70 pb-10">
          {all.map((one) => (
            <Row
              key={one.imp.id}
              of={one}
              project={project}
              tries={tries[one.imp.id] ?? NO_TRIES}
              facts={standing(one)}
            />
          ))}
        </ul>
      )}
      {starting && <StartDialog project={project} onClose={() => setStarting(false)} />}
    </div>
  );
}

function Row({ of, project, tries, facts }: { of: Improving; project: Project; tries: Try[]; facts: Facts }) {
  const { imp, task } = of;
  const slug = useSlug();
  const measure = measureOf(imp);
  const { was, now } = wentFrom(imp, tries);
  const words = measure && gainWords(measure, was, now);
  const over = imp.state === "ended";
  return (
    <li>
      <Link
        to={improvementPath(slug, project.key, task.key)}
        className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-5 gap-y-1 px-4 py-3 hover:bg-hover md:grid-cols-[minmax(0,1fr)_120px_11rem_9rem]"
      >
        <span className="min-w-0">
          <span className="block truncate text-sm font-medium">{task.title}</span>
          <span className="block truncate text-xs text-ink-2">{measure?.what ?? task.key}</span>
        </span>
        <span className="max-md:hidden">
          <Sparkline imp={imp} tries={tries} quiet={over} />
        </span>
        <span className="text-right text-sm tnum max-md:col-start-1 max-md:row-start-2 max-md:text-left">
          {words && <span className="block font-medium">{words}</span>}
          {was !== undefined && now !== undefined && (
            <span className="block text-xs text-ink-2">
              {words
                ? t("improve.fromTo", { from: amount(was, undefined), to: amount(now, measure?.unit) })
                : t("improve.nowAt", { amount: amount(now, measure?.unit) })}
            </span>
          )}
        </span>
        <span className="justify-self-end max-md:col-start-2 max-md:row-start-1">
          <StandingBadge imp={imp} facts={facts} />
        </span>
      </Link>
    </li>
  );
}
