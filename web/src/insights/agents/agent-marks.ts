// Where each agent stands, for the sidebar's Agents: one mark by a fixed
// priority, from what the copy holds. "needs": questions it asked and tasks
// it handed back wait on the reader, how many (insights/agents/needs.ts,
// which its page shows); "working": runs of it are at work (claimed or
// running), how many; "cannot": it cannot run as it is (it has no program
// chosen); otherwise nothing. Whether its program is found and signed in
// where Quadit runs agents is not in the copy, so that is not said here.

import { useMemo } from "react";
import { useRows } from "@/data/selectors";
import { type Needs, NO_NEEDS, useNeeds } from "@/insights/agents/needs";
import type { Member } from "@/types/core";
import type { Run } from "@/types/runs";

export type AgentMark =
  { kind: "needs"; things: number } | { kind: "working"; runs: number } | { kind: "cannot" } | null;

export interface AgentFacts {
  /** What each agent needs of the reader. */
  needs: ReadonlyMap<string, Needs>;
  /** How many runs of each agent are at work. */
  working: ReadonlyMap<string, number>;
}

export function agentMark(agent: Member, facts: AgentFacts): AgentMark {
  const { questions, reviews } = facts.needs.get(agent.user_id) ?? NO_NEEDS;
  const things = questions.length + reviews.length;
  if (things > 0) return { kind: "needs", things };
  const runs = facts.working.get(agent.user_id) ?? 0;
  if (runs > 0) return { kind: "working", runs };
  if (!agent.program) return { kind: "cannot" };
  return null;
}

/** How many runs of each agent are at work, by its user id. */
export function workingRuns(runs: readonly Run[]): Map<string, number> {
  const working = new Map<string, number>();
  for (const run of runs)
    if (run.state === "claimed" || run.state === "running")
      working.set(run.agent_id, (working.get(run.agent_id) ?? 0) + 1);
  return working;
}

/** Each agent's mark, by user id. */
export function useAgentMarks(agents: readonly Member[]): Map<string, AgentMark> {
  const needs = useNeeds();
  const runs = useRows("runs");
  return useMemo(() => {
    const facts = { needs, working: workingRuns(runs) };
    return new Map(agents.map((agent) => [agent.user_id, agentMark(agent, facts)]));
  }, [agents, needs, runs]);
}

/** Agents shown first: those turned on (not suspended); the others behind "Show all". By name. */
export function splitAgents(members: readonly Member[]): { on: Member[]; off: Member[] } {
  const agents = members
    .filter((m) => m.kind === "agent" && !m.removed_at)
    .sort((a, b) => a.name.localeCompare(b.name));
  return { on: agents.filter((a) => !a.suspended_at), off: agents.filter((a) => !!a.suspended_at) };
}
