// Right-click menu and shared rename dialog for a chat row (sidebar and All chats).

import { type ReactElement, useState } from "react";
import { Archive, Link2, Pencil, RotateCcw, Trash2 } from "lucide-react";
import { archiveChat, renameChat, trashChat } from "@/chats/actions";
import { useCan } from "@/data/access";
import { copyAndSay } from "@/data/files";
import { t } from "@/lib/i18n";
import { chatPath } from "@/nav/task-link";
import type { Chat } from "@/types/chats";
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuItem,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from "@/ui/context-menu";
import { FormField, useFieldErrors } from "@/ui/form";
import { FormDialog } from "@/ui/form-dialog";
import { Input } from "@/ui/input";

export function RenameChatDialog({ chat, onClose }: { chat: Chat; onClose: () => void }) {
  const [title, setTitle] = useState(chat.title);
  const errors = useFieldErrors();
  const next = title.replace(/\s+/g, " ").trim();
  return (
    <FormDialog
      title={t("chats.renameTitle")}
      submit={t("common.save")}
      ready={!!next && next !== chat.title}
      errors={errors}
      onSubmit={() => renameChat(chat, next)}
      onClose={onClose}
    >
      <FormField label={t("chats.rename")} htmlFor="chat-title">
        <Input id="chat-title" value={title} onChange={(e) => setTitle(e.target.value)} maxLength={80} />
      </FormField>
    </FormDialog>
  );
}

/** Wraps a chat row with its custom right-click menu. */
export function ChatContextMenu({
  slug,
  chatKey,
  chat,
  children,
}: {
  slug: string;
  chatKey: string;
  chat?: Chat;
  children: ReactElement;
}) {
  const can = useCan();
  const [renaming, setRenaming] = useState(false);
  const editable = Boolean(chat && can.keepChat(chat) && !chat.deleted_at);

  return (
    <>
      <ContextMenu>
        <ContextMenuTrigger asChild>{children}</ContextMenuTrigger>
        <ContextMenuContent>
          <ContextMenuItem
            icon={<Link2 />}
            onSelect={() => void copyAndSay(window.location.origin + chatPath(slug, chatKey))}
          >
            {t("palette.copyLink")}
          </ContextMenuItem>
          {editable && chat && (
            <>
              <ContextMenuSeparator />
              <ContextMenuItem icon={<Pencil />} onSelect={() => setRenaming(true)}>
                {t("chats.renameTitle")}
              </ContextMenuItem>
              <ContextMenuItem
                icon={chat.archived_at ? <RotateCcw /> : <Archive />}
                onSelect={() => archiveChat(chat, !chat.archived_at)}
              >
                {chat.archived_at ? t("chats.unarchive") : t("chats.archive")}
              </ContextMenuItem>
              <ContextMenuSeparator />
              <ContextMenuItem icon={<Trash2 />} danger onSelect={() => trashChat(chat, true)}>
                {t("chats.delete")}
              </ContextMenuItem>
            </>
          )}
        </ContextMenuContent>
      </ContextMenu>
      {renaming && chat && <RenameChatDialog chat={chat} onClose={() => setRenaming(false)} />}
    </>
  );
}
