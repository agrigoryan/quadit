// An edit of a message an agent had already: it does not reach that agent,
// so its writer is told, with what they wrote ready to send as a new one.

import { useState } from "react";
import { getState } from "@/data/store";
import type { MessageAsk } from "@/data/task-detail";
import { type CommentOn, createComment, updateComment } from "@/detail/comment-actions";
import { joinPhrases, t } from "@/lib/i18n";
import type { Message } from "@/types/core";
import { Button } from "@/ui/button";

interface Late {
  agents: string[];
  body: string;
}

/** Whether an agent works on a thread: a message its run began with asks nothing more, and is what it works on. */
const isWorkedOn = (threadId: string) =>
  Object.values(getState().collections.runs).some(
    (run) => run.thread_id === threadId && (run.state === "claimed" || run.state === "running"),
  );

/** Editing a message: `begin` as its editor opens, `save` with what was written, `late` once an agent had it before that. */
export function useEdit(message: Message, asks: readonly MessageAsk[] | undefined) {
  const [editing, setEditing] = useState(false);
  // Whether an agent still had to do with it when the edit began: a run may take it, as it was, before the edit is
  // saved. One that all are done with is corrected with no word of them.
  const [current, setCurrent] = useState(false);
  const [late, setLate] = useState<Late | null>(null);
  return {
    editing,
    late: editing ? null : late,
    begin: () => {
      setCurrent(!!asks?.length || isWorkedOn(message.thread_id));
      setLate(null);
      setEditing(true);
    },
    cancel: () => setEditing(false),
    save: (body: string) => {
      if (body !== message.body)
        void updateComment(message, body).then((agents) => {
          if (agents.length > 0 && current) setLate({ agents, body });
        });
      setEditing(false);
    },
    dismiss: () => setLate(null),
  };
}

interface Props {
  on: CommentOn;
  message: Message;
  late: Late;
  readOnly: boolean;
  onDone: () => void;
  className?: string;
}

export function LateEdit({ on, message, late, readOnly, onDone, className = "" }: Props) {
  return (
    <output className={`flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-ink-2 ${className}`}>
      <span>{t("comment.takenBeforeEdit", { agents: joinPhrases(late.agents) })}</span>
      {!readOnly && (
        <Button
          variant="ghost"
          size="sm"
          className="h-6 px-1.5 max-md:h-9"
          onClick={() => {
            createComment({ on, body: late.body, parentId: message.parent_id });
            onDone();
          }}
        >
          {t("comment.sendAsNew")}
        </Button>
      )}
      <Button variant="ghost" size="sm" className="h-6 px-1.5 max-md:h-9" onClick={onDone}>
        {t("common.dismiss")}
      </Button>
    </output>
  );
}
