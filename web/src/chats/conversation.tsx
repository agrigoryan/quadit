// A chat's conversation, filling its page above the message
// box docked at its foot: people's messages as bubbles, each turn of its
// agent as one block (chats/agent-turn.tsx) with the tasks it made under
// it, its questions as cards, and what happened around it (a task of it
// came to something, another agent chosen, the context reset) as thin
// centred lines. With nothing said yet it says what the chat is for. The list scrolls and opens at its end; while the reader is
// at the bottom it keeps there as things come, and once they scroll up it
// stays put and offers the way back to the latest. The list is a log;
// what is new in it (someone else's message, a run starting, ending) is
// told politely to screen readers, not every row a working agent writes.

import { memo, useEffect, useLayoutEffect, useMemo, useRef } from "react";
import { ArrowDown } from "lucide-react";
import { AgentTurn, TaskCards, useFolds } from "@/chats/agent-turn";
import { ChatComposer } from "@/chats/chat-composer";
import { useChatTasks, useSharedChat } from "@/chats/data";
import { MessageBubble } from "@/chats/message-bubble";
import { useSchedules } from "@/chats/schedules";
import { OutcomeThinLine } from "@/chats/outcome-line";
import { type ChatItem, chatTurns } from "@/chats/turns";
import { useCan } from "@/data/access";
import { useNow } from "@/data/live";
import { useAttachmentsOn, useLookup, useLookupEvenIfGone, useMe, useMember, useRows } from "@/data/selectors";
import {
  type MessageAsk,
  useEarlierHistory,
  useAsks,
  useRetryable,
  useRunWaits,
  useTaskEvents,
} from "@/data/task-detail";
import { chatOwner } from "@/data/threads";
import { When } from "@/detail/comment-card";
import { nameOf } from "@/detail/data";
import { ShowEarlier } from "@/detail/timeline";
import { useTimelineNews } from "@/detail/timeline-announce";
import { useStoredRows } from "@/detail/timeline-known";
import { buildTimeline, type FreshItem, type LineItem } from "@/detail/timeline-model";
import { useFollowBottom } from "@/detail/transcript/follow";
import { useTranscriptShows } from "@/detail/transcript/shows";
import { useAnswerKey } from "@/decisions/answer-key";
import { useTaskDecisions } from "@/decisions/data";
import { DecisionBlock } from "@/decisions/decision-block";
import { joinPhrases, t } from "@/lib/i18n";
import { GoalReport } from "@/goals/goal-report";
import type { Chat } from "@/types/chats";
import type { Attached, Message } from "@/types/core";
import { isOpenRun, type Run } from "@/types/runs";
import { Loading } from "@/ui/spinner";

/** A thin centred line: something that happened around the conversation. */
const ThinLine = memo(function ThinLine({ item }: { item: LineItem | FreshItem }) {
  const actor = useMember(item.actorId);
  const agent = useMember(item.kind === "fresh" ? item.agentId : undefined);
  if (item.kind === "fresh" && !item.agentId)
    return (
      <li className="flex items-center gap-2 text-xs leading-5 text-ink-3">
        <span aria-hidden className="h-px flex-1 bg-line" />
        <span className="min-w-0 text-center">
          {t("chats.reset.line", { name: nameOf(actor) })} <When at={item.at} />
        </span>
        <span aria-hidden className="h-px flex-1 bg-line" />
      </li>
    );
  const words =
    item.kind === "fresh"
      ? t("timeline.fresh", { agent: agent ? `@${agent.handle}` : t("common.agent"), name: nameOf(actor) })
      : `${nameOf(actor)} ${joinPhrases(item.phrases)}`;
  return (
    <li className="px-6 text-center text-xs leading-5 text-ink-3 [overflow-wrap:anywhere]">
      {words} <When at={item.at} />
    </li>
  );
});

const NO_FILES: Attached[] = [];

/**
 * How far a message got, as its own line says it. One that an open run
 * starts with has none: that run's turn, right under it, says whether it
 * waits or is at work, and a line here would be gone a moment later.
 */
function asksToSay(asks: MessageAsk[] | undefined, message: Message, runs: readonly Run[]): MessageAsk[] | undefined {
  const starts = runs.some((run) => isOpenRun(run) && (run.claimed_at ?? Infinity) >= message.created_at);
  return starts && asks?.every((ask) => ask.state === "waiting") ? undefined : asks;
}

/**
 * How far each message to a run seen at work got, by what the run's row
 * says: there from the moment it is sent, where the server's own word of it
 * (useAsks) comes later and would push down what the agent said meanwhile.
 */
function asksOfWatched(items: readonly ChatItem[], watched: ReadonlySet<string>, handleOf: (id: string) => string) {
  const out: Record<string, MessageAsk[]> = {};
  for (const item of items) {
    if (item.kind !== "turn" || !item.run || !watched.has(item.run.id)) continue;
    const { run } = item;
    for (const { under, known } of item.more) {
      if (!known && !isOpenRun(run)) continue;
      const state = known ? "received" : run.stop_requested_at ? "next_run" : "waiting";
      out[under] = [{ agent: handleOf(run.agent_id), state }];
    }
  }
  return out;
}

interface Props {
  chat: Chat;
  /** The chat's contents have not arrived yet. */
  loading: boolean;
  /** Nor are they being asked for, until the server can be reached. */
  waiting: boolean;
}

/** A chat nothing was said in yet: what it is for. */
function Empty({ chat }: { chat: Chat }) {
  const project = useLookupEvenIfGone("projects")[chat.project_id ?? ""];
  return (
    <div className="m-auto flex max-w-md flex-col gap-1.5 text-center">
      <h2 className="text-xl font-semibold tracking-tight">
        {project ? t("chats.empty.project", { project: project.name }) : t("chats.empty.workspace")}
      </h2>
      <p className="text-sm text-ink-2">{t(project ? "chats.empty.projectLead" : "chats.empty.workspaceLead")}</p>
    </div>
  );
}

/** Where the reader left each chat's conversation, scrolled up from its end, while the app is open. */
const scrolledAway = new Map<string, number>();

/**
 * Keeps where the reader is in the chat's conversation as they scroll, and
 * puts them back there when they come back to it (not at its end, which is
 * where a chat opens otherwise). Returns the ref for the scroll.
 */
function useKeptScroll(chatId: string, ready: boolean) {
  const ref = useRef<HTMLDivElement>(null);
  const restored = useRef(false);
  // Declared before following starts, so that following starts from the place put back.
  useLayoutEffect(() => {
    const scroller = ref.current;
    if (!ready || !scroller || restored.current) return;
    restored.current = true;
    const top = scrolledAway.get(chatId);
    if (top !== undefined && !window.location.hash) scroller.scrollTop = top;
  }, [ready, chatId]);
  useEffect(() => {
    const scroller = ref.current;
    if (!scroller) return;
    const look = () => {
      if (!restored.current) return;
      const away = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight > 48;
      if (away) scrolledAway.set(chatId, scroller.scrollTop);
      else scrolledAway.delete(chatId);
    };
    scroller.addEventListener("scroll", look, { passive: true });
    return () => scroller.removeEventListener("scroll", look);
  }, [chatId]);
  return ref;
}

export function Conversation({ chat, loading, waiting }: Props) {
  const task = chatOwner(chat);
  const me = useMe().user_id;
  const events = useTaskEvents(chat.id);
  const earlier = useEarlierHistory(chat.id);
  const comments = useLookup("messages");
  const stored = useStoredRows();
  const files = useAttachmentsOn("message");
  const allRuns = useRows("runs");
  const runs = useMemo(() => allRuns.filter((run) => run.thread_id === chat.thread_id), [allRuns, chat.thread_id]);
  const decisions = useTaskDecisions(chat.thread_id);
  const allHandoffs = useRows("handoffs");
  const handoffs = useMemo(
    () => allHandoffs.filter((h) => h.thread_id === chat.thread_id),
    [allHandoffs, chat.thread_id],
  );
  const schedules = useSchedules(chat);
  const owner = useMemo(() => ({ id: chat.id, thread_id: chat.thread_id }), [chat.id, chat.thread_id]);
  const timeline = useMemo(
    () => buildTimeline(owner, { events, earlier, comments, stored, runs, decisions }),
    [owner, events, earlier, comments, stored, runs, decisions],
  );
  const folds = useFolds(runs);
  const { watched } = folds;
  const members = useLookupEvenIfGone("members");
  const items = useMemo(
    () => chatTurns(timeline, { me, isAgent: (id) => members[id]?.kind === "agent", handoffs, schedules, watched }),
    [timeline, me, members, handoffs, schedules, watched],
  );
  const sent = useMemo(
    () => asksOfWatched(items, watched, (id) => (members[id] ? `@${members[id].handle}` : t("common.agent"))),
    [items, watched, members],
  );
  const shared = useSharedChat(chat);
  const chatTasks = useChatTasks(chat);
  const tasks = useMemo(() => new Map(chatTasks.map((item) => [item.task.id, item])), [chatTasks]);
  const can = useCan();
  const readOnly = !can.editTask(chat);
  const on = useMemo(() => ({ chat }), [chat]);
  // The clock only has to run while a run is open.
  const now = useNow(runs.some(isOpenRun) ? 15_000 : 600_000);
  const waits = useRunWaits(
    chat.id,
    runs.some((run) => run.state === "requested"),
  );
  const retryable = useRetryable(chat.id);
  const asks = useAsks(chat.id);
  const answers = useAnswerKey(task, decisions);
  const ready = !loading;
  const { said, news } = useTimelineNews(timeline, ready, asks, events[0]?.seq ?? 0, waits);
  const runIds = useMemo(() => runs.map((run) => run.id), [runs]);
  // Where the reader left it, while the app is open: before following starts, which takes it from there.
  const scroller = useKeptScroll(chat.id, ready);
  // It opens at its newest, or where the reader left it; one opened at an anchor (#decision-…) goes there
  // instead (detail/reveal-hash.ts).
  const { attach, behind, away, toBottom } = useFollowBottom(
    ready,
    news,
    runIds,
    useTranscriptShows(),
    !window.location.hash && !scrolledAway.has(chat.id),
    { scrollerResizes: true },
  );
  // An agent chosen before anything was said is no conversation yet.
  const empty = ready && !earlier && items.every((item) => item.kind === "line");

  return (
    <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
      <div ref={scroller} data-task-scroll className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
        {/* There from the first paint, list or not: following hangs on it (detail/transcript/follow.ts). */}
        <div ref={attach} className="mx-auto flex min-h-full w-full max-w-3xl flex-col px-4 pt-6 pb-6 md:px-6">
          {earlier && <ShowEarlier taskId={chat.id} />}
          {empty ? (
            <Empty chat={chat} />
          ) : loading && !waiting && items.length === 0 ? (
            <Loading />
          ) : (
            <ol
              // A log, whose news is told by the line below it: the rows a working agent adds are not each read out.
              role="log"
              aria-live="off"
              aria-label={t("chats.conversation")}
              className="flex flex-col gap-6"
            >
              {items.map((item) => {
                switch (item.kind) {
                  case "message":
                    return (
                      <li key={item.id}>
                        <MessageBubble
                          item={item}
                          on={on}
                          files={files[item.message.id] ?? NO_FILES}
                          readOnly={readOnly}
                          asks={asksToSay(asks[item.message.id] ?? sent[item.message.id], item.message, runs)}
                        />
                      </li>
                    );
                  case "turn":
                  case "more": {
                    const turn = item.kind === "more" ? item.turn : item;
                    return (
                      <AgentTurn
                        key={item.id}
                        turn={turn}
                        part={item.kind === "more" ? item.part : undefined}
                        chat={chat}
                        shared={shared}
                        tasks={tasks}
                        waits={turn.run && waits[turn.run.id]}
                        now={now}
                        retryable={!!turn.run && retryable.has(turn.run.id)}
                        readOnly={readOnly}
                        files={files}
                        folds={folds}
                      />
                    );
                  }
                  case "question":
                    return (
                      <li key={item.id}>
                        <DecisionBlock decision={item.decision} answerKey={item.decision.id === answers} />
                      </li>
                    );
                  case "handoffs": {
                    const cards = item.handoffs.flatMap((h) => tasks.get(h.task_id) ?? []);
                    return cards.length > 0 ? (
                      <li key={item.id}>
                        <TaskCards cards={cards} />
                      </li>
                    ) : null;
                  }
                  case "goal":
                    return (
                      <li key={item.id} className="empty:hidden">
                        <GoalReport epicId={item.epicId} taskId={item.taskId} />
                      </li>
                    );
                  case "line":
                    return item.line.kind === "outcome" ? (
                      <OutcomeThinLine
                        key={item.id}
                        taskId={item.line.taskId}
                        outcome={item.line.outcome}
                        at={item.line.at}
                      />
                    ) : (
                      <ThinLine key={item.id} item={item.line} />
                    );
                }
              })}
            </ol>
          )}
          {waiting && (
            <output className="mt-3 block text-center text-sm text-ink-2">{t("timeline.noConnection")}</output>
          )}
        </div>
      </div>
      <p className="sr-only" aria-live="polite">
        {said}
      </p>
      <div className="relative mx-auto w-full max-w-3xl shrink-0 px-4 pb-4 md:px-6">
        {away && (
          <div className="pointer-events-none absolute inset-x-0 -top-12 flex justify-center">
            <button
              type="button"
              onClick={toBottom}
              className="pointer-events-auto flex h-8 items-center gap-1.5 rounded-full border border-line bg-surface px-3 text-xs font-medium text-ink shadow-pop hover:bg-hover max-md:h-9"
            >
              <ArrowDown className="size-3.5" aria-hidden />
              {behind ? t("transcript.newActivity") : t("chats.jumpToLatest")}
            </button>
          </div>
        )}
        {!readOnly && <ChatComposer chat={chat} />}
      </div>
    </div>
  );
}
