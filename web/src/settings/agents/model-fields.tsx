// An agent's model and reasoning level, chosen from what its program
// offers. A saved model or level that is no longer offered stays chosen and
// says so. A model can always be typed: when no list is known, and for one
// the list leaves out.

import { useState } from "react";
import { type AgentModel, levelKept, levelsOf, modelOf, useAgentModels, withoutDefault } from "@/data/agent-models";
import { t, tMaybe } from "@/lib/i18n";
import type { AgentDraft } from "@/settings/agents/agent-form";
import { Button } from "@/ui/button";
import { type FieldErrors, FormField, NativeSelect } from "@/ui/form";
import { Input } from "@/ui/input";

const MODEL_MOST = 100;
/** The choice that asks for a name; no model's id has a space in it. */
const OTHER = "another model";

const levelName = (level: string) => tMaybe(`agent.effort.${level}`, level);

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
  const typed = !!draft.program && !!offered && (offered.length === 0 || typing);
  const id = draft.model.trim();
  const levels = levelsOf(models, id);
  const setModel = (model: string) => set({ model, effort: levelKept(models, model, draft.effort) });

  return (
    <>
      <FormField label={t("agent.model")} htmlFor="agent-model" error={errors.fields.model}>
        {typed ? (
          <>
            <Input
              id="agent-model"
              value={draft.model}
              onChange={(e) => set({ model: e.target.value })}
              disabled={disabled}
              maxLength={MODEL_MOST}
              placeholder={typing ? t("agent.modelName") : t("agent.modelDefault")}
              autoCapitalize="none"
              spellCheck={false}
            />
            {typing && models.length > 0 && (
              <Button
                variant="ghost"
                size="sm"
                className="self-start"
                disabled={disabled}
                onClick={() => {
                  setTyping(false);
                  if (!modelOf(models, id)) setModel("");
                }}
              >
                {t("agent.modelPick")}
              </Button>
            )}
          </>
        ) : (
          <NativeSelect
            id="agent-model"
            value={id && (modelOf(models, id)?.id ?? id)}
            onChange={(v) => (v === OTHER ? setTyping(true) : setModel(v))}
            disabled={disabled || !draft.program || !offered}
            options={modelChoices(models, id)}
          />
        )}
      </FormField>
      <FormField label={t("agent.effort")} htmlFor="agent-effort" error={errors.fields.effort}>
        <NativeSelect
          id="agent-effort"
          value={draft.effort}
          onChange={(v) => set({ effort: v })}
          disabled={disabled || !draft.program || (levels.length === 0 && !draft.effort)}
          options={[
            { value: "", label: t(levels.length > 0 ? "agent.effortDefault" : "agent.effortNone") },
            ...levels.map((level) => ({ value: level, label: levelName(level) })),
            ...(draft.effort && !levels.includes(draft.effort)
              ? [{ value: draft.effort, label: t("agent.effortUnlisted", { level: levelName(draft.effort) }) }]
              : []),
          ]}
        />
      </FormField>
    </>
  );
}

/** The model choices: the program's default, those it suggests, the older ones, and one to type. */
function modelChoices(models: AgentModel[], id: string) {
  const usual = modelOf(models, "");
  const choice = (m: { id: string; name: string }) => ({ value: m.id, label: m.name });
  const older = models.filter((m) => m.older);
  return [
    { value: "", label: usual ? t("agent.modelDefaultIs", { model: usual.name }) : t("agent.modelDefault") },
    ...(id && !modelOf(models, id)
      ? [{ value: id, label: models.length > 0 ? t("agent.modelUnlisted", { model: id }) : id }]
      : []),
    ...models.filter((m) => !m.older).map(choice),
    ...(older.length > 0 ? [{ label: t("agent.modelOlder"), options: older.map(choice) }] : []),
    ...(models.length > 0 ? [{ value: OTHER, label: t("agent.modelOther") }] : []),
  ];
}
