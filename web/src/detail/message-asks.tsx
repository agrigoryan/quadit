// The line under a message that asks an agent: how far it got with each.
// Waiting (Quadit has it, the agent does not yet), received (the agent took
// it while it works), or for the next run (the run going on is not given
// it). While it waits it can still be edited or deleted, and what the agent
// reads is as it is then. The server tells of a message only while its run
// is open; what this line said while it was watched stays said, so that the
// run's end does not take a line out from above its reply.

import { useState } from "react";
import { Check, Clock } from "lucide-react";
import type { MessageAsk } from "@/data/task-detail";
import { joinPhrases, t } from "@/lib/i18n";
import { cx } from "@/lib/cx";
import { Button } from "@/ui/button";

const STATES = ["received", "waiting", "next_run"] as const;

const words = {
  waiting: "comment.asks.waiting",
  received: "comment.asks.received",
  next_run: "comment.asks.nextRun",
} as const;

/** The agents, by @handle, that did not take it yet. */
export const waitingFor = (asks: readonly MessageAsk[] | undefined): string[] =>
  (asks ?? []).filter((a) => a.state !== "received").map((a) => a.agent);

interface Props {
  asks: readonly MessageAsk[] | undefined;
  /** Edits it, for who may. */
  onEdit?: () => void;
  /** Deletes it, for who may. */
  onDelete?: () => void;
  className?: string;
}

export function MessageAsks({ asks: told, onEdit, onDelete, className }: Props) {
  const [last, setLast] = useState(told);
  if (told?.length && told !== last) setLast(told);
  // Nothing told any more: those that took it have it still; one that waited may have been answered or called off.
  const asks = told?.length ? told : last?.filter((a) => a.state === "received");
  if (!asks || !last?.length) return null;
  const waits = waitingFor(asks).length > 0;
  return (
    // As tall with its buttons as without: the message taken, what is under it does not move.
    <p className={cx("flex min-h-6 flex-wrap items-center gap-x-2 gap-y-1 text-xs text-ink-2", className)}>
      {STATES.map((state) => {
        const agents = asks.filter((a) => a.state === state).map((a) => a.agent);
        if (agents.length === 0) return null;
        const Icon = state === "received" ? Check : Clock;
        return (
          <span key={state} className="flex items-center gap-1.5">
            <Icon className="size-3.5 shrink-0 text-ink-3" aria-hidden />
            {t(words[state], { agents: joinPhrases(agents) })}
          </span>
        );
      })}
      {waits && onEdit && (
        <Button variant="ghost" size="sm" className="h-6 px-1.5 max-md:h-9" onClick={onEdit}>
          {t("common.edit")}
        </Button>
      )}
      {waits && onDelete && (
        <Button variant="ghost" size="sm" className="h-6 px-1.5 text-danger max-md:h-9" onClick={onDelete}>
          {t("comment.deleteShort")}
        </Button>
      )}
    </p>
  );
}
