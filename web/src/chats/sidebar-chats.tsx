// The sidebar's "Chats", under Inbox and My work: the reader's own chats,
// newest activity first, at most eight, a dot on one whose agent is working
// or whose agent's last message is unread; then "New chat" and "All chats".
// Folded to icons, only those two.

import { MessageSquare, MessagesSquare, SquarePen } from "lucide-react";
import { t } from "@/lib/i18n";
import { SIDEBAR_CHATS, useChatsWithNews, useMyChats } from "@/chats/data";
import { chatPath } from "@/nav/task-link";
import { NavItem, NavSection } from "@/ui/nav-item";

export function SidebarChats({ slug, collapsed }: { slug: string; collapsed: boolean }) {
  const chats = useMyChats().slice(0, SIDEBAR_CHATS);
  const news = useChatsWithNews(chats);
  return (
    <NavSection title={t("chats.nav")} collapsed={collapsed}>
      {!collapsed &&
        chats.map((chat) => (
          <NavItem
            key={chat.id}
            to={chatPath(slug, chat.key)}
            label={chat.title}
            icon={<MessageSquare />}
            dot={news.has(chat.id) ? t("chats.news") : undefined}
          />
        ))}
      <NavItem to={`/${slug}/chats/new`} label={t("chats.new")} icon={<SquarePen />} collapsed={collapsed} end />
      <NavItem to={`/${slug}/chats`} label={t("chats.all")} icon={<MessagesSquare />} collapsed={collapsed} end />
    </NavSection>
  );
}
