// A chat's row in the sidebar (a project's Chat, the Workspace chat), with
// a mark that says where it stands (chats/marks.ts), drawn as the sidebar's
// marks are (ui/nav-item.tsx).

import type { ReactNode } from "react";
import { useMatch } from "react-router";
import { useMainChat } from "@/chats/data";
import { type ChatMark, useChatMark } from "@/chats/marks";
import { t } from "@/lib/i18n";
import { NavItem, type NavMark } from "@/ui/nav-item";

interface Props {
  /** Whose main chat: a project's; the reader's own without. */
  projectId?: string;
  to: string;
  label: string;
  icon: ReactNode;
  hint?: string;
  nested?: boolean;
  collapsed?: boolean;
}

const KINDS: Record<NonNullable<ChatMark>, NavMark["kind"]> = {
  needs: "needs",
  working: "working",
  starting: "working",
  held: "waiting",
  waiting: "waiting",
  failed: "failed",
  unread: "new",
};

export function ChatNavItem({ projectId, ...item }: Props) {
  // Opened, it is being read: what comes is no news to say in its row.
  const open = useMatch(item.to) !== null;
  const stands = useChatMark(useMainChat(projectId));
  const mark = open && stands === "unread" ? null : stands;
  return <NavItem {...item} mark={mark ? { kind: KINDS[mark], label: t(`chats.mark.${mark}`) } : undefined} />;
}
