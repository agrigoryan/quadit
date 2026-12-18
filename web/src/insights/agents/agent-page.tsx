// An agent's own page, at /:ws/agents/:handle: a place to act with it. Top
// to bottom: who it is, with turning it off or on (for an admin, as its
// settings do) and the way to its settings (unchanged, under Settings);
// the new chat's box with this agent fixed (chats/new-chat.tsx), in the
// project of the reader's last chat with it; what it runs now, each run
// with the task or chat it is on and its Stop; its chats (the chat list
// with the agent fixed, chats/chats-page.tsx); and the tasks it has, open
// ones first. Everything but its chats is read from the copy.

import { useMemo, useState } from "react";
import { Settings2 } from "lucide-react";
import { Link, useParams } from "react-router";
import { ChatList } from "@/chats/chats-page";
import { NewChat } from "@/chats/new-chat";
import { useCan } from "@/data/access";
import { useNow } from "@/data/live";
import { mutate, send } from "@/data/mutate";
import { useLookup, useMe, useMembers, useProjects, useRows } from "@/data/selectors";
import { RunRow } from "@/insights/agents/run-row";
import { t } from "@/lib/i18n";
import { usePageTitle } from "@/lib/ui-state";
import { useTaskLink } from "@/nav/task-link";
import { useSettingsBase } from "@/settings/base";
import { isOpenCategory, type Member, type Task } from "@/types/core";
import { isOpenRun } from "@/types/runs";
import { Avatar } from "@/ui/avatar";
import { Badge } from "@/ui/badge";
import { Button, buttonLook } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm-dialog";
import { StatusIcon } from "@/ui/icons";
import { NotFoundPage } from "@/ui/not-found";

/** How many of its tasks are listed before "Show all". */
const TASKS_SHOWN = 20;

export function AgentPage() {
  const handle = useParams().handle?.replace(/^@/, "");
  const agent = useMembers().find((m) => m.kind === "agent" && m.handle === handle);
  return agent ? <Agent agent={agent} /> : <NotFoundPage />;
}

function Heading({ children, count }: { children: string; count?: number }) {
  return (
    <h2 className="flex items-baseline gap-2 border-b border-line px-4 py-2 text-sm font-semibold">
      {children}
      {!!count && <span className="text-xs font-normal text-ink-3 tnum">{count}</span>}
    </h2>
  );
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

/** The project of the reader's last chat with the agent: the new chat starts there. */
function useLastProjectWith(agent: Member): string | null {
  const me = useMe().user_id;
  const chats = useRows("chats");
  const projects = useProjects();
  return useMemo(() => {
    let last: { project_id: string; activity_seq: number } | undefined;
    for (const c of chats)
      if (c.agent_id === agent.user_id && c.created_by === me && (!last || c.activity_seq > last.activity_seq))
        last = c;
    return projects.find((p) => p.id === last?.project_id)?.key ?? null;
  }, [chats, projects, agent.user_id, me]);
}

function TaskLine({ task }: { task: Task }) {
  const link = useTaskLink(task);
  const status = useLookup("statuses")[task.status_id];
  return (
    <li>
      <Link {...link} className="flex min-h-9 items-center gap-2.5 px-4 py-1.5 text-sm hover:bg-hover">
        {status && <StatusIcon category={status.category} title={status.name} className="shrink-0" />}
        <span className="shrink-0 text-xs text-ink-3 tnum">{task.key}</span>
        <span className="min-w-0 flex-1 truncate">{task.title}</span>
        {status && <span className="shrink-0 text-xs text-ink-3">{status.name}</span>}
      </Link>
    </li>
  );
}

/** The tasks it has: open ones first, then the rest, each by newest first. */
function Tasks({ agent }: { agent: Member }) {
  const tasks = useRows("tasks");
  const statuses = useLookup("statuses");
  const [all, setAll] = useState(false);
  const mine = useMemo(() => {
    const open = (task: Task) => isOpenCategory(statuses[task.status_id]?.category);
    return tasks
      .filter((task) => task.assignee_id === agent.user_id)
      .sort((a, b) => Number(open(b)) - Number(open(a)) || b.number - a.number);
  }, [tasks, statuses, agent.user_id]);
  const openCount = mine.filter((task) => isOpenCategory(statuses[task.status_id]?.category)).length;
  const shown = all ? mine : mine.slice(0, TASKS_SHOWN);
  return (
    <section aria-labelledby="agent-tasks">
      <div id="agent-tasks">
        <Heading count={openCount}>{t("agents.page.tasks")}</Heading>
      </div>
      {mine.length === 0 ? (
        <p className="px-4 py-3 text-sm text-ink-3">{t("agents.page.noTasks")}</p>
      ) : (
        <ul>
          {shown.map((task) => (
            <TaskLine key={task.id} task={task} />
          ))}
        </ul>
      )}
      {mine.length > TASKS_SHOWN && (
        <button
          type="button"
          onClick={() => setAll(!all)}
          className="px-4 py-2 text-xs text-accent-text underline-offset-2 hover:underline"
        >
          {all ? t("agents.showLess") : t("agents.showMore", { n: mine.length - TASKS_SHOWN })}
        </button>
      )}
    </section>
  );
}

/** What it runs now: each open run, with what it is on and its Stop. */
function RunningNow({ agent }: { agent: Member }) {
  const runs = useRows("runs");
  const now = useNow(15_000);
  const open = useMemo(
    () =>
      runs
        .filter((run) => run.agent_id === agent.user_id && isOpenRun(run))
        .sort((a, b) => b.requested_at - a.requested_at),
    [runs, agent.user_id],
  );
  return (
    <section aria-labelledby="agent-running">
      <div id="agent-running">
        <Heading count={open.length}>{t("agents.page.running")}</Heading>
      </div>
      {open.length === 0 ? (
        <p className="px-4 py-3 text-sm text-ink-3">{t("agents.page.notRunning")}</p>
      ) : (
        <ul className="px-4">
          {open.map((run) => (
            <RunRow key={run.id} run={run} now={now} showTask />
          ))}
        </ul>
      )}
    </section>
  );
}

function Agent({ agent }: { agent: Member }) {
  usePageTitle(agent.name);
  const settings = useSettingsBase();
  const project = useLastProjectWith(agent);
  return (
    <div className="h-full overflow-y-auto pb-10">
      <header className="flex flex-wrap items-center gap-3 border-b border-line px-4 py-3">
        <Avatar member={agent} size="lg" />
        <div className="min-w-0 flex-1">
          <h1 className="flex min-w-0 items-center gap-2 text-base font-semibold">
            <span className="truncate">{agent.name}</span>
            {!!agent.suspended_at && <Badge tone="wait">{t("agents.suspended")}</Badge>}
          </h1>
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
      {!agent.suspended_at && (
        <div className="border-b border-line bg-canvas">
          {/* Keyed by the agent: another agent's page starts from its own project and draft. */}
          <NewChat key={agent.user_id} agent={agent} askedProject={project} inline />
        </div>
      )}
      <RunningNow agent={agent} />
      <ChatList agent={agent} embedded />
      <Tasks agent={agent} />
    </div>
  );
}
