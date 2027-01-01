import { memo } from "react";
import {
  Archive,
  AtSign,
  CircleCheck,
  CircleDot,
  CirclePause,
  CircleSlash,
  ClipboardCheck,
  Clock,
  Hourglass,
  Layers,
  type LucideIcon,
  Mail,
  MailOpen,
  MessageCircleQuestion,
  MessageSquare,
  Reply,
  UserPlus,
} from "lucide-react";
import { Link } from "react-router";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { canSeePage } from "@/data/access";
import { archive } from "@/data/inbox-archive";
import { useChatNames } from "@/data/chat-name";
import { useLookup, useMe, useMember, useSlug } from "@/data/selectors";
import { useThreadOwner } from "@/data/threads";
import type { Dict } from "@/data/store";
import { linkInText, linkWords, pageIdOf, pageRefInText } from "@/lib/page-refs";
import { exact } from "@/lib/time";
import type { Notification, NotificationType } from "@/types/core";
import type { Doc } from "@/types/docs";
import { anchorOf, epicPathOf, markOpened, markRead, markUnread, sentenceOf, titleBeside } from "@/pages/inbox-actions";
import { chatPath, useTaskLink } from "@/nav/task-link";
import { Avatar } from "@/ui/avatar";
import { IconButton } from "@/ui/button";
import { DecisionMark } from "@/ui/icons";
import { Ago } from "@/ui/ago";
import { docTitle } from "@/ui/page-name";

const icons: Record<NotificationType, LucideIcon | null> = {
  assigned: UserPlus,
  mentioned: AtSign,
  waiting_on: Hourglass,
  decision_asked: null, // drawn with the app's own question mark
  picked: CircleCheck,
  unclear: MessageCircleQuestion,
  replied: Reply,
  comment: MessageSquare,
  result: ClipboardCheck,
  status: CircleDot,
  not_needed: CircleSlash,
  epic_changed: Layers,
  schedule_paused: Clock,
  interrupted: CirclePause,
  circles: CirclePause,
  quiet: Hourglass,
  review: ClipboardCheck,
};

/**
 * What an item quotes. A question closed as no longer needed comes with the
 * server's "no longer needed: <note>": the row's sentence says the first
 * part, so only the note is shown.
 */
const snippetOf = (item: Notification) =>
  item.type === "not_needed" ? (item.snippet ?? "").replace(/^no longer needed:?\s*/, "") : (item.snippet ?? "");

/** A link, or a page named by doc:ID or [[Title]], in one pass: what one turns into is not read again. */
const linkOrPage = new RegExp(`${linkInText.source}|${pageRefInText.source}`, "g");

/**
 * A snippet is the start of a Markdown text, shown on one line inside the
 * row's link: its bold and code marks are only noise, and a link is its
 * words. A page it names is said as Markdown shows it (ui/page-mention.tsx):
 * by its title as it is now, when the reader may see the page.
 */
function plain(snippet: string, docs: Dict<Doc>, userId: string): string {
  const titleOf = (id: string | undefined) => {
    const doc = id ? docs[id] : undefined;
    return doc && canSeePage(doc, userId) ? docTitle(doc) : undefined;
  };
  return snippet
    .replace(/(\*\*|~~|`)(.+?)\1/g, "$2")
    .replace(
      linkOrPage,
      (ref, words: string | undefined, href: string | undefined, id: string | undefined, title: string | undefined) =>
        words !== undefined ? (titleOf(pageIdOf(href ?? "")) ?? linkWords(words)) : (title ?? titleOf(id) ?? ref),
    );
}

interface Props {
  item: Notification;
  focused: boolean;
  onOpen: (item: Notification) => void;
  /** No marking read or archiving: the member may change nothing. */
  readOnly?: boolean;
}

/**
 * One inbox item: who did what, on which task, and the words that came with
 * it. Unread items carry the highlighter dot and stronger text.
 */
export const InboxRow = memo(function InboxRow({ item, focused, onOpen, readOnly }: Props) {
  const actor = useMember(item.actor_id);
  const unread = !item.read_at;
  const owner = useThreadOwner(item.thread_id);
  // The key of the task it is on (in the trash too: its page shows it as trashed); an item on anything else has none.
  const taskKey = owner?.kind === "task" ? owner.row.key : undefined;
  // An item on a chat says the chat, not a key as a task's, and opens the chat.
  const chat = owner?.kind === "chat" ? owner.row : undefined;
  const chatName = useChatNames();
  const slug = useSlug();
  const { key, title } = chat
    ? { key: "", title: t("chats.inChat", { title: chatName(chat) }) }
    : { key: taskKey ?? "", title: titleBeside(item.title, taskKey) };
  const Icon = icons[item.type] ?? MessageSquare;
  const who = actor ? `@${actor.handle}` : t("common.someone");
  const sentence = sentenceOf(item, who);
  const docs = useLookup("docs");
  const me = useMe();
  const snippet = item.snippet ? plain(snippetOf(item), docs, me.user_id) : "";
  // The row is a link to its task, so it opens in a new tab like any link; one about no task is a plain button.
  const link = useTaskLink({ key: taskKey ?? "" });
  const anchor = anchorOf(item);
  // An item about an epic opens the epic's page, read from its row so the link follows a move between projects.
  const epicTo = owner?.kind === "epic" ? epicPathOf(item) : undefined;
  const to = chat ? chatPath(slug, chat.key) + (anchor ? `#${anchor}` : "") : anchor ? `${link.to}#${anchor}` : link.to;
  const what = (
    <>
      {key && <span className="shrink-0 text-xs text-ink-3 tnum">{key}</span>}
      <span className={cx("min-w-0 truncate", unread ? "font-medium text-ink" : "text-ink-2")}>{title}</span>
      {snippet && <span className="min-w-0 flex-1 basis-0 truncate text-ink-3 max-md:hidden">{snippet}</span>}
    </>
  );
  const whatStyle =
    "flex min-w-0 items-baseline gap-2 text-left outline-none after:absolute after:inset-0 after:content-[''] focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-accent max-md:mt-0.5 max-md:w-full md:flex-1";
  const label = `${sentence}. ${chat ? title : (item.title ?? "")}`;

  return (
    <div
      data-focused={focused || undefined}
      className={cx(
        "group relative flex gap-2.5 border-b border-line/70 pr-2 pl-3 text-sm max-md:py-2 md:h-9 md:items-center",
        focused ? "bg-hover" : "bg-surface",
      )}
    >
      {focused && <span className="absolute inset-y-0 left-0 w-0.5 bg-accent" aria-hidden />}
      <span className="flex h-5 w-2 shrink-0 items-center justify-center">
        {/* oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- a picture drawn with CSS or SVG, not an image file */}
        {unread && <span className="size-2 rounded-full bg-move" role="img" aria-label={t("inbox.unread")} />}
      </span>
      <span className="flex h-5 shrink-0 items-center">
        <Avatar member={actor} size="sm" />
      </span>

      <div className="min-w-0 flex-1 md:flex md:items-center md:gap-3">
        <p className={cx("flex min-w-0 items-center gap-1.5 md:w-60 md:shrink-0", unread ? "text-ink" : "text-ink-2")}>
          {item.type === "decision_asked" ? (
            <DecisionMark mine={unread} />
          ) : (
            <Icon className="size-3.5 shrink-0 text-ink-3" aria-hidden />
          )}
          <span className="truncate">{sentence}</span>
        </p>
        {epicTo ? (
          <Link
            to={epicTo}
            onClick={() => unread && !readOnly && markOpened(item.id)}
            aria-label={label}
            aria-current={focused || undefined}
            className={whatStyle}
          >
            {what}
          </Link>
        ) : chat ? (
          <Link
            to={to}
            onClick={() => unread && !readOnly && markOpened(item.id)}
            aria-label={label}
            aria-current={focused || undefined}
            className={whatStyle}
          >
            {what}
          </Link>
        ) : taskKey ? (
          <Link
            {...link}
            to={to}
            onClick={() => unread && !readOnly && markOpened(item.id)}
            aria-label={label}
            // J and K move a marker, not the page's focus: the row's link says it is the one they are on.
            aria-current={focused || undefined}
            className={whatStyle}
          >
            {what}
          </Link>
        ) : (
          <button
            type="button"
            onClick={() => onOpen(item)}
            aria-label={label}
            aria-current={focused || undefined}
            className={whatStyle}
          >
            {what}
          </button>
        )}
        {snippet && <p className="mt-0.5 truncate text-ink-3 md:hidden">{snippet}</p>}
      </div>

      <time
        dateTime={new Date(item.created_at).toISOString()}
        title={exact(item.created_at)}
        className="shrink-0 text-xs text-ink-3 tnum md:w-12 md:text-right"
      >
        <Ago ms={item.created_at} />
      </time>
      {!readOnly && (
        <div
          className={cx(
            "z-[1] flex items-center gap-0.5 bg-inherit",
            "max-md:absolute max-md:right-1 max-md:bottom-0.5",
            "md:absolute md:inset-y-0 md:right-2 md:pl-2 md:opacity-0 md:group-hover:opacity-100 md:group-data-[focused]:opacity-100 md:focus-within:opacity-100",
          )}
        >
          <IconButton
            label={unread ? t("inbox.markRead") : t("inbox.markUnread")}
            hint="U"
            size="sm"
            className="max-md:hidden"
            onClick={() => (unread ? markRead([item.id]) : markUnread([item.id]))}
          >
            {unread ? <MailOpen className="size-3.5" /> : <Mail className="size-3.5" />}
          </IconButton>
          <IconButton
            label={t("inbox.archive")}
            hint="E"
            size="sm"
            className="max-md:size-10"
            onClick={() => archive([item.id])}
          >
            <Archive className="size-3.5 max-md:size-4" />
          </IconButton>
        </div>
      )}
    </div>
  );
});
