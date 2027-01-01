// One turn of a chat's agent, as one block with no frame: first a line that
// folds what its run did ("Worked for 5s · Ran 6 commands and edited 3 files"), open while the run is
// at work with the rows its transcript gives as they come (its words among
// them). One that ends while it is watched stays open; one that had ended
// when the chat was opened is folded, but for a run that failed, was
// stopped or did not start, which stays open on why. Then its reply, plain
// prose at reading size; a run that ended with none says its last words
// (or its summary) there instead. Then the tasks it made, as cards, and the
// files it changed. A message the agent wrote outside a run is the reply
// alone.
//
// What was said to the run as it worked, and what its agent answered, stand
// where they came, and the turn goes on under each, in a part of its own
// (chats/turns.ts): the work begun since, then the reply. One line folds
// the work of all of them. Opened again later, the reply is under the last
// message the run knew of, as anyone who reads the answer expects it.
//
// The turn holds still while it is watched: what is drawn keeps its place,
// and what comes, comes under it. So its words stand where its reply will
// (the same size, the same edge, the same gap above), the line of the work
// is in the margin, and nothing comes between its last words and its reply:
// why it stopped is told below its work.
//
// The rows are the run block's own (detail/transcript/entries.tsx), as the
// task's page shows them; this is a chat's block, not the task's.

import { type ReactNode, useId, useMemo, useRef, useState } from "react";
import { ChevronRight, CirclePause, Clock, Square, X } from "lucide-react";
import type { ChatTask } from "@/chats/data";
import { ScheduleCard } from "@/chats/schedules";
import { TaskCard } from "@/chats/task-card";
import type { Made, TurnItem } from "@/chats/turns";
import { retryTranscript, type TranscriptWant, useTranscript } from "@/data/run-items";
import { useMember } from "@/data/selectors";
import type { Dict } from "@/data/store";
import { chatOwner } from "@/data/threads";
import { When } from "@/detail/comment-card";
import { Entries } from "@/detail/transcript/entries";
import { doingNow, planOf } from "@/detail/transcript/plan";
import { RunFacts, RunFiles } from "@/detail/transcript/run-facts";
import { RunTree } from "@/detail/transcript/run-place";
import { splitAt } from "@/detail/transcript/parts";
import { lastWords, RetryButton, saidByReply, useSeen } from "@/detail/transcript/run-block";
import { RunStop, SilentNote, StoppedNote } from "@/detail/transcript/run-stop";
import { useTranscriptShows } from "@/detail/transcript/shows";
import { heardFrom, thinkingNow } from "@/detail/transcript/stage";
import { type Entry, entriesOf } from "@/detail/transcript/stretches";
import { useWhatItDid } from "@/detail/transcript/what-it-did";
import { RepliedOn, Waits } from "@/insights/agents/run-row";
import { isInCircles, isInterrupted, silentMs, startedAt, waitsNow, workedMs } from "@/insights/agents/run-state";
import { reasonWords } from "@/insights/agents/run-words";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { lengthOfMs } from "@/lib/time";
import type { Chat } from "@/types/chats";
import type { Attached, Member, Message } from "@/types/core";
import { isOpenRun, type Run, type WaitsFor } from "@/types/runs";
import { Avatar } from "@/ui/avatar";
import { Button } from "@/ui/button";
import { FileGrid } from "@/ui/file-grid";
import { Markdown } from "@/ui/markdown";
import { WorkingMark } from "@/ui/working-mark";

/**
 * The fold's words: what the run is or did, for how long. It is at work
 * (or thinking) from the moment it was asked for, unless it is known to
 * wait (insights/agents/run-state.ts).
 */
export function foldWords(run: Run, now: number, thinking: boolean, waits?: WaitsFor): string {
  const ms = workedMs(run, now);
  const duration = ms !== null && ms >= 1000 ? lengthOfMs(ms) : null;
  switch (run.state) {
    case "requested":
    case "claimed":
    case "running":
      if (waits) return t(waits.reason === "account_held" ? "chats.turn.held" : "chats.turn.waiting");
      if (thinking) return t("run.state.thinking");
      return duration ? t("chats.turn.working", { duration }) : t("run.state.working");
    case "failed":
      if (isInterrupted(run))
        return duration ? t("chats.turn.interruptedAfter", { duration }) : t("chats.turn.interrupted");
      return duration ? t("chats.turn.failedAfter", { duration }) : t("chats.turn.failed");
    case "stopped":
      return duration ? t("chats.turn.stoppedAfter", { duration }) : t("chats.turn.stopped");
    case "not_started":
      return t("chats.turn.notStarted");
    default:
      return duration ? t("chats.turn.worked", { duration }) : t("chats.turn.done");
  }
}

/** The mark before the fold's words: a clock while it waits, the working mark while at work, a pause where it was cut short or agents went in circles, a cross where it failed, a square where it was stopped. */
function FoldMark({ run, waits }: { run: Run; waits: WaitsFor | undefined }) {
  if (waits) return <Clock className="size-3.5 text-ink-3" aria-hidden />;
  if (isOpenRun(run)) return <WorkingMark className="size-3.5 text-accent-text" />;
  if (isInterrupted(run) || isInCircles(run)) return <CirclePause className="size-3.5 text-ink-2" aria-hidden />;
  if (run.state === "failed" || run.state === "not_started")
    return <X className="size-3.5 text-danger" strokeWidth={2.4} aria-hidden />;
  if (run.state === "stopped") return <Square className="size-3 text-ink-2" aria-hidden />;
  return (
    <ChevronRight className="size-3.5 text-ink-3 transition-transform group-aria-expanded:rotate-90" aria-hidden />
  );
}

/** How the reader has the work of each run of a chat: kept for the chat, since a turn is several items of its list. */
export interface Folds {
  /** The runs seen at work: their words stay where they were said, and their end folds nothing under the reader's eye. */
  watched: ReadonlySet<string>;
  /** What the reader chose, by run: open or folded. */
  chosen: Readonly<Record<string, boolean>>;
  choose: (runId: string, open: boolean) => void;
}

export function useFolds(runs: readonly Run[]): Folds {
  const [watched, setWatched] = useState<ReadonlySet<string>>(new Set());
  const [chosen, setChosen] = useState<Readonly<Record<string, boolean>>>({});
  const begun = runs.filter((run) => isOpenRun(run) && !watched.has(run.id));
  if (begun.length > 0) setWatched(new Set([...watched, ...begun.map((run) => run.id)]));
  return { watched, chosen, choose: (runId, open) => setChosen((now) => ({ ...now, [runId]: open })) };
}

interface Props {
  turn: TurnItem;
  chat: Chat;
  /** Other people read the chat too: the run's facts (whom it was for, when, its use) can be opened. */
  shared: boolean;
  /** The chat's tasks the reader has, by task id. */
  tasks: ReadonlyMap<string, ChatTask>;
  waits: WaitsFor | undefined;
  now: number;
  retryable: boolean;
  readOnly: boolean;
  files: Dict<Attached[]>;
  folds: Folds;
}

type RunProps = Props & { run: Run };

/**
 * Where a watched run's reply is while the end of its transcript is still on
 * its way: what is left of it (`rest`) after the answers it joins that stand
 * above, whole; and the words that have begun to say that rest, if any.
 */
function soFar(entries: readonly Entry[], reply: string): { answer?: Entry; rest: string } {
  let rest = reply;
  const last = lastWords(entries);
  for (const entry of entries) {
    if (entry.kind !== "text") continue;
    const words = entry.item.body?.trim();
    if (!words) continue;
    if (entry.item.state !== "running" && rest.startsWith(`${words}\n\n`)) rest = rest.slice(words.length).trim();
    else if (entry === last && rest.startsWith(words)) return { answer: entry, rest };
  }
  return { rest };
}

/** A run's work and what it came to, by the parts its turn goes on in: each part reads its own of it. */
function useRunWork({ turn, run, retryable, folds }: RunProps, seen: boolean) {
  const { more, ends } = turn;
  /** The reply it made, whose words the transcript's last ones are not said twice beside. */
  const reply = turn.reply ?? turn.repliedOn?.comment;
  const shows = useTranscriptShows();
  const ended = !isOpenRun(run);
  const live = run.state === "claimed" || run.state === "running";
  const watched = folds.watched.has(run.id);
  const interrupted = isInterrupted(run);
  const troubled = run.state === "failed" || run.state === "stopped" || run.state === "not_started";
  // Until the reader chooses, open when it was seen at work or went wrong: of one cut short, only while it waits for
  // the reader to continue it.
  const expanded = folds.chosen[run.id] ?? (watched || (interrupted ? retryable : troubled));
  // Followed while it works; an ended one is read when opened or scrolled to, for what it did and its last words:
  // those with no reply are said under a message, which may be read with its first line out of sight.
  const wanted = expanded || seen || (!reply && ends > 0);
  const want: TranscriptWant = live ? "live" : ended && wanted ? "once" : "none";
  const transcript = useTranscript(run.id, want);
  const whole = transcript.ended;
  const parts = useMemo(() => {
    const times = more.slice(0, ends).map((part) => part.since);
    return splitAt(transcript.items, times).map((items) => entriesOf(items, shows, ended || whole));
  }, [transcript.items, more, ends, shows, ended, whole]);

  const stands = watched && expanded;
  const { drawn, words } = useMemo(() => {
    const all = parts.flat();
    const last = ended ? lastWords(all) : undefined;
    const partOf = (entry: Entry) => parts.findIndex((entries) => entries.includes(entry));
    const without = (gone: ReadonlySet<Entry>) => parts.map((entries) => entries.filter((entry) => !gone.has(entry)));
    // With no reply, the turn says its last words as one; not of a turn watched and open, where they stand as said.
    if (!reply) {
      if (last && !stands)
        return { drawn: without(new Set([last])), words: { part: partOf(last), body: last.item.body } };
      return { drawn: parts, words: { part: ends, body: ended && !last ? run.summary : undefined } };
    }
    const body = reply.body.trim();
    if (!ended) return { drawn: parts, words: { part: ends, body } };
    // What is said as the reply is not said twice.
    if (stands && !whole) {
      const { answer, rest } = soFar(all, body);
      return {
        drawn: without(new Set(answer && [answer])),
        words: { part: answer ? partOf(answer) : ends, body: rest },
      };
    }
    const said = saidByReply(all, body);
    const answer = last && said.has(last) ? last : undefined;
    const part = watched && answer ? partOf(answer) : ends;
    if (!stands || !answer || said.size === 1) return { drawn: without(said), words: { part, body } };
    // Watched, each answer stands where it was given, and the reply, which joins them, says only the last.
    return { drawn: without(new Set([answer])), words: { part, body: answer.item.body } };
  }, [parts, ended, whole, watched, stands, reply, ends, run.summary]);
  /** Folding hides something: work, or that a reply of several answers was given in turns. */
  const folding = drawn.some((entries) => entries.length > 0) || (watched && parts.flat().length > 1);

  return { transcript, live, ended, interrupted, troubled, expanded, drawn, words, folding };
}

type Work = ReturnType<typeof useRunWork>;

/** Whether the run has a state to tell under its work, or something to ask of the reader. */
function useNoted({ run, waits: told, now, retryable }: RunProps, transcript: Work["transcript"]) {
  const waits = waitsNow(run, told);
  const silent = silentMs(run, told, heardFrom(run, transcript), now);
  const failed = run.state === "failed" || run.state === "not_started";
  const noted = !!(waits || silent || failed || retryable || run.state === "stopped" || run.stop_requested_at);
  return { waits, silent, noted };
}

/** The run's state, under the last of its work: why it waits, is silent, failed or was stopped, and what to do. */
function RunNotes(props: RunProps & { transcript: Work["transcript"] }) {
  const { run, now, retryable, readOnly } = props;
  const agent = useMember(run.agent_id);
  const { waits, silent } = useNoted(props, props.transcript);
  const reason = run.state === "failed" || run.state === "not_started" ? reasonWords(run, agent) : null;
  return (
    <div className="flex flex-col gap-0.5 text-xs text-ink-2">
      {waits && <Waits run={run} waits={waits} agent={agent} now={now} />}
      {silent && <SilentNote agent={agent} ms={silent} />}
      {reason && (
        <>
          <span>{reason.why}</span>
          {reason.todo && <span>{reason.todo}</span>}
        </>
      )}
      <StoppedNote run={run} />
      {/* Stop is the message box's; a stop under way offers Force stop here. */}
      {isOpenRun(run) && run.stop_requested_at && <RunStop run={run} className="mt-1" />}
      {retryable && !readOnly && <RetryButton run={run} />}
    </div>
  );
}

/** One part of a run's turn: its work (`above` it, what only the first has), then what it says and made. */
function Part({
  part,
  work,
  id,
  above,
  ...props
}: RunProps & { part: number; work: Work; id: string; above?: ReactNode }) {
  const { turn, run, chat, shared, tasks, files } = props;
  const { transcript, expanded, drawn, words } = work;
  const { noted } = useNoted(props, transcript);
  const entries = drawn[part] ?? [];
  const notes = part === turn.ends && noted;
  const says = part === words.part;
  return (
    <>
      {expanded && (above || entries.length > 0 || notes) && (
        <div id={id} className="-ml-3.5 flex flex-col gap-2 border-l-2 border-line pl-3">
          {above}
          {entries.length > 0 && <Entries entries={entries} settled={transcript.caughtUp} size="reading" />}
          {notes && <RunNotes {...props} transcript={transcript} />}
        </div>
      )}
      {says && turn.reply && <Said message={turn.reply} body={words.body} files={files[turn.reply.id] ?? NO_FILES} />}
      {says && !turn.reply && !turn.repliedOn && words.body && <Markdown text={words.body} by="agent" />}
      {says && turn.repliedOn && (
        <p className="text-sm">
          <RepliedOn question={turn.repliedOn.decision} parent={chatOwner(chat)} />
        </p>
      )}
      <MadeHere made={turn.more[part - 1] ?? turn} chat={chat} tasks={tasks} />
      {part === turn.ends && expanded && shared && <RunTree run={run} />}
      {part === turn.ends && expanded && <RunFiles run={run} />}
    </>
  );
}

/** A run's turn where it begins: the line that says what it is or did and folds all of its work, and its first part. */
function RunTurn(props: RunProps) {
  const { turn, run, shared, now, folds } = props;
  const agent = useMember(run.agent_id);
  const shows = useTranscriptShows();
  const here = useRef<HTMLDivElement>(null);
  const body = useId();
  const [details, setDetails] = useState(false);
  const seen = useSeen(here, !isOpenRun(run));
  const work = useRunWork(props, seen);
  const { transcript, live, ended, interrupted, troubled, expanded, folding } = work;
  const { waits, noted } = useNoted(props, transcript);
  const open = !ended;
  const thinking = useMemo(
    () => thinkingNow(run, { items: transcript.items, ended: transcript.ended }),
    [run, transcript.items, transcript.ended],
  );
  const plan = useMemo(
    () => (live && !transcript.ended ? planOf(transcript.items) : undefined),
    [live, transcript.items, transcript.ended],
  );
  const doing = doingNow(plan);
  const did = useWhatItDid(ended, transcript, shows);
  const words = [foldWords(run, now, thinking, waits), did].filter(Boolean).join(" · ");

  // With nothing under it, its line is words alone: work just begun, or a reply given with no steps.
  const reading = ended && transcript.state !== "ready" && transcript.state !== "none";
  const detailed = shared && !!startedAt(run);
  const opens = detailed || noted || reading || folding || !!run.files?.length;
  const line = cx(
    "-ml-1 flex min-w-0 items-center gap-1.5 rounded-sm px-1 py-0.5 text-left text-sm",
    troubled && !interrupted && run.state !== "stopped" ? "text-danger" : "text-ink-2",
  );
  const saying = (
    <>
      {/* On a phone what it did may take a second line: it is what the line is there to say. */}
      <span className={did ? "min-w-0" : "truncate"}>{words}</span>
      {doing && (
        <span className="truncate text-ink">
          <span aria-hidden> · </span>
          {t("transcript.plan.now", { entry: doing })}
        </span>
      )}
    </>
  );
  const startsToRead = transcript.state === "loading" && transcript.items.length === 0 && !live;
  const above = (detailed || startsToRead || transcript.state === "failed") && (
    <>
      {detailed && (
        <button
          type="button"
          aria-expanded={details}
          onClick={() => setDetails(!details)}
          className="w-fit rounded-sm text-xs text-ink-3 underline-offset-2 hover:text-ink hover:underline max-md:py-1.5"
        >
          {t(details ? "transcript.detailsHide" : "transcript.details")}
        </button>
      )}
      {detailed && details && (
        <RunFacts run={run} usage={live ? transcript.usage : undefined} className="rounded-md bg-sunken px-2.5 py-2" />
      )}
      {startsToRead && <p className="text-xs text-ink-2">{t("transcript.reading")}</p>}
      {transcript.state === "failed" && (
        <p className="flex flex-wrap items-center gap-2 text-xs text-ink-2">
          {t("transcript.readFailed", { why: transcript.error })}
          <Button size="sm" onClick={() => retryTranscript(run.id)}>
            {t("common.tryAgain")}
          </Button>
        </p>
      )}
    </>
  );

  return (
    <li data-run={run.id}>
      <TurnBlock agent={agent}>
        <TurnHead turn={turn} agent={agent} />
        <div ref={here} className="flex min-h-7 items-center gap-2">
          {opens ? (
            <button
              type="button"
              aria-expanded={expanded}
              aria-controls={body}
              onClick={() => folds.choose(run.id, !expanded)}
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
        <Part {...props} part={0} work={work} id={body} above={above} />
      </TurnBlock>
    </li>
  );
}

/** A run's turn going on under what was said as it worked. With nothing in it yet it leaves no gap. */
function RunGoesOn({ part, ...props }: RunProps & { part: number }) {
  const agent = useMember(props.run.agent_id);
  const work = useRunWork(props, false);
  return (
    <li data-run={props.run.id} className="has-[>article:empty]:hidden">
      <TurnBlock agent={agent}>
        <Part {...props} part={part} work={work} id={useId()} />
      </TurnBlock>
    </li>
  );
}

/** What the agent said: prose at reading size, and the files that came with it. `body`: what of it is said here, when not all. */
function Said({ message, body = message.body, files }: { message: Message; body?: string; files: Attached[] }) {
  return (
    // Its id is the address of it: a link at #comment-<id> scrolls here (detail/reveal-hash.ts).
    <div id={`comment-${message.id}`} className="scroll-mt-3">
      <Markdown text={body} by="agent" className="text-ink" />
      {files.length > 0 && <FileGrid files={files} small className="mt-2" />}
    </div>
  );
}

const NO_FILES: Attached[] = [];

const TurnBlock = ({ agent, children }: { agent: Member | undefined; children: ReactNode }) => (
  <article
    aria-label={t("chats.turn.label", { agent: agent?.name ?? t("common.agent") })}
    className="group/turn flex flex-col gap-2"
  >
    {children}
  </article>
);

/** Above a turn, where it is so: that its agent started afresh, and whose turn it is. */
function TurnHead({ turn, agent }: { turn: TurnItem; agent: Member | undefined }) {
  return (
    <>
      {turn.newSession && turn.run && (
        <p className="flex items-center gap-2 text-xs text-ink-3">
          <span aria-hidden className="h-px flex-1 bg-line" />
          <span className="shrink-0">
            {t("transcript.newSession", { agent: agent ? `@${agent.handle}` : t("common.agent") })}
          </span>
          <span aria-hidden className="h-px flex-1 bg-line" />
        </p>
      )}
      {turn.named && (
        <p className="flex items-center gap-1.5 text-xs font-medium text-ink">
          <Avatar member={agent} size="xs" />
          {agent?.name ?? t("common.agent")}
        </p>
      )}
    </>
  );
}

/** What was made in a turn, or in a part of it: its tasks as cards, and its schedules. */
function MadeHere({ made, chat, tasks }: { made: Made } & Pick<Props, "chat" | "tasks">) {
  const cards = made.handoffs.flatMap((h) => tasks.get(h.task_id) ?? []);
  return (
    <>
      {cards.length > 0 && <TaskCards cards={cards} />}
      {made.schedules.map((schedule) => (
        <ScheduleCard key={schedule.id} schedule={schedule} chat={chat} />
      ))}
    </>
  );
}

/** A message its agent wrote outside a run. */
function MessageTurn({ turn, chat, tasks, files }: Props) {
  const { reply } = turn;
  const agent = useMember(reply?.author_id);
  return (
    <li>
      <TurnBlock agent={agent}>
        <TurnHead turn={turn} agent={agent} />
        {reply && (
          <>
            <span className="-mb-1 opacity-0 transition-opacity group-hover/turn:opacity-100 group-focus-within/turn:opacity-100">
              <When at={reply.created_at} />
            </span>
            <Said message={reply} files={files[reply.id] ?? NO_FILES} />
          </>
        )}
        <MadeHere made={turn} chat={chat} tasks={tasks} />
      </TurnBlock>
    </li>
  );
}

/** A turn as an item of the chat's list, or the part of a run's it goes on in there. */
export function AgentTurn({ part = 0, ...props }: Props & { part?: number }) {
  const { run } = props.turn;
  if (!run) return <MessageTurn {...props} />;
  return part > 0 ? <RunGoesOn {...props} run={run} part={part} /> : <RunTurn {...props} run={run} />;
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
