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

import { Fragment, type ReactNode, useId, useMemo, useRef, useState } from "react";
import { ChevronRight, CirclePause, Clock, Square, X } from "lucide-react";
import type { ChatTask } from "@/chats/data";
import { ScheduleCard } from "@/chats/schedules";
import { TaskCard } from "@/chats/task-card";
import type { ChatItem, Made, TurnItem } from "@/chats/turns";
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
import { entriesOf } from "@/detail/transcript/stretches";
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
  /** Draws what was said as the run worked. */
  draw: (item: ChatItem) => ReactNode;
}

function RunTurn(props: Props & { run: Run }) {
  const { turn, run, chat, shared, tasks, waits: told, now, retryable, readOnly, files, draw } = props;
  const { more } = turn;
  /** The reply it made, whose words the transcript's last ones are not said twice beside. */
  const reply = turn.reply ?? turn.repliedOn?.comment;
  const waits = waitsNow(run, told);
  const agent = useMember(run.agent_id);
  const shows = useTranscriptShows();
  const here = useRef<HTMLDivElement>(null);
  const body = useId();
  const open = isOpenRun(run);
  const live = run.state === "claimed" || run.state === "running";
  const interrupted = isInterrupted(run);
  const troubled = run.state === "failed" || run.state === "stopped" || run.state === "not_started";
  // What the reader chose; until they choose, open while it is open or went wrong: of one cut short, only while it
  // waits for the reader to continue it. Its end folds nothing under
  // the reader's eye: it stays as it was.
  const [chosen, setChosen] = useState<boolean | null>(null);
  const [wasOpen, setWasOpen] = useState(open);
  /** The reader saw it at work: its words stay where they were said. */
  const [watched] = useState(open);
  if (wasOpen !== open) {
    setWasOpen(open);
    if (!open) setChosen(chosen ?? true);
  }
  const expanded = chosen ?? (open || (interrupted ? retryable : troubled));
  const [details, setDetails] = useState(false);
  // Down to the last message it knew of: what came after waits for the next run, and its reply is above that.
  const known = more.findLastIndex((part) => part.known) + 1;
  // With no reply, its last words are said under that message, which may be read with its first line out of sight.
  const seen = useSeen(here, !open) || (!reply && known > 0);
  // Followed while it works; an ended one is read when opened or scrolled to, for what it did and its last words.
  const want: TranscriptWant = live ? "live" : !open && (expanded || seen) ? "once" : "none";
  const transcript = useTranscript(run.id, want);
  const said = !open || transcript.ended;
  const ended = !open;
  // Watched, it went on under every message, and stays so.
  const reach = watched ? more.length : known;
  const parts = useMemo(() => {
    const times = more.slice(0, reach).map((part) => part.since);
    return splitAt(transcript.items, times).map((items) => entriesOf(items, shows, said));
  }, [transcript.items, more, reach, shows, said]);
  const all = useMemo(() => parts.flat(), [parts]);
  const last = ended ? lastWords(all) : undefined;
  // With no reply, the turn says its last words as one; not of a turn watched and open, where they stand as said.
  const spoken = reply || (watched && expanded) ? undefined : last;
  const answers = useMemo(
    () => (ended && reply ? [...saidByReply(all, reply.body, transcript.ended)] : []),
    [all, ended, reply, transcript.ended],
  );
  const answer = last && answers.includes(last) ? last : undefined;
  // A reply that joins several answers says only the last of them where the reader saw each of them given.
  const standing = watched && expanded && answers.length > 1 ? answer : undefined;
  // What is said as the reply is not said twice.
  const drawn = useMemo(() => {
    const repeated = new Set(standing ? [standing] : answers);
    return parts.map((entries) => entries.filter((entry) => entry !== spoken && !repeated.has(entry)));
  }, [parts, answers, standing, spoken]);
  const partOf = (entry: typeof last) => (entry ? parts.findIndex((entries) => entries.includes(entry)) : -1);
  /** The part that says the reply: the one its words were said in, when they were watched. */
  const replyIn = watched && answer ? partOf(answer) : reach;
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
  const silent = silentMs(run, told, heardFrom(run, transcript), now);
  const reason = run.state === "failed" || run.state === "not_started" ? reasonWords(run, agent) : null;

  const noted = !!(waits || silent || reason || retryable || run.state === "stopped" || run.stop_requested_at);
  // With nothing under it, its line is words alone: work just begun, or a reply given with no steps.
  const reading = !open && transcript.state !== "ready" && transcript.state !== "none";
  const opens =
    (shared && !!startedAt(run)) ||
    noted ||
    reading ||
    drawn.some((entries) => entries.length > 0) ||
    !!run.files?.length;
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

  /** Its state, told under the last of its work. */
  const notes = noted && (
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
      {open && run.stop_requested_at && <RunStop run={run} className="mt-1" />}
      {retryable && !readOnly && <RetryButton run={run} />}
    </div>
  );
  const startsToRead = transcript.state === "loading" && transcript.items.length === 0 && !live;
  const above = ((shared && !!startedAt(run)) || startsToRead || transcript.state === "failed") && (
    <>
      {shared && !!startedAt(run) && (
        <button
          type="button"
          aria-expanded={details}
          onClick={() => setDetails(!details)}
          className="w-fit rounded-sm text-xs text-ink-3 underline-offset-2 hover:text-ink hover:underline max-md:py-1.5"
        >
          {t(details ? "transcript.detailsHide" : "transcript.details")}
        </button>
      )}
      {shared && details && (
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

  const workOf = (part: number): ReactNode => {
    const entries = drawn[part] ?? [];
    const first = part === 0 && above;
    const last = part === reach && notes;
    if (!opens || !expanded || !(first || entries.length > 0 || last)) return null;
    return (
      <div id={`${body}-${part}`} className="-ml-3.5 flex flex-col gap-2 border-l-2 border-line pl-3">
        {first}
        {entries.length > 0 && <Entries entries={entries} settled={transcript.caughtUp} size="reading" />}
        {last}
      </div>
    );
  };
  /** The reply; with none, its last words, or its summary when its transcript holds none, said as one. */
  const saidIn = (part: number): ReactNode => {
    if (turn.reply)
      return (
        part === replyIn && (
          <Said message={turn.reply} body={standing?.item.body} files={files[turn.reply.id] ?? NO_FILES} />
        )
      );
    if (reply) return null;
    if (spoken) return part === partOf(spoken) && <Markdown text={spoken.item.body ?? ""} by="agent" />;
    return part === reach && ended && !last && !!run.summary && <Markdown text={run.summary} by="agent" />;
  };
  const under = (part: number) => (
    <>
      {saidIn(part)}
      {part === replyIn && turn.repliedOn && (
        <p className="text-sm">
          <RepliedOn question={turn.repliedOn.decision} parent={chatOwner(chat)} />
        </p>
      )}
      <MadeHere made={more[part - 1] ?? turn} chat={chat} tasks={tasks} />
      {part === reach && expanded && shared && <RunTree run={run} />}
      {part === reach && expanded && <RunFiles run={run} />}
    </>
  );

  return (
    <>
      <li data-run={run.id}>
        <TurnBlock agent={agent}>
          <TurnHead turn={turn} agent={agent} />
          <div ref={here} className="flex flex-col gap-2">
            <div className="flex min-h-7 items-center gap-2">
              {opens ? (
                <button
                  type="button"
                  aria-expanded={expanded}
                  aria-controls={parts.map((_, part) => `${body}-${part}`).join(" ")}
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
            {workOf(0)}
          </div>
          {under(0)}
        </TurnBlock>
      </li>
      {more.map(({ after }, i) => (
        <Fragment key={after.at(-1)?.id}>
          {after.map(draw)}
          {/* With nothing in it yet it leaves no gap. */}
          <li data-run={run.id} className="has-[>article:empty]:hidden">
            <TurnBlock agent={agent}>
              {workOf(i + 1)}
              {under(i + 1)}
            </TurnBlock>
          </li>
        </Fragment>
      ))}
    </>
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

/** A turn, as the list's items: one, and for a run two more for each message it goes on under. */
export const AgentTurn = (props: Props) =>
  props.turn.run ? <RunTurn {...props} run={props.turn.run} /> : <MessageTurn {...props} />;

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
