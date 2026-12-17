// One run of an agent, as a block in the task's timeline at the place it
// was asked. Its line: the agent, the state in words (the stage while it
// starts), what asked it, the computer, how long, Details, and Stop while it
// can be stopped. Under the line: why a queued run waits, how it starts, why
// one failed or did not start, how one was stopped. Then, live while it
// works, the agent's words and its work folded per stretch
// (detail/transcript/entries.tsx); an ended run is its line and its reply
// until opened, and is read when opened or scrolled to. The reply (the
// agent's comment made from the run's final message) is the block's last
// message, and the transcript's last words are left out only when they are
// the reply's; a run with no reply shows its last words, or its summary
// when its transcript has none. The files it changed close it.

import { useEffect, useMemo, useRef, useState } from "react";
import { ChevronRight, Info } from "lucide-react";
import { retryTranscript, type TranscriptWant, useTranscript } from "@/data/run-items";
import { useMember, useRowEvenIfGone } from "@/data/selectors";
import type { Dict } from "@/data/store";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { ago, exact, lengthOfMs } from "@/lib/time";
import type { Attached, Comment, Decision } from "@/types/core";
import { isOpenRun, type WaitsFor } from "@/types/runs";
import type { RunStage, TranscriptRun } from "@/types/transcript";
import { CommentCard, When } from "@/detail/comment-card";
import type { CommentOn } from "@/detail/comment-actions";
import type { Earlier } from "@/detail/timeline-model";
import { Entries } from "@/detail/transcript/entries";
import { RunFacts, RunFiles } from "@/detail/transcript/run-facts";
import { RunStop, StoppedNote } from "@/detail/transcript/run-stop";
import { useTranscriptShows } from "@/detail/transcript/shows";
import { stageOf } from "@/detail/transcript/stage";
import { type Entry, entriesOf } from "@/detail/transcript/stretches";
import { Asked, StateMark, Waits } from "@/insights/agents/run-row";
import { programName, reasonWords, runTitle, type ShownState } from "@/insights/agents/run-words";
import { Avatar } from "@/ui/avatar";
import { Button, IconButton } from "@/ui/button";
import { Markdown } from "@/ui/markdown";

/** True once the element has been on screen: an ended run's transcript is read when it is scrolled to. */
function useSeen(ref: React.RefObject<HTMLElement | null>, wanted: boolean): boolean {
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

/** The note under a starting run's line, by its stage; none once it works. */
function startingNote(stage: RunStage | undefined) {
  if (stage === "working") return null;
  if (stage === "preparing") return "transcript.preparing" as const;
  if (stage === "resuming") return "transcript.resuming" as const;
  return "agents.run.starting" as const;
}

/** Bytes past which a run's final message was cut for its reply (the server keeps 64 KiB of it). */
const REPLY_MOST = 64 * 1024;

/**
 * Whether the transcript's last words are the reply's: the same once
 * trimmed, or the reply their start because it was cut. Only then are they
 * left out of the block, the reply saying them.
 */
function sameWords(last: string, reply: string): boolean {
  const a = last.trim();
  const b = reply.trim();
  if (a === b) return true;
  return !!b && a.startsWith(b) && new TextEncoder().encode(a).length > REPLY_MOST;
}

/** How long a run has worked or worked: from when its program took the prompt (or it was claimed) to its end or now. */
function worked(run: TranscriptRun, now: number): string | null {
  const since = run.accepted_at ?? run.claimed_at;
  if (!since) return null;
  const until = run.ended_at ?? now;
  if (!run.ended_at && until - since < 60_000) return t("agents.run.workingJustNow");
  // A clock that went back tells no length.
  if (until - since <= 0) return null;
  return t(run.ended_at ? "transcript.took" : "agents.run.working", { duration: lengthOfMs(until - since) });
}

/** The last words of a run, its transcript's last text, for a run that ended with no reply. */
const lastWords = (entries: Entry[]) => entries.findLast((entry) => entry.kind === "text");

interface Props {
  run: TranscriptRun;
  /** The agent's reply, which a done run posts, with the thread under it. */
  reply?: { comment: Comment; replies: Comment[] };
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
}

export function RunBlock({ run, reply, newSession, question, waits, now, on, readOnly, files, history }: Props) {
  const agent = useMember(run.agent_id);
  const askedBy = useMember(run.asked_by);
  const task = useRowEvenIfGone("tasks", run.task_id);
  const shows = useTranscriptShows();
  const block = useRef<HTMLElement>(null);
  const open = isOpenRun(run);
  const live = run.state === "claimed" || run.state === "running";
  const [opened, setOpened] = useState(false);
  const [details, setDetails] = useState(false);
  // A run that ends while it is watched stays open.
  const [wasLive, setWasLive] = useState(live);
  if (wasLive !== live) {
    setWasLive(live);
    if (!live) setOpened(true);
  }
  const seen = useSeen(block, !open);
  // Followed while it works, on screen or not: the pill and the side box hear its rows (data/run-items.ts).
  const want: TranscriptWant = live ? "live" : !open && (opened || seen) ? "once" : "none";
  const transcript = useTranscript(run.id, want);
  const all = useMemo(() => entriesOf(transcript.items, shows, !open), [transcript.items, shows, open]);
  const replied = run.state === "done" && !!reply;
  const replyWords = reply?.comment.body ?? "";
  // The reply says the run's last words: they are not said twice.
  const entries = useMemo(() => {
    const last = replied ? lastWords(all) : undefined;
    return last?.kind === "text" && sameWords(last.item.body ?? "", replyWords)
      ? all.filter((entry) => entry !== last)
      : all;
  }, [all, replied, replyWords]);
  const expanded = live || opened;
  const stage = stageOf(run, transcript);

  const handle = agent ? `@${agent.handle}` : t("common.agent");
  const title = runTitle(run, askedBy);
  const shown: ShownState = run.state === "done" && question ? "awaiting" : run.state;
  const reason = run.state === "failed" || run.state === "not_started" ? reasonWords(run, agent) : null;
  const took = worked(run, now);
  const program = programName(run.program || agent?.program);
  const computer = run.machine_name || t("agents.run.theComputer");
  // Nothing to open: a run that never started, or one whose transcript the server does not keep.
  const hasWork =
    run.state !== "requested" &&
    run.state !== "not_started" &&
    transcript.state !== "none" &&
    !(transcript.state === "ready" && transcript.ended && entries.length === 0);
  const ended = !open;
  const last = lastWords(all);
  const words = !replied && ended && !expanded ? last : undefined;
  const notes = "flex flex-col gap-0.5 text-xs text-ink-2";
  const note = run.state === "claimed" ? startingNote(stage) : null;

  return (
    <div className="flex flex-col gap-2.5">
      {newSession && (
        <p className="flex items-center gap-2 text-xs text-ink-3">
          <span aria-hidden className="h-px flex-1 bg-line" />
          <span className="shrink-0">{t("transcript.newSession", { program })}</span>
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
          <StateMark shown={shown} word={stage ? t(`transcript.stage.${stage}`) : undefined} />
          <span className="min-w-0 flex-1 basis-24 truncate text-xs text-ink-2" title={title}>
            {title}
          </span>
          <span className="flex shrink-0 items-center gap-2 text-xs text-ink-2 tnum">
            {run.machine_name && <span className="max-w-32 truncate max-md:hidden">{run.machine_name}</span>}
            {run.state === "requested" ? (
              <span title={exact(run.requested_at)}>
                {t("agents.run.queuedAgo", { time: ago(run.requested_at, now) })}
              </span>
            ) : (
              took && <span>{took}</span>
            )}
            {!!run.ended_at && <When at={run.ended_at} />}
          </span>
          <IconButton
            label={t(details ? "transcript.detailsHide" : "transcript.details")}
            size="sm"
            aria-expanded={details}
            className="-mr-1 max-md:size-9"
            onClick={() => setDetails(!details)}
          >
            <Info className="size-3.5" />
          </IconButton>
          <RunStop run={run} />
        </div>

        <div className="flex flex-col gap-2.5 pt-1 pr-3 pb-3 pl-10">
          {(waits || note || reason || run.state === "stopped" || (shown === "awaiting" && question)) && (
            <p className={notes}>
              {run.state === "requested" && waits && <Waits run={run} waits={waits} agent={agent} now={now} />}
              {note && t(note, { program, computer })}
              {reason && (
                <>
                  <span className="text-ink-2">{reason.why}</span>
                  {reason.todo && <span>{reason.todo}</span>}
                </>
              )}
              <StoppedNote run={run} />
              {shown === "awaiting" && question && task && (
                <Asked question={question} agent={agent} taskKey={task.key} />
              )}
            </p>
          )}

          {details && (
            <RunFacts
              run={run}
              usage={live ? transcript.usage : undefined}
              className="rounded-md bg-sunken px-2.5 py-2"
            />
          )}

          {ended && hasWork && (
            <button
              type="button"
              aria-expanded={opened}
              onClick={() => setOpened(!opened)}
              className="-ml-1 flex w-fit items-center gap-1 rounded-sm px-1 text-xs text-ink-2 hover:bg-hover hover:text-ink max-md:min-h-9"
            >
              <ChevronRight className={cx("size-3 shrink-0 transition-transform", opened && "rotate-90")} aria-hidden />
              {t(opened ? "transcript.hideWork" : "transcript.showWork")}
            </button>
          )}

          {expanded && transcript.state === "loading" && transcript.items.length === 0 && !live && (
            <p className="text-xs text-ink-2">{t("transcript.reading")}</p>
          )}
          {expanded && transcript.state === "failed" && (
            <p className="flex flex-wrap items-center gap-2 text-xs text-ink-2">
              {t("transcript.readFailed", { why: transcript.error })}
              <Button size="sm" onClick={() => retryTranscript(run.id)}>
                {t("common.tryAgain")}
              </Button>
            </p>
          )}
          {expanded && entries.length > 0 && <Entries entries={entries} settled={transcript.caughtUp} />}

          {words?.kind === "text" && <Markdown text={words.item.body ?? ""} tight imagesAsLinks />}
          {/* Its summary is all there is of its last words while its transcript holds none: shown, opened or not. */}
          {!replied && ended && !last && run.summary && <Markdown text={run.summary} tight />}

          <RunFiles run={run} />
        </div>

        {reply && (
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
      </article>
    </div>
  );
}
