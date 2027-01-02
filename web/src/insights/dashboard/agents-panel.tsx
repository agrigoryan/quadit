// Agents at a glance: who is working on what, and who waits on whom.

import { Link } from "react-router";
import { t } from "@/lib/i18n";
import { useLookupEvenIfGone, useSlug, useTaskByKeyEvenIfGone } from "@/data/selectors";
import type { Member } from "@/types/core";
import { useMembersByHandle } from "@/insights/members-by-handle";
import type { AgentState } from "@/types/dashboard";
import { UnlessNotReady } from "@/insights/agents/sign-in";
import { AgentStateChip } from "@/insights/ui/agent-state";
import { Panel, PanelEmpty } from "@/insights/ui/panel";
import { useTaskLink } from "@/nav/task-link";
import { Avatar } from "@/ui/avatar";

function TaskRef({ taskKey, title }: { taskKey: string; title?: string }) {
  const link = useTaskLink({ key: taskKey });
  // The server names the task; its title is shown even if it has since been archived or trashed.
  const task = useTaskByKeyEvenIfGone(taskKey);
  return (
    <Link {...link} className="min-w-0 truncate text-ink-2 underline-offset-2 hover:text-ink hover:underline">
      <span className="tnum">{taskKey}</span> {title || task?.title}
    </Link>
  );
}

/** One line of plain words for what the agent is doing. */
function Doing({ agent }: { agent: AgentState }) {
  if (agent.state === "working") {
    return agent.task ? (
      <TaskRef taskKey={agent.task} title={agent.doing} />
    ) : (
      <span className="truncate text-ink-2">{agent.doing}</span>
    );
  }
  if (agent.state === "waiting")
    return <span className="truncate text-ink-2">{t("dash.agents.waitsOn", { who: agent.waits_on ?? "" })}</span>;
  if (agent.state === "has_work")
    return <span className="truncate text-ink-2">{t("dash.agents.queue", { n: agent.waiting_on_it })}</span>;
  return (
    <span className="truncate text-ink-3">
      {agent.open_tasks > 0 ? t("dash.agents.open", { n: agent.open_tasks }) : t("dash.agents.nothing")}
    </span>
  );
}

function Row({ agent, member }: { agent: AgentState; member: Member | undefined }) {
  return (
    <li className="border-b border-line/70 py-2 pr-4 pl-4">
      <div className="flex min-w-0 items-center gap-2 text-sm">
        <Avatar member={member} size="md" />
        <span className="shrink-0 font-medium">{agent.name}</span>
        {member ? (
          <UnlessNotReady agent={member}>
            <AgentStateChip state={agent.state} />
          </UnlessNotReady>
        ) : (
          <AgentStateChip state={agent.state} />
        )}
        <span className="min-w-0 flex-1 truncate">
          <Doing agent={agent} />
        </span>
      </div>
    </li>
  );
}

export function AgentsPanel({ agents, className }: { agents: AgentState[]; className?: string }) {
  const slug = useSlug();
  // The server names the agents; one since removed is still found by id.
  const members = useLookupEvenIfGone("members");
  const byHandle = useMembersByHandle();
  const memberOf = (a: AgentState) => members[a.user_id] ?? byHandle(a.handle);
  return (
    <Panel
      title={t("nav.agents")}
      action={
        <Link
          to={`/${slug}/agents`}
          className="text-xs font-medium text-accent-text underline-offset-2 hover:underline"
        >
          {t("dash.agents.all")}
        </Link>
      }
      className={className}
      flush
    >
      {agents.length === 0 ? (
        <PanelEmpty>{t("dash.agents.empty")}</PanelEmpty>
      ) : (
        <ul className="border-t border-line/70">
          {agents.map((agent) => (
            <Row key={agent.user_id} agent={agent} member={memberOf(agent)} />
          ))}
        </ul>
      )}
    </Panel>
  );
}
