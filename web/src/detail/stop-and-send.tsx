// "Stop and send", beside Send while an agent the message is for works
// here: Send reaches the agent as it works, at its next step; this stops
// its run and starts the next with the message, in the same session.

import { useRows } from "@/data/selectors";
import { t } from "@/lib/i18n";
import type { Run } from "@/types/runs";
import { Button } from "@/ui/button";
import { Tooltip } from "@/ui/tooltip";

/** The runs of the thread in which one of these agents works, and that no one asked to stop. */
export function useWorking(threadId: string, agentIds: readonly string[]): Run[] {
  return useRows("runs").filter(
    (r) =>
      r.thread_id === threadId &&
      (r.state === "claimed" || r.state === "running") &&
      !r.stop_requested_at &&
      agentIds.includes(r.agent_id),
  );
}

export function StopAndSend({ onClick }: { onClick: () => void }) {
  return (
    <Tooltip label={t("comment.stopAndSendHint")}>
      <Button size="sm" variant="ghost" className="shrink-0 max-md:h-9" onClick={onClick}>
        {t("comment.stopAndSend")}
      </Button>
    </Tooltip>
  );
}
