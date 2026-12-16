// The lines under a comment box (the task's, or a reply's in a thread)
// while what is being written addresses an agent: for each such agent,
// what sending it would do now, as the server works it out (GET
// /tasks/KEY/run-outlook): the agent starts on one of my computers, goes on
// in the run it has open here, waits and why, or starts nothing and why (it
// may not see the project, the task is closed, it has no program).

import { Bot } from "lucide-react";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { useLive, useNow } from "@/data/live";
import { useLookup, useMe, useMembers } from "@/data/selectors";
import type { Comment, Member, Task } from "@/types/core";
import type { Outlook } from "@/types/runs";
import { programName, waitsWords } from "@/insights/agents/run-words";

/** The same handles the server reads as mentions (internal/engine/notify.go mentionRE). */
const mention = /(^|[^A-Za-z0-9_@/])@([a-z0-9][a-z0-9_-]{1,31})/g;

/** The handles a text mentions. */
const mentioned = (text: string) => [...text.matchAll(mention)].map((m) => m[2] ?? "");

interface Written {
  /** What is being written. */
  body: string;
  task: Pick<Task, "assignee_id" | "waiting_on_id">;
  /** Whom the comment hands the task to, if anyone. */
  handTo: string | null;
  /** For a reply, the comments of its thread before it, the first one first. */
  thread?: readonly Pick<Comment, "author_id" | "body" | "run_id">[];
  members: readonly Member[];
  /** My user id. */
  me: string;
}

/**
 * The agents a comment I write on a task is for, as the server decides it
 * (internal/engine/ch_comments.go): those it mentions; whom I hand the task
 * to; when it names no one but me, the task's assignee and whoever it waits
 * on, and, for a reply, whoever wrote earlier in its thread; and, for a
 * reply that names someone else, those in the thread who asked me there by
 * mention (a run's reply asks no one). Agents that are suspended are told
 * nothing.
 */
export function addressedAgents({ body, task, handTo, thread = [], members, me }: Written): Member[] {
  const byHandle = new Map(members.map((m) => [m.handle, m]));
  const named = mentioned(body).flatMap((handle) => byHandle.get(handle) ?? []);
  const ids = new Set(named.map((m) => m.user_id));
  const namesOthers = named.some((m) => m.user_id !== me);
  if (handTo) ids.add(handTo);
  if (!namesOthers) {
    if (task.assignee_id) ids.add(task.assignee_id);
    if (task.waiting_on_id) ids.add(task.waiting_on_id);
  }
  const myHandle = members.find((m) => m.user_id === me)?.handle;
  for (const earlier of thread) {
    const askedMe = !earlier.run_id && myHandle !== undefined && mentioned(earlier.body).includes(myHandle);
    if (!namesOthers || askedMe) ids.add(earlier.author_id);
  }
  return members.filter((m) => ids.has(m.user_id) && m.kind === "agent" && !m.suspended_at);
}

/** What addressing `agent` on a task of the project with key `project` would do, in words; "" for an outlook a person never meets. */
export function outlookWords(outlook: Outlook, agent: Member, project: string, now: number): string {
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
    case "no_longer_asked":
      return t("comment.outlook.no_longer_asked", { agent: name });
    case "no_asker":
    case "run_cap":
    case "no_progress":
      return "";
    default: {
      const why = waitsWords(
        { ...outlook, reason: outlook.outlook },
        { person: null, agent: name, program: programName(agent.program), project },
        now,
      );
      return why && `${t("comment.outlook.waits", { agent: name })} ${why}`;
    }
  }
}

function OutlookLine({ task, agent }: { task: Task; agent: Member }) {
  const now = useNow();
  const project = useLookup("projects")[task.project_id];
  // Read again as runs and members change, and on a beat: a computer coming or going is no event.
  const { data } = useLive<Outlook>(`/tasks/${task.key}/run-outlook?agent=@${agent.handle}`, {
    only: ["run", "member", "task"],
    everyMs: 30_000,
  });
  const words = data ? outlookWords(data, agent, project?.key ?? "", now) : "";
  if (!words) return null;
  return (
    <p className="flex items-start gap-1.5">
      <Bot className="mt-px size-3.5 shrink-0 text-ink-3" aria-hidden />
      {words}
    </p>
  );
}

/** What sending the comment would do, for each agent it addresses; nothing while it addresses none. */
export function RunOutlooks({
  task,
  body,
  handTo,
  thread,
  className,
}: {
  task: Task;
  body: string;
  handTo: string | null;
  /** For a reply, the comments of its thread before it. */
  thread?: readonly Comment[];
  className?: string;
}) {
  const me = useMe();
  const members = useMembers();
  const agents = body.trim() ? addressedAgents({ body, task, handTo, thread, members, me: me.user_id }) : [];
  return (
    <div aria-live="polite" className={cx("flex flex-col gap-0.5 text-xs text-ink-2 empty:hidden", className)}>
      {agents.map((agent) => (
        <OutlookLine key={agent.user_id} task={task} agent={agent} />
      ))}
    </div>
  );
}
