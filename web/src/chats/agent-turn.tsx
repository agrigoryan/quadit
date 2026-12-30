// One turn of a chat's agent, as one block with no frame: first a line that
// folds what its run did ("Worked for 5s · 4 steps"), open while the run is
// at work with the rows its transcript gives as they come (its words among
// them). One that ends while it is watched stays open; one that had ended
// when the chat was opened is folded, but for a run that failed, was
// stopped or did not start, which stays open on why. Then its reply, plain
// prose at reading size; a run that ended with none says its last words
// (or its summary) there instead. Then the tasks it made, as cards, and the
// files it changed. A message the agent wrote outside a run is the reply
// alone.
//
// The turn holds still while it is watched: what is drawn keeps its place,
// and what comes, comes under it. So its words stand where its reply will
// (the same size, the same edge, the same gap above), the line of the work
// is in the margin, and nothing comes between its last words and its reply:
// where it ran is told above its work, why it stopped below.
//
// The rows are the run block's own (detail/transcript/entries.tsx), as the
// task's page shows them; this is a chat's block, not the task's.

import { type ReactNode, useId, useMemo, useRef, useState } from "react";
import { ChevronRight, Clock, Loader, Square, X } from "lucide-react";
import type { ChatTask } from "@/chats/data";
import { ScheduleCard } from "@/chats/schedules";
import { TaskCard } from "@/chats/task-card";
import type { TurnItem } from "@/chats/turns";
import { retryTranscript, type TranscriptWant, useTranscript } from "@/data/run-items";
import { useMember } from "@/data/selectors";
import type { Dict } from "@/data/store";
import { chatOwner } from "@/data/threads";
import { When } from "@/detail/comment-card";
import { Entries } from "@/detail/transcript/entries";
import { doingNow, planOf } from "@/detail/transcript/plan";
import { RunFacts, RunFiles } from "@/detail/transcript/run-facts";
import { RunPlace, RunTree } from "@/detail/transcript/run-place";
import { lastWords, RetryButton, saidByReply, useSeen } from "@/detail/transcript/run-block";
import { RunStop, StoppedNote } from "@/detail/transcript/run-stop";
import { useTranscriptShows } from "@/detail/transcript/shows";
import { thinkingNow } from "@/detail/transcript/stage";
import { type Entry, entriesOf } from "@/detail/transcript/stretches";
import { RepliedOn, Waits } from "@/insights/agents/run-row";
import { programName, reasonWords } from "@/insights/agents/run-words";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { lengthOfMs } from "@/lib/time";
import type { Chat } from "@/types/chats";
import type { Attached, Message } from "@/types/core";
import type { TranscriptItem } from "@/types/transcript";
import { isOpenRun, type Run, type WaitsFor } from "@/types/runs";
import { Avatar } from "@/ui/avatar";
import { Button } from "@/ui/button";
import { FileGrid } from "@/ui/file-grid";
import { Markdown } from "@/ui/markdown";

/** How long a run worked: from when its program took the prompt (or it was claimed) to its end or now; null when that is not known. */
function workedMs(run: Run, now: number): number | null {
  const since = run.accepted_at ?? run.claimed_at;
  if (!since) return null;
  const length = (run.ended_at ?? now) - since;
  return length > 0 ? length : null;
}

/** The steps a run took: its calls of tools and subagents, at the top. */
const stepsOf = (items: readonly TranscriptItem[]) =>
  items.filter((item) => !item.parent && (item.kind === "tool" || item.kind === "subagent")).length;

/**
 * The fold's words: what the run is or did, for how long. It is starting
 * until its program runs with the prompt or has written something, whatever
 * is being made ready meanwhile; then working (or thinking).
 */
export function foldWords(run: Run, now: number, thinking: boolean, rows: boolean, waits?: WaitsFor): string {
  const ms = workedMs(run, now);
  const duration = ms !== null && ms >= 1000 ? lengthOfMs(ms) : null;
  const working = () => {
    if (thinking) return t("transcript.stage.thinking");
    return duration ? t("chats.turn.working", { duration }) : t("transcript.stage.working");
  };
  switch (run.state) {
    case "requested":
      if (waits) return t(waits.reason === "account_held" ? "chats.turn.held" : "chats.turn.waiting");
      return t("chats.turn.starting");
    case "claimed":
      return rows ? working() : t("chats.turn.starting");
    case "running":
      return working();
    case "failed":
      return duration ? t("chats.turn.failedAfter", { duration }) : t("chats.turn.failed");
    case "stopped":
      return duration ? t("chats.turn.stoppedAfter", { duration }) : t("chats.turn.stopped");
    case "not_started":
      return t("chats.turn.notStarted");
    default:
      return duration ? t("chats.turn.worked", { duration }) : t("chats.turn.done");
  }
}

/** The mark before the fold's words: a clock while held/waiting, turning while starting or working, a cross where it failed, a square where it was stopped. */
function FoldMark({ run, waits }: { run: Run; waits: WaitsFor | undefined }) {
  if (waits) return <Clock className="size-3.5 text-ink-3" aria-hidden />;
  if (run.state === "requested" || run.state === "claimed" || run.state === "running")
    return <Loader className="size-3.5 animate-spin text-accent-text [animation-duration:2.4s]" aria-hidden />;
  if (run.state === "failed" || run.state === "not_started")
    return <X className="size-3.5 text-danger" strokeWidth={2.4} aria-hidden />;
  if (run.state === "stopped") return <Square className="size-3 text-ink-2" aria-hidden />;
  return (
    <ChevronRight className="size-3.5 text-ink-3 transition-transform group-aria-expanded:rotate-90" aria-hidden />
  );
}

/** Past this long without a word from its program, a start is said to be slow: most take seconds. */
const SLOW_START_MS = 60_000;

/** How long a run has been starting, once that is long. */
function slowStart(run: Run, now: number): string | null {
  const waited = now - (run.claimed_at ?? now);
  return waited >= SLOW_START_MS ? lengthOfMs(waited) : null;
}

interface RunProps {
  run: Run;
  /** Other people read the chat too: the run's facts (whom it was for, when, its use) and its place are shown. */
  shared: boolean;
  /** The reply it made, whose words the transcript's last ones are not said twice beside. */
  reply: Message | undefined;
  waits: WaitsFor | undefined;
  now: number;
  retryable: boolean;
  readOnly: boolean;
  /** Its last words, for a run that ended with no reply: given to the turn to say as its reply. */
  children: (last: ReactNode) => ReactNode;
}

function RunFold({ run, shared, reply, waits: told, now, retryable, readOnly, children }: RunProps) {
  // One that starts next waits for nothing a reader needs told; and what was told of a run that has started is past.
  const waits = run.state === "requested" && told?.reason ? told : undefined;
  const agent = useMember(run.agent_id);
  const shows = useTranscriptShows();
  const here = useRef<HTMLDivElement>(null);
  const body = useId();
  const open = isOpenRun(run);
  const live = run.state === "claimed" || run.state === "running";
  const troubled = run.state === "failed" || run.state === "stopped" || run.state === "not_started";
  // What the reader chose; until they choose, open while it is open or went wrong. Its end folds nothing under
  // the reader's eye: it stays as it was.
  const [chosen, setChosen] = useState<boolean | null>(null);
  const [wasOpen, setWasOpen] = useState(open);
  /** The reader saw it at work: its words stay where they were said. */
  const [watched] = useState(open);
  if (wasOpen !== open) {
    setWasOpen(open);
    if (!open) setChosen(chosen ?? true);
  }
  const expanded = chosen ?? (open || troubled);
  const [details, setDetails] = useState(false);
  const seen = useSeen(here, !open);
  // Followed while it works; an ended one is read when opened or scrolled to, for its steps and its last words.
  const want: TranscriptWant = live ? "live" : !open && (expanded || seen) ? "once" : "none";
  const transcript = useTranscript(run.id, want);
  const said = !open || transcript.ended;
  const all = useMemo(() => entriesOf(transcript.items, shows, said), [transcript.items, shows, said]);
  const ended = !open;
  const last = ended ? lastWords(all) : undefined;
  // With no reply, the turn says its last words as one; not of a turn watched and open, where they stand as said.
  const spoken = reply || (watched && expanded) ? undefined : last;
  // What is said as the reply is not said twice.
  const entries = useMemo(() => {
    const repeated = ended && reply ? saidByReply(all, reply.body, transcript.ended) : new Set<Entry>();
    return all.filter((entry) => entry !== spoken && !repeated.has(entry));
  }, [all, ended, reply, spoken, transcript.ended]);
  // Rows come before the run's own row says it runs: with any, it is at work.
  const rows = transcript.items.length > 0;
  const thinking = useMemo(
    () =>
      thinkingNow(run.state === "claimed" && rows ? { ...run, state: "running" } : run, {
        items: transcript.items,
        ended: transcript.ended,
      }),
    [run, rows, transcript.items, transcript.ended],
  );
  const plan = useMemo(
    () => (live && !transcript.ended ? planOf(transcript.items) : undefined),
    [live, transcript.items, transcript.ended],
  );
  const doing = doingNow(plan);
  const steps = transcript.state === "ready" || live ? stepsOf(transcript.items) : 0;
  const words = [foldWords(run, now, thinking, rows, waits), steps > 0 ? t("chats.turn.steps", { n: steps }) : ""]
    .filter(Boolean)
    .join(" · ");
  const program = programName(run.program || agent?.program);
  const slow = run.state === "claimed" && !rows ? slowStart(run, now) : null;
  const reason = run.state === "failed" || run.state === "not_started" ? reasonWords(run, agent) : null;

  const noted = !!(waits || slow || reason || retryable || run.state === "stopped" || run.stop_requested_at);
  // With nothing under it, its line is words alone: a start, or a reply given with no steps.
  const reading = !open && transcript.state !== "ready" && transcript.state !== "none";
  const opens = shared || noted || reading || entries.length > 0 || !!run.files?.length;
  const line = cx(
    "-ml-1 flex min-w-0 items-center gap-1.5 rounded-sm px-1 py-0.5 text-left text-sm",
    troubled && run.state !== "stopped" ? "text-danger" : "text-ink-2",
  );
  const saying = (
    <>
      <span className="truncate">{words}</span>
      {doing && (
        <span className="truncate text-ink">
          <span aria-hidden> · </span>
          {t("transcript.plan.now", { entry: doing })}
        </span>
      )}
    </>
  );

  // Its last words, or its summary when its transcript holds none, said as the turn's reply.
  const lastSaid =
    reply || !ended ? null : spoken ? (
      <Markdown text={spoken.item.body ?? ""} by="agent" />
    ) : !last && run.summary ? (
      <Markdown text={run.summary} by="agent" />
    ) : null;

  return (
    <>
      <div ref={here} className="flex flex-col gap-2">
        <div className="flex min-h-7 items-center gap-2">
          {opens ? (
            <button
              type="button"
              aria-expanded={expanded}
              aria-controls={body}
              onClick={() => setChosen(!expanded)}
              className={cx(line, "group hover:bg-hover max-md:min-h-9", !troubled && "hover:text-ink")}
            >
              <FoldMark run={run} waits={waits} />
              {saying}
            </button>
          ) : (
            <p className={line}>
              {open && <FoldMark run={run} waits={waits} />}
              {saying}
            </p>
          )}
          {!!run.ended_at && (
            <span className="opacity-0 transition-opacity group-hover/turn:opacity-100 group-focus-within/turn:opacity-100">
              <When at={run.ended_at} />
            </span>
          )}
        </div>
        {opens && expanded && (
          <div id={body} className="-ml-3.5 flex flex-col gap-2 border-l-2 border-line pl-3">
            {shared && (
              <div className="flex flex-wrap items-baseline gap-x-2 text-xs">
                <RunPlace run={run} />
                <button
                  type="button"
                  aria-expanded={details}
                  onClick={() => setDetails(!details)}
                  className="w-fit rounded-sm text-ink-3 underline-offset-2 hover:text-ink hover:underline max-md:py-1.5"
                >
                  {t(details ? "transcript.detailsHide" : "transcript.details")}
                </button>
              </div>
            )}
            {shared && details && (
              <RunFacts
                run={run}
                usage={live ? transcript.usage : undefined}
                className="rounded-md bg-sunken px-2.5 py-2"
              />
            )}
            {transcript.state === "loading" && transcript.items.length === 0 && !live && (
              <p className="text-xs text-ink-2">{t("transcript.reading")}</p>
            )}
            {transcript.state === "failed" && (
              <p className="flex flex-wrap items-center gap-2 text-xs text-ink-2">
                {t("transcript.readFailed", { why: transcript.error })}
                <Button size="sm" onClick={() => retryTranscript(run.id)}>
                  {t("common.tryAgain")}
                </Button>
              </p>
            )}
            {entries.length > 0 && <Entries entries={entries} settled={transcript.caughtUp} size="reading" />}
            {noted && (
              <div className="flex flex-col gap-0.5 text-xs text-ink-2">
                {waits && <Waits run={run} waits={waits} agent={agent} now={now} />}
                {slow && t("chats.turn.slowStart", { program, duration: slow })}
                {reason && (
                  <>
                    <span>{reason.why}</span>
                    {reason.todo && <span>{reason.todo}</span>}
                  </>
                )}
                <StoppedNote run={run} />
                {/* Stop is the message box's; a stop under way offers Force stop here. */}
                {open && run.stop_requested_at && <RunStop run={run} className="mt-1" />}
                {retryable && !readOnly && <RetryButton run={run} />}
              </div>
            )}
          </div>
        )}
      </div>
      {children(lastSaid)}
      {expanded && shared && <RunTree run={run} />}
      {expanded && <RunFiles run={run} />}
    </>
  );
}

/** What the agent said: prose at reading size, and the files that came with it. */
function Said({ message, files }: { message: Message; files: Attached[] }) {
  return (
    // Its id is the address of it: a link at #comment-<id> scrolls here (detail/reveal-hash.ts).
    <div id={`comment-${message.id}`} className="scroll-mt-3">
      <Markdown text={message.body} by="agent" className="text-ink" />
      {files.length > 0 && <FileGrid files={files} small className="mt-2" />}
    </div>
  );
}

const NO_FILES: Attached[] = [];

interface Props {
  turn: TurnItem;
  /** The chat's tasks the reader has, by task id. */
  chat: Chat;
  shared: boolean;
  tasks: ReadonlyMap<string, ChatTask>;
  waits: WaitsFor | undefined;
  now: number;
  retryable: boolean;
  readOnly: boolean;
  files: Dict<Attached[]>;
}

export function AgentTurn({ turn, chat, shared, tasks, waits, now, retryable, readOnly, files }: Props) {
  const agent = useMember(turn.run?.agent_id ?? turn.reply?.author_id);
  const cards = turn.handoffs.flatMap((h) => tasks.get(h.task_id) ?? []);
  const name = agent?.name ?? t("common.agent");
  const tail = (last: ReactNode) => (
    <>
      {turn.reply ? !turn.replyBelow && <Said message={turn.reply} files={files[turn.reply.id] ?? NO_FILES} /> : last}
      {turn.repliedOn && (
        <p className="text-sm">
          <RepliedOn question={turn.repliedOn.decision} parent={chatOwner(chat)} />
        </p>
      )}
      {cards.length > 0 && <TaskCards cards={cards} />}
      {turn.schedules.map((schedule) => (
        <ScheduleCard key={schedule.id} schedule={schedule} chat={chat} />
      ))}
    </>
  );
  return (
    <article aria-label={t("chats.turn.label", { agent: name })} className="group/turn flex flex-col gap-2">
      {shared && turn.newSession && turn.run && (
        <p className="flex items-center gap-2 text-xs text-ink-3">
          <span aria-hidden className="h-px flex-1 bg-line" />
          <span className="shrink-0">
            {t("transcript.newSession", { program: programName(turn.run.program || agent?.program) })}
          </span>
          <span aria-hidden className="h-px flex-1 bg-line" />
        </p>
      )}
      {turn.named && (
        <p className="flex items-center gap-1.5 text-xs font-medium text-ink">
          <Avatar member={agent} size="xs" />
          {name}
        </p>
      )}
      {turn.run ? (
        <RunFold
          run={turn.run}
          shared={shared}
          reply={turn.reply ?? turn.repliedOn?.comment}
          waits={waits}
          now={now}
          retryable={retryable}
          readOnly={readOnly}
        >
          {tail}
        </RunFold>
      ) : (
        <>
          {turn.reply && (
            <span className="-mb-1 opacity-0 transition-opacity group-hover/turn:opacity-100 group-focus-within/turn:opacity-100">
              <When at={turn.reply.created_at} />
            </span>
          )}
          {tail(null)}
        </>
      )}
    </article>
  );
}

/** The tasks a turn made. */
export function TaskCards({ cards }: { cards: ChatTask[] }) {
  return (
    <ul aria-label={t("chats.turn.tasks")} className="flex flex-col gap-1.5">
      {cards.map((item) => (
        <TaskCard key={item.handoff.id} item={item} />
      ))}
    </ul>
  );
}
