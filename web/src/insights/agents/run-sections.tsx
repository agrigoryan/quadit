// An agent's runs as its page tells them: what it works on now, with what
// it is doing and Stop; what is queued, and why each waits; and what it
// finished last, a line each. A run that waits on the reader's answer is
// not finished: its question is told above (needs-you.tsx).

import { useMemo } from "react";
import { useMember } from "@/data/selectors";
import { useLive } from "@/data/live";
import { useTranscript } from "@/data/run-items";
import { useRetryable, useTaskDetail } from "@/data/task-detail";
import { useThreadTaskOrChat } from "@/data/threads";
import { RetryButton } from "@/detail/transcript/run-block";
import { RunStop, StoppedNote } from "@/detail/transcript/run-stop";
import { activityOf, stageOf, thinkingNow } from "@/detail/transcript/stage";
import { OnLink, PageSection } from "@/insights/agents/page-section";
import { StateMark, Waits } from "@/insights/agents/run-row";
import { reasonWords, runTitle } from "@/insights/agents/run-words";
import { t } from "@/lib/i18n";
import { ago, exact, lengthOfMs } from "@/lib/time";
import type { Member } from "@/types/core";
import { isOpenRun, type Run, type WaitsFor } from "@/types/runs";

const isWorking = (run: Run) => run.state === "claimed" || run.state === "running";

const row = "flex flex-col gap-1 border-b border-line/70 py-2 first:pt-0 last:border-b-0 last:pb-0";
const line = "flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1";
const when = "shrink-0 text-xs text-ink-3 tnum";

/**
 * How many runs are followed as they work. Each is a stream of its own, and
 * a browser opens six connections to a server over HTTP/1.1: the rest are
 * left for the workspace's feed, an open task and what the page sends.
 */
const FOLLOWED = 3;

function WorkingRun({ run, now, follow }: { run: Run; now: number; follow: boolean }) {
  const parent = useThreadTaskOrChat(run.thread_id);
  const askedBy = useMember(run.asked_by);
  const transcript = useTranscript(run.id, follow ? "live" : "none");
  const stage = stageOf(run, transcript);
  const word = thinkingNow(run, transcript) ? t("transcript.stage.thinking") : stage && t(`transcript.stage.${stage}`);
  const doing = activityOf(transcript.items);
  const since = run.accepted_at ?? run.claimed_at;
  return (
    <li className={row}>
      <div className={line}>
        <StateMark shown={run.state} word={word} />
        {parent && <OnLink parent={parent} className="flex-1 basis-40" />}
        {!!since && now - since >= 60_000 && (
          <span className={when} title={exact(since)}>
            {t("agents.run.working", { duration: lengthOfMs(now - since) })}
          </span>
        )}
        <RunStop run={run} />
      </div>
      <p className="truncate text-xs text-ink-2" title={doing || undefined}>
        {doing || runTitle(run, askedBy)}
      </p>
    </li>
  );
}

/** What it is at now; said too when that is nothing, so the page tells an idle agent from a broken one. */
export function WorkingNow({ runs, now }: { runs: readonly Run[]; now: number }) {
  const working = runs.filter(isWorking).sort((a, b) => (a.claimed_at ?? 0) - (b.claimed_at ?? 0));
  return (
    <PageSection title={t("agents.page.working")} count={working.length}>
      {working.length === 0 ? (
        <p className="text-sm text-ink-3">{t("agents.page.notWorking")}</p>
      ) : (
        <ul>
          {working.map((run, i) => (
            <WorkingRun key={run.id} run={run} now={now} follow={i < FOLLOWED} />
          ))}
        </ul>
      )}
    </PageSection>
  );
}

function QueuedRun({ run, waits, agent, now }: { run: Run; waits?: WaitsFor; agent: Member; now: number }) {
  const parent = useThreadTaskOrChat(run.thread_id);
  return (
    <li className={row}>
      <div className={line}>
        {parent && <OnLink parent={parent} className="flex-1 basis-40" />}
        <span className={when} title={exact(run.requested_at)}>
          {t("agents.run.queuedAgo", { time: ago(run.requested_at, now) })}
        </span>
        <RunStop run={run} />
      </div>
      {waits && (
        <div className="text-xs text-ink-2">
          {waits.reason ? <Waits run={run} waits={waits} agent={agent} now={now} /> : t("agents.waits.next")}
        </div>
      )}
    </li>
  );
}

/** What is queued, in the order it was asked for, each with why it waits, which the server works out. */
export function UpNext({ runs, agent, now }: { runs: readonly Run[]; agent: Member; now: number }) {
  const queued = runs.filter((run) => run.state === "requested").sort((a, b) => a.requested_at - b.requested_at);
  const live = useLive<{ waits_for?: Record<string, WaitsFor> }>(queued.length > 0 ? "/agents" : null, {
    everyMs: 30_000,
  });
  if (queued.length === 0) return null;
  return (
    <PageSection title={t("agents.page.next")} count={queued.length}>
      <ul>
        {queued.map((run) => (
          <QueuedRun key={run.id} run={run} waits={live.data?.waits_for?.[run.id]} agent={agent} now={now} />
        ))}
      </ul>
      {live.error && (
        <p role="alert" className="mt-1 text-xs text-danger">
          {t("ins.loadFailed", { why: live.error })}
        </p>
      )}
    </PageSection>
  );
}

/** How many results are told; its tasks have the rest. */
const FINISHED_SHOWN = 5;

/**
 * The last runs that ended, newest first: the last one of each task or
 * chat, none of one with a run at work or queued, and none that ended
 * because nothing asked for it any more. One that went well on a thread
 * whose question waits on the reader (`asking`) has not finished it, and
 * the question is told above; one that went wrong there is told.
 */
export function lastFinished(runs: readonly Run[], asking: ReadonlySet<string>): Run[] {
  const seen = new Set(runs.filter(isOpenRun).map((run) => run.thread_id));
  const out: Run[] = [];
  const ended = runs.filter((run) => !isOpenRun(run) && run.reason !== "no_longer_asked");
  for (const run of ended.sort((a, b) => (b.ended_at ?? b.requested_at) - (a.ended_at ?? a.requested_at))) {
    if (seen.has(run.thread_id)) continue;
    seen.add(run.thread_id);
    if (run.state === "done" && asking.has(run.thread_id)) continue;
    out.push(run);
    if (out.length === FINISHED_SHOWN) break;
  }
  return out;
}

/** The first line of what it said last, without the marks of its Markdown. */
const firstLine = (text: string | undefined) =>
  (text?.split("\n").find((l) => l.trim()) ?? "")
    .replace(/^[\s#>*-]+/, "")
    .replaceAll("**", "")
    .replaceAll("`", "");

/** Asks a run that went wrong again, where the server says the reader may: its task's read tells. */
function Retry({ run, parentId }: { run: Run; parentId: string }) {
  useTaskDetail(parentId);
  return useRetryable(parentId).has(run.id) ? <RetryButton run={run} /> : null;
}

function FinishedRun({ run, agent, now }: { run: Run; agent: Member; now: number }) {
  const parent = useThreadTaskOrChat(run.thread_id);
  const reason = run.state === "failed" || run.state === "not_started" ? reasonWords(run, agent) : null;
  const ended = run.ended_at ?? run.requested_at;
  if (!parent) return null;
  return (
    <li className={row}>
      <div className={line}>
        <StateMark shown={run.state} />
        <OnLink parent={parent} className="max-w-full sm:max-w-1/2" />
        <span className="min-w-0 flex-1 basis-32 truncate text-xs text-ink-2">
          {run.state === "done" && firstLine(run.summary)}
        </span>
        <span className={when} title={exact(ended)}>
          {ago(ended, now)}
        </span>
      </div>
      {run.state !== "done" && (
        <div className="flex flex-col gap-0.5 text-xs text-ink-2">
          {reason && <span>{[reason.why, reason.todo].filter(Boolean).join(" ")}</span>}
          <StoppedNote run={run} />
          <Retry run={run} parentId={parent.row.id} />
        </div>
      )}
    </li>
  );
}

export function RecentlyFinished({
  runs,
  agent,
  asking,
  now,
}: {
  runs: readonly Run[];
  agent: Member;
  asking: ReadonlySet<string>;
  now: number;
}) {
  const finished = useMemo(() => lastFinished(runs, asking), [runs, asking]);
  if (finished.length === 0) return null;
  return (
    <PageSection title={t("agents.page.finished")}>
      <ul>
        {finished.map((run) => (
          <FinishedRun key={run.id} run={run} agent={agent} now={now} />
        ))}
      </ul>
    </PageSection>
  );
}
