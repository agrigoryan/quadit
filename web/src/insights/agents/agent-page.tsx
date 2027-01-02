// An agent's own page, at /:ws/agents/:handle. Top to bottom: who it is,
// with turning it off or on (for an admin, as its settings do) and the way
// to its settings (under Settings); the questions it asks of the reader and
// the tasks it handed back, answered here; what it works on now, with Stop; what is queued and why it
// waits; what it finished last; and the way to all its tasks, project by
// project. A part with nothing in it is left out, but for what it works on:
// with nothing asked of the reader the page opens on that.

import { useCallback, useMemo, useState } from "react";
import { Settings2 } from "lucide-react";
import { Link, useParams } from "react-router";
import { useCan } from "@/data/access";
import { useNow } from "@/data/live";
import { mutate, send } from "@/data/mutate";
import { useLiveTasks, useLookup, useMembers, useProjects } from "@/data/selectors";
import { NeedsYou } from "@/insights/agents/needs-you";
import { PageSection } from "@/insights/agents/page-section";
import { ProgramNotice } from "@/insights/agents/sign-in";
import { NO_NEEDS, useNeeds } from "@/insights/agents/needs";
import { useRuns } from "@/insights/agents/run-data";
import { RecentlyFinished, UpNext, useOpenRuns, WorkingNow } from "@/insights/agents/run-sections";
import { t } from "@/lib/i18n";
import { usePageTitle } from "@/lib/ui-state";
import { useTasksPath } from "@/nav/tasks-path";
import { useSettingsBase } from "@/settings/base";
import { isOpenCategory, type Member } from "@/types/core";
import type { Run } from "@/types/runs";
import { Avatar } from "@/ui/avatar";
import { Badge } from "@/ui/badge";
import { Button, buttonLook } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm-dialog";
import { NotFoundPage } from "@/ui/not-found";
import { ProjectGlyph } from "@/ui/project-glyph";

export function AgentPage() {
  const handle = useParams().handle?.replace(/^@/, "");
  const agent = useMembers().find((m) => m.kind === "agent" && m.handle === handle);
  return agent ? <Agent key={agent.user_id} agent={agent} /> : <NotFoundPage />;
}

/** Turning it off (suspending it) and on again, for an admin: what its settings do, here too. */
function OnOff({ agent }: { agent: Member }) {
  const [asking, setAsking] = useState(false);
  if (!useCan().administer) return null;
  if (agent.suspended_at)
    return (
      <Button
        size="sm"
        onClick={() =>
          send({ type: "member.update", args: { id: agent.user_id, suspended: false } }, (tx) =>
            tx.patch("members", agent.user_id, { suspended_at: null }),
          )
        }
      >
        {t("agent.resume")}
      </Button>
    );
  return (
    <>
      <Button size="sm" onClick={() => setAsking(true)}>
        {t("agent.suspend")}
      </Button>
      <ConfirmDialog
        open={asking}
        onOpenChange={setAsking}
        title={t("agent.suspend.title", { name: agent.name })}
        body={t("agent.suspendLead")}
        confirm={t("members.suspend")}
        onConfirm={() =>
          mutate({ type: "member.update", args: { id: agent.user_id, suspended: true } }, undefined, { quiet: true })
        }
      />
    </>
  );
}

/**
 * The way to all its tasks: Tasks is a project's, so there is one link for
 * each project it has tasks in, to that project's Tasks kept to it, with
 * how many are open.
 */
function TasksLinks({ agent }: { agent: Member }) {
  const tasks = useLiveTasks();
  const statuses = useLookup("statuses");
  const projects = useProjects();
  const tasksPath = useTasksPath();
  const open = useMemo(() => {
    const out = new Map<string, number>();
    for (const task of tasks) {
      if (task.assignee_id !== agent.user_id) continue;
      const isOpen = isOpenCategory(statuses[task.status_id]?.category);
      out.set(task.project_id, (out.get(task.project_id) ?? 0) + Number(isOpen));
    }
    return out;
  }, [tasks, statuses, agent.user_id]);
  const its = projects.filter((project) => open.has(project.id));
  if (its.length === 0) return null;
  return (
    <PageSection title={t("agents.page.tasks")}>
      <ul className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
        {its.map((project) => (
          <li key={project.id}>
            <Link
              to={`${tasksPath(project)}?assignee=@${agent.handle}`}
              className="inline-flex items-center gap-1.5 text-accent-text underline-offset-2 hover:underline max-md:min-h-9"
            >
              <ProjectGlyph project={project} />
              {project.name}
              <span className="text-xs text-ink-2 tnum">
                {t("agents.page.openTasks", { n: open.get(project.id) ?? 0 })}
              </span>
            </Link>
          </li>
        ))}
      </ul>
    </PageSection>
  );
}

/** How many of its runs are read for what it finished last: several may be on one task. */
const RUNS_READ = 50;

function Agent({ agent }: { agent: Member }) {
  usePageTitle(agent.name);
  const settings = useSettingsBase();
  const needs = useNeeds().get(agent.user_id) ?? NO_NEEDS;
  const asking = useMemo(
    () =>
      new Set([
        ...needs.questions.map((q) => q.decision.thread_id),
        ...needs.reviews.map((task) => task.thread_id),
        ...needs.interrupted.map((cut) => cut.parent.row.thread_id),
      ]),
    [needs],
  );
  const its = useCallback((run: Run) => run.agent_id === agent.user_id, [agent.user_id]);
  const { runs, error } = useRuns(`agent=${agent.user_id}&limit=${RUNS_READ}`, its);
  const open = useOpenRuns(runs);
  const now = useNow(15_000);
  return (
    <div className="h-full overflow-y-auto pb-10">
      <header className="flex flex-wrap items-center gap-3 border-b border-line px-4 py-3">
        <Avatar member={agent} size="lg" />
        <div className="min-w-0 flex-1">
          {/* The top bar's heading names the page; this one leads its parts. */}
          <h2 className="flex min-w-0 items-center gap-2 text-base font-semibold">
            <span className="truncate">{agent.name}</span>
            {!!agent.suspended_at && <Badge tone="wait">{t("agents.suspended")}</Badge>}
          </h2>
          <p className="truncate text-xs text-ink-3">
            @{agent.handle}
            {agent.title && <span className="text-ink-2"> · {agent.title}</span>}
          </p>
        </div>
        <OnOff agent={agent} />
        <Link to={`${settings}/agents/${agent.handle}`} className={buttonLook("secondary", "sm")}>
          <Settings2 className="size-3.5" aria-hidden />
          {t("agents.card.settings")}
        </Link>
      </header>
      <div>
        <ProgramNotice agent={agent} className="border-b border-line px-4 py-3" />
        <NeedsYou needs={needs} />
        <WorkingNow open={open} now={now} />
        <UpNext open={open} agent={agent} now={now} />
        <RecentlyFinished runs={runs} agent={agent} asking={asking} now={now} />
        {error && (
          <p role="alert" className="px-4 py-2 text-xs text-danger">
            {t("ins.loadFailed", { why: error })}
          </p>
        )}
        <TasksLinks agent={agent} />
      </div>
    </div>
  );
}
