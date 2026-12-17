// All chats, at /:ws/chats: every chat the reader may read (GET /chats),
// newest activity first, each with its project, its agent and person, its
// last message and what its agent is doing; the archived ones under a
// switch. Read again as the feed moves.

import { useState } from "react";
import { MessagesSquare } from "lucide-react";
import { Link } from "react-router";
import { useLive } from "@/data/live";
import { useSlug } from "@/data/selectors";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { usePageTitle } from "@/lib/ui-state";
import { chatPath } from "@/nav/task-link";
import type { ChatView } from "@/types/chats";
import { buttonLook } from "@/ui/button";
import { EmptyState } from "@/ui/empty";
import { Switch } from "@/ui/form";
import { LoadFailed } from "@/ui/load-gate";
import { Loading } from "@/ui/spinner";

/** What a chat's agent is doing, in a word; nothing when it is not at work. */
function stateOf(chat: ChatView): string {
  if (chat.archived_at) return t("chats.list.archived");
  if (chat.run === "working") return t("chats.list.working");
  if (chat.run === "queued") return t("chats.list.queued");
  return "";
}

function ChatRow({ chat, slug }: { chat: ChatView; slug: string }) {
  const state = stateOf(chat);
  return (
    <li className="relative flex min-h-12 items-center gap-3 border-b border-line/70 px-4 py-2 text-sm hover:bg-hover">
      <div className="min-w-0 flex-1">
        <p className="flex min-w-0 items-baseline gap-2">
          <Link
            to={chatPath(slug, chat.key)}
            className={cx(
              "min-w-0 truncate font-medium outline-none after:absolute after:inset-0 after:content-['']",
              chat.archived_at ? "text-ink-2" : "text-ink",
            )}
          >
            {chat.title}
          </Link>
          <span className="shrink-0 text-xs text-ink-3">{chat.project}</span>
          <span className="shrink-0 text-xs text-ink-3">
            {t("chats.list.by", { agent: chat.agent, person: chat.person })}
          </span>
        </p>
        {chat.last && (
          <p className="mt-0.5 truncate text-xs text-ink-2">
            <span className="text-ink-3">{chat.last.author}:</span> {chat.last.text}
          </p>
        )}
      </div>
      {state && <span className="shrink-0 text-xs font-medium text-ink-2">{state}</span>}
    </li>
  );
}

export function ChatsPage() {
  usePageTitle(t("chats.list.title"));
  const slug = useSlug();
  const [archived, setArchived] = useState(false);
  const list = useLive<{ chats: ChatView[] }>(`/chats${archived ? "?archived=1" : ""}`, {
    only: ["chat", "comment", "run"],
  });
  const chats = (list.data?.chats ?? []).filter((c) => archived || !c.archived_at);

  return (
    <div className="h-full overflow-y-auto pb-10">
      <header className="sticky top-0 z-[2] flex min-h-12 items-center gap-3 border-b border-line bg-surface px-4">
        <h1 className="text-base font-semibold">{t("chats.list.title")}</h1>
        <label className="ml-auto flex items-center gap-2 text-xs text-ink-2">
          {t("chats.list.showArchived")}
          <Switch checked={archived} onChange={setArchived} />
        </label>
        <Link to={`/${slug}/chats/new`} className={buttonLook("primary", "sm")}>
          {t("chats.new")}
        </Link>
      </header>
      {list.loading ? (
        <Loading />
      ) : list.error && !list.data ? (
        <LoadFailed error={list.error} onRetry={list.refetch} />
      ) : chats.length === 0 ? (
        <EmptyState
          icon={<MessagesSquare />}
          title={archived ? t("chats.noneArchived") : t("chats.noneYet")}
          hint={t("chats.what")}
        />
      ) : (
        <ul>
          {chats.map((chat) => (
            <ChatRow key={chat.id} chat={chat} slug={slug} />
          ))}
        </ul>
      )}
    </div>
  );
}
