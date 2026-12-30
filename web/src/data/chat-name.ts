// What a chat is called: by whose it is. A project's main chat bears the
// project's name; a person's own is the workspace chat, which only they see.

import { useCallback } from "react";
import { getRowEvenIfGone, useLookupEvenIfGone } from "@/data/selectors";
import { t } from "@/lib/i18n";
import type { Chat } from "@/types/chats";
import type { Project } from "@/types/core";

type Whose = Pick<Chat, "project_id">;

const nameOf = (chat: Whose, project: Project | undefined) =>
  chat.project_id ? t("chats.ofProject", { project: project?.name ?? "" }) : t("chats.workspace");

/** A chat's name, by its row: for lists of what may be in several chats. */
export function useChatNames(): (chat: Whose) => string {
  const projects = useLookupEvenIfGone("projects");
  return useCallback((chat) => nameOf(chat, projects[chat.project_id ?? ""]), [projects]);
}

/** useChatNames outside a component. */
export const getChatName = (chat: Whose): string => nameOf(chat, getRowEvenIfGone("projects", chat.project_id));
