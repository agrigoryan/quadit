// Which agent does a piece of work and with what model and reasoning level:
// two small buttons side by side, in the box the work is asked in and
// wherever else the two are chosen together.

import { ChevronDown } from "lucide-react";
import { type ModelChoice, useModelsFor } from "@/data/agent-models";
import { t } from "@/lib/i18n";
import { memberItems } from "@/tasks/property-picker";
import type { Member } from "@/types/core";
import { Avatar } from "@/ui/avatar";
import { Button } from "@/ui/button";
import { ModelPicker } from "@/ui/model-picker";
import { Picker } from "@/ui/picker";

export interface AgentChosen extends ModelChoice {
  agentId: string;
}

interface Props extends ModelChoice {
  agents: Member[];
  /** None while one is still to be picked. */
  agent: Member | undefined;
  /** Another agent comes with no model chosen: one is chosen for an agent. */
  onPick: (choice: AgentChosen) => void;
}

export function AgentChoice({ agents, agent, model, effort, onPick }: Props) {
  const models = useModelsFor(agent);
  return (
    <div className="flex min-w-0 items-center gap-1">
      <Picker
        label={t("prompt.agent")}
        placeholder={t("prompt.agent")}
        value={agent?.user_id ?? ""}
        items={memberItems(agents, undefined)}
        onPick={(agentId) => onPick({ agentId, model: "", effort: "" })}
      >
        <Button variant="ghost" size="sm" className="min-w-0 max-md:h-9">
          {agent && <Avatar member={agent} size="xs" />}
          <span className="truncate">
            {agent ? t("prompt.for", { agent: `@${agent.handle}` }) : t("prompt.pickAgent")}
          </span>
          <ChevronDown className="size-3 shrink-0 text-ink-3" aria-hidden />
        </Button>
      </Picker>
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
