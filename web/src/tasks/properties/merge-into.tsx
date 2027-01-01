// The branch a task's work is merged into: its project's, or another, for
// this task alone. It is chosen before the work starts, which begins from
// that branch; once it has, the row says where it goes and cannot be
// changed. Only where agents work on branches.

import { GitMerge } from "lucide-react";
import { useMember, useRows } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { useProjectSource } from "@/settings/projects/source-data";
import { setMergeInto } from "@/tasks/actions";
import { orNone, Pill, pill } from "@/tasks/properties/create-pill";
import { PickerRow } from "@/tasks/properties/panel-row";
import {
  asText,
  type CreateProps,
  NONE,
  type PanelProps,
  shared,
  type TaskProperty,
} from "@/tasks/properties/property";
import { isLive } from "@/types/worktrees";
import { Picker, type PickerItem } from "@/ui/picker";

const icon = <GitMerge className="size-3.5 shrink-0 text-ink-3" aria-hidden />;

/** The project's branch, then those other tasks of the project go into, and `chosen`. */
function useBranches(projectId: string | undefined, chosen?: string): PickerItem[] {
  const own = useProjectSource(projectId)?.base;
  const others = useRows("tasks").flatMap((task) =>
    task.project_id === projectId && task.merge_into ? [task.merge_into] : [],
  );
  const named = [...new Set(chosen ? [...others, chosen] : others)].sort();
  return [
    { id: NONE, label: own || t("mergeInto.project"), icon, hint: own ? t("mergeInto.project") : undefined },
    ...named.map((name) => ({ id: name, label: name, icon })),
  ];
}

function MergeIntoRow(panel: PanelProps) {
  const { task, readOnly } = panel;
  const source = useProjectSource(task.project_id);
  const agent = useMember(task.assignee_id)?.kind === "agent";
  const started = useRows("worktrees").find((w) => w.task_id === task.id && isLive(w) && w.disk !== "none");
  if (!task.merge_into && !started && !(agent && source?.mode === "worktree")) return null;
  const branch = started?.base || task.merge_into || source?.base;
  const words = branch || t("mergeInto.project");
  return (
    <PickerRow
      property={mergeInto}
      panel={{ ...panel, readOnly: readOnly || !!started }}
      value={words}
      empty={!task.merge_into}
    >
      <span className="truncate">{words}</span>
    </PickerRow>
  );
}

/** Offered where the agent it is assigned to works on a branch. */
function MergeIntoPill({ project, value, onChange }: CreateProps) {
  const source = useProjectSource(project.id);
  const agent = useMember(value.assigneeId)?.kind === "agent";
  const items = useBranches(project.id, value.mergeInto);
  if (!agent || source?.mode !== "worktree") return null;
  return (
    <Picker
      label={t("prop.mergeInto")}
      placeholder={t("prop.set.mergeInto")}
      value={value.mergeInto || NONE}
      items={items}
      onPick={(id) => onChange({ mergeInto: orNone(id) })}
      onCreate={(name) => onChange({ mergeInto: name })}
      createLabel={(name) => t("mergeInto.other", { name })}
    >
      <button type="button" className={pill}>
        <Pill icon={<GitMerge className="size-3.5" aria-hidden />} set={!!value.mergeInto}>
          {value.mergeInto || t("prop.mergeInto")}
        </Pill>
      </button>
    </Picker>
  );
}

export const mergeInto = {
  name: "mergeInto",
  title: () => t("prop.mergeInto"),
  picker: {
    title: () => t("prop.set.mergeInto"),
    useItems: (tasks) => ({
      items: useBranches(tasks[0]?.project_id),
      value: shared(tasks, (task) => task.merge_into || NONE),
    }),
    pick: (tasks, id) => setMergeInto(tasks, id === NONE ? null : id),
  },
  make: { run: (_project, name) => name, label: (name) => t("mergeInto.other", { name }) },
  Panel: MergeIntoRow,
  Create: MergeIntoPill,
  timeline: [
    {
      field: "merge_into",
      say: (c) => (c.to ? t("timeline.mergeInto", { branch: asText(c.to) }) : t("timeline.mergeIntoCleared")),
    },
  ],
} satisfies TaskProperty<"mergeInto">;
