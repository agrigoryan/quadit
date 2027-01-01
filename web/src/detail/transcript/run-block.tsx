// One run of an agent, as a block in the task's timeline at the place it
// was asked. Its line: the agent, the state in words (the stage while it
// starts), what asked it, how long, Details, and Stop while it
// can be stopped; while it works, "Thinking" while thinking is all it does,
// and the entry of its plan in progress; how it starts, until it works. Under the line: why a queued run waits, why
// one failed or did not start, how one was stopped. Then, live while it
// works, the agent's words and its work folded per stretch
// (detail/transcript/entries.tsx); an ended run is its line and its reply
// until opened, and is read when opened or scrolled to. The reply (the
// agent's comment made from the run's final message) is the block's last
// message, and the transcript's last words are left out only when they are
// the reply's; a run with no reply shows its last words, or its summary
// when its transcript has none. The files it changed close it. A failed,
// stopped or not-started run the server says may be asked again offers
// Retry (Continue, for one cut short); the latest run of a conversation with nothing open offers, in its
// menu, a new session.

import { useEffect, useMemo, useRef, useState } from "react";
import { ChevronRight, Info, MoreHorizontal, Play, RotateCcw, SquarePen } from "lucide-react";
import { mutate } from "@/data/mutate";
import { readTaskAgain } from "@/data/task-detail";
import { retryTranscript, type TranscriptWant, useTranscript } from "@/data/run-items";
import { useMember, useRow } from "@/data/selectors";
import { getThreadTaskOrChat, isChat, useThreadTaskOrChat } from "@/data/threads";
import type { Dict } from "@/data/store";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { ago, exact, lengthOfMs } from "@/lib/time";
import type { Attached, Message, Decision } from "@/types/core";
import { isOpenRun, type Run, type WaitsFor } from "@/types/runs";
import { CommentCard, When } from "@/detail/comment-card";
import type { CommentOn } from "@/detail/comment-actions";
import type { Earlier } from "@/detail/timeline-model";
import { Entries } from "@/detail/transcript/entries";
import { ReviewNotes } from "@/detail/transcript/review-notes";
import { RunFacts, RunFiles } from "@/detail/transcript/run-facts";
import { RunTree } from "@/detail/transcript/run-place";
import { NewSessionDialog } from "@/detail/transcript/new-session";
import { RunStop, SilentNote, StoppedNote } from "@/detail/transcript/run-stop";
import { useTranscriptShows } from "@/detail/transcript/shows";
import { doingNow, planOf } from "@/detail/transcript/plan";
import { heardFrom, thinkingNow } from "@/detail/transcript/stage";
import { type Entry, entriesOf } from "@/detail/transcript/stretches";
import { useWhatItDid } from "@/detail/transcript/what-it-did";
import { Asked, RepliedOn, StateMark, Waits } from "@/insights/agents/run-row";
import {
  isInCircles,
  isInterrupted,
  shownState,
  silentMs,
  startedAt,
  waitsNow,
  workedMs,
} from "@/insights/agents/run-state";
import { reasonWords, runTitle } from "@/insights/agents/run-words";
import { Avatar } from "@/ui/avatar";
import { Badge } from "@/ui/badge";
import { Button, IconButton } from "@/ui/button";
import { Markdown } from "@/ui/markdown";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/ui/menu";

/** True once the element has been on screen: an ended run's transcript is read when it is scrolled to. */
export function useSeen(ref: React.RefObject<HTMLElement | null>, wanted: boolean): boolean {
  const [seen, setSeen] = useState(false);
  useEffect(() => {
    const element = ref.current;
    if (!wanted || seen || !element || typeof IntersectionObserver === "undefined") return;
    const watch = new IntersectionObserver((entries) => {
      if (entries.some((entry) => entry.isIntersecting)) setSeen(true);
    });
    watch.observe(element);
    return () => watch.disconnect();
  }, [ref, wanted, seen]);
  return seen;
}

/** Bytes past which a run's final message was cut for its reply (the server keeps 64 KiB of it). */
const REPLY_MOST = 64 * 1024;

/** The agent's words among a run's entries. */
type Words = Extract<Entry, { kind: "text" }>;

/** The last words of a run, its transcript's last text, for a run that ended with no reply. */
export const lastWords = (entries: readonly Entry[]) =>
  entries.findLast((entry): entry is Words => entry.kind === "text");

/**
 * The entries whose words the reply says, left out of the work so that they
 * are not said twice: the transcript's last words, when they are the reply's
 * once trimmed, or the reply is their start because it was cut, or (`whole`
 * false: the end of the transcript is still on its way) they are the
 * reply's start; or, in a run that answered more than once as it heard
 * messages, each of its answers, which the server joins into one reply with
 * a blank line between. None when the reply says something else.
 */
export function saidByReply(entries: readonly Entry[], reply: string, whole = true): ReadonlySet<Entry> {
  const last = lastWords(entries);
  const words = last?.item.body?.trim();
  if (!last || !words) return new Set();
  let left = reply.trim();
  if (
    left === words ||
    (!whole && left.startsWith(words)) ||
    (left && words.startsWith(left) && new TextEncoder().encode(words).length > REPLY_MOST)
  )
    return new Set([last]);
  const answers = new Set<Entry>();
  const begun = whole ? -1 : left.lastIndexOf(`\n\n${words}`);
  let before = entries;
  if (begun > 0) {
    // The last of several answers, as far as it came: those before it are whole.
    answers.add(last);
    left = left.slice(0, begun).trimEnd();
    before = entries.slice(0, entries.indexOf(last));
  }
  for (const entry of before.toReversed()) {
    const answer = entry.kind === "text" ? entry.item.body?.trim() : "";
    if (!answer) continue;
    if (left === answer) return answers.add(entry);
    if (!left.endsWith(`\n\n${answer}`)) continue;
    answers.add(entry);
    left = left.slice(0, -answer.length).trimEnd();
  }
  return new Set();
}

/** How long a run has worked or worked, in words; not of one that began under a minute ago. */
function worked(run: Run, now: number): string | null {
  const ms = workedMs(run, now);
  if (ms === null || (!run.ended_at && ms < 60_000)) return null;
  return t(run.ended_at ? "transcript.took" : "agents.run.working", { duration: lengthOfMs(ms) });
}

const NOTHING_SAID: ReadonlySet<Entry> = new Set();

interface Props {
  run: Run;
  /** The agent's reply, which a done run posts, with the thread under it. */
  reply?: { comment: Message; replies: Message[] };
  /** Its reply is on a question it asked: the question's card says it, and the block leads there. */
  repliedOn?: { decision: Decision; comment: Message };
  /** The reply is said further down, after what the run heard: here is its work alone. */
  replyBelow?: boolean;
  /** A new session of the agent's program began with this run. */
  newSession: boolean;
  /** The open question its agent asked on the task since, given for its newest run there. */
  question?: Decision;
  /** Why it waits, for a queued run. */
  waits?: WaitsFor;
  now: number;
  /** What the reply's thread needs, as the timeline gives each comment card. */
  on: CommentOn;
  readOnly: boolean;
  files: Dict<Attached[]>;
  history: Dict<Earlier[]>;
  /** The server says the reader may ask it again (run.retry). */
  retryable?: boolean;
  /** Its conversation may start afresh from here (session.fresh): it is the latest, and nothing of it is open. */
  fresh?: boolean;
}

export function RunBlock({
  run,
  reply,
  repliedOn,
  replyBelow,
  newSession,
  question,
  waits: told,
  now,
  on,
  readOnly,
  files,
  history,
  retryable,
  fresh,
}: Props) {
  const agent = useMember(run.agent_id);
  const askedBy = useMember(run.asked_by);
  const task = useThreadTaskOrChat(run.thread_id);
  const shows = useTranscriptShows();
  const block = useRef<HTMLElement>(null);
  const open = isOpenRun(run);
  const live = run.state === "claimed" || run.state === "running";
  const [opened, setOpened] = useState(live);
  const [details, setDetails] = useState(false);
  const [freshing, setFreshing] = useState(false);
  const menuButton = useRef<HTMLButtonElement>(null);
  // Open as it starts to work; its end leaves it as the reader has it.
  const [wasLive, setWasLive] = useState(live);
  if (wasLive !== live) {
    setWasLive(live);
    if (live) setOpened(true);
  }
  const seen = useSeen(block, !open);
  // Followed while it works, on screen or not: the pill and the side box hear its rows (data/run-items.ts).
  const want: TranscriptWant = live ? "live" : !open && (opened || seen) ? "once" : "none";
  const transcript = useTranscript(run.id, want);
  // A transcript that has ended is said and done, whatever the run's row still says: nothing in it is still being written.
  const said = !open || transcript.ended;
  const all = useMemo(() => entriesOf(transcript.items, shows, said), [transcript.items, shows, said]);
  const replyComment = reply?.comment ?? repliedOn?.comment;
  const replied = run.state === "done" && !!replyComment;
  const replyWords = replyComment?.body ?? "";
  // The reply says the run's last words: they are not said twice.
  const entries = useMemo(() => {
    const repeated = replied ? saidByReply(all, replyWords, transcript.ended) : NOTHING_SAID;
    return repeated.size > 0 ? all.filter((entry) => !repeated.has(entry)) : all;
  }, [all, replied, replyWords, transcript.ended]);
  const thinking = useMemo(
    () => thinkingNow(run, { items: transcript.items, ended: transcript.ended }),
    [run, transcript.items, transcript.ended],
  );
  // While it works, its line names the entry of its plan in progress.
  const plan = useMemo(
    () => (live && !transcript.ended ? planOf(transcript.items) : undefined),
    [live, transcript.items, transcript.ended],
  );
  const doing = useMemo(() => doingNow(plan), [plan]);

  const handle = agent ? `@${agent.handle}` : t("common.agent");
  const review = useRow("reviews", run.review_id);
  const title = review && review.round > 1 ? t("reviews.runAgain") : runTitle(run, askedBy);
  const shown = run.state === "done" && question ? "awaiting" : shownState(run, told);
  const reason = run.state === "failed" || run.state === "not_started" ? reasonWords(run, agent) : null;
  // Its verdict counts once taken: not when the review was stopped, or given up, after it.
  const taken = review?.state === "passed" || review?.state === "needs_fix";
  const verdict = taken && reply?.comment.run_id === run.id && review.verdict;
  const took = worked(run, now);
  // Nothing to open: a run that never started, or one whose transcript the server does not keep.
  const hasWork =
    run.state !== "requested" &&
    run.state !== "not_started" &&
    transcript.state !== "none" &&
    !(transcript.state === "ready" && transcript.ended && entries.length === 0);
  const ended = !open;
  // What it did, on the line that opens it.
  const did = useWhatItDid(ended, transcript, shows);
  const last = lastWords(all);
  const words = !replied && ended && !opened ? last : undefined;
  const notes = "flex flex-col gap-0.5 text-xs text-ink-2";
  const waits = waitsNow(run, told);
  const silent = silentMs(run, told, heardFrom(run, transcript), now);
  const aside = doing && t("transcript.plan.now", { entry: doing });

  return (
    <div className="flex flex-col gap-2.5">
      {newSession && (
        <p className="flex items-center gap-2 text-xs text-ink-3">
          <span aria-hidden className="h-px flex-1 bg-line" />
          <span className="shrink-0">{t("transcript.newSession", { agent: handle })}</span>
          <span aria-hidden className="h-px flex-1 bg-line" />
        </p>
      )}
      <article
        ref={block}
        aria-label={t("transcript.block", { agent: handle, title })}
        className="rounded-lg border border-line"
      >
        <div className="flex min-h-6 flex-wrap items-center gap-x-2 gap-y-1 px-3 pt-2.5">
          <Avatar member={agent} size="sm" />
          <span className="min-w-0 truncate text-sm font-medium">{agent?.name ?? t("common.agent")}</span>
          {verdict ? (
            <Badge tone={verdict === "pass" ? "ok" : "danger"}>
              {t(verdict === "pass" ? "reviews.verdict.passed" : "reviews.verdict.needs_fix")}
            </Badge>
          ) : (
            <StateMark shown={shown} thinking={thinking} />
          )}
          <span
            className="min-w-0 flex-1 basis-24 truncate text-xs text-ink-2"
            title={aside ? `${title} · ${aside}` : title}
          >
            {title}
            {aside && (
              <>
                <span aria-hidden> · </span>
                <span className="text-ink">{aside}</span>
              </>
            )}
          </span>
          <span className="flex shrink-0 items-center gap-2 text-xs text-ink-2 tnum">
            {waits ? (
              <span title={exact(run.requested_at)}>
                {t("agents.run.askedAgo", { time: ago(run.requested_at, now) })}
              </span>
            ) : (
              took && <span>{took}</span>
            )}
            {!!run.ended_at && <When at={run.ended_at} />}
          </span>
          {!!startedAt(run) && (
            <IconButton
              label={t(details ? "transcript.detailsHide" : "transcript.details")}
              size="sm"
              aria-expanded={details}
              className="-mr-1 max-md:size-9"
              onClick={() => setDetails(!details)}
            >
              <Info className="size-3.5" />
            </IconButton>
          )}
          <RunStop run={run} />
          {fresh && !readOnly && task && !isChat(task) && (
            <Menu>
              <MenuTrigger asChild>
                <IconButton
                  ref={menuButton}
                  label={t("transcript.runActions", { agent: handle })}
                  size="sm"
                  className="-mr-1 max-md:size-9"
                >
                  <MoreHorizontal className="size-3.5" />
                </IconButton>
              </MenuTrigger>
              <MenuContent align="end">
                <MenuItem icon={<SquarePen />} onSelect={() => setFreshing(true)}>
                  {t("transcript.freshFromHere")}
                </MenuItem>
              </MenuContent>
            </Menu>
          )}
        </div>
        {task && !isChat(task) && (
          <NewSessionDialog
            task={task}
            agentId={freshing ? run.agent_id : null}
            onClose={() => setFreshing(false)}
            finalFocus={() => menuButton.current}
          />
        )}

        <div className="flex flex-col gap-2.5 pt-1 pr-3 pb-3 pl-10">
          {(waits ||
            silent ||
            reason ||
            retryable ||
            run.state === "stopped" ||
            repliedOn ||
            (shown === "awaiting" && question)) && (
            <div className={notes}>
              {waits && <Waits run={run} waits={waits} agent={agent} now={now} />}
              {silent && <SilentNote agent={agent} ms={silent} />}
              {reason && (
                <>
                  <span className="text-ink-2">{reason.why}</span>
                  {reason.todo && <span>{reason.todo}</span>}
                </>
              )}
              <StoppedNote run={run} />
              {retryable && !readOnly && <RetryButton run={run} />}
              {repliedOn && task && <RepliedOn question={repliedOn.decision} parent={task} />}
              {shown === "awaiting" && question && question.id !== repliedOn?.decision.id && task && (
                <Asked question={question} agent={agent} parent={task} />
              )}
            </div>
          )}

          {details && (
            <RunFacts
              run={run}
              usage={live ? transcript.usage : undefined}
              className="rounded-md bg-sunken px-2.5 py-2"
            />
          )}

          {/* There from its first words on: come later, it would push them down. */}
          {hasWork && (ended || entries.length > 0) && (
            <button
              type="button"
              aria-expanded={opened}
              onClick={() => setOpened(!opened)}
              className="-ml-1 flex w-fit items-center gap-1 rounded-sm px-1 text-left text-xs text-ink-2 hover:bg-hover hover:text-ink max-md:min-h-9"
            >
              <ChevronRight className={cx("size-3 shrink-0 transition-transform", opened && "rotate-90")} aria-hidden />
              {opened ? t("transcript.hideWork") : did || t("transcript.showWork")}
            </button>
          )}

          {opened && transcript.state === "loading" && transcript.items.length === 0 && !live && (
            <p className="text-xs text-ink-2">{t("transcript.reading")}</p>
          )}
          {opened && transcript.state === "failed" && (
            <p className="flex flex-wrap items-center gap-2 text-xs text-ink-2">
              {t("transcript.readFailed", { why: transcript.error })}
              <Button size="sm" onClick={() => retryTranscript(run.id)}>
                {t("common.tryAgain")}
              </Button>
            </p>
          )}
          {opened && entries.length > 0 && <Entries entries={entries} settled={transcript.caughtUp} />}

          {words?.kind === "text" && <Markdown text={words.item.body ?? ""} tight by="agent" />}
          {/* Its summary is all there is of its last words while its transcript holds none: shown, opened or not. */}
          {!replied && ended && !last && run.summary && <Markdown text={run.summary} tight by="agent" />}

          <RunTree run={run} />
          <RunFiles run={run} />
        </div>

        {reply && !replyBelow && (
          <div className="border-t border-line">
            <CommentCard
              on={on}
              readOnly={readOnly}
              comment={reply.comment}
              replies={reply.replies}
              files={files}
              history={history}
              inRun
            />
          </div>
        )}
        {verdict && <ReviewNotes notes={review.notes} />}
      </article>
    </div>
  );
}

/**
 * Retry, or Continue for one that was cut short or stopped as agents went in circles: asks the run again, or to
 * go on (run.retry), once however often it is pressed while that is on its way. A refusal (what it was asked was deleted since,
 * the task closed) is said, and the task is read again: the button goes.
 */
export function RetryButton({ run }: { run: Run }) {
  const [busy, setBusy] = useState(false);
  const goesOn = isInterrupted(run) || isInCircles(run);
  return (
    <span>
      <Button
        size="sm"
        className="mt-1 max-md:h-9"
        disabled={busy}
        onClick={() => {
          setBusy(true);
          mutate({ type: "run.retry", args: { id: run.id } })
            .catch(() => readTaskAgain(getThreadTaskOrChat(run.thread_id)?.row.id ?? ""))
            .finally(() => setBusy(false));
        }}
      >
        {goesOn ? <Play className="size-3" aria-hidden /> : <RotateCcw className="size-3" aria-hidden />}
        {t(goesOn ? "transcript.continue" : "transcript.retry")}
      </Button>
    </span>
  );
}
