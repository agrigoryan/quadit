// Which agent does a piece of work or answers, and with what model and
// reasoning level: two small buttons side by side, in the box the work is
// asked in, in a chat's message box and wherever else the two are chosen
// together.

import { ChevronDown } from "lucide-react";
import { type ModelChoice, useModelsFor } from "@/data/agent-models";
import { programName } from "@/insights/agents/run-words";
import { t } from "@/lib/i18n";
import type { Member } from "@/types/core";
import { Avatar } from "@/ui/avatar";
import { Button } from "@/ui/button";
import { ModelPicker } from "@/ui/model-picker";
import { Picker } from "@/ui/picker";

interface AgentProps {
  /** Those there are to choose from. */
  agents: Member[];
  /** None while one is still to be picked. */
  agent: Member | undefined;
  /** What the agent is chosen for, where "Agent" does not say it. */
  label?: string;
  /** Held open or shut by whoever shows it; it opens by itself otherwise. */
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
}

/** The agent, by name, to pick another. Two that share a name are told apart by the program each runs. */
export function AgentPicker({
  agents,
  agent,
  label = t("prompt.agent"),
  readOnly,
  open,
  onOpenChange,
  onPick,
}: AgentProps & {
  /** For one who may not choose: the agent is only named. */
  readOnly?: boolean;
  onPick: (agentId: string) => void;
}) {
  const sameName = agents.filter((a) => a.name === agent?.name).length > 1;
  const shown = (
    <>
      {agent && <Avatar member={agent} size="xs" />}
      <span className="truncate text-ink">{agent?.name ?? t("prompt.pickAgent")}</span>
      {agent && sameName && <span className="shrink-0 font-normal text-ink-3">{programName(agent.program)}</span>}
    </>
  );
  if (readOnly) return <span className="flex h-7 min-w-0 items-center gap-1.5 text-xs font-medium">{shown}</span>;
  return (
    <Picker
      label={label}
      value={agent?.user_id ?? ""}
      empty={t("prompt.noneHere")}
      items={agents.map((a) => ({
        id: a.user_id,
        label: a.name,
        icon: <Avatar member={a} size="xs" />,
        hint: programName(a.program),
        keywords: `@${a.handle}`,
      }))}
      open={open}
      onOpenChange={onOpenChange}
      onPick={onPick}
    >
      <Button
        variant="ghost"
        size="sm"
        aria-label={agent ? `${label}: @${agent.handle}` : t("prompt.pickAgent")}
        className="h-7 min-w-0 shrink! max-md:h-9"
      >
        {shown}
        <ChevronDown className="size-3 shrink-0 text-ink-3" aria-hidden />
      </Button>
    </Picker>
  );
}

export interface AgentChosen extends ModelChoice {
  agentId: string;
}

interface Props extends AgentProps, ModelChoice {
  /** Another agent comes with no model chosen: one is chosen for an agent. */
  onPick: (choice: AgentChosen) => void;
}

const NONE: ModelChoice = { model: "", effort: "" };

export function AgentChoice({ model, effort, onPick, ...who }: Props) {
  const { agent } = who;
  const models = useModelsFor(agent);
  return (
    <div className="flex min-w-0 items-center gap-1 max-md:flex-wrap">
      <AgentPicker
        {...who}
        // The same one again keeps the model chosen for it.
        onPick={(agentId) => onPick({ agentId, ...(agentId === agent?.user_id ? { model, effort } : NONE) })}
      />
      {agent && (
        <ModelPicker
          models={models}
          base={agent}
          own={t("works.own")}
          model={model}
          effort={effort}
          look="bare"
          onPick={(choice) => onPick({ ...choice, agentId: agent.user_id })}
        />
      )}
    </div>
  );
}
