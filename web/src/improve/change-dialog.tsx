// Changes an improvement that runs: when it stops, and which agent works on
// it with what model.

import { useState } from "react";
import { changeImproving, type Improving } from "@/improve/data";
import { LIMIT_FIELDS, LimitFields, useLimits } from "@/improve/limit-fields";
import { t } from "@/lib/i18n";
import { AgentChoice, type AgentChosen } from "@/tasks/agent-choice";
import { useAgentsFor } from "@/tasks/prompt-task";
import { useFieldErrors } from "@/ui/form";
import { FormDialog } from "@/ui/form-dialog";

export function ChangeDialog({ of, onClose }: { of: Improving; onClose: () => void }) {
  const { imp, task } = of;
  const agents = useAgentsFor(task.project_id);
  const limits = useLimits(imp.limits);
  const [chosen, setChosen] = useState<AgentChosen>({
    agentId: task.assignee_id ?? "",
    model: task.model ?? "",
    effort: task.effort ?? "",
  });
  const agent = agents.find((a) => a.user_id === chosen.agentId);
  const errors = useFieldErrors(LIMIT_FIELDS);
  const { args } = limits;
  return (
    <FormDialog
      title={t("improve.change.title")}
      description={t("improve.change.lead")}
      submit={t("common.save")}
      ready={!!args && !!agent}
      errors={errors}
      onSubmit={async () => {
        if (args) await changeImproving(of, args, chosen);
      }}
      onClose={onClose}
    >
      <LimitFields limits={limits} unit={imp.measure?.unit} refused={errors.fields} />
      <div className="-ml-2">
        <AgentChoice agents={agents} agent={agent} model={chosen.model} effort={chosen.effort} onPick={setChosen} />
      </div>
    </FormDialog>
  );
}
