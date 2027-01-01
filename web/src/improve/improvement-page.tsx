// One improvement on a page of its own, from its first question to its
// result: while it is prepared, what happens and what its person is asked;
// while it runs, how far it came, every try on a chart and in a list; once
// it ended, what it gained and what becomes of it.

import { useRef, useState } from "react";
import { ChevronLeft } from "lucide-react";
import { Link, useParams } from "react-router";
import { useCan } from "@/data/access";
import { useMember, useProjectByKey, useSlug } from "@/data/selectors";
import { useTaskDetail } from "@/data/task-detail";
import { nameOf } from "@/decisions/data";
import { ChangeDialog } from "@/improve/change-dialog";
import {
  type Facts,
  type Improving,
  measureOf,
  stopImproving,
  useImprovements,
  useStanding,
  useTries,
} from "@/improve/data";
import { AlwaysTrue, Script } from "@/improve/measure-facts";
import { Preparing } from "@/improve/preparing";
import { Outcome } from "@/improve/outcome";
import { Progress, UnderWay } from "@/improve/progress";
import { StandingBadge } from "@/improve/standing-badge";
import { MarksKey, TriesChart } from "@/improve/tries-chart";
import { TriesList, tryRowId } from "@/improve/tries-list";
import { Waiting } from "@/improve/waiting";
import { PageBar } from "@/insights/ui/panel";
import { t } from "@/lib/i18n";
import { usePageTitle } from "@/lib/ui-state";
import { useEscapeBack } from "@/nav/escape-back";
import { useTaskLink } from "@/nav/task-link";
import type { Project } from "@/types/core";
import { Avatar } from "@/ui/avatar";
import { Button } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm-dialog";
import { NotFoundPage } from "@/ui/not-found";

export function ImprovementPage() {
  const { key, task } = useParams();
  const project = useProjectByKey(key);
  const of = useImprovements(project?.id ?? "").find((one) => one.task.key === task?.toUpperCase());
  return project && of ? <View key={of.imp.id} project={project} of={of} /> : <NotFoundPage />;
}

type Asking = "change" | "stop" | null;

function View({ project, of }: { project: Project; of: Improving }) {
  const { imp, task } = of;
  usePageTitle(task.title);
  useTaskDetail(task.id); // what is said on its questions, and how far its review is
  const slug = useSlug();
  const list = `/${slug}/p/${project.key}/improvements`;
  useEscapeBack(list);
  const facts = useStanding()(of);
  const agent = useMember(task.assignee_id);
  const may = useCan().edit(project.id);
  const link = useTaskLink(task);
  const [asking, setAsking] = useState<Asking>(null);
  const begun = !!imp.measure;
  const before = imp.state === "preparing" || imp.state === "asked";

  return (
    <div className="flex h-full flex-col">
      <PageBar>
        <Link
          to={list}
          className="flex h-7 items-center gap-1 rounded-md pr-2 pl-1 text-sm text-ink-2 hover:bg-hover hover:text-ink"
        >
          <ChevronLeft className="size-4" aria-hidden />
          {t("nav.improvements")}
        </Link>
        <span className="flex-1" />
        {may && imp.state === "running" && <Button onClick={() => setAsking("change")}>{t("improve.change")}</Button>}
        {may && (before || imp.state === "running") && (
          <Button onClick={() => setAsking("stop")}>{t(before ? "improve.cancel" : "improve.stop")}</Button>
        )}
      </PageBar>
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto flex max-w-5xl flex-col gap-6 px-4 pt-5 pb-16 md:px-8">
          <header className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
            <h1 className="min-w-0 text-lg font-semibold tracking-tight [overflow-wrap:anywhere]">{task.title}</h1>
            <StandingBadge imp={imp} facts={facts} />
            <span className="flex items-center gap-1.5 text-xs text-ink-2">
              <Avatar member={agent} size="xs" />
              {nameOf(agent, t("common.someone"))}
            </span>
            <Link {...link} className="text-xs text-ink-2 underline-offset-2 hover:text-ink hover:underline">
              {t("improve.seeWork")}
            </Link>
          </header>
          {begun ? <Running of={of} facts={facts} /> : before && <Preparing of={of} facts={facts} />}
        </div>
      </div>
      {asking === "change" && <ChangeDialog of={of} onClose={() => setAsking(null)} />}
      <ConfirmDialog
        open={asking === "stop"}
        onOpenChange={(open) => !open && setAsking(null)}
        safe
        title={t(before ? "improve.cancelTitle" : "improve.stop.title")}
        body={t(before ? "improve.cancelBody" : "improve.stop.body")}
        confirm={t(before ? "improve.cancel" : "improve.stop")}
        cancel={t(before ? "improve.keep" : "improve.stop.keep")}
        onConfirm={() => stopImproving(imp)}
      />
    </div>
  );
}

function Running({ of, facts }: { of: Improving; facts: Facts }) {
  const { imp, task } = of;
  const tries = useTries(imp, task);
  const [open, setOpen] = useState<number | null>(null);
  const list = useRef<HTMLDivElement>(null);
  const measure = measureOf(imp);
  if (!measure) return null;
  const show = (n: number) => {
    setOpen(n);
    const row = list.current?.querySelector(`#${tryRowId(n)}`);
    const still = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    row?.scrollIntoView({ block: "center", behavior: still ? "auto" : "smooth" });
  };
  const ended = imp.state === "ended";
  return (
    <>
      {ended ? <Outcome of={of} tries={tries} facts={facts} /> : <Progress imp={imp} measure={measure} tries={tries} />}
      <Waiting of={of} facts={facts} />
      <div>
        <div className="mb-1 flex flex-wrap items-baseline justify-between gap-x-6 gap-y-1">
          <h2 className="text-sm font-semibold">{measure.what}</h2>
          <MarksKey />
        </div>
        <TriesChart
          imp={imp}
          measure={measure}
          tries={tries}
          working={imp.state === "running" && facts.standing === "working"}
          onOpen={show}
        />
      </div>
      {!ended && <UnderWay of={of} tries={tries} facts={facts} />}
      <div className="grid gap-x-10 gap-y-7 lg:grid-cols-[minmax(0,1fr)_17rem]">
        <section ref={list} aria-label={t("improve.tries.title")}>
          <h2 className="mb-1.5 text-sm font-semibold">{t("improve.tries.title")}</h2>
          <TriesList imp={imp} measure={measure} tries={tries} open={open} onOpen={setOpen} />
        </section>
        <section aria-label={t("improve.always")} className="flex flex-col gap-3">
          <h2 className="text-sm font-semibold">{t("improve.always")}</h2>
          <AlwaysTrue measure={measure} />
          <Script measure={measure} />
        </section>
      </div>
    </>
  );
}
