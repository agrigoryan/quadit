// "Needs you" on an agent's page: each question it asks of the reader, in
// full, answered right there, each task it handed back, with what it
// said, to find good or send back, and its work that was cut short, to
// continue. The first two are the task's own question and
// hand-back, drawn by the task's own blocks (decisions/decision-block.tsx,
// detail/hand-back.tsx), so what is done here is done on the task. What was
// said on the task before is a press away, and the task itself is a link.

import { type ReactNode, useMemo, useState } from "react";
import { ChevronRight } from "lucide-react";
import { useLookup, useMember, useOpenDecisionsByThread, useRows } from "@/data/selectors";
import { archive } from "@/data/inbox-archive";
import { useNow } from "@/data/live";
import { useRetryable, useTaskDetail } from "@/data/task-detail";
import { isChat, taskOwner, type TaskOrChat } from "@/data/threads";
import { nameOf } from "@/decisions/data";
import { DecisionBlock } from "@/decisions/decision-block";
import { CommentEntry } from "@/decisions/thread";
import { createComment } from "@/detail/comment-actions";
import { HandBack, mayMarkDone } from "@/detail/hand-back";
import { RunStop, SilentNote } from "@/detail/transcript/run-stop";
import { RetryButton } from "@/detail/transcript/run-block";
import { OnLink, PageSection } from "@/insights/agents/page-section";
import { type Needs, needsCount } from "@/insights/agents/needs";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import type { Task } from "@/types/core";
import { Button } from "@/ui/button";
import { MentionTextarea } from "@/ui/mention-textarea";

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

/** One thing that waits: what it is on, the block that acts on it, and the task's last messages behind "Show more". */
function OneNeed({ parent, children }: { parent: TaskOrChat; children: ReactNode }) {
  // Its files, comments and history come with its task's contents.
  const detail = useTaskDetail(parent.row.id);
  const messages = useLastMessages(parent);
  const [more, setMore] = useState(false);
  const settled = detail === "ready" || detail === "loading" || detail === "waiting";
  return (
    <li className="flex flex-col gap-2.5 rounded-lg border border-line p-3">
      <div className="flex min-w-0 items-baseline">
        <OnLink parent={parent} />
      </div>
      {children}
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

/** A task handed back: the result it came with, and the task's own ways out of the wait. */
function Review({ task, onFound }: { task: Task; onFound: () => void }) {
  const messages = useLastMessages(taskOwner(task));
  const result = messages.findLast((m) => m.kind === "result") ?? messages.at(-1);
  return (
    <>
      {result && (
        <ul>
          <CommentEntry comment={result} />
        </ul>
      )}
      <HandBack
        task={task}
        onFound={onFound}
        replyBox={(handTo, close) => <SendBack task={task} handTo={handTo} onSent={close} />}
      />
    </>
  );
}

/** A comment that hands the task back to whoever handed it over. */
function SendBack({ task, handTo, onSent }: { task: Task; handTo: string | undefined; onSent: () => void }) {
  const [body, setBody] = useState("");
  const to = nameOf(useMember(handTo ?? task.assignee_id), t("common.agent"));
  const submit = () => {
    if (!body.trim()) return;
    createComment({ on: { task }, body: body.trim(), handTo: handTo ?? task.assignee_id });
    onSent();
  };
  return (
    <div className="mt-2.5 flex flex-col items-end gap-2">
      <MentionTextarea
        value={body}
        onChange={setBody}
        onSubmit={submit}
        rows={2}
        autoFocus
        placeholder={t("agents.page.sendBackHint", { name: to })}
        aria-label={t("agents.page.sendBackHint", { name: to })}
        className="w-full max-sm:text-base"
      />
      <Button variant="move" className="max-sm:h-10" disabled={!body.trim()} onClick={submit}>
        {t("agents.page.sendBack")}
      </Button>
    </div>
  );
}

/** Tasks found good here that may still be marked done: kept in place for that, though they wait no more. */
function useFoundGood() {
  const [ids, setIds] = useState<readonly string[]>([]);
  const tasks = useLookup("tasks");
  const statuses = useLookup("statuses");
  const open = useOpenDecisionsByThread();
  const kept = ids.flatMap((id) => {
    const task = tasks[id];
    return task && mayMarkDone(task, Object.values(statuses), open[task.thread_id] ?? []) ? [task] : [];
  });
  return { kept, keep: (id: string) => setIds((had) => [...had.filter((other) => other !== id), id]) };
}

/** Work cut short, or stopped as agents went in circles, that waits for the reader: Continue, where the server says they may, or leave it as it is. */
function Interrupted({ parent, item }: Needs["interrupted"][number]) {
  const agent = useMember(item.actor_id);
  // Its own read brings the run, and says whether the reader may.
  useTaskDetail(parent.row.id);
  const run = useLookup("runs")[item.entity_id ?? ""];
  const mayContinue = useRetryable(parent.row.id).has(item.entity_id ?? "");
  return (
    <div className="flex flex-col gap-1 text-sm">
      <p>
        {item.type === "circles"
          ? t("agents.page.circles")
          : t("agents.page.interrupted", { agent: agent ? `@${agent.handle}` : t("common.agent") })}
      </p>
      <div className="flex flex-wrap items-center gap-2">
        {run && mayContinue && <RetryButton run={run} />}
        <Button
          size="sm"
          variant="ghost"
          className="mt-1 max-md:h-9"
          title={t("agents.page.leaveHint")}
          onClick={() => archive([item.id])}
        >
          {t("agents.page.leave")}
        </Button>
      </div>
    </div>
  );
}

/** Work nothing has come of for long, though its agent was asked: stop it, or let it work on. */
function Quiet({ parent, item }: Needs["interrupted"][number]) {
  const agent = useMember(item.actor_id);
  const now = useNow();
  useTaskDetail(parent.row.id); // brings the run
  const run = useLookup("runs")[item.entity_id ?? ""];
  return (
    <div className="flex flex-col gap-2 text-sm">
      {run?.quiet_since && <SilentNote agent={agent} ms={Math.max(now - run.quiet_since, 0)} />}
      <div className="flex flex-wrap items-center gap-2">
        {run && <RunStop run={run} />}
        <Button
          size="sm"
          variant="ghost"
          className="max-md:h-9"
          title={t("agents.page.keepWaitingHint")}
          onClick={() => archive([item.id])}
        >
          {t("agents.page.keepWaiting")}
        </Button>
      </div>
    </div>
  );
}

export function NeedsYou({ needs }: { needs: Needs }) {
  const { questions, reviews, interrupted } = needs;
  const { kept, keep } = useFoundGood();
  const shown = [...reviews, ...kept].sort((a, b) => a.created_at - b.created_at);
  if (questions.length + shown.length + interrupted.length === 0) return null;
  return (
    <PageSection title={t("agents.page.needs")} count={needsCount(needs)}>
      <ul className="flex flex-col gap-3">
        {questions.map(({ decision, parent }) => (
          <OneNeed key={decision.id} parent={parent}>
            <DecisionBlock decision={decision} />
          </OneNeed>
        ))}
        {shown.map((task) => (
          <OneNeed key={task.id} parent={taskOwner(task)}>
            <Review task={task} onFound={() => keep(task.id)} />
          </OneNeed>
        ))}
        {interrupted.map((cut) => (
          <OneNeed key={cut.item.id} parent={cut.parent}>
            {cut.item.type === "quiet" ? <Quiet {...cut} /> : <Interrupted {...cut} />}
          </OneNeed>
        ))}
      </ul>
    </PageSection>
  );
}
