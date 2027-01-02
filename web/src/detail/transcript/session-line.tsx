// The line above a run whose agent does not simply go on from the one
// before: it started afresh, or works with another provider from here. Above
// a run's block on a task and a turn in a chat alike.

import { programName } from "@/insights/agents/run-words";
import { t } from "@/lib/i18n";

interface Props {
  /** The agent, as "@handle". */
  agent: string;
  newSession: boolean;
  turnedTo?: string;
}

export function SessionLine({ agent, newSession, turnedTo }: Props) {
  if (!newSession && !turnedTo) return null;
  return (
    <p className="flex items-center gap-2 text-xs text-ink-3">
      <span aria-hidden className="h-px flex-1 bg-line" />
      <span className="shrink-0">
        {turnedTo
          ? t("transcript.turnedTo", { agent, provider: programName(turnedTo) })
          : t("transcript.newSession", { agent })}
      </span>
      <span aria-hidden className="h-px flex-1 bg-line" />
    </p>
  );
}
