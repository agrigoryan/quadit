// A person's message in a chat, as a bubble: the reader's own on the right,
// with no avatar and no name, its time on hover; someone else's on the left
// under their name. Its files show under its words. The reader's own can be
// edited and deleted from the menu beside it, and one that asks the agent
// says how far it got (detail/message-asks.tsx).

import { memo } from "react";
import { Clock, MoreHorizontal, Pencil, Trash2 } from "lucide-react";
import type { MessageItem } from "@/chats/turns";
import { useCan } from "@/data/access";
import { useMember } from "@/data/selectors";
import type { MessageAsk } from "@/data/task-detail";
import { type CommentOn, deleteComment, projectOf } from "@/detail/comment-actions";
import { SmallComposer, When } from "@/detail/comment-card";
import { LateEdit, useEdit } from "@/detail/late-edit";
import { MessageAsks } from "@/detail/message-asks";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import type { Attached } from "@/types/core";
import { Avatar } from "@/ui/avatar";
import { IconButton } from "@/ui/button";
import { FileGrid } from "@/ui/file-grid";
import { Markdown, writerOf } from "@/ui/markdown";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/ui/menu";

interface Props {
  item: MessageItem;
  on: CommentOn;
  files: Attached[];
  readOnly: boolean;
  /** How far it got with the agents it asks. */
  asks?: MessageAsk[];
}

export const MessageBubble = memo(function MessageBubble({ item, on, files, readOnly, asks }: Props) {
  const { message, mine } = item;
  const author = useMember(message.author_id);
  const can = useCan();
  const edit = useEdit(message, asks);
  const { editing } = edit;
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
          <MenuItem icon={<Pencil />} onSelect={edit.begin}>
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
              onCancel={edit.cancel}
              onSubmit={edit.save}
            />
          ) : (
            <Markdown text={message.body} by={writerOf(author)} className="text-ink" />
          )}
          {files.length > 0 && <FileGrid files={files} small className="mt-2" />}
        </div>
        {actions}
      </div>
      {(mine || !!message.edited_at || !!message.schedule_id) && (
        <div className="flex items-center gap-1.5 px-1">
          {!!message.schedule_id && (
            <span className="flex items-center gap-1 text-xs text-ink-3">
              <Clock className="size-3" aria-hidden />
              {t("chats.bubble.scheduled")}
            </span>
          )}
          {!!message.edited_at && <span className="text-xs text-ink-3">{t("comment.edited")}</span>}
          {mine && time}
        </div>
      )}
      {edit.late && (
        <LateEdit
          on={on}
          message={message}
          late={edit.late}
          readOnly={readOnly}
          onDone={edit.dismiss}
          className="px-1"
        />
      )}
      {!editing && (
        <MessageAsks
          // Another text is another message to the agents: what was said of the one before is not said of it.
          key={message.edited_at ?? 0}
          asks={asks}
          onEdit={!readOnly && mine ? edit.begin : undefined}
          onDelete={canDelete ? () => deleteComment(message) : undefined}
          className="px-1"
        />
      )}
    </article>
  );
});
