// At the side of a task's own page, the facts of each run of it at work:
// its agent and state, model, context meter, tokens and cost as its
// program tells them while it works. Its block in the timeline has the same
// facts behind Details; here they stay in view.

import { useMemo } from "react";
import { useTranscript } from "@/data/run-items";
import { useMember, useRows } from "@/data/selectors";
import { isChat, useThreadTaskOrChat } from "@/data/threads";
import { t } from "@/lib/i18n";
import type { Run } from "@/types/runs";
import { RunFacts } from "@/detail/transcript/run-facts";
import { RunPlace } from "@/detail/transcript/run-place";
import { plainStage, stageOf, thinkingNow } from "@/detail/transcript/stage";
import { StateMark } from "@/insights/agents/run-row";
import { Avatar } from "@/ui/avatar";

function RunAtWork({ run }: { run: Run }) {
  const agent = useMember(run.agent_id);
  const transcript = useTranscript(run.id, "live");
  const on = useThreadTaskOrChat(run.thread_id);
  const told = stageOf(run, transcript);
  const stage = on && isChat(on) ? plainStage(told) : told;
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

/** Each of the task's (or the chat's) runs that is starting or working, by its thread; nothing when none is. */
export function RunsAside({ threadId }: { threadId: string }) {
  const runs = useRows("runs");
  const working = useMemo(
    () => runs.filter((run) => run.thread_id === threadId && (run.state === "claimed" || run.state === "running")),
    [runs, threadId],
  );
  if (working.length === 0) return null;
  return (
    <div className="flex flex-col gap-3 border-t border-line px-4 py-3 md:px-6 lg:px-5">
      {working.map((run) => (
        <RunAtWork key={run.id} run={run} />
      ))}
    </div>
  );
}
