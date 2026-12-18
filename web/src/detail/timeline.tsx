// The conversation on a task or in a chat, oldest first: changes as short lines,
// comments as messages, agents' runs as blocks and questions as cards at the
// place each was asked, and the comment box at the end. While the reader is
// at the bottom it follows new activity; scrolled up, a pill says there is
// some. Runs' states and new messages are told to screen readers.

import { memo, useMemo, useState } from "react";
import { ArrowDown } from "lucide-react";
import { useCan } from "@/data/access";
import { useNow } from "@/data/live";
import { cx } from "@/lib/cx";
import { joinPhrases, t } from "@/lib/i18n";
import { useAttachmentsOn, useLookup, useMember, useOpenDecisionsByThread, useRows } from "@/data/selectors";
import { isChat, type TaskOrChat } from "@/data/threads";
import { errorMessage } from "@/data/api";
import {
  readEarlier,
  useEarlierHistory,
  useQueuedFor,
  useRetryable,
  useRunWaits,
  useTaskEvents,
} from "@/data/task-detail";
import { toast } from "@/lib/toast";
import type { Decision } from "@/types/core";
import { isOpenRun, type Run } from "@/types/runs";
import { CommentCard, When } from "@/detail/comment-card";
import { Composer } from "@/detail/composer";
import { nameOf } from "@/detail/data";
import { Section } from "@/detail/section";
import { useTimelineNews } from "@/detail/timeline-announce";
import { buildTimeline, commentHistory, type FreshItem, type LineItem } from "@/detail/timeline-model";
import { useStoredRows } from "@/detail/timeline-known";
import { useFollowBottom } from "@/detail/transcript/follow";
import { useFreshAgents } from "@/detail/transcript/new-session";
import { RunBlock } from "@/detail/transcript/run-block";
import { ShowsMenu } from "@/detail/transcript/shows-menu";
import { useTranscriptShows } from "@/detail/transcript/shows";
import { useAnswerKey } from "@/decisions/answer-key";
import { useTaskDecisions } from "@/decisions/data";
import { DecisionBlock } from "@/decisions/decision-block";
import { Avatar } from "@/ui/avatar";
import { OutcomeLine } from "@/chats/outcome-line";
import { Loading } from "@/ui/spinner";

interface LineProps {
  actorId: string;
  at: number;
  text: string;
  note?: string;
  /** Something taken away: said, but faintly. */
  quiet?: boolean;
}

/** "Aram moved this from Todo to In progress", with when: a line of a task's timeline or an epic's activity. */
export const Line = memo(function Line({ actorId, at, text, note, quiet }: LineProps) {
  const actor = useMember(actorId);
  return (
    <li className={cx("flex items-start gap-2 px-3 text-xs leading-5", quiet ? "text-ink-3" : "text-ink-2")}>
      <span className={cx("flex h-5 w-5 shrink-0 items-center justify-center", quiet && "opacity-60")}>
        <Avatar member={actor} size="xs" />
      </span>
      <div className="min-w-0 flex-1 [overflow-wrap:anywhere]">
        <p>
          <span className={cx("font-medium", quiet ? "text-ink-2" : "text-ink")}>{nameOf(actor)}</span> {text}{" "}
          <When at={at} />
        </p>
        {note && <p className="mt-0.5 border-l-2 border-line pl-2 text-ink-2">{note}</p>}
      </div>
    </li>
  );
});

const lineText = (item: LineItem) => joinPhrases(item.phrases);

/** Where a person asked an agent's conversation to start afresh: a divider, as where a session began. */
const FreshDivider = memo(function FreshDivider({ item }: { item: FreshItem }) {
  const actor = useMember(item.actorId);
  const agent = useMember(item.agentId);
  return (
    <li className="flex items-center gap-2 px-3 text-xs text-ink-3">
      <span aria-hidden className="h-px flex-1 bg-line" />
      <span className="shrink-0">
        {t("timeline.fresh", { agent: agent ? `@${agent.handle}` : t("common.agent"), name: nameOf(actor) })}
      </span>
      <When at={item.at} />
      <span aria-hidden className="h-px flex-1 bg-line" />
    </li>
  );
});

/**
 * The runs whose session may start afresh from their block: of each
 * agent freshAgents names, its newest run on the task.
 */
function freshRuns(runs: Run[], agents: string[]): Set<string> {
  const newest = new Map<string, Run>();
  for (const run of runs) {
    if (!agents.includes(run.agent_id)) continue;
    const have = newest.get(run.session_id);
    if (!have || run.requested_at > have.requested_at) newest.set(run.session_id, run);
  }
  return new Set([...newest.values()].map((run) => run.id));
}

/**
 * The question each run waits on, by run id: a run waits for an answer
 * (never stored: it is read from the task's questions) when it is its
 * agent's newest on the task, it is done, and that agent has asked a
 * question on the task that is still open; the newest such question.
 */
function awaited(runs: Run[], open: Decision[] | undefined): Map<string, Decision> {
  const out = new Map<string, Decision>();
  const newest = new Map<string, Run>();
  for (const run of runs) {
    const have = newest.get(run.agent_id);
    if (!have || run.requested_at > have.requested_at) newest.set(run.agent_id, run);
  }
  for (const run of newest.values()) {
    if (run.state !== "done") continue;
    const question = open
      ?.filter((d) => d.created_by === run.agent_id)
      .reduce<Decision | undefined>((last, d) => (last && last.created_at > d.created_at ? last : d), undefined);
    if (question) out.set(run.id, question);
  }
  return out;
}

interface Props {
  task: TaskOrChat;
  /** The task's contents have not arrived yet. */
  loading: boolean;
  /**
   * They are not being asked for either, until the server can be reached: said in words, not with a spinner
   * that never ends, and under whatever of the task the page already holds (a comment that came live).
   */
  waiting?: boolean;
  /** Opens at the newest entry even before any run: a chat's. */
  openAtEnd?: boolean;
  /** The section's title; "Activity" when not given. */
  title?: string;
}

/** "Show earlier activity": reads the page of the task's history before what is shown. */
export function ShowEarlier({ taskId }: { taskId: string }) {
  const [reading, setReading] = useState(false);
  const read = () => {
    setReading(true);
    readEarlier(taskId)
      .catch((err: unknown) => toast.error(t("timeline.earlierFailed", { why: errorMessage(err) })))
      .finally(() => setReading(false));
  };
  return (
    <button
      type="button"
      disabled={reading}
      onClick={read}
      className="mb-1.5 w-fit rounded-sm text-xs text-ink-2 underline-offset-2 hover:text-ink hover:underline disabled:opacity-60 max-md:py-1.5"
    >
      {t("timeline.earlier")}
    </button>
  );
}

export function Timeline({ task, loading, waiting, openAtEnd, title }: Props) {
  const events = useTaskEvents(task.row.id);
  const earlier = useEarlierHistory(task.row.id);
  const comments = useLookup("messages");
  const stored = useStoredRows();
  const files = useAttachmentsOn("message");
  const allRuns = useRows("runs");
  const runs = useMemo(
    () => allRuns.filter((run) => run.thread_id === task.row.thread_id),
    [allRuns, task.row.thread_id],
  );
  const decisions = useTaskDecisions(task.row.thread_id);
  const owner = useMemo(() => ({ id: task.row.id, thread_id: task.row.thread_id }), [task.row.id, task.row.thread_id]);
  const items = useMemo(
    () => buildTimeline(owner, { events, earlier, comments, stored, runs, decisions }),
    [owner, events, earlier, comments, stored, runs, decisions],
  );
  const can = useCan();
  const history = useMemo(() => commentHistory(events), [events]);
  const on = useMemo(() => (isChat(task) ? { chat: task.row } : { task: task.row }), [task]);
  const readOnly = !can.editTask(task.row);
  // The clock only has to run while a run is open.
  const now = useNow(runs.some(isOpenRun) ? 15_000 : 600_000);
  const waits = useRunWaits(
    task.row.id,
    runs.some((run) => run.state === "requested"),
  );
  const open = useOpenDecisionsByThread()[task.row.thread_id];
  const asked = useMemo(() => awaited(runs, open), [runs, open]);
  const answers = useAnswerKey(task, decisions);
  const retryable = useRetryable(task.row.id);
  const freshAgents = useFreshAgents(task);
  const fresh = useMemo(() => freshRuns(runs, freshAgents), [runs, freshAgents]);
  const ready = !loading;
  const { said, news } = useTimelineNews(items, ready, useQueuedFor(task.row.id), events[0]?.seq ?? 0);
  const runIds = useMemo(() => runs.map((run) => run.id), [runs]);
  // A conversation opens at its newest; a task opened at an anchor goes there instead (detail/reveal-hash.ts).
  const atEnd = (openAtEnd || runs.length > 0) && !window.location.hash;
  const { attach, behind, toBottom } = useFollowBottom(ready, news, runIds, useTranscriptShows(), atEnd);

  return (
    <Section title={title ?? t("timeline.title")} action={<ShowsMenu />} className="pb-6">
      {/* There from the first paint, list or not: following hangs on it (follow.ts). */}
      <div ref={attach}>
        {earlier && <ShowEarlier taskId={task.row.id} />}
        {loading && !waiting && items.length === 0 ? (
          <Loading />
        ) : (
          <ol className="mt-1 flex flex-col gap-2.5">
            {items.map((item) => {
              switch (item.kind) {
                case "line":
                  return (
                    <Line
                      key={item.id}
                      actorId={item.actorId}
                      at={item.at}
                      text={lineText(item)}
                      note={item.note}
                      quiet={item.quiet}
                    />
                  );
                case "comment":
                  return (
                    <li key={item.id}>
                      <CommentCard
                        on={on}
                        readOnly={readOnly}
                        comment={item.comment}
                        replies={item.replies}
                        files={files}
                        history={history}
                      />
                    </li>
                  );
                case "run":
                  return (
                    <li key={item.id} data-run={item.run.id}>
                      <RunBlock
                        run={item.run}
                        reply={item.reply}
                        newSession={item.newSession}
                        question={asked.get(item.run.id)}
                        waits={waits[item.run.id]}
                        now={now}
                        on={on}
                        readOnly={readOnly}
                        files={files}
                        history={history}
                        retryable={retryable.has(item.run.id)}
                        fresh={fresh.has(item.run.id)}
                      />
                    </li>
                  );
                case "fresh":
                  return <FreshDivider key={item.id} item={item} />;
                case "outcome":
                  return <OutcomeLine key={item.id} taskId={item.taskId} outcome={item.outcome} at={item.at} />;
                case "question":
                  return (
                    <li key={item.id} className="py-1">
                      <DecisionBlock decision={item.decision} answerKey={item.decision.id === answers} />
                    </li>
                  );
              }
            })}
          </ol>
        )}
      </div>
      {waiting && (
        <output className="mt-3 block px-3 text-center text-sm text-ink-2">{t("timeline.noConnection")}</output>
      )}
      <p className="sr-only" aria-live="polite">
        {said}
      </p>
      {!readOnly && (
        <div className="mt-3">
          <Composer task={task} />
        </div>
      )}
      {behind && (
        <div className="pointer-events-none sticky bottom-3 z-10 flex h-0 justify-center">
          <button
            type="button"
            onClick={toBottom}
            className="pointer-events-auto flex h-7 -translate-y-full items-center gap-1.5 rounded-full bg-accent px-3 text-xs font-medium text-accent-ink shadow-pop hover:bg-accent-hover max-md:h-9"
          >
            <ArrowDown className="size-3.5" aria-hidden />
            {t("transcript.newActivity")}
          </button>
        </div>
      )}
    </Section>
  );
}
