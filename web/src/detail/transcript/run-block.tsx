// One run of an agent, as a block in the task's timeline at the place it
// was asked. Its line: the agent, the state in words (the stage while it
// starts), what asked it, the computer, how long, Details, and Stop while it
// can be stopped. Under the line: why a queued run waits, how it starts, why
// one failed or did not start, how one was stopped. Then, live while it
// works, the agent's words and its work folded per stretch
// (detail/transcript/entries.tsx); an ended run is its line and its reply
// until opened, and is read when opened or scrolled to. The reply (the
// agent's comment made from the run's final message) is the block's last
// message; a failed or stopped run shows its last words instead. The files
// it changed close it.

import { useEffect, useMemo, useRef, useState } from "react";
import { ChevronRight, Info } from "lucide-react";
import { type Transcript, retryTranscript, type TranscriptWant, useTranscript } from "@/data/run-items";
import { useMember, useRowEvenIfGone } from "@/data/selectors";
import type { Dict } from "@/data/store";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { ago, exact, lengthOfMs } from "@/lib/time";
import type { Attached, Comment, Decision } from "@/types/core";
import { isOpenRun, type WaitsFor } from "@/types/runs";
import type { TranscriptRun } from "@/types/transcript";
import { CommentCard, When } from "@/detail/comment-card";
import type { CommentOn } from "@/detail/comment-actions";
import type { Earlier } from "@/detail/timeline-model";
import { Entries } from "@/detail/transcript/entries";
import { RunFacts, RunFiles } from "@/detail/transcript/run-facts";
import { RunStop, StoppedNote } from "@/detail/transcript/run-stop";
import { useTranscriptShows } from "@/detail/transcript/shows";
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

/** The state word of a run that is starting or working, by where it is. */
function stageWord(run: TranscriptRun, transcript: Transcript): string | undefined {
  if (run.state !== "claimed" && run.state !== "running") return undefined;
  return transcript.stage ? t(`transcript.stage.${transcript.stage}`) : undefined;
}

/** How long a run has worked or worked: from when its program took the prompt (or it was claimed) to its end or now. */
function worked(run: TranscriptRun, now: number): string | null {
  const since = run.accepted_at ?? run.claimed_at;
  if (!since) return null;
  const until = run.ended_at ?? now;
  if (!run.ended_at && until - since < 60_000) return t("agents.run.workingJustNow");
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
  const want: TranscriptWant = live ? "live" : !open && (opened || seen) ? "once" : "none";
  const transcript = useTranscript(run.id, want);
  const all = useMemo(() => entriesOf(transcript.items, shows), [transcript.items, shows]);
  // A done run's last words are its reply: shown once, as the reply.
  const replied = run.state === "done" && !!reply;
  const entries = useMemo(() => {
    const last = replied ? lastWords(all) : undefined;
    return last ? all.filter((entry) => entry !== last) : all;
  }, [all, replied]);
  const expanded = live || opened;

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
  const words = !replied && ended && !expanded ? lastWords(all) : undefined;
  const notes = "flex flex-col gap-0.5 text-xs text-ink-3";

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
          <StateMark shown={shown} word={stageWord(run, transcript)} />
          <span className="min-w-0 flex-1 basis-24 truncate text-xs text-ink-3" title={title}>
            {title}
          </span>
          <span className="flex shrink-0 items-center gap-2 text-xs text-ink-3 tnum">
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
          {(waits ||
            run.state === "claimed" ||
            reason ||
            run.state === "stopped" ||
            (shown === "awaiting" && question)) && (
            <p className={notes}>
              {run.state === "requested" && waits && <Waits run={run} waits={waits} agent={agent} now={now} />}
              {run.state === "claimed" &&
                t(
                  transcript.stage === "preparing"
                    ? "transcript.preparing"
                    : transcript.stage === "resuming"
                      ? "transcript.resuming"
                      : "agents.run.starting",
                  { program, computer },
                )}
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
              className="-ml-1 flex w-fit items-center gap-1 rounded-sm px-1 text-xs text-ink-3 hover:bg-hover hover:text-ink max-md:min-h-9"
            >
              <ChevronRight className={cx("size-3 shrink-0 transition-transform", opened && "rotate-90")} aria-hidden />
              {t(opened ? "transcript.hideWork" : "transcript.showWork")}
            </button>
          )}

          {expanded && transcript.state === "loading" && transcript.items.length === 0 && !live && (
            <p className="text-xs text-ink-3">{t("transcript.reading")}</p>
          )}
          {expanded && transcript.state === "failed" && (
            <p className="flex flex-wrap items-center gap-2 text-xs text-ink-3">
              {t("transcript.readFailed", { why: transcript.error })}
              <Button size="sm" onClick={() => retryTranscript(run.id)}>
                {t("common.tryAgain")}
              </Button>
            </p>
          )}
          {expanded && entries.length > 0 && <Entries entries={entries} />}

          {words?.kind === "text" && <Markdown text={words.item.body ?? ""} tight />}
          {!replied && ended && !expanded && !words && run.summary && <Markdown text={run.summary} tight />}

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
