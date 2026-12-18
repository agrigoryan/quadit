// Where each agent stands, for the sidebar's Agents: one mark by a fixed
// priority, from what the copy holds. "needs": a question this agent asked
// waits open on the reader; "working": runs of it are at work (claimed or
// running), how many; "cannot": it cannot run as it is (it has no program
// chosen); otherwise nothing. Whether a computer serves its program is not
// in the copy (computers are read from the server, and only their owners'
// and an admin's), so that is not said here.

import { useMemo } from "react";
import { useMe, useRows } from "@/data/selectors";
import type { Decision, Member } from "@/types/core";
import type { Run } from "@/types/runs";

export type AgentMark = { kind: "needs" } | { kind: "working"; runs: number } | { kind: "cannot" } | null;

export interface AgentFacts {
  /** Agents with an open question asked of the reader. */
  asking: ReadonlySet<string>;
  /** How many runs of each agent are at work. */
  working: ReadonlyMap<string, number>;
}

export function agentMark(agent: Member, facts: AgentFacts): AgentMark {
  if (facts.asking.has(agent.user_id)) return { kind: "needs" };
  const runs = facts.working.get(agent.user_id) ?? 0;
  if (runs > 0) return { kind: "working", runs };
  if (!agent.program) return { kind: "cannot" };
  return null;
}

export function agentFacts(decisions: readonly Decision[], runs: readonly Run[], me: string): AgentFacts {
  const asking = new Set<string>();
  for (const d of decisions) if (d.state === "open" && d.asked_id === me) asking.add(d.created_by);
  const working = new Map<string, number>();
  for (const run of runs)
    if (run.state === "claimed" || run.state === "running")
      working.set(run.agent_id, (working.get(run.agent_id) ?? 0) + 1);
  return { asking, working };
}

/** Each agent's mark, by user id. */
export function useAgentMarks(agents: readonly Member[], enabled = true): Map<string, AgentMark> {
  const me = useMe().user_id;
  const decisions = useRows("decisions");
  const runs = useRows("runs");
  return useMemo(() => {
    const out = new Map<string, AgentMark>();
    if (!enabled) return out;
    const facts = agentFacts(decisions, runs, me);
    for (const agent of agents) out.set(agent.user_id, agentMark(agent, facts));
    return out;
  }, [agents, decisions, runs, me, enabled]);
}

/** Agents shown first: those turned on (not suspended); the others behind "Show all". By name. */
export function splitAgents(members: readonly Member[]): { on: Member[]; off: Member[] } {
  const agents = members
    .filter((m) => m.kind === "agent" && !m.removed_at)
    .sort((a, b) => a.name.localeCompare(b.name));
  return { on: agents.filter((a) => !a.suspended_at), off: agents.filter((a) => !!a.suspended_at) };
}
