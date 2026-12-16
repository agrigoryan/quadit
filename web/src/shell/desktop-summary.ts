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
import { useLookup, useMe, useOpenDecisions, useProjects, useRows, useSlug } from "@/data/selectors";
import { useStore } from "@/data/store";
import { t } from "@/lib/i18n";
import { taskPath } from "@/nav/task-link";
import { pickAction } from "@/shell/desktop-requests";
import { type AgentSession, type Decision, isOpenCategory, isOpenSession, type Task } from "@/types/core";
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
  const openDecisions = useOpenDecisions();
  const tasks = useLookup("tasks");
  const statuses = useLookup("statuses");
  const members = useLookup("members");
  const projects = useProjects();
  const sessions = useRows("sessions");
  const states = useAgentStates().data;

  return useMemo(() => {
    if (!workspace) return null;
    const access = can(me);
    const open = (task: Task | undefined) => !!task && isOpenCategory(statuses[task.status_id]?.category);
    const path = (task: Task) => taskPath(slug, task.key);

    const decisions = Object.values(openDecisions).flat();
    const asked = decisions
      .filter((d) => d.asked_id === me.user_id && tasks[d.task_id])
      .sort((a, b) => b.created_at - a.created_at);
    const waiting = asked.slice(0, LIST_MAX).map((decision) => {
      const task = tasks[decision.task_id];
      return {
        title: decision.question,
        detail: task ? `${task.key} ${task.title}` : "",
        path: task ? `${taskPath(slug, task.key)}#decision-${decision.id}` : `/${slug}`,
        actions: (decision.options ?? []).slice(0, ACTIONS_MAX).map((option) => pickAction(decision, option)),
      };
    });

    // A task with a question asked of me is said once, by its question.
    const askedOn = new Set(asked.map((d) => d.task_id));
    const waitsOnMe = Object.values(tasks)
      .filter((task) => task.waiting_on_id === me.user_id && open(task) && !askedOn.has(task.id))
      .sort((a, b) => b.updated_seq - a.updated_seq)
      .map((task) => ({
        key: task.key,
        title: task.title,
        who: task.assignee_id ? `@${members[task.assignee_id]?.handle ?? ""}` : "",
        path: path(task),
      }));

    const working = runsOpen(sessions, decisions, tasks).map(({ session, task, awaiting }) => {
      const agent = members[session.agent_id];
      return {
        agent: agent ? `@${agent.handle}` : t("common.agent"),
        key: task.key,
        title: task.title,
        state: t(`agents.session.${awaiting ? "awaiting" : session.state}`),
        since: session.started_at,
        path: path(task),
        ...(mayStop(session, task, access) ? { stop: stopAction(session) } : {}),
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
  }, [workspace, slug, me, openDecisions, tasks, statuses, members, projects, sessions, states]);
}

/** The first LIST_MAX of `items`, and how many more. */
function listOf<T>(items: T[]): SummaryList<T> {
  return { items: items.slice(0, LIST_MAX), more: Math.max(items.length - LIST_MAX, 0) };
}

/**
 * The runs open now, longest running first: waiting or working, and a run
 * done whose agent asked a question on its task since, which waits for an
 * answer (as the task's Sessions say it).
 */
function runsOpen(
  sessions: readonly AgentSession[],
  decisions: readonly Decision[],
  tasks: Record<string, Task>,
): { session: AgentSession; task: Task; awaiting: boolean }[] {
  const newestDone = new Map<string, AgentSession>();
  for (const session of sessions) {
    if (session.state !== "done" || !session.machine_id) continue;
    const key = `${session.agent_id}\n${session.task_id ?? ""}`;
    if ((newestDone.get(key)?.started_at ?? -1) < session.started_at) newestDone.set(key, session);
  }
  const asking = new Set(decisions.map((d) => `${d.created_by}\n${d.task_id}`));
  return [
    ...sessions.filter(isOpenSession).map((session) => ({ session, awaiting: false })),
    ...[...newestDone]
      .filter(([key]) => asking.has(key))
      .filter(
        ([, done]) =>
          !sessions.some((s) => isOpenSession(s) && s.agent_id === done.agent_id && s.task_id === done.task_id),
      )
      .map(([, session]) => ({ session, awaiting: true })),
  ]
    .sort((a, b) => a.session.started_at - b.session.started_at)
    .flatMap(({ session, awaiting }) => {
      const task = session.task_id ? tasks[session.task_id] : undefined;
      return task ? [{ session, task, awaiting }] : [];
    });
}

/** Whether `me` may stop a run: the rule of the task page's Stop (StopRun), a runner's open run on a task they may change. */
function mayStop(session: AgentSession, task: Task, access: Access): boolean {
  return !!session.machine_id && isOpenSession(session) && !session.stop_requested_at && access.editTask(task);
}

/** The button that asks a run to stop; the page carries it out (desktop-requests.ts, act). */
const stopAction = (session: AgentSession): DesktopAction => ({
  label: t("agents.session.stop"),
  request: `stop:${session.id}`,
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
