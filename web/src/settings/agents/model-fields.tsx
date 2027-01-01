// An agent's model and reasoning level, chosen from what its program
// offers. A saved model or level that is no longer offered stays chosen and
// says so. A model can always be named by hand, for one the list leaves out.

import { useState } from "react";
import { modelOf, useAgentModels, withoutDefault } from "@/data/agent-models";
import { t } from "@/lib/i18n";
import type { AgentDraft } from "@/settings/agents/agent-form";
import { type FieldErrors, FormField } from "@/ui/form";
import { Input } from "@/ui/input";
import { choiceNote, ModelPicker } from "@/ui/model-picker";

const MODEL_MOST = 100;
const NONE_SET = {};

interface Props {
  draft: AgentDraft;
  set: (patch: Partial<AgentDraft>) => void;
  errors: FieldErrors;
  disabled?: boolean;
}

export function ModelFields({ draft, set, errors, disabled }: Props) {
  const offered = useAgentModels(draft.program);
  const [typing, setTyping] = useState(false);
  const models = draft.accountId ? withoutDefault(offered ?? []) : (offered ?? []);
  const model = draft.model.trim();
  // A model named by hand is passed to the program as it is.
  const known = !model || !!modelOf(models, model);
  const note = known ? choiceNote(models, NONE_SET, { model, effort: draft.effort }, "") : "";
  return (
    <div className="flex min-w-0 flex-col gap-3.5 sm:col-span-2">
      <FormField
        label={t("agent.model")}
        htmlFor="agent-model"
        hint={note || undefined}
        error={errors.fields.model || errors.fields.effort}
      >
        <ModelPicker
          id="agent-model"
          models={models}
          base={NONE_SET}
          own={t("agent.modelDefault")}
          model={model}
          effort={draft.effort}
          look="field"
          disabled={disabled || !draft.program || !offered}
          onPick={(choice) => {
            if (choice.model !== model) setTyping(false);
            set(choice);
          }}
          onOther={() => setTyping(true)}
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
