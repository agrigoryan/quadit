// What every agent is doing right now (GET /agents), read from the server
// and read again as the feed moves.

import { useMemo } from "react";
import { useLive } from "@/data/live";
import type { AgentState } from "@/types/dashboard";

/** What every agent is doing right now, by user id: the reading the Agents page and the dashboard show. */
export function useAgentStates(): { data: Record<string, AgentState> | undefined; error: string } {
  const live = useLive<{ agents: AgentState[] }>("/agents", {
    only: ["member", "task", "session", "webhook", "decision"],
  });
  const data = useMemo(() => {
    if (!live.data) return undefined;
    const out: Record<string, AgentState> = {};
    for (const row of live.data.agents) out[row.user_id] = row;
    return out;
  }, [live.data]);
  return { data, error: live.error };
}
