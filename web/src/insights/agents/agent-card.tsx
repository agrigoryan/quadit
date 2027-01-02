// One agent, as a card, read in this order: who it is, and whether it is
// suspended; then, below a line, what it works on, what waits on it, and its
// runs, the open ones first, a queued one saying why it waits. A small menu
// has the rest.

import { useState } from "react";
import { MoreHorizontal, Settings2, Trash2 } from "lucide-react";
import { Link, useNavigate } from "react-router";
import { t } from "@/lib/i18n";
import { ago, exact, parseWhen, timeOfDay } from "@/lib/time";
import type { Member } from "@/types/core";
import { isOpenRun, type Run, type WaitsFor } from "@/types/runs";
import { useCan } from "@/data/access";
import { useChatNames } from "@/data/chat-name";
import { useLookup } from "@/data/selectors";
import { isChat, type TaskOrChat, taskOwner, useThreadTaskOrChat } from "@/data/threads";
import { count } from "@/lib/amounts";
import type { AgentState } from "@/types/dashboard";
import type { Claim } from "@/types/agents";
import { UnlessNotReady } from "@/insights/agents/sign-in";
import { AgentStateChip } from "@/insights/ui/agent-state";
import { Badge } from "@/ui/badge";
import type { AgentWork } from "@/insights/agents/agent-data";
import { RunRow, StopRun } from "@/insights/agents/run-row";
import { shownState } from "@/insights/agents/run-state";
import { stateWord } from "@/insights/agents/run-words";
import { useSettingsBase } from "@/settings/base";
import { RemoveAgentDialog } from "@/settings/agents/remove-agent";
import { useParentLink } from "@/nav/task-link";
import { Avatar } from "@/ui/avatar";
import { IconButton } from "@/ui/button";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/ui/menu";
import { DecisionMark, StatusIcon } from "@/ui/icons";
import { lastActionWords } from "@/ui/last-action";

const SHOWN = 4;
const label = "text-xs font-medium text-ink-2";

/** A task named in a sentence: its key and title, opening its panel. */
function TaskRef({ task, text }: { task: TaskOrChat; text?: string }) {
  const link = useParentLink(task);
  const chatName = useChatNames();
  // A chat is named by whose it is: its key is no task's.
  return (
    <Link {...link} className="min-w-0 truncate underline-offset-2 hover:underline">
      {isChat(task) ? (
        t("chats.inChat", { title: chatName(task.row) })
      ) : (
        <>
          <span className="mr-1.5 text-xs text-ink-3 tnum">{task.row.key}</span>
          {text ?? task.row.title}
        </>
      )}
    </Link>
  );
}

/** What the agent has in hand: an open run, a task it holds, or why it has neither. */
function Doing({
  state,
  work,
  running,
  waits,
  now,
}: {
  state: AgentState | undefined;
  work: AgentWork;
  running: Run | undefined;
  /** Why that run waits, as the server last said. */
  waits: WaitsFor | undefined;
  now: number;
}) {
  const held = work.held.filter((task) => (task.lease_until ?? 0) > now);
  // The task an open run is on is named even if it has since been archived or trashed.
  const runTask = useThreadTaskOrChat(running?.thread_id);
  const lines: React.ReactNode[] = [];
  if (running && runTask) {
    lines.push(
      <p key="run" className="flex min-w-0 items-baseline gap-1.5">
        <span className="shrink-0 text-xs font-medium text-ink-2">{stateWord(shownState(running, waits))}</span>
        <TaskRef task={runTask} />
        <span className="ml-auto shrink-0 self-center">
          <StopRun run={running} />
        </span>
      </p>,
    );
  }
  for (const task of held) {
    if (task.id === runTask?.row.id) continue;
    lines.push(
      <p key={task.id} className="flex min-w-0 items-baseline gap-1.5">
        <TaskRef task={taskOwner(task)} />
        <span className="shrink-0 text-xs text-ink-3 tnum" title={exact(task.lease_until ?? 0)}>
          {t("agents.holdsUntil", { time: timeOfDay(task.lease_until ?? 0) })}
        </span>
      </p>,
    );
  }
  if (lines.length === 0) {
    const text =
      state?.state === "waiting" && state.waits_on
        ? t("agents.doing.waiting", { who: state.waits_on })
        : state?.state === "has_work"
          ? t("agents.doing.hasWork", { n: state.waiting_on_it })
          : state?.state === "working" && state.task
            ? t("agents.doing.working", { task: state.task })
            : t("agents.doing.idle", { n: state?.open_tasks ?? 0 });
    lines.push(
      <p key="none" className="text-ink-2">
        {text}
      </p>,
    );
  }
  return <div className="flex flex-col gap-0.5 text-sm">{lines}</div>;
}

/** Tasks handed to the agent and questions asked of it, oldest first. */
function WaitsOnIt({ work, now }: { work: AgentWork; now: number }) {
  const [all, setAll] = useState(false);
  const statuses = useLookup("statuses");
  const rows = [
    ...work.asked.map(({ decision, task }) => ({
      id: decision.id,
      at: decision.created_at,
      task,
      question: decision.question,
    })),
    ...work.waiting.map((task) => ({
      id: task.id,
      at: task.updated_at,
      task: taskOwner(task),
      question: undefined as string | undefined,
    })),
  ];
  if (rows.length === 0) return <p className="text-sm text-ink-3">{t("agents.waits.none")}</p>;
  const shown = all ? rows : rows.slice(0, SHOWN);
  return (
    <ul className="flex flex-col text-sm">
      {shown.map((row) => (
        <li key={row.id} className="flex min-h-6 min-w-0 items-center gap-1.5 max-md:min-h-8">
          <span className="flex size-4 shrink-0 items-center justify-center">
            {row.question ? (
              <DecisionMark mine={false} title={t("agents.waits.question")} />
            ) : (
              <StatusIcon
                category={(row.task.kind === "task" && statuses[row.task.row.status_id]?.category) || "unstarted"}
              />
            )}
          </span>
          <TaskRef task={row.task} text={row.question} />
          <span className="flex-1" />
          <span className="shrink-0 text-xs text-ink-3 tnum" title={exact(row.at)}>
            {ago(row.at, now)}
          </span>
        </li>
      ))}
      {rows.length > SHOWN && (
        <li>
          <button
            type="button"
            onClick={() => setAll(!all)}
            className="h-6 text-xs text-accent-text underline-offset-2 hover:underline max-md:h-8"
          >
            {all ? t("agents.showLess") : t("agents.showMore", { n: rows.length - SHOWN })}
          </button>
        </li>
      )}
    </ul>
  );
}

/** The card's menu: the agent's settings; removing it, for an admin. */
function CardMenu({ member }: { member: Member }) {
  const can = useCan();
  const settings = useSettingsBase();
  const navigate = useNavigate();
  const [removing, setRemoving] = useState(false);
  return (
    <>
      <Menu>
        <MenuTrigger asChild>
          <IconButton label={t("agents.card.more", { name: member.name })} size="sm" className="-mr-1 max-md:size-8">
            <MoreHorizontal className="size-3.5" />
          </IconButton>
        </MenuTrigger>
        <MenuContent align="end">
          <MenuItem icon={<Settings2 />} onSelect={() => void navigate(`${settings}/agents/${member.handle}`)}>
            {t("agents.card.settings")}
          </MenuItem>
          {can.administer && (
            <MenuItem danger icon={<Trash2 />} onSelect={() => setRemoving(true)}>
              {t("agent.remove")}
            </MenuItem>
          )}
        </MenuContent>
      </Menu>
      <RemoveAgentDialog agent={member} open={removing} onOpenChange={setRemoving} />
    </>
  );
}

interface Props {
  member: Member;
  /** From the server; missing until the first answer arrives. */
  state: AgentState | undefined;
  work: AgentWork;
  /** Its runs, newest first. */
  runs: Run[];
  /** Why each queued run waits, by run id, as the server last said. */
  waitsFor: Record<string, WaitsFor>;
  /** Names of the shared resources its claims are on. */
  resourceNames: Record<string, string>;
  now: number;
}

function claimLine(claim: Claim, name: string): string {
  if (claim.state === "holding") return t("agents.claim.holding", { name, time: timeOfDay(claim.lease_until ?? 0) });
  return t("agents.claim.waiting", { name });
}

export function AgentCard({ member, state, work, runs, waitsFor, resourceNames, now }: Props) {
  const [allRuns, setAllRuns] = useState(false);
  const settings = useSettingsBase();
  const running = runs.find(isOpenRun);
  const waits = work.asked.length + work.waiting.length;
  // Every open run, then the last few that ended.
  const open = runs.filter(isOpenRun);
  const ended = runs.filter((run) => !isOpenRun(run));
  const shown = [...open, ...(allRuns ? ended : ended.slice(0, Math.max(SHOWN - open.length, 0)))];
  const more = open.length + ended.length - shown.length;
  const seen = parseWhen(state?.last_seen);
  const did = seen > 0 ? lastActionWords(state?.last_action) : "";
  // The run in hand has its Stop above, in what the agent works on, when that is shown.
  const runTask = useThreadTaskOrChat(running?.thread_id);
  const stopAbove = !member.suspended_at && !!running && !!runTask;
  return (
    <article
      aria-label={member.name}
      className="flex min-w-0 flex-col gap-3 border-r border-b border-line bg-surface p-4"
    >
      {/* Who it is. */}
      <header className="flex min-w-0 items-start gap-3">
        <Avatar member={member} size="lg" className="mt-0.5" />
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-2">
            <h3 className="min-w-0 flex-1 truncate text-base leading-5 font-semibold">
              <Link to={`${settings}/agents/${member.handle}`} className="underline-offset-2 hover:underline">
                {member.name}
              </Link>
            </h3>
            <CardMenu member={member} />
          </div>
          <p className="flex items-center gap-2 text-xs text-ink-3">
            @{member.handle}
            {!!member.suspended_at && <Badge tone="wait">{t("agents.suspended")}</Badge>}
          </p>
          {member.title && <p className="truncate text-xs text-ink-2">{member.title}</p>}
        </div>
      </header>

      {/* What it works on, below the line. */}
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 border-t border-line pt-3 text-xs text-ink-3">
        {state && (
          <UnlessNotReady agent={member}>
            <AgentStateChip state={state.state} />
          </UnlessNotReady>
        )}
        {/* Said only from the server's reading: none comes for a suspended agent. */}
        {state && (
          <span className="min-w-0 truncate" title={seen ? exact(seen) : undefined}>
            {seen ? t("agents.lastActed", { when: ago(seen, now) }) : t("agents.neverActed")}
            {did && <span className="text-ink-2"> · {did}</span>}
          </span>
        )}
      </div>
      {member.suspended_at ? (
        <p className="text-sm text-ink-2">{t("agents.suspendedNote")}</p>
      ) : (
        <Doing state={state} work={work} running={running} waits={running && waitsFor[running.id]} now={now} />
      )}
      {work.claims.length > 0 && (
        <ul className="-mt-2 text-xs text-ink-2">
          {work.claims.map((c) => (
            <li key={c.id}>{claimLine(c, resourceNames[c.resource_id] ?? "")}</li>
          ))}
        </ul>
      )}

      <section>
        <h4 className={label}>
          {t("agents.waits")}
          {waits > 0 && <span className="ml-1.5 font-normal text-ink-3 tnum">{count(waits)}</span>}
        </h4>
        <WaitsOnIt work={work} now={now} />
      </section>

      <section>
        <h4 className={label}>{t("agents.runs")}</h4>
        {runs.length === 0 ? (
          <p className="text-sm text-ink-3">{t("agents.runs.none")}</p>
        ) : (
          <ul>
            {shown.map((run) => (
              // The run in hand has its Stop above when that is shown; any other open run keeps its own here.
              <RunRow
                key={run.id}
                run={run}
                now={now}
                waits={waitsFor[run.id]}
                showTask
                noStop={stopAbove && run.id === running?.id}
              />
            ))}
          </ul>
        )}
        {(more > 0 || allRuns) && (
          <button
            type="button"
            onClick={() => setAllRuns(!allRuns)}
            className="h-6 text-xs text-accent-text underline-offset-2 hover:underline max-md:h-8"
          >
            {allRuns ? t("agents.showLess") : t("agents.showMore", { n: more })}
          </button>
        )}
      </section>
    </article>
  );
}
