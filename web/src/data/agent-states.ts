// What every agent is doing right now, and why each queued run waits (GET
// /agents), read from the server and read again as the feed moves. The
// shell always reads it (shell/desktop-summary.ts), so any place that shows
// a run has its reason at hand (useKnownWaits), opened before or not.

import { useMemo } from "react";
import { useLastRead, useLive } from "@/data/live";
import { useRows } from "@/data/selectors";
import type { AgentState } from "@/types/dashboard";
import type { WaitsFor } from "@/types/runs";

interface AgentStates {
  /** What each is doing, by user id. */
  data: Record<string, AgentState> | undefined;
  /** Why each queued run waits, by run id. */
  waitsFor: Readonly<Record<string, WaitsFor>>;
  error: string;
}

interface AgentsRead {
  agents: AgentState[];
  waits_for?: Record<string, WaitsFor>;
}

const PATH = "/agents";
const NO_WAITS: Readonly<Record<string, WaitsFor>> = {};
/** While a run is queued: what it waits for (a limit, a pause) changes with no event. */
const QUEUED_EVERY_MS = 30_000;

/** What every agent is doing right now: the reading the Agents page and the dashboard show. */
export function useAgentStates(): AgentStates {
  const queued = useRows("runs").some((run) => run.state === "requested");
  const live = useLive<AgentsRead>(PATH, {
    only: ["member", "task", "run", "webhook", "decision"],
    everyMs: queued ? QUEUED_EVERY_MS : undefined,
  });
  const data = useMemo(() => {
    if (!live.data) return undefined;
    const out: Record<string, AgentState> = {};
    for (const row of live.data.agents) out[row.user_id] = row;
    return out;
  }, [live.data]);
  return { data, waitsFor: live.data?.waits_for ?? NO_WAITS, error: live.error };
}

/** Why each queued run waits, by run id, as last read; asks the server nothing, so that many may use it. */
export function useKnownWaits(): Readonly<Record<string, WaitsFor>> {
  return useLastRead<AgentsRead>(PATH)?.waits_for ?? NO_WAITS;
}
