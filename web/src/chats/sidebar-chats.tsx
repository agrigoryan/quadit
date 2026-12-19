// The sidebar's "Chats", under Inbox and My work: the reader's own chats,
// grouped by what they need: "Needs you" (a question or an approval waits
// on the reader), "Working" (its agent is at work,
// or starting: a run asked for, or a chat sent from here whose row has not
// come), then "Recent" by last activity; at most
// eight in all, then "New chat" (for one who may start one) and "All
// chats". A row: the agent's avatar, the title (in medium weight, with a
// small dot, when it holds something unread), and at its right one mark. A row changes group only as its state changes, and nothing
// moves while the pointer is over the list. Folded to icons, only New chat
// and All chats.

import { useMemo, useState } from "react";
import { MessagesSquare, SquarePen } from "lucide-react";
import { NavLink } from "react-router";
import { SIDEBAR_CHATS, useMayStartChat, useMyChats } from "@/chats/data";
import { ChatContextMenu } from "@/chats/chat-context-menu";
import { type ChatGroups, type ChatMark, groupChats, useChatMarks } from "@/chats/list-state";
import { type StartingChat, titleFrom, useStartingChats } from "@/chats/starting";
import { useLookup, useMember } from "@/data/selectors";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { ui } from "@/lib/ui-state";
import { chatPath } from "@/nav/task-link";
import type { Chat } from "@/types/chats";
import { Avatar } from "@/ui/avatar";
import { NavItem, NavSection } from "@/ui/nav-item";

const row =
  "group flex h-7 items-center gap-2 rounded-md px-2 text-sm text-ink-2 transition-colors hover:bg-press/60 hover:text-ink aria-[current=page]:bg-press aria-[current=page]:text-ink";

/** The mark at a row's right, in words for those who cannot see its colour. */
export function MarkWord({ mark }: { mark: ChatMark }) {
  if (!mark) return null;
  // Unread: the title in medium weight, and a small dot; the words are in the row's name.
  if (mark === "unread") return <span aria-hidden className="mr-1 size-1.5 shrink-0 rounded-full bg-ink-2" />;
  return (
    <span
      className={cx(
        "shrink-0 text-2xs font-medium",
        mark === "needs" && "rounded-sm bg-move px-1 text-move-ink",
        mark === "working" && "text-accent-text",
        (mark === "starting" || mark === "held" || mark === "waiting") && "text-ink-3",
        mark === "failed" && "text-danger",
      )}
    >
      {t(`chats.mark.${mark}`)}
    </span>
  );
}

function ChatRow({ slug, chat, mark }: { slug: string; chat: Chat; mark: ChatMark }) {
  const agent = useMember(chat.agent_id);
  return (
    <ChatContextMenu slug={slug} chatKey={chat.key} chat={chat}>
      <NavLink
        to={chatPath(slug, chat.key)}
        onClick={() => ui.setDrawer(false)}
        // Its title, then its mark in words.
        aria-label={mark ? `${chat.title}, ${t(`chats.mark.${mark}`)}` : chat.title}
        className={row}
      >
        <Avatar member={agent} size="xs" />
        <span className={cx("min-w-0 flex-1 truncate", mark === "unread" && "font-medium text-ink")}>{chat.title}</span>
        <MarkWord mark={mark} />
      </NavLink>
    </ChatContextMenu>
  );
}

/** A chat sent from this page whose row has not come yet. */
function StartingRow({ slug, chat }: { slug: string; chat: StartingChat }) {
  const agent = useMember(chat.agentId);
  const content = (
    <>
      <Avatar member={agent} size="xs" />
      <span className="min-w-0 flex-1 truncate">{titleFrom(chat.message)}</span>
      <MarkWord mark="starting" />
    </>
  );
  return chat.key ? (
    <NavLink to={chatPath(slug, chat.key)} className={row}>
      {content}
    </NavLink>
  ) : (
    <span className={row}>{content}</span>
  );
}

function Group({ title, children }: { title?: string; children: React.ReactNode }) {
  return (
    <>
      {title && <h3 className="mt-1.5 mb-0.5 px-2 text-2xs font-medium tracking-wide text-ink-3 uppercase">{title}</h3>}
      {children}
    </>
  );
}

/** The ids of each group, as they stood when the pointer came over the list. */
type Frozen = Record<keyof ChatGroups, string[]>;

export function SidebarChats({ slug, collapsed }: { slug: string; collapsed: boolean }) {
  const mine = useMyChats();
  // Folded to icons, no chat is listed: nothing to work out.
  const marks = useChatMarks(mine, !collapsed);
  const groups = useMemo(() => groupChats(mine, marks, SIDEBAR_CHATS), [mine, marks]);
  const chats = useLookup("chats");
  // Once its row has come, its run says it is starting.
  const starting = useStartingChats((s) => s.starting).filter((c) => !chats[c.id]);
  const mayStart = useMayStartChat();
  const [frozen, setFrozen] = useState<Frozen | null>(null);
  // While the pointer is over the list, each row stays in the group and the place it had; its mark still changes.
  const shown: ChatGroups = frozen
    ? {
        needs: frozen.needs.flatMap((id) => chats[id] ?? []),
        working: frozen.working.flatMap((id) => chats[id] ?? []),
        recent: frozen.recent.flatMap((id) => chats[id] ?? []),
      }
    : groups;
  const ids = (list: Chat[]) => list.map((c) => c.id);
  const split = shown.needs.length + shown.working.length + starting.length > 0;
  const rows = (list: Chat[]) =>
    list.map((chat) => <ChatRow key={chat.id} slug={slug} chat={chat} mark={marks.get(chat.id) ?? null} />);
  return (
    <NavSection title={t("chats.nav")} collapsed={collapsed}>
      {!collapsed && (
        <div
          className="flex flex-col gap-px"
          onPointerEnter={() =>
            setFrozen({ needs: ids(groups.needs), working: ids(groups.working), recent: ids(groups.recent) })
          }
          onPointerLeave={() => setFrozen(null)}
        >
          {shown.needs.length > 0 && <Group title={t("chats.group.needs")}>{rows(shown.needs)}</Group>}
          {(shown.working.length > 0 || starting.length > 0) && (
            <Group title={t("chats.group.working")}>
              {starting.map((chat) => (
                <StartingRow key={chat.id} slug={slug} chat={chat} />
              ))}
              {rows(shown.working)}
            </Group>
          )}
          {shown.recent.length > 0 && (
            <Group title={split ? t("chats.group.recent") : undefined}>{rows(shown.recent)}</Group>
          )}
        </div>
      )}
      {mayStart && (
        <NavItem
          to={`/${slug}/chats/new`}
          label={t("chats.new")}
          icon={<SquarePen />}
          collapsed={collapsed}
          hint="Shift N"
          end
        />
      )}
      <NavItem to={`/${slug}/chats`} label={t("chats.all")} icon={<MessagesSquare />} collapsed={collapsed} end />
    </NavSection>
  );
}
