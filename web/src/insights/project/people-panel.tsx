// Who works in a project: its lead, everyone an open task of it is given to
// or waits on, and the agents at work on it or listening to it. An agent
// shows its state as the agents page does.

import { useMemo } from "react";
import { Link } from "react-router";
import { t } from "@/lib/i18n";
import { useLiveTasks, useLookup, useSlug } from "@/data/selectors";
import { mayBeGivenWork } from "@/data/access";
import { hears, useFreshStates } from "@/data/listening";
import { AgentStateChip, isStranded, NotListening } from "@/insights/ui/agent-state";
import { Panel, PanelEmpty } from "@/insights/ui/panel";
import { isOpenCategory, type Member, type Project } from "@/types/core";
import type { AgentState } from "@/types/dashboard";
import { Avatar } from "@/ui/avatar";

interface Worker {
  member: Member;
  /** The project's open tasks given to them or waiting on them. */
  open: number;
  lead: boolean;
  /** For an agent: what it is doing in this project, its listening as this project hears it. */
  agent?: AgentState;
}

/**
 * The project's people and agents: the lead first, then whoever has the
 * most open tasks here. `agents` are the dashboard's, kept to this project.
 */
export function useWorkers(project: Project, agents: AgentState[] | undefined): Worker[] {
  const tasks = useLiveTasks();
  const statuses = useLookup("statuses");
  const members = useLookup("members");
  const fresh = useFreshStates();
  return useMemo(() => {
    const open = new Map<string, number>();
    const count = (id: string | undefined) => id && open.set(id, (open.get(id) ?? 0) + 1);
    for (const task of tasks) {
      if (task.project_id !== project.id || !isOpenCategory(statuses[task.status_id]?.category)) continue;
      count(task.assignee_id);
      if (task.waiting_on_id !== task.assignee_id) count(task.waiting_on_id);
    }
    // An agent's listening is whether something hears this project's work, not anything at all.
    const states = new Map(
      (agents ?? []).map((a) => {
        const state = fresh(a);
        return [a.user_id, { ...state, listening: hears(state, project.id) }];
      }),
    );
    const ids = new Set([...(project.lead_id ? [project.lead_id] : []), ...open.keys()]);
    // An agent with nothing given to it here still works here when it is busy here, or listens here and may work here.
    for (const state of states.values()) {
      const member = members[state.user_id];
      if (state.state !== "idle" || (state.listening && !!member && mayBeGivenWork(member, project.id)))
        ids.add(state.user_id);
    }
    const out: Worker[] = [];
    for (const id of ids) {
      const member = members[id];
      if (!member || member.suspended_at) continue;
      out.push({ member, open: open.get(id) ?? 0, lead: id === project.lead_id, agent: states.get(id) });
    }
    return out.sort(
      (a, b) => Number(b.lead) - Number(a.lead) || b.open - a.open || a.member.name.localeCompare(b.member.name),
    );
  }, [tasks, statuses, members, fresh, agents, project.id, project.lead_id]);
}

function Row({ worker }: { worker: Worker }) {
  const { member, agent } = worker;
  return (
    <li className="flex min-h-9 flex-wrap items-center gap-x-2 gap-y-1 border-b border-line/70 py-1.5 pr-4 pl-4 text-sm">
      <Avatar member={member} size="md" />
      <span className="min-w-0 truncate font-medium">{member.name}</span>
      {worker.lead && <span className="shrink-0 text-xs text-ink-3">{t("project.home.lead")}</span>}
      <span className="flex-1" />
      {agent && <AgentStateChip state={agent.state} />}
      {agent && (isStranded(agent) || !agent.listening) && <NotListening urgent={isStranded(agent)} />}
      {!agent && (
        <span className="shrink-0 text-xs text-ink-3 tnum">
          {worker.open > 0 ? t("project.home.openTasks", { n: worker.open }) : t("project.home.noOpenTasks")}
        </span>
      )}
    </li>
  );
}

export function PeoplePanel({ workers, className }: { workers: Worker[]; className?: string }) {
  const slug = useSlug();
  return (
    <Panel
      title={t("project.home.people")}
      action={
        workers.some((w) => w.agent) ? (
          <Link
            to={`/${slug}/agents`}
            className="text-xs font-medium text-accent-text underline-offset-2 hover:underline"
          >
            {t("dash.agents.all")}
          </Link>
        ) : undefined
      }
      className={className}
      flush
    >
      {workers.length === 0 ? (
        <PanelEmpty>{t("project.home.peopleEmpty")}</PanelEmpty>
      ) : (
        <ul className="border-t border-line/70">
          {workers.map((worker) => (
            <Row key={worker.member.user_id} worker={worker} />
          ))}
        </ul>
      )}
    </Panel>
  );
}
