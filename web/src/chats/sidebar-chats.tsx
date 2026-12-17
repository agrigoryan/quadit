// The sidebar's "Chats", under Inbox and My work: the reader's own chats,
// newest activity first, at most eight, a dot on one whose agent is working
// or whose newest message is its agent's and unread, each said in words;
// then "New chat" (for one who may start one) and "All chats".
// Folded to icons, only those two.

import { useMemo } from "react";
import { MessageSquare, MessagesSquare, SquarePen } from "lucide-react";
import { t } from "@/lib/i18n";
import { type ChatNews, SIDEBAR_CHATS, useChatNews, useMayStartChat, useMyChats } from "@/chats/data";
import { useMember } from "@/data/selectors";
import type { Task } from "@/types/core";
import { chatPath } from "@/nav/task-link";
import { NavItem, NavSection } from "@/ui/nav-item";

function ChatItem({ slug, chat, news }: { slug: string; chat: Task; news: ChatNews | undefined }) {
  const agent = useMember(chat.assignee_id);
  const said =
    news === "working"
      ? t("chats.news.working", { agent: agent ? `@${agent.handle}` : t("common.agent") })
      : news === "reply"
        ? t("chats.news.reply")
        : undefined;
  return <NavItem to={chatPath(slug, chat.key)} label={chat.title} icon={<MessageSquare />} dot={said} />;
}

export function SidebarChats({ slug, collapsed }: { slug: string; collapsed: boolean }) {
  const mine = useMyChats();
  const chats = useMemo(() => mine.slice(0, SIDEBAR_CHATS), [mine]);
  // Folded to icons, no chat is listed: nothing to work out.
  const news = useChatNews(chats, !collapsed);
  const mayStart = useMayStartChat();
  return (
    <NavSection title={t("chats.nav")} collapsed={collapsed}>
      {!collapsed && chats.map((chat) => <ChatItem key={chat.id} slug={slug} chat={chat} news={news.get(chat.id)} />)}
      {mayStart && (
        <NavItem to={`/${slug}/chats/new`} label={t("chats.new")} icon={<SquarePen />} collapsed={collapsed} end />
      )}
      <NavItem to={`/${slug}/chats`} label={t("chats.all")} icon={<MessagesSquare />} collapsed={collapsed} end />
    </NavSection>
  );
}
