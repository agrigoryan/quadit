// "Mentioned in": the tasks and pages whose text names this task, or one of
// its questions, so a reader can follow the thread back. The server keeps
// these references and says what each source is called; they come with the
// task's detail. The tasks that name the task are listed in the panel (the
// pages, in its Pages section: detail/pages.tsx), and what names a question
// under that question.

import { useMemo } from "react";
import { FileText, MessageSquare } from "lucide-react";
import { Link } from "react-router";
import { t } from "@/lib/i18n";
import { useChatNames } from "@/data/chat-name";
import { useRow, useRowEvenIfGone, useSlug } from "@/data/selectors";
import { type MentionRef, useTaskMentions } from "@/data/task-detail";
import type { Task } from "@/types/core";
import { Section } from "@/detail/section";
import { docPath } from "@/nav/page-link";
import { PageIcon } from "@/ui/page-name";
import { chatPath, useTaskLink } from "@/nav/task-link";
import { StatusIcon } from "@/ui/icons";

export interface Mention {
  kind: "task" | "doc";
  /** The id of the task or page the mention is in. */
  id: string;
  title: string;
  key?: string;
  /** The question that is mentioned, when it is not the task as a whole. */
  decisionId?: string;
  /** It is in a chat: named by its title, opening the chat. */
  chat?: boolean;
}

/** Each source once per thing it mentions, however often it names it; a task naming itself is not news. */
function read(refs: MentionRef[], taskId: string): Mention[] {
  const seen = new Set<string>();
  const list: Mention[] = [];
  for (const ref of refs) {
    const chat = ref.from_scope_type === "chat";
    // A chat that names the task is listed among the tasks that do, opening the chat.
    const kind = ref.from_scope_type === "doc" ? "doc" : ref.from_scope_type === "task" || chat ? "task" : null;
    const decisionId = ref.to_type === "decision" ? ref.to_id : undefined;
    const once = `${decisionId ?? ""}:${ref.from_scope_id}`;
    if (!kind || ref.from_scope_id === taskId || seen.has(once)) continue;
    seen.add(once);
    list.push({ kind, id: ref.from_scope_id, title: ref.title ?? "", key: ref.key ?? ref.chat, decisionId, chat });
  }
  return list;
}

/** What mentions the task, as it came with the task's detail (data/task-detail.ts). */
function useMentions(taskId: string): Mention[] {
  const refs = useTaskMentions(taskId);
  return useMemo(() => read(refs, taskId), [refs, taskId]);
}

const rowStyle =
  "group relative -mx-1.5 flex h-8 items-center gap-1.5 rounded-md px-1.5 text-sm hover:bg-hover max-md:h-10";
const linkStyle = "min-w-0 flex-1 truncate py-1.5 outline-none after:absolute after:inset-0 after:content-['']";

function ChatMention({ mention }: { mention: Mention }) {
  const slug = useSlug();
  const chat = useRowEvenIfGone("chats", mention.id);
  const chatName = useChatNames();
  const key = chat?.key ?? mention.key ?? "";
  return (
    <li className={rowStyle}>
      <span className="flex size-6 shrink-0 items-center justify-center">
        <MessageSquare className="size-4 text-ink-3" aria-hidden />
      </span>
      <Link to={chatPath(slug, key)} className={linkStyle}>
        {t("chats.inChat", { title: chat ? chatName(chat) : mention.title })}
      </Link>
    </li>
  );
}

function TaskMention({ mention }: { mention: Mention }) {
  // What mentions this task stays listed, trashed or archived, as the server lists it.
  const task = useRowEvenIfGone("tasks", mention.id);
  const status = useRow("statuses", task?.status_id);
  const key = task?.key ?? mention.key ?? "";
  const link = useTaskLink({ key });
  return (
    <li className={rowStyle}>
      <span className="flex size-6 shrink-0 items-center justify-center">
        {status && <StatusIcon category={status.category} title={status.name} />}
      </span>
      <span className="shrink-0 text-xs text-ink-3 tnum">{key}</span>
      <Link {...link} className={linkStyle}>
        {task?.title ?? mention.title}
      </Link>
    </li>
  );
}

function DocMention({ mention }: { mention: Mention }) {
  const slug = useSlug();
  const doc = useRowEvenIfGone("docs", mention.id);
  return (
    <li className={rowStyle}>
      <span className="flex size-6 shrink-0 items-center justify-center">
        {doc ? <PageIcon doc={doc} /> : <FileText className="size-4 text-ink-3" aria-hidden />}
      </span>
      <span className="shrink-0 text-xs text-ink-3">{t("detail.mentions.page")}</span>
      <Link to={docPath(slug, mention.id)} className={linkStyle}>
        {doc?.title || mention.title || t("detail.mentions.untitled")}
      </Link>
    </li>
  );
}

function Rows({ mentions }: { mentions: Mention[] }) {
  return (
    <ul>
      {mentions.map((m) =>
        m.kind === "doc" ? (
          <DocMention key={m.id} mention={m} />
        ) : m.chat ? (
          <ChatMention key={m.id} mention={m} />
        ) : (
          <TaskMention key={m.id} mention={m} />
        ),
      )}
    </ul>
  );
}

/** The panel's section: the tasks that mention the task itself (pages are in detail/pages.tsx). Draws nothing when none does. */
export function MentionedIn({ task }: { task: Task }) {
  const all = useMentions(task.id);
  const mentions = all.filter((m) => !m.decisionId && m.kind === "task");
  if (mentions.length === 0) return null;
  return (
    <Section title={t("detail.mentions")} meta={<span className="text-xs text-ink-3 tnum">{mentions.length}</span>}>
      <Rows mentions={mentions} />
    </Section>
  );
}

/** Under a question: the tasks and pages that mention that question. Draws nothing when none does. */
export function DecisionMentions({ taskId, decisionId }: { taskId: string; decisionId: string }) {
  const all = useMentions(taskId);
  const mentions = all.filter((m) => m.decisionId === decisionId);
  if (mentions.length === 0) return null;
  return (
    <section aria-label={t("detail.mentions.decision")} className="mt-2">
      <h4 className="text-xs font-medium text-ink-2">
        {t("detail.mentions.decision")} <span className="font-normal text-ink-3 tnum">{mentions.length}</span>
      </h4>
      <Rows mentions={mentions} />
    </section>
  );
}
