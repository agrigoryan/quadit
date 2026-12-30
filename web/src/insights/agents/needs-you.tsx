// "Needs you" on an agent's page: each question it asks of the reader, in
// full, answered right there. It is the task's own question, drawn by the
// task's own block (decisions/decision-block.tsx), so an answer or a
// comment here is one on the task. What was said on the task before is a
// press away, and the task itself is a link.

import { useMemo, useState } from "react";
import { ChevronRight } from "lucide-react";
import { useRows } from "@/data/selectors";
import { useTaskDetail } from "@/data/task-detail";
import { isChat, type TaskOrChat } from "@/data/threads";
import { DecisionBlock } from "@/decisions/decision-block";
import { CommentEntry } from "@/decisions/thread";
import { OnLink, PageSection } from "@/insights/agents/page-section";
import type { Question } from "@/insights/agents/questions";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";

/** How many of a task's last messages "Show more" opens; the task has the rest. */
const MESSAGES_SHOWN = 5;

/** What was last said on the task or the chat itself, oldest first; what was said on its questions is with them. */
function useLastMessages(parent: TaskOrChat) {
  const messages = useRows("messages");
  const threadId = parent.row.thread_id;
  return useMemo(
    () =>
      messages
        .filter((m) => m.thread_id === threadId && !m.decision_id && !m.block_id)
        .sort((a, b) => a.created_at - b.created_at)
        .slice(-MESSAGES_SHOWN),
    [messages, threadId],
  );
}

function OneQuestion({ question: { decision, parent } }: { question: Question }) {
  // Its files and comments come with its task's contents.
  const detail = useTaskDetail(parent.row.id);
  const messages = useLastMessages(parent);
  const [more, setMore] = useState(false);
  const settled = detail === "ready" || detail === "loading" || detail === "waiting";
  return (
    <li className="flex flex-col gap-2.5 rounded-lg border border-line p-3">
      <div className="flex min-w-0 items-baseline">
        <OnLink parent={parent} />
      </div>
      <DecisionBlock decision={decision} />
      {!settled && (
        <p role="alert" className="text-xs text-danger">
          {t("ins.loadFailed", { why: detail })}
        </p>
      )}
      {messages.length > 0 && (
        <button
          type="button"
          aria-expanded={more}
          onClick={() => setMore(!more)}
          className="-ml-1 flex w-fit items-center gap-1 rounded-sm px-1 text-xs text-ink-2 hover:bg-hover hover:text-ink max-md:min-h-9"
        >
          <ChevronRight className={cx("size-3 shrink-0 transition-transform", more && "rotate-90")} aria-hidden />
          {t(more ? "agents.page.lessOf" : isChat(parent) ? "agents.page.moreOfChat" : "agents.page.moreOfTask")}
        </button>
      )}
      {more && (
        <ul className="flex flex-col gap-2.5 border-l-2 border-line pl-3">
          {messages.map((message) => (
            <CommentEntry key={message.id} comment={message} />
          ))}
        </ul>
      )}
    </li>
  );
}

export function NeedsYou({ questions }: { questions: readonly Question[] }) {
  if (questions.length === 0) return null;
  return (
    <PageSection title={t("agents.page.needs")} count={questions.length}>
      <ul className="flex flex-col gap-3">
        {questions.map((question) => (
          <OneQuestion key={question.decision.id} question={question} />
        ))}
      </ul>
    </PageSection>
  );
}
