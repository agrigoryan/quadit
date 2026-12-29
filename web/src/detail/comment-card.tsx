// One comment thread in a task's timeline or on an epic's page: the comment,
// its replies one level deep, and a place to reply, which on a task says
// what the reply would start. Your own comments can be edited and deleted;
// one that waits for an agent's run to take it says so, with Edit and
// Delete at hand until a run takes it (a run is handed it as it is then).

import { memo, useState } from "react";
import { Clock, MoreHorizontal, Pencil, Reply, Trash2 } from "lucide-react";
import { useCan } from "@/data/access";
import { useQueuedFor } from "@/data/task-detail";
import { MOD } from "@/hooks/hotkeys";
import { joinPhrases, t } from "@/lib/i18n";
import { useMe, useMember } from "@/data/selectors";
import { cx } from "@/lib/cx";
import type { Dict } from "@/data/store";
import { exact } from "@/lib/time";
import type { Attached, Message, Member } from "@/types/core";
import { caretToEnd } from "@/detail/caret-to-end";
import { chatOwner, taskOwner } from "@/data/threads";
import { type CommentOn, createComment, deleteComment, projectOf, updateComment } from "@/detail/comment-actions";
import type { Earlier } from "@/detail/timeline-model";
import { RunOutlooks } from "@/detail/run-outlook";
import { Avatar } from "@/ui/avatar";
import { Badge } from "@/ui/badge";
import { Button, IconButton } from "@/ui/button";
import { FileGrid } from "@/ui/file-grid";
import { Markdown, type Writer, writerOf } from "@/ui/markdown";
import { MentionTextarea } from "@/ui/mention-textarea";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/ui/menu";
import { Popover, PopoverContent, PopoverTrigger } from "@/ui/popover";
import { Tooltip } from "@/ui/tooltip";
import { Ago } from "@/ui/ago";

/** A time as "5m", with the exact moment on hover. */
export function When({ at }: { at: number }) {
  return (
    <Tooltip label={exact(at)} side="top">
      <time dateTime={new Date(at).toISOString()} className="shrink-0 text-xs whitespace-nowrap text-ink-3">
        <Ago ms={at} />
      </time>
    </Tooltip>
  );
}

interface BoxProps {
  label: string;
  /** The task's project, whose pages the box writes with their titles (ui/mention-textarea.tsx). */
  projectId?: string;
  initial?: string;
  submitLabel: string;
  onSubmit: (body: string) => void;
  onCancel: () => void;
  /** What to show under the box, from what is written in it. */
  below?: (body: string) => React.ReactNode;
}

/** A small text box with its two buttons: used to edit a comment and to reply. */
export function SmallComposer({ label, projectId, initial = "", submitLabel, onSubmit, onCancel, below }: BoxProps) {
  const [body, setBody] = useState(initial);
  const submit = () => body.trim() && onSubmit(body.trim());
  return (
    <div>
      <MentionTextarea
        autoFocus
        aria-label={label}
        placeholder={label}
        value={body}
        projectId={projectId}
        onChange={setBody}
        onSubmit={submit}
        onFocus={caretToEnd}
        className="min-h-16 text-sm"
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            e.stopPropagation();
            onCancel();
          }
        }}
      />
      {below?.(body)}
      <div className="mt-1.5 flex items-center justify-end gap-2">
        <Button variant="ghost" size="sm" className="max-md:h-9" onClick={onCancel}>
          {t("common.cancel")}
        </Button>
        <Tooltip label={`${MOD} Enter`}>
          <Button variant="primary" size="sm" className="max-md:h-9" disabled={!body.trim()} onClick={submit}>
            {submitLabel}
          </Button>
        </Tooltip>
      </div>
    </div>
  );
}

const evidenceFields = [
  ["checked", "comment.evidence.checked"],
  ["measured", "comment.evidence.measured"],
  ["not_verified", "comment.evidence.notVerified"],
] as const;

/**
 * "edited" on a comment that was changed. When the task's history has what it
 * said before, the word opens that: nothing a person wrote is lost from view.
 */
function Edited({ earlier, by }: { earlier: Earlier[]; by: Writer }) {
  if (earlier.length === 0) return <span className="shrink-0 text-xs text-ink-3">{t("comment.edited")}</span>;
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button
          type="button"
          aria-label={t("comment.editedShow")}
          className="shrink-0 rounded-sm text-xs text-ink-3 underline decoration-dotted underline-offset-2 hover:text-ink data-[state=open]:text-ink max-md:py-1.5"
        >
          {t("comment.edited")}
        </button>
      </PopoverTrigger>
      <PopoverContent aria-label={t("comment.earlier")} className="w-80 max-w-[calc(100vw-1rem)] p-3">
        <h4 className="text-xs font-medium text-ink-2">{t("comment.earlier")}</h4>
        <ol className="mt-1.5 flex flex-col gap-2.5">
          {earlier.map((version, i) => (
            <li key={`${version.until}-${i}`} className="border-l-2 border-line pl-2.5">
              <Markdown text={version.body} tight by={by} className="text-ink-2" />
              <p className="mt-0.5 text-xs text-ink-3">{t("comment.earlierUntil", { when: exact(version.until) })}</p>
            </li>
          ))}
        </ol>
      </PopoverContent>
    </Popover>
  );
}

/**
 * Marks a run's reply shown on its own: what an agent's program said last
 * when its run ended, posted for the person the run was for. A reply whose
 * run the timeline holds is shown inside the run's block instead; this one's
 * run is older than what the copy keeps, so the mark only says what it is.
 */
function RunReply({ author }: { author: Member | undefined }) {
  const agent = author ? `@${author.handle}` : t("common.agent");
  return (
    <Tooltip label={t("comment.fromRunHint", { agent })} side="top">
      <span
        // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- focusable so the keyboard can show the tooltip that says what it is
        tabIndex={0}
        className="min-w-0 shrink truncate text-xs text-ink-3"
      >
        {t("comment.fromRun")}
      </span>
    </Tooltip>
  );
}

interface EntryProps {
  /** What it is written on: an edit that came too late is sent again there. */
  on: CommentOn;
  comment: Message;
  files: Attached[];
  /** What the comment said before each edit, oldest first. */
  earlier: Earlier[];
  /** The task's project: who may delete a comment depends on it. */
  projectId?: string;
  readOnly: boolean;
  onReply?: () => void;
  /** Shown inside its run's block, which says whose run it is. */
  inRun?: boolean;
  /** The agents it waits for, by @handle, until a run takes it. */
  queuedFor?: string[];
}

/** One comment or reply: who, when, what they wrote, and what they attached. */
function Entry({ on, comment, files, earlier, projectId, readOnly, onReply, inRun, queuedFor }: EntryProps) {
  const me = useMe();
  const can = useCan();
  const author = useMember(comment.author_id);
  const [editing, setEditing] = useState(false);
  // The agents it waited for when the edit began: a run may take it, as it was, before the edit is saved.
  const [waitedFor, setWaitedFor] = useState<string[]>([]);
  const [late, setLate] = useState<{ agents: string[]; body: string } | null>(null);
  const edit = () => {
    setWaitedFor(queuedFor ?? []);
    setLate(null);
    setEditing(true);
  };
  const mine = comment.author_id === me.user_id;
  // The server lets only the author edit a comment, and the author or an admin delete it.
  const canDelete = can.editMadeBy(comment.author_id, projectId);
  const evidence = evidenceFields.filter(([field]) => comment.extras?.evidence?.[field]);

  return (
    // Its id is the address of it: a link to the task at #comment-<id> scrolls here (detail/reveal-hash.ts).
    <div id={`comment-${comment.id}`} className="scroll-mt-3 px-3 py-2.5">
      <div className="flex h-6 items-center gap-2">
        <Avatar member={author} size="sm" />
        <span className="min-w-0 truncate text-sm font-medium">{author?.name ?? t("common.someone")}</span>
        {comment.kind === "result" && <Badge tone="ok">{t("comment.result")}</Badge>}
        {comment.run_id && !inRun && <RunReply author={author} />}
        <When at={comment.created_at} />
        {/* An edit by someone else arrives as an event that changes only the text: the history then says it was edited. */}
        {(!!comment.edited_at || earlier.length > 0) && <Edited earlier={earlier} by={writerOf(author)} />}
        <span className="flex-1" />
        {!readOnly && onReply && (
          <IconButton label={t("comment.reply")} size="sm" className="max-md:size-9" onClick={onReply}>
            <Reply className="size-3.5" />
          </IconButton>
        )}
        {!readOnly && canDelete && (
          <Menu>
            <MenuTrigger asChild>
              <IconButton label={t("comment.actions")} size="sm" className="max-md:size-9">
                <MoreHorizontal className="size-3.5" />
              </IconButton>
            </MenuTrigger>
            <MenuContent align="end">
              {mine && (
                <MenuItem icon={<Pencil />} onSelect={edit}>
                  {t("common.edit")}
                </MenuItem>
              )}
              <MenuItem danger icon={<Trash2 />} onSelect={() => deleteComment(comment)}>
                {t("comment.delete")}
              </MenuItem>
            </MenuContent>
          </Menu>
        )}
      </div>

      <div className="mt-1 pl-7">
        {editing ? (
          <SmallComposer
            label={t("comment.editLabel")}
            projectId={projectId}
            initial={comment.body}
            submitLabel={t("common.save")}
            onCancel={() => setEditing(false)}
            onSubmit={(body) => {
              const agents = waitedFor;
              if (body !== comment.body)
                void updateComment(comment, body).then((taken) => {
                  if (taken && agents.length > 0) setLate({ agents, body });
                });
              setEditing(false);
            }}
          />
        ) : (
          <Markdown text={comment.body} tight by={writerOf(author)} />
        )}
        {evidence.length > 0 && (
          <dl className="mt-2 grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5 border-l-2 border-line pl-2.5 text-xs">
            {evidence.map(([field, label]) => (
              <div key={field} className="col-span-2 grid grid-cols-subgrid">
                <dt className="text-ink-3">{t(label)}</dt>
                <dd className="min-w-0 text-ink-2 [overflow-wrap:anywhere]">{comment.extras?.evidence?.[field]}</dd>
              </div>
            ))}
          </dl>
        )}
        <FileGrid files={files} small className="mt-2" />
        {late && !editing && (
          <output className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-ink-2">
            <span>{t("comment.takenBeforeEdit", { agents: joinPhrases(late.agents) })}</span>
            {!readOnly && (
              <Button
                variant="ghost"
                size="sm"
                className="h-6 px-1.5 max-md:h-9"
                onClick={() => {
                  createComment({ on, body: late.body, parentId: comment.parent_id });
                  setLate(null);
                }}
              >
                {t("comment.sendAsNew")}
              </Button>
            )}
            <Button variant="ghost" size="sm" className="h-6 px-1.5 max-md:h-9" onClick={() => setLate(null)}>
              {t("common.dismiss")}
            </Button>
          </output>
        )}
        {!!queuedFor?.length && !editing && (
          <p className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-ink-2">
            <Clock className="size-3.5 shrink-0 text-ink-3" aria-hidden />
            <span>{t("comment.queuedFor", { agents: joinPhrases(queuedFor) })}</span>
            {!readOnly && mine && (
              <Button variant="ghost" size="sm" className="h-6 px-1.5 max-md:h-9" onClick={edit}>
                {t("common.edit")}
              </Button>
            )}
            {!readOnly && canDelete && (
              <Button
                variant="ghost"
                size="sm"
                className="h-6 px-1.5 text-danger max-md:h-9"
                onClick={() => deleteComment(comment)}
              >
                {t("comment.deleteShort")}
              </Button>
            )}
          </p>
        )}
      </div>
    </div>
  );
}

interface Props {
  /** What the thread is on; keep it the same object between renders, the card is drawn again only when it changes. */
  on: CommentOn;
  /** Shown, not answered: the member may not change what it is on. */
  readOnly: boolean;
  comment: Message;
  replies: Message[];
  /** Files by the comment they are on. */
  files: Dict<Attached[]>;
  /** Earlier wordings by comment, from the task's history. */
  history?: Dict<Earlier[]>;
  /** The reply of a run, drawn inside the run's block: no frame of its own. */
  inRun?: boolean;
}

const NO_FILES: Attached[] = [];
const NO_EDITS: Earlier[] = [];

export const CommentCard = memo(function CommentCard({ on, readOnly, comment, replies, files, history, inRun }: Props) {
  const [replying, setReplying] = useState(false);
  const projectId = projectOf(on);
  const queued = useQueuedFor("task" in on ? on.task.id : "chat" in on ? on.chat.id : undefined);
  return (
    <article className={cx(!inRun && "rounded-lg border border-line")}>
      <Entry
        on={on}
        inRun={inRun}
        comment={comment}
        files={files[comment.id] ?? NO_FILES}
        earlier={history?.[comment.id] ?? NO_EDITS}
        projectId={projectId}
        readOnly={readOnly}
        onReply={() => setReplying(true)}
        queuedFor={queued[comment.id]}
      />
      {replies.map((reply) => (
        <div key={reply.id} className="ml-7 border-t border-line">
          <Entry
            on={on}
            comment={reply}
            files={files[reply.id] ?? NO_FILES}
            earlier={history?.[reply.id] ?? NO_EDITS}
            projectId={projectId}
            readOnly={readOnly}
            queuedFor={queued[reply.id]}
          />
        </div>
      ))}
      {replying && (
        <div className="ml-7 border-t border-line px-3 py-2.5">
          <SmallComposer
            label={t("comment.replyPlaceholder")}
            projectId={projectId}
            submitLabel={t("comment.sendReply")}
            onCancel={() => setReplying(false)}
            below={
              // On a task or in a chat, the line its comment box shows: what the reply would start.
              "task" in on || "chat" in on
                ? (body) => (
                    <RunOutlooks
                      task={"task" in on ? taskOwner(on.task) : chatOwner(on.chat)}
                      body={body}
                      handTo={null}
                      thread={[comment, ...replies]}
                      className="pt-1.5"
                    />
                  )
                : undefined
            }
            onSubmit={(body) => {
              createComment({ on, body, parentId: comment.id });
              setReplying(false);
            }}
          />
        </div>
      )}
    </article>
  );
});
