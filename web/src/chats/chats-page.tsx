// All chats, at /:ws/chats: every chat the reader may read (GET /chats),
// newest activity first, each with its project, its agent and person, its
// last message and where it stands; the archived ones under a switch;
// fifty at a time, "Load more" for the next. Read again as the feed moves.

import { useMemo, useState } from "react";
import { MessagesSquare } from "lucide-react";
import { Link } from "react-router";
import { useLive } from "@/data/live";
import { useMe, useRows, useSlug } from "@/data/selectors";
import { useMayStartChat } from "@/chats/data";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { usePageTitle } from "@/lib/ui-state";
import { chatPath } from "@/nav/task-link";
import type { ChatView } from "@/types/chats";
import { Button, buttonLook } from "@/ui/button";
import { EmptyState } from "@/ui/empty";
import { Switch } from "@/ui/form";
import { LoadFailed } from "@/ui/load-gate";
import { Loading } from "@/ui/spinner";

/** How many chats a page of the list holds: "Load more" asks for as many again. */
export const CHAT_PAGE = 50;

/** The most the server lists at once. */
const MOST = 500;

/** Where a chat stands, in a word: waiting on the reader (a question of it asked of them), its agent at work or queued, archived. */
function stateOf(chat: ChatView, asksMe: boolean): string {
  if (asksMe) return t("chats.list.waitsOnYou");
  if (chat.run === "working") return t("chats.list.working");
  if (chat.run === "queued") return t("chats.list.queued");
  if (chat.archived_at) return t("chats.list.archived");
  return "";
}

function ChatRow({ chat, slug, asksMe }: { chat: ChatView; slug: string; asksMe: boolean }) {
  const state = stateOf(chat, asksMe);
  return (
    <li className="relative flex min-h-12 items-center gap-3 border-b border-line/70 px-4 py-2 text-sm hover:bg-hover">
      <div className="min-w-0 flex-1">
        <p className="flex min-w-0 items-baseline gap-2">
          <Link
            to={chatPath(slug, chat.key)}
            className={cx(
              "min-w-0 truncate font-medium outline-none after:absolute after:inset-0 after:content-[''] focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-accent",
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
      {state && <span className={cx("shrink-0 text-xs font-medium", asksMe ? "text-ink" : "text-ink-2")}>{state}</span>}
    </li>
  );
}

export function ChatsPage() {
  usePageTitle(t("chats.list.title"));
  const slug = useSlug();
  const me = useMe().user_id;
  const mayStart = useMayStartChat();
  const [archived, setArchived] = useState(false);
  // Pages loaded: read as one list (limit), so that every loaded row is read again together as the feed moves.
  const [pages, setPages] = useState(1);
  const limit = Math.min(pages * CHAT_PAGE, MOST);
  const list = useLive<{ chats: ChatView[] }>(`/chats?limit=${limit}${archived ? "&archived=1" : ""}`, {
    // What changes a row: its chat, a message, a run, a question, an outcome, a name, a project's key.
    only: ["chat", "message", "run", "decision", "handoff", "member", "project"],
  });
  // While the next page loads, the rows already there stay.
  const [shown, setShown] = useState<ChatView[]>([]);
  if (list.data && list.data.chats !== shown) setShown(list.data.chats);
  const chats = (list.data?.chats ?? shown).filter((c) => archived || !c.archived_at);
  const more = !!list.data && list.data.chats.length >= limit && limit < MOST;
  // Questions in a chat waiting on me, from the copy.
  const decisions = useRows("decisions");
  const asksMe = useMemo(
    () => new Set(decisions.filter((d) => d.state === "open" && d.asked_id === me).map((d) => d.thread_id)),
    [decisions, me],
  );
  const flip = (on: boolean) => {
    setArchived(on);
    setPages(1);
    setShown([]);
  };

  return (
    <div className="h-full overflow-y-auto pb-10">
      <header className="sticky top-0 z-[2] flex min-h-12 items-center gap-3 border-b border-line bg-surface px-4">
        <h1 className="text-base font-semibold">{t("chats.list.title")}</h1>
        <label className="ml-auto flex items-center gap-2 text-xs text-ink-2">
          {t("chats.list.showArchived")}
          <Switch checked={archived} onChange={flip} />
        </label>
        {mayStart && (
          <Link to={`/${slug}/chats/new`} className={buttonLook("primary", "sm")}>
            {t("chats.new")}
          </Link>
        )}
      </header>
      {list.error && list.data && (
        <p role="alert" className="px-4 py-2 text-xs text-danger">
          {t("chats.list.refreshFailed")}
        </p>
      )}
      {list.loading && chats.length === 0 ? (
        <Loading />
      ) : list.error && !list.data && chats.length === 0 ? (
        <LoadFailed error={list.error} onRetry={list.refetch} />
      ) : chats.length === 0 ? (
        <EmptyState
          icon={<MessagesSquare />}
          title={archived ? t("chats.noneArchived") : t("chats.noneYet")}
          hint={t("chats.what")}
        />
      ) : (
        <>
          <ul>
            {chats.map((chat) => (
              <ChatRow key={chat.id} chat={chat} slug={slug} asksMe={asksMe.has(chat.thread_id)} />
            ))}
          </ul>
          {(more || list.loading) && (
            <div className="flex justify-center py-3">
              <Button size="sm" disabled={list.loading} onClick={() => setPages((n) => n + 1)}>
                {t("chats.list.more")}
              </Button>
            </div>
          )}
        </>
      )}
    </div>
  );
}
