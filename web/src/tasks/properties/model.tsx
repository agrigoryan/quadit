// The model and the reasoning level a task's agent works on it with, chosen
// for this task alone; nothing chosen, the agent's own. Whoever chose them
// (a person, or the agent that made the task) is named, and so is what comes
// of a choice the agent's program does not take as it is.

import { lastKnownName, levelName, useModelsFor } from "@/data/agent-models";
import { useMember } from "@/data/selectors";
import { who } from "@/detail/data";
import { t } from "@/lib/i18n";
import { setModel } from "@/tasks/actions";
import { PropRow } from "@/tasks/properties/panel-row";
import { asText, type CreateProps, type PanelProps, type TaskProperty } from "@/tasks/properties/property";
import { choiceNote, ModelPicker } from "@/ui/model-picker";

/** The task's assignee, when that is an agent with a program. */
function useTaskAgent(assigneeId: string | undefined) {
  const member = useMember(assigneeId);
  return member?.kind === "agent" && member.program ? member : undefined;
}

function Row({ task, readOnly, takeControl }: PanelProps) {
  const agent = useTaskAgent(task.assignee_id);
  const models = useModelsFor(agent);
  if (!agent) return null;
  const choice = { model: task.model ?? "", effort: task.effort ?? "" };
  const after = [
    choiceNote(models, agent, choice, agent.name),
    task.model_by && t("works.chosenBy", { who: who(task.model_by) }),
  ]
    .filter(Boolean)
    .join(". ");
  return (
    <PropRow label={t("prop.model")}>
      <ModelPicker
        ref={takeControl}
        models={models}
        base={agent}
        own={t("works.own")}
        {...choice}
        look="row"
        disabled={readOnly}
        onPick={(picked) => setModel(task, picked)}
      />
      {after && <p className="basis-full pb-1 text-xs text-ink-3">{after}</p>}
    </PropRow>
  );
}

function Create({ value, onChange }: CreateProps) {
  const agent = useTaskAgent(value.assigneeId);
  const models = useModelsFor(agent);
  if (!agent) return null;
  return (
    <ModelPicker
      models={models}
      base={agent}
      own={t("works.own")}
      model={value.model}
      effort={value.effort}
      look="pill"
      onPick={onChange}
    />
  );
}

export const model = {
  name: "model",
  title: () => t("prop.model"),
  Panel: Row,
  Create,
  timeline: [
    {
      field: "model",
      say: (c) => (c.to ? t("timeline.model", { model: lastKnownName(asText(c.to)) }) : t("timeline.modelCleared")),
    },
    {
      field: "effort",
      say: (c) => (c.to ? t("timeline.effort", { level: levelName(asText(c.to)) }) : t("timeline.effortCleared")),
    },
  ],
} satisfies TaskProperty<"model">;
