// A chat's row in the sidebar (a project's Chat, the Workspace chat), with
// a dot that says where it stands (chats/marks.ts): loud when it needs the
// reader, in the accent while its agent is at work, quiet for the rest.

import type { ReactNode } from "react";
import { useMainChat } from "@/chats/data";
import { useChatMark } from "@/chats/marks";
import { t } from "@/lib/i18n";
import { NavItem } from "@/ui/nav-item";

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

export function ChatNavItem({ projectId, ...item }: Props) {
  const mark = useChatMark(useMainChat(projectId));
  const tone = mark === "needs" ? "loud" : mark === "working" || mark === "starting" ? "working" : "quiet";
  return <NavItem {...item} dot={mark ? t(`chats.mark.${mark}`) : undefined} dotTone={tone} />;
}
