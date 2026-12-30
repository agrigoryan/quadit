// The lines under a comment box (the task's, or a reply's in a thread)
// while what is being written addresses an agent: for each such agent,
// what sending it would do now, as the server works it out (GET
// /tasks/KEY/run-outlook): the agent starts, goes on
// in the run it has open here, waits and why, or starts nothing and why (it
// may not see the project, the task is closed, it has no program).

import { Bot } from "lucide-react";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { useLive, useNow } from "@/data/live";
import { useCommentMentions } from "@/data/task-detail";
import { useLookup, useMe, useMembers } from "@/data/selectors";
import { isChat, type TaskOrChat } from "@/data/threads";
import type { Message, Member } from "@/types/core";
import type { Outlook } from "@/types/runs";
import { programName, waitsWords } from "@/insights/agents/run-words";
import { BlockedWait } from "@/insights/agents/blocked-wait";

/** The same handles the server reads as mentions (internal/engine/notify.go mentionRE). */
const mention = /(^|[^A-Za-z0-9_@/])@([a-z0-9][a-z0-9_-]{1,31})/g;

/** The handles a text mentions. */
export const mentioned = (text: string) => [...text.matchAll(mention)].map((m) => m[2] ?? "");

interface Written {
  /** What is being written. */
  body: string;
  task: TaskOrChat;
  /** Whom the comment hands the task to, if anyone. */
  handTo: string | null;
  /** For a reply, the comments of its thread before it, the first one first. */
  thread?: readonly Pick<Message, "id" | "author_id" | "body" | "run_id">[];
  /**
   * Whether an earlier comment mentions me, as the server stored it; undefined
   * when it is not known (then its text is read, as the server read it).
   */
  mentionsMe?: (comment: Pick<Message, "id">) => boolean | undefined;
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
 * mention, by the mentions the server stored where they are known, so that
 * a handle renamed or reused since misleads nothing (a run's reply asks no
 * one). Agents that are suspended are told nothing. In a chat, its agent
 * alone, whatever the text names.
 */
export function addressedAgents({ body, task, handTo, thread = [], mentionsMe, members, me }: Written): Member[] {
  // In a chat every person's message is for its agent, whoever it mentions; another agent named there starts nothing.
  if (isChat(task))
    return members.filter((m) => m.user_id === task.row.agent_id && m.kind === "agent" && !m.suspended_at);
  const byHandle = new Map(members.map((m) => [m.handle, m]));
  const named = mentioned(body).flatMap((handle) => byHandle.get(handle) ?? []);
  const ids = new Set(named.map((m) => m.user_id));
  const namesOthers = named.some((m) => m.user_id !== me);
  if (handTo) ids.add(handTo);
  if (!namesOthers) {
    if (task.row.assignee_id) ids.add(task.row.assignee_id);
    if (task.row.waiting_on_id) ids.add(task.row.waiting_on_id);
  }
  const myHandle = members.find((m) => m.user_id === me)?.handle;
  for (const earlier of thread) {
    const askedMe =
      !earlier.run_id &&
      (mentionsMe?.(earlier) ?? (myHandle !== undefined && mentioned(earlier.body).includes(myHandle)));
    if (!namesOthers || askedMe) ids.add(earlier.author_id);
  }
  return members.filter((m) => ids.has(m.user_id) && m.kind === "agent" && !m.suspended_at);
}

/**
 * What addressing `agent` on a task of the project with key `project` would do, in words; "" for an outlook a person never meets.
 * In a chat (`chat`), a folder of worktrees is worked in at its main checkout, as the chat's side says of its runs.
 */
export function outlookWords(outlook: Outlook, agent: Member, project: string, now: number, chat = false): string {
  const name = `@${agent.handle}`;
  switch (outlook.outlook) {
    case "starts":
      return t(
        outlook.mode !== "worktree"
          ? "comment.outlook.starts"
          : chat
            ? "comment.outlook.startsMain"
            : "comment.outlook.startsWorktree",
        { agent: name },
      );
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

export function OutlookLine({ task, agent }: { task: TaskOrChat; agent: Member }) {
  const now = useNow();
  const project = useLookup("projects")[task.row.project_id ?? ""];
  // Read again as runs and members change, and on a beat: the agents' host changing is no event.
  // A chat's outlook is read under /chats as a task's is under /tasks.
  const where = isChat(task) ? "chats" : "tasks";
  const { data } = useLive<Outlook>(`/${where}/${task.row.key}/run-outlook?agent=@${agent.handle}`, {
    only: ["run", "member", "task", "chat"],
    everyMs: 30_000,
  });
  const words = data ? outlookWords(data, agent, project?.key ?? "", now, isChat(task)) : "";
  if (!words) return null;
  return (
    <p className="flex items-start gap-1.5">
      <Bot className="mt-px size-3.5 shrink-0 text-ink-3" aria-hidden />
      {data?.outlook === "blocked" ? (
        // The same words as the run's, its blocker's key a link.
        <span>
          {t("comment.outlook.waits", { agent: `@${agent.handle}` })}{" "}
          <BlockedWait taskId={task.row.id} waits={{ ...data, reason: "blocked" }} wayOut={false} />
        </span>
      ) : (
        words
      )}
    </p>
  );
}

interface Draft {
  task: TaskOrChat;
  body: string;
  handTo: string | null;
  /** For a reply, the comments of its thread before it. */
  thread?: readonly Message[];
}

/** The agents what I am writing is for (addressedAgents); none while nothing is written. */
export function useAddressed({ task, body, handTo, thread }: Draft): Member[] {
  const me = useMe();
  const members = useMembers();
  const { refs, readAt } = useCommentMentions(task.row.id);
  // An earlier comment the task was read with names me by its stored mention, whatever my handle is now.
  const mentionsMe = (c: Pick<Message, "id">) => {
    const known = thread?.find((t) => t.id === c.id);
    if (!known || !readAt || known.created_at > readAt || (known.edited_at ?? 0) > readAt) return undefined;
    return refs.some(
      (r) => r.from_type === "message" && r.from_id === c.id && r.to_type === "member" && r.to_id === me.user_id,
    );
  };
  if (!body.trim()) return [];
  return addressedAgents({ body, task, handTo, thread, mentionsMe, members, me: me.user_id });
}

/** What sending the comment would do, for each agent it addresses; nothing while it addresses none. */
export function RunOutlooks({ className, ...draft }: Draft & { className?: string }) {
  const agents = useAddressed(draft);
  return (
    <div aria-live="polite" className={cx("flex flex-col gap-0.5 text-xs text-ink-2 empty:hidden", className)}>
      {agents.map((agent) => (
        <OutlookLine key={agent.user_id} task={draft.task} agent={agent} />
      ))}
    </div>
  );
}
