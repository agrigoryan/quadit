// A person's message in a chat, as a bubble: the reader's own on the right,
// with no avatar and no name, its time on hover; someone else's on the left
// under their name. Its files show under its words. The reader's own can be
// edited and deleted from the menu beside it, and one that waits for a run
// to take it says so, with Edit and Delete at hand until one does.

import { memo, useState } from "react";
import { Clock, MoreHorizontal, Pencil, Trash2 } from "lucide-react";
import type { MessageItem } from "@/chats/turns";
import { useCan } from "@/data/access";
import { useMember } from "@/data/selectors";
import { type CommentOn, deleteComment, projectOf, updateComment } from "@/detail/comment-actions";
import { SmallComposer, When } from "@/detail/comment-card";
import { cx } from "@/lib/cx";
import { joinPhrases, t } from "@/lib/i18n";
import type { Attached } from "@/types/core";
import { Avatar } from "@/ui/avatar";
import { Button, IconButton } from "@/ui/button";
import { FileGrid } from "@/ui/file-grid";
import { Markdown, writerOf } from "@/ui/markdown";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/ui/menu";

interface Props {
  item: MessageItem;
  on: CommentOn;
  files: Attached[];
  readOnly: boolean;
  /** The agents it waits for, by @handle, until a run takes it. */
  queuedFor?: string[];
}

export const MessageBubble = memo(function MessageBubble({ item, on, files, readOnly, queuedFor }: Props) {
  const { message, mine } = item;
  const author = useMember(message.author_id);
  const can = useCan();
  const [editing, setEditing] = useState(false);
  const canDelete = !readOnly && can.editMadeBy(message.author_id, projectOf(on));
  const name = author?.name ?? t("common.someone");
  const time = (
    <span className="opacity-0 transition-opacity group-hover/message:opacity-100 group-focus-within/message:opacity-100">
      <When at={message.created_at} />
    </span>
  );
  const actions = (mine || canDelete) && !readOnly && !editing && (
    <Menu>
      <MenuTrigger asChild>
        <IconButton
          label={t("comment.actions")}
          size="sm"
          className="opacity-0 transition-opacity group-hover/message:opacity-100 focus-visible:opacity-100 data-[state=open]:opacity-100 max-md:size-9 max-md:opacity-100"
        >
          <MoreHorizontal className="size-3.5" />
        </IconButton>
      </MenuTrigger>
      <MenuContent align={mine ? "end" : "start"}>
        {mine && (
          <MenuItem icon={<Pencil />} onSelect={() => setEditing(true)}>
            {t("common.edit")}
          </MenuItem>
        )}
        {canDelete && (
          <MenuItem danger icon={<Trash2 />} onSelect={() => deleteComment(message)}>
            {t("comment.delete")}
          </MenuItem>
        )}
      </MenuContent>
    </Menu>
  );

  return (
    // Its id is the address of it: a link at #comment-<id> scrolls here (detail/reveal-hash.ts).
    <article
      id={`comment-${message.id}`}
      aria-label={mine ? t("chats.bubble.mine") : t("chats.bubble.theirs", { name })}
      className={cx("group/message flex scroll-mt-3 flex-col gap-1", mine ? "items-end" : "items-start")}
    >
      {!mine && (
        <div className="flex items-center gap-1.5 text-xs">
          <Avatar member={author} size="xs" />
          <span className="font-medium text-ink">{name}</span>
          {time}
        </div>
      )}
      <div className={cx("flex max-w-[85%] items-start gap-1", mine ? "flex-row-reverse" : "flex-row")}>
        <div
          className={cx(
            "min-w-0 rounded-2xl px-3.5 py-2 [overflow-wrap:anywhere]",
            mine ? "rounded-br-md bg-sunken" : "rounded-bl-md border border-line bg-surface",
            editing && "w-[min(36rem,80vw)]",
          )}
        >
          {editing ? (
            <SmallComposer
              label={t("comment.editLabel")}
              projectId={projectOf(on)}
              initial={message.body}
              submitLabel={t("common.save")}
              onCancel={() => setEditing(false)}
              onSubmit={(body) => {
                if (body !== message.body) void updateComment(message, body);
                setEditing(false);
              }}
            />
          ) : (
            <Markdown text={message.body} by={writerOf(author)} className="text-ink" />
          )}
          {files.length > 0 && <FileGrid files={files} small className="mt-2" />}
        </div>
        {actions}
      </div>
      {(mine || !!message.edited_at) && (
        <div className="flex items-center gap-1.5 px-1">
          {!!message.edited_at && <span className="text-xs text-ink-3">{t("comment.edited")}</span>}
          {mine && time}
        </div>
      )}
      {!!queuedFor?.length && !editing && (
        <p className="flex flex-wrap items-center gap-x-2 gap-y-1 px-1 text-xs text-ink-2">
          <Clock className="size-3.5 shrink-0 text-ink-3" aria-hidden />
          <span>{t("comment.queuedFor", { agents: joinPhrases(queuedFor) })}</span>
          {!readOnly && mine && (
            <Button variant="ghost" size="sm" className="h-6 px-1.5 max-md:h-9" onClick={() => setEditing(true)}>
              {t("common.edit")}
            </Button>
          )}
          {canDelete && (
            <Button
              variant="ghost"
              size="sm"
              className="h-6 px-1.5 text-danger max-md:h-9"
              onClick={() => deleteComment(message)}
            >
              {t("comment.deleteShort")}
            </Button>
          )}
        </p>
      )}
    </article>
  );
});
