// At the side of a task's own page, the facts of each run of it at work:
// its agent and state, model, context meter, tokens and cost as its
// program tells them while it works. Its block in the timeline has the same
// facts behind Details; here they stay in view. And, to the owner of its
// computer, the task's last run in a worktree once it ended, with the line
// that goes on with its own session there in a terminal.

import { useMemo } from "react";
import { useTranscript } from "@/data/run-items";
import { useMember, useRows } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { isOpenRun, type Run } from "@/types/runs";
import { RunFacts } from "@/detail/transcript/run-facts";
import { RunPlace, useRunResume } from "@/detail/transcript/run-place";
import { stageOf, thinkingNow } from "@/detail/transcript/stage";
import { StateMark } from "@/insights/agents/run-row";
import { Avatar } from "@/ui/avatar";

function RunAtWork({ run }: { run: Run }) {
  const agent = useMember(run.agent_id);
  const transcript = useTranscript(run.id, "live");
  const stage = stageOf(run, transcript);
  const thinking = thinkingNow(run, transcript);
  return (
    <section aria-label={t("transcript.atWork", { agent: agent ? `@${agent.handle}` : t("common.agent") })}>
      <div className="flex h-7 items-center gap-2">
        <Avatar member={agent} size="xs" />
        <span className="min-w-0 truncate text-sm font-medium">{agent?.name ?? t("common.agent")}</span>
        <StateMark
          shown={run.state}
          word={thinking ? t("transcript.stage.thinking") : stage ? t(`transcript.stage.${stage}`) : undefined}
        />
      </div>
      <RunFacts run={run} usage={transcript.usage} className="mt-1" />
      <RunPlace run={run} className="mt-1.5" />
    </section>
  );
}

/** The task's last run in a worktree that ended, whose session its computer's owner may go on with. */
function RunEnded({ run }: { run: Run }) {
  const agent = useMember(run.agent_id);
  return (
    <section aria-label={t("transcript.ended", { agent: agent ? `@${agent.handle}` : t("common.agent") })}>
      <div className="flex h-7 items-center gap-2">
        <Avatar member={agent} size="xs" />
        <span className="min-w-0 truncate text-sm font-medium">{agent?.name ?? t("common.agent")}</span>
        <StateMark shown={run.state} />
      </div>
      <RunPlace run={run} className="mt-1.5" resume />
    </section>
  );
}

/** Each of the task's (or the chat's) runs that is starting or working, by its thread; nothing when none is. */
export function RunsAside({ threadId }: { threadId: string }) {
  const runs = useRows("runs");
  const working = useMemo(
    () => runs.filter((run) => run.thread_id === threadId && (run.state === "claimed" || run.state === "running")),
    [runs, threadId],
  );
  const last = useMemo(
    () =>
      runs
        .filter((run) => run.thread_id === threadId && !isOpenRun(run) && run.place?.mode === "worktree")
        .reduce<Run | undefined>((a, b) => (!a || (b.ended_at ?? 0) > (a.ended_at ?? 0) ? b : a), undefined),
    [runs, threadId],
  );
  const resumable = useRunResume(last);
  if (working.length === 0 && !resumable) return null;
  return (
    <div className="flex flex-col gap-3 border-t border-line px-4 py-3 md:px-6 lg:px-5">
      {working.map((run) => (
        <RunAtWork key={run.id} run={run} />
      ))}
      {last && resumable && <RunEnded run={last} />}
    </div>
  );
}
