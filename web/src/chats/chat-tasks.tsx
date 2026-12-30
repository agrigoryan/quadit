// The tasks of a chat at its side ("Tasks from this chat"): each task its
// agent made or gave out there that the reader has, with its key, title,
// status and assignee, its last run's state in a word and its latest
// worktree in words (how it ended, or what it holds as last seen). And, at a task's side, the chat it came
// from ("From the chat <title>").

import { MessageSquare } from "lucide-react";
import { Link } from "react-router";
import { useChatOfTask, useChatTasks, type ChatTask } from "@/chats/data";
import { useChatNames } from "@/data/chat-name";
import { useLookup, useLookupEvenIfGone, useMember, useSlug } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { stateWord } from "@/insights/agents/run-words";
import { treeWords } from "@/insights/agents/worktree-words";
import { chatPath, useTaskLink } from "@/nav/task-link";
import type { Chat } from "@/types/chats";
import type { Task } from "@/types/core";
import { Avatar } from "@/ui/avatar";

function ChatTaskRow({ item }: { item: ChatTask }) {
  const { task, run, tree } = item;
  const link = useTaskLink(task);
  const status = useLookupEvenIfGone("statuses")[task.status_id];
  const assignee = useMember(task.assignee_id);
  const facts = [status?.name, run ? stateWord(run.state) : "", tree ? treeWords(tree) : ""].filter(Boolean);
  return (
    <li className="relative flex items-start gap-2 rounded-md px-1.5 py-1 hover:bg-hover">
      <span className="mt-0.5 shrink-0 text-xs text-ink-3 tnum">{task.key}</span>
      <div className="min-w-0 flex-1">
        <Link
          {...link}
          className="block truncate text-sm text-ink outline-none after:absolute after:inset-0 after:rounded-md after:content-[''] focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-accent"
        >
          {task.title}
        </Link>
        <p className="truncate text-xs text-ink-3">{facts.join(" · ")}</p>
      </div>
      {assignee && (
        <span className="mt-0.5 shrink-0" title={`@${assignee.handle}`}>
          <Avatar member={assignee} size="xs" />
        </span>
      )}
    </li>
  );
}

/** "Tasks from this chat", at the chat's side. */
export function ChatTasks({ chat }: { chat: Chat }) {
  const items = useChatTasks(chat);
  return (
    <section aria-labelledby="chat-tasks">
      <h3 id="chat-tasks" className="mb-1 text-xs font-medium text-ink-3">
        {t("chats.side.tasks")}
      </h3>
      {items.length === 0 ? (
        <p className="text-xs text-ink-2">{t("chats.side.noTasks")}</p>
      ) : (
        <ul className="-mx-1.5 flex flex-col">
          {items.map((item) => (
            <ChatTaskRow key={item.handoff.id} item={item} />
          ))}
        </ul>
      )}
    </section>
  );
}

/** "From <chat>", at the side of a task a chat handed off; nothing for one that came from none the reader has. */
export function FromTheChat({ task }: { task: Pick<Task, "id"> }) {
  const chat = useChatOfTask(task.id);
  const chatName = useChatNames();
  const slug = useSlug();
  const projects = useLookup("projects");
  if (!chat || (chat.project_id && !projects[chat.project_id])) return null;
  return (
    <p className="flex min-w-0 items-center gap-1.5 px-4 py-2 text-xs text-ink-2 md:px-6 lg:px-5">
      <MessageSquare className="size-3.5 shrink-0 text-ink-3" aria-hidden />
      <span className="shrink-0">{t("chats.from")}</span>
      <Link
        to={chatPath(slug, chat.key)}
        className="min-w-0 truncate font-medium text-ink underline-offset-2 hover:underline"
      >
        {chatName(chat)}
      </Link>
    </p>
  );
}
