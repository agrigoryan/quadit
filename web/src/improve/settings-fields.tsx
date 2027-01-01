// What a person sets of an improvement: when it stops, and which agent with
// what model works on it. Asked as one is approved, and changed while it runs.

import { useState } from "react";
import type { Improving, ImproveSettings } from "@/improve/data";
import { LimitFields, type LimitsTyped, useLimits } from "@/improve/limit-fields";
import { AgentChoice, type AgentChosen } from "@/tasks/agent-choice";
import { useAgentsFor } from "@/tasks/prompt-task";
import type { ImproveLimits } from "@/types/improve";

interface SettingsTyped {
  projectId: string;
  limits: LimitsTyped;
  chosen: AgentChosen;
  setChosen: (chosen: AgentChosen) => void;
  /** What to send; undefined while something typed is no limit, or no agent is chosen. */
  settings: ImproveSettings | undefined;
}

/** The settings of an improvement being edited, its limits from those given. */
export function useSettings({ task }: Improving, from: ImproveLimits): SettingsTyped {
  const limits = useLimits(from);
  const [chosen, setChosen] = useState<AgentChosen>({
    agentId: task.assignee_id ?? "",
    model: task.model ?? "",
    effort: task.effort ?? "",
  });
  const there = useAgentsFor(task.project_id).some((a) => a.user_id === chosen.agentId);
  const settings = limits.args && there ? { limits: limits.args, agent: chosen } : undefined;
  return { projectId: task.project_id, limits, chosen, setChosen, settings };
}

interface Props {
  of: SettingsTyped;
  unit: string | undefined;
  /** Why these limits are suggested, in the agent's words. */
  why?: string;
  /** What the server said of them, by field. */
  refused?: Record<string, string>;
}

export function SettingsFields({ of: { projectId, limits, chosen, setChosen }, unit, why, refused }: Props) {
  const agents = useAgentsFor(projectId);
  const agent = agents.find((a) => a.user_id === chosen.agentId);
  return (
    <>
      <LimitFields limits={limits} unit={unit} why={why} refused={refused} />
      <div className="-ml-2">
        <AgentChoice agents={agents} agent={agent} model={chosen.model} effort={chosen.effort} onPick={setChosen} />
      </div>
    </>
  );
}
