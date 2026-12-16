// The lines under the comment box while what is being written addresses an
// agent: for each such agent, what sending it would do now, as the server
// works it out (GET /tasks/KEY/run-outlook): the agent starts on one of my
// computers, goes on in the run it has open here, waits and why, or starts
// nothing and why (it may not see the project, the task is closed, it has
// no program).

import { Bot } from "lucide-react";
import { t } from "@/lib/i18n";
import { useLive, useNow } from "@/data/live";
import { useMe, useMembers } from "@/data/selectors";
import type { Member, Task } from "@/types/core";
import type { Outlook } from "@/types/runs";
import { programName, waitsWords } from "@/insights/agents/run-words";

/** The same handles the server reads as mentions (internal/engine/notify.go mentionRE). */
const mention = /(^|[^A-Za-z0-9_@/])@([a-z0-9][a-z0-9_-]{1,31})/g;

/**
 * The agents a comment I write on `task` is for, as the server decides it:
 * those it mentions; whom I hand the task to; and, when it names no one but
 * me, the task's assignee and whoever it waits on. Agents that are
 * suspended are told nothing.
 */
export function addressedAgents(
  body: string,
  task: Pick<Task, "assignee_id" | "waiting_on_id">,
  handTo: string | null,
  members: readonly Member[],
  me: string,
): Member[] {
  const byHandle = new Map(members.map((m) => [m.handle, m]));
  const named = [...body.matchAll(mention)].flatMap((m) => byHandle.get(m[2] ?? "") ?? []);
  const ids = new Set(named.map((m) => m.user_id));
  if (handTo) ids.add(handTo);
  if (!named.some((m) => m.user_id !== me)) {
    if (task.assignee_id) ids.add(task.assignee_id);
    if (task.waiting_on_id) ids.add(task.waiting_on_id);
  }
  return members.filter((m) => ids.has(m.user_id) && m.kind === "agent" && !m.suspended_at);
}

/** What addressing `agent` would do, in words; "" for an outlook a person never meets. */
export function outlookWords(outlook: Outlook, agent: Member, now: number): string {
  const name = `@${agent.handle}`;
  switch (outlook.outlook) {
    case "starts":
      return t("comment.outlook.starts", { agent: name, computer: outlook.computer ?? "" });
    case "queued":
      return t("comment.outlook.queued", { agent: name });
    case "none":
      return t("comment.outlook.none", { agent: name });
    case "no_program":
      return t("comment.outlook.no_program", { agent: name });
    case "task_closed":
      return t("comment.outlook.task_closed", { agent: name });
    case "no_asker":
    case "run_cap":
    case "no_progress":
      return "";
    default: {
      const why = waitsWords({ ...outlook, reason: outlook.outlook }, null, programName(agent.program), now);
      return why && `${t("comment.outlook.waits", { agent: name })} ${why}`;
    }
  }
}

function OutlookLine({ taskKey, agent }: { taskKey: string; agent: Member }) {
  const now = useNow();
  // Read again as runs and members change, and on a beat: a computer coming or going is no event.
  const { data } = useLive<Outlook>(`/tasks/${taskKey}/run-outlook?agent=@${agent.handle}`, {
    only: ["run", "member", "task"],
    everyMs: 30_000,
  });
  const words = data ? outlookWords(data, agent, now) : "";
  if (!words) return null;
  return (
    <p className="flex items-start gap-1.5">
      <Bot className="mt-px size-3.5 shrink-0 text-ink-3" aria-hidden />
      {words}
    </p>
  );
}

/** What sending the comment would do, for each agent it addresses; nothing while it addresses none. */
export function RunOutlooks({ task, body, handTo }: { task: Task; body: string; handTo: string | null }) {
  const me = useMe();
  const members = useMembers();
  const agents = body.trim() ? addressedAgents(body, task, handTo, members, me.user_id) : [];
  return (
    <div aria-live="polite" className="flex flex-col gap-0.5 px-3 pb-1 text-xs text-ink-2 empty:hidden">
      {agents.map((agent) => (
        <OutlookLine key={agent.user_id} taskKey={task.key} agent={agent} />
      ))}
    </div>
  );
}
