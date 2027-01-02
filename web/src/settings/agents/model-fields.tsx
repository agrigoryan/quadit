// What an agent works on: a provider, a model of it and a reasoning level.
// A saved model or level that is no longer offered stays chosen and says
// so. A model can always be named by hand, for one the list leaves out.

import { useState } from "react";
import { type AgentRuns, type ModelChoice, modelOf, modelsOn, useProviders, worksWith } from "@/data/agent-models";
import { choiceNote, ModelPicker } from "@/insights/agents/model-picker";
import { t } from "@/lib/i18n";
import type { AgentDraft } from "@/settings/agents/agent-form";
import { type FieldErrors, FormField } from "@/ui/form";
import { Input } from "@/ui/input";

const MODEL_MOST = 100;

interface Props {
  draft: AgentDraft;
  set: (patch: Partial<AgentDraft>) => void;
  errors: FieldErrors;
  disabled?: boolean;
}

export function ModelFields({ draft, set, errors, disabled }: Props) {
  const [typing, setTyping] = useState(false);
  const choice: ModelChoice = { program: draft.program, model: draft.model.trim(), effort: draft.effort };
  // What is chosen here is the agent's own setting, a model its provider does not list as well.
  const agent: AgentRuns = { ...choice, program: draft.program || undefined, account_id: draft.accountId || undefined };
  const providers = useProviders(agent);
  const models = modelsOn(providers, choice.program);
  // A model named by hand is passed to the provider as it is.
  const known = !choice.model || !!modelOf(models, choice.model);
  const note = known ? choiceNote(providers, worksWith(providers, agent, choice), choice) : "";

  // An account is one provider's: another starts with the machine's sign-in.
  const pick = (picked: ModelChoice) => set({ ...picked, ...(picked.program !== draft.program && { accountId: "" }) });

  return (
    <div className="flex min-w-0 flex-col gap-3.5">
      <FormField
        label={t("agent.model")}
        htmlFor="agent-model"
        hint={note || undefined}
        error={errors.fields.program || errors.fields.model || errors.fields.effort}
      >
        <ModelPicker
          id="agent-model"
          providers={providers}
          agent={agent}
          choice={choice}
          look="field"
          disabled={disabled}
          onPick={(picked) => {
            if (picked.model !== choice.model) setTyping(false);
            pick(picked);
          }}
          onOther={(program) => {
            if (program !== draft.program) pick({ program, model: "", effort: "" });
            setTyping(true);
          }}
        />
      </FormField>
      {typing && (
        <FormField label={t("agent.modelName")} htmlFor="agent-model-name">
          <Input
            id="agent-model-name"
            autoFocus
            value={draft.model}
            onChange={(e) => set({ model: e.target.value })}
            disabled={disabled}
            maxLength={MODEL_MOST}
            autoCapitalize="none"
            spellCheck={false}
          />
        </FormField>
      )}
    </div>
  );
}
