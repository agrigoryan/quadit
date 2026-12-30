// The comment thread of one option (or of a decision as a whole): a quiet
// toggle that shows the count, and the thread itself with a one-line box.
// On an agent's open question this is where a person asks back: under what
// they wrote is how far it got with the agent, whose reply comes here too.

import { useState } from "react";
import { Loader, MessageSquare, SendHorizontal } from "lucide-react";
import { cx } from "@/lib/cx";
import { MOD } from "@/hooks/hotkeys";
import { t } from "@/lib/i18n";
import { useMember, useRows } from "@/data/selectors";
import { type MessageAsk, useAsks } from "@/data/task-detail";
import { useThreadTaskOrChat } from "@/data/threads";
import { MessageAsks } from "@/detail/message-asks";
import { mentioned } from "@/detail/run-outlook";
import { exact } from "@/lib/time";
import type { Decision, Member, Message } from "@/types/core";
import { Avatar } from "@/ui/avatar";
import { IconButton } from "@/ui/button";
import { Markdown, writerOf } from "@/ui/markdown";
import { MentionTextarea } from "@/ui/mention-textarea";
import { addComment } from "@/decisions/actions";
import { nameOf, useAnswerer, useThread } from "@/decisions/data";
import { Ago } from "@/ui/ago";

interface Subject {
  decision: Decision;
  /** Leave out for the thread on the decision as a whole. */
  optionId?: string;
}

const useSubjectThread = ({ decision, optionId }: Subject) =>
  useThread(optionId ? { option: optionId } : { decision: decision.id });

interface ToggleProps extends Subject {
  open: boolean;
  onToggle: () => void;
  /** What it says while the thread is empty; "Comment" without. */
  label?: string;
  className?: string;
}

/** "2 comments" or "Comment": opens and closes the thread. */
export function ThreadToggle({ open, onToggle, label, className, ...subject }: ToggleProps) {
  const count = useSubjectThread(subject).length;
  return (
    <button
      type="button"
      aria-expanded={open}
      onClick={onToggle}
      className={cx(
        "inline-flex h-7 items-center gap-1.5 rounded-md px-1.5 text-xs hover:bg-hover hover:text-ink aria-expanded:bg-hover aria-expanded:text-ink max-sm:h-9",
        count > 0 ? "font-medium text-ink" : "text-ink-2",
        className,
      )}
    >
      <MessageSquare className="size-3.5" aria-hidden />
      {count > 0 ? t("decision.comments", { n: count }) : (label ?? t("decision.comment"))}
    </button>
  );
}

/**
 * The agent answering `last`, the thread's last comment, if one is: a run
 * of it here, for who wrote the comment, is at work that began after it. A
 * comment that names others is for them. One written while a run works says
 * itself how far it got (asks).
 */
function useAnswering(decision: Decision, last: Message | undefined): Member | undefined {
  const runs = useRows("runs");
  const answerer = useAnswerer(decision);
  const author = useMember(last?.author_id);
  if (!last || !answerer || decision.state !== "open" || last.author_id === answerer.user_id) return undefined;
  const named = mentioned(last.body).filter((handle) => handle !== author?.handle);
  if (named.length > 0 && !named.includes(answerer.handle)) return undefined;
  const answers = runs.some(
    (run) =>
      run.thread_id === decision.thread_id &&
      run.agent_id === answerer.user_id &&
      run.asked_by === last.author_id &&
      (run.state === "claimed" || run.state === "running") &&
      (run.claimed_at ?? 0) >= last.created_at,
  );
  return answers ? answerer : undefined;
}

function Answering({ agent }: { agent: Member }) {
  return (
    <output className="flex min-h-6 items-center gap-1.5 text-xs text-ink-2">
      <Loader className="size-3.5 animate-spin text-accent-text [animation-duration:2.4s]" aria-hidden />
      {t("decision.answering", { agent: nameOf(agent, t("common.agent")) })}
    </output>
  );
}

/** One comment as a line of a conversation: who, when, what, and, given `asks`, how far it got. */
export function CommentEntry({
  comment,
  asks,
  answering,
}: {
  comment: Message;
  asks?: MessageAsk[];
  answering?: Member;
}) {
  const author = useMember(comment.author_id);
  return (
    <li className="flex gap-2">
      <Avatar member={author} size="xs" className="mt-0.5" />
      <div className="min-w-0 flex-1">
        <p className="flex items-baseline gap-1.5 text-xs">
          <span className="truncate font-medium text-ink">{nameOf(author, t("common.someone"))}</span>
          <time className="shrink-0 text-ink-3" title={exact(comment.created_at)}>
            <Ago ms={comment.created_at} />
          </time>
        </p>
        <Markdown text={comment.body} tight by={writerOf(author)} />
        {answering ? <Answering agent={answering} /> : <MessageAsks asks={asks} />}
      </div>
    </li>
  );
}

interface BodyProps extends Subject {
  placeholder: string;
  autoFocus?: boolean;
  className?: string;
  /** Shows the comments without the box to add one. */
  readOnly?: boolean;
}

/** The comments and the box to add one. Cmd/Ctrl-Enter sends. */
export function ThreadBody({ placeholder, autoFocus, className, readOnly, ...subject }: BodyProps) {
  const comments = useSubjectThread(subject);
  const { decision } = subject;
  const asks = useAsks(useThreadTaskOrChat(decision.thread_id)?.row.id);
  const last = comments.at(-1);
  const answering = useAnswering(decision, last);
  const [draft, setDraft] = useState("");

  function submit() {
    const body = draft.trim();
    if (!body) return;
    addComment(subject.decision, subject.optionId, body);
    setDraft("");
  }

  return (
    <div className={cx("flex flex-col gap-2.5", className)}>
      {comments.length > 0 && (
        <ul className="flex flex-col gap-2.5">
          {comments.map((c) => (
            <CommentEntry key={c.id} comment={c} asks={asks[c.id]} answering={c === last ? answering : undefined} />
          ))}
        </ul>
      )}
      {!readOnly && (
        <div className="flex items-end gap-1">
          <div className="min-w-0 flex-1">
            <MentionTextarea
              value={draft}
              onChange={setDraft}
              onSubmit={submit}
              rows={1}
              autoFocus={autoFocus}
              placeholder={placeholder}
              aria-label={placeholder}
              className="min-h-8 max-sm:min-h-10 max-sm:py-2 max-sm:text-base"
            />
          </div>
          <IconButton
            label={t("decision.commentSend")}
            hint={`${MOD} ↵`}
            disabled={!draft.trim()}
            onClick={submit}
            className="mb-0.5 max-sm:size-10"
          >
            <SendHorizontal className="size-4" />
          </IconButton>
        </div>
      )}
    </div>
  );
}
