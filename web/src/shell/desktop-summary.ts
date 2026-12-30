// What the desktop app's own windows (its menu-bar panel, quick capture)
// are told about the workspace this window shows: what waits on me (the
// questions asked of me with a button per option, the tasks that wait on
// me), the runs open now with Stop where I may stop them, the agents and
// what each is doing, and the projects a task can be made in. Each list is
// short (at most 10, and how many more). The app counts what waits on me
// for its menu-bar number, and holds the summary only while this window
// shows the workspace.

import { useEffect, useMemo, useRef } from "react";
import { type Access, can } from "@/data/access";
import { useAgentStates } from "@/data/agent-states";
import type { AgentState } from "@/types/dashboard";
import { useChatNames } from "@/data/chat-name";
import { useLookup, useMe, useOpenDecisionsByThread, useProjects, useRows, useSlug } from "@/data/selectors";
import { isChat, taskOrChatAmong, type TaskOrChat } from "@/data/threads";
import { useStore } from "@/data/store";
import { t } from "@/lib/i18n";
import { chatPath, taskPath } from "@/nav/task-link";
import { pickAction } from "@/shell/desktop-requests";
import { type Decision, isOpenCategory, type Task } from "@/types/core";
import { isOpenRun, type Run } from "@/types/runs";
import { shownState, startedAt } from "@/insights/agents/run-state";
import { stateWord } from "@/insights/agents/run-words";
import type { DesktopAction, DesktopSummary, SummaryList } from "@/types/desktop";

const LIST_MAX = 10;
const ACTIONS_MAX = 6;
const AGENTS_MAX = 50;
const PROJECTS_MAX = 200;

/**
 * Keeps the desktop app told about this window's workspace, for as long as
 * the shell is on screen. Only in the app: it reads what the agents are
 * doing from the server, which a browser has no use for.
 */
export function useDesktopSummary() {
  const summary = useSummary();
  // Most edits to the copy change nothing the app is told: it is told again only when what it holds would change.
  const told = useRef("");

  useEffect(() => {
    const text = JSON.stringify(summary);
    if (!summary || text === told.current) return;
    told.current = text;
    window.quaditDesktop?.publish?.(summary);
  }, [summary]);

  // The shell going (signing out, say) takes the summary back; another workspace replaces it.
  useEffect(() => {
    const desktop = window.quaditDesktop;
    return () => desktop?.publish?.(null);
  }, []);
}

/** The summary of the open workspace, or null until its copy is loaded. */
export function useSummary(): DesktopSummary | null {
  const workspace = useStore((s) => s.workspace);
  const slug = useSlug();
  const me = useMe();
  const openDecisions = useOpenDecisionsByThread();
  const tasks = useLookup("tasks");
  // A question asked, or a run at work, in a chat is told as one on a task is.
  const chats = useLookup("chats");
  const chatName = useChatNames();
  const statuses = useLookup("statuses");
  const members = useLookup("members");
  const projects = useProjects();
  const runs = useRows("runs");
  const { data: states, waitsFor } = useAgentStates();

  return useMemo(() => {
    if (!workspace) return null;
    const access = can(me);
    const open = (task: Task | undefined) => !!task && isOpenCategory(statuses[task.status_id]?.category);
    const path = (task: TaskOrChat) => (isChat(task) ? chatPath(slug, task.row.key) : taskPath(slug, task.row.key));
    const parentOf = (threadId: string) => taskOrChatAmong(tasks, chats, threadId);

    const decisions = Object.values(openDecisions).flat();
    const asked = decisions
      .filter((d) => d.asked_id === me.user_id && parentOf(d.thread_id))
      .sort((a, b) => b.created_at - a.created_at);
    const waiting = asked.slice(0, LIST_MAX).map((decision) => {
      const task = parentOf(decision.thread_id);
      return {
        title: decision.question,
        detail: !task
          ? ""
          : isChat(task)
            ? t("chats.inChat", { title: chatName(task.row) })
            : `${task.row.key} ${task.row.title}`,
        path: task ? `${path(task)}#decision-${decision.id}` : `/${slug}`,
        actions: (decision.options ?? []).slice(0, ACTIONS_MAX).map((option) => pickAction(decision, option)),
      };
    });

    // A task with a question asked of me is said once, by its question.
    const askedOn = new Set(asked.map((d) => d.thread_id));
    const waitsOnMe = Object.values(tasks)
      .filter((task) => task.waiting_on_id === me.user_id && open(task) && !askedOn.has(task.thread_id))
      .sort((a, b) => b.updated_seq - a.updated_seq)
      .map((task) => ({
        key: task.key,
        title: task.title,
        who: task.assignee_id ? `@${members[task.assignee_id]?.handle ?? ""}` : "",
        path: taskPath(slug, task.key),
      }));

    const working = runsOpen(runs, decisions, parentOf).map(({ run, task, awaiting }) => {
      const agent = members[run.agent_id];
      return {
        agent: agent ? `@${agent.handle}` : t("common.agent"),
        // A chat has no key of a task's: its name says it.
        key: isChat(task) ? "" : task.row.key,
        title: isChat(task) ? t("chats.inChat", { title: chatName(task.row) }) : task.row.title,
        state: stateWord(awaiting ? "awaiting" : shownState(run, waitsFor[run.id])),
        since: startedAt(run) ?? run.requested_at,
        path: path(task),
        ...(mayStop(run, task, access) ? { stop: stopAction(run) } : {}),
      };
    });

    const agents = Object.values(members)
      .filter((member) => member.kind === "agent" && !member.suspended_at)
      .sort((a, b) => a.handle.localeCompare(b.handle))
      .slice(0, AGENTS_MAX)
      .map((member) => {
        const state = states?.[member.user_id];
        return {
          id: member.user_id,
          handle: member.handle,
          name: member.name,
          state: state?.state ?? "idle",
          detail: state ? detailOf(state) : "",
          path: state?.state === "working" && state.task ? taskPath(slug, state.task) : `/${slug}/agents`,
        };
      });

    return {
      workspace: { id: workspace.id, slug: workspace.slug, name: workspace.name },
      waiting,
      waitingMore: Math.max(asked.length - LIST_MAX, 0),
      tasks: listOf(waitsOnMe),
      working: listOf(working),
      agents,
      projects: projects
        .filter((p) => access.edit(p.id))
        .slice(0, PROJECTS_MAX)
        .map((p) => ({ key: p.key, name: p.name })),
    };
  }, [workspace, slug, me, openDecisions, tasks, chats, chatName, statuses, members, projects, runs, states, waitsFor]);
}

/** The first LIST_MAX of `items`, and how many more. */
function listOf<T>(items: T[]): SummaryList<T> {
  return { items: items.slice(0, LIST_MAX), more: Math.max(items.length - LIST_MAX, 0) };
}

/**
 * The runs open now, oldest first: waiting or working, and an
 * agent's newest run on a task, done, when the agent asked a question on
 * the task since, which waits for an answer (as the task's runs say it).
 */
function runsOpen(
  runs: readonly Run[],
  decisions: readonly Decision[],
  parentOf: (threadId: string) => TaskOrChat | undefined,
): { run: Run; task: TaskOrChat; awaiting: boolean }[] {
  const newest = new Map<string, Run>();
  for (const run of runs) {
    const key = `${run.agent_id}\n${run.thread_id}`;
    if ((newest.get(key)?.requested_at ?? -1) < run.requested_at) newest.set(key, run);
  }
  const asking = new Set(decisions.map((d) => `${d.created_by}\n${d.thread_id}`));
  return [
    ...runs.filter(isOpenRun).map((run) => ({ run, awaiting: false })),
    ...[...newest]
      .filter(([key, run]) => run.state === "done" && asking.has(key))
      .map(([, run]) => ({ run, awaiting: true })),
  ]
    .sort((a, b) => a.run.requested_at - b.run.requested_at)
    .flatMap(({ run, awaiting }) => {
      const task = parentOf(run.thread_id);
      return task ? [{ run, task, awaiting }] : [];
    });
}

/** Whether `me` may stop a run: the rule of the task page's Stop (StopRun), an open run on a task they may change. */
function mayStop(run: Run, task: TaskOrChat, access: Access): boolean {
  return isOpenRun(run) && !run.stop_requested_at && access.editTask(task.row);
}

/** The button that asks a run to stop; the page carries it out (desktop-requests.ts, act). */
const stopAction = (run: Run): DesktopAction => ({
  label: t("agents.run.stop"),
  request: `stop:${run.id}`,
});

/** One line of plain words for what an agent is doing, as the dashboard says it. */
function detailOf(agent: AgentState): string {
  switch (agent.state) {
    case "working":
      return [agent.task, agent.doing].filter(Boolean).join(" ");
    case "waiting":
      return t("dash.agents.waitsOn", { who: agent.waits_on ?? "" });
    case "has_work":
      return t("dash.agents.queue", { n: agent.waiting_on_it });
    case "idle":
      return agent.open_tasks > 0 ? t("dash.agents.open", { n: agent.open_tasks }) : t("dash.agents.nothing");
  }
}
