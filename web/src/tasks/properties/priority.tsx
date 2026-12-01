// How urgent a task is: 1 (urgent) to 4 (low), or 0 for none.

import { SignalHigh } from "lucide-react";
import { t, tMaybe } from "@/lib/i18n";
import { setPriority } from "@/tasks/actions";
import { Pill, pill } from "@/tasks/properties/create-pill";
import { PickerRow } from "@/tasks/properties/panel-row";
import { type CreateProps, type PanelProps, shared, type TaskProperty } from "@/tasks/properties/property";
import { PriorityIcon } from "@/ui/icons";
import { Picker } from "@/ui/picker";

function PriorityRow(panel: PanelProps) {
  const p = panel.task.priority;
  const name = t(`priority.${p}` as "priority.0");
  return (
    <PickerRow property={priority} panel={panel} value={name} empty={!p}>
      <PriorityIcon priority={p} title="" />
      <span className="truncate">{name}</span>
    </PickerRow>
  );
}

/** Every priority, "no priority" first. */
export const PRIORITIES = [0, 1, 2, 3, 4];

/** Every priority as a picker offers it, with its icon; an epic's priority is picked from these too. */
export const priorityItems = () =>
  PRIORITIES.map((p) => ({
    id: String(p),
    label: tMaybe(`priority.${p}`),
    icon: <PriorityIcon priority={p} title="" />,
  }));

function PriorityPill({ value, onChange }: CreateProps) {
  return (
    <Picker
      label={t("prop.priority")}
      placeholder={t("prop.set.priority")}
      value={String(value.priority)}
      items={priorityItems()}
      onPick={(id) => onChange({ priority: Number(id) })}
    >
      <button type="button" className={pill}>
        <Pill icon={<PriorityIcon priority={value.priority} title="" />} set={value.priority > 0}>
          {value.priority > 0 ? tMaybe(`priority.${value.priority}`) : t("prop.priority")}
        </Pill>
      </button>
    </Picker>
  );
}

export const priority = {
  name: "priority",
  title: () => t("prop.priority"),
  key: { key: "p", shortcut: "shortcuts.priority" },
  picker: {
    title: () => t("prop.set.priority"),
    useItems: (tasks) => ({
      items: PRIORITIES.map((p) => ({
        id: String(p),
        label: t(`priority.${p}` as "priority.0"),
        icon: <PriorityIcon priority={p} title="" />,
        hint: String(p),
      })),
      value: shared(tasks, (task) => String(task.priority)),
    }),
    pick: (tasks, id) => setPriority(tasks, Number(id)),
  },
  Panel: PriorityRow,
  Create: PriorityPill,
  palette: {
    title: () => t("prop.set.priority"),
    icon: <SignalHigh />,
    // Urgent first and "no priority" last, unlike the picker's list.
    useChoices: (task) =>
      [1, 2, 3, 4, 0].map((p) => ({
        id: String(p),
        label: t(`priority.${p}` as "priority.0"),
        icon: <PriorityIcon priority={p} title="" />,
        checked: p === task.priority,
        apply: () => setPriority([task], p),
      })),
  },
  bulk: { place: "bar", icon: <PriorityIcon priority={2} title="" /> },
  timeline: [
    {
      field: "priority",
      say: (c) => {
        const p = Number(c.to) || 0;
        return p ? t("timeline.priority", { name: t(`priority.${p}` as "priority.1") }) : t("timeline.priorityCleared");
      },
    },
  ],
  filter: {
    word: "priority",
    title: () => t("filter.priority"),
    holds: "numbers",
    useOptions: () =>
      PRIORITIES.map((p) => ({
        id: String(p),
        label: tMaybe(`priority.${p}`),
        icon: <PriorityIcon priority={p} title="" />,
      })),
    matches: (task, picked) => picked.includes(String(task.priority)),
    read: (q) => (q.priority ?? []).filter((p) => PRIORITIES.includes(p)).map(String),
  },
  group: {
    title: () => t("group.priority"),
    // Urgent first, "no priority" last.
    groups: () => [1, 2, 3, 4, 0].map((p) => ({ id: String(p), title: tMaybe(`priority.${p}`), value: String(p) })),
    place: (task) => [String(task.priority)],
    Icon: ({ group }) => <PriorityIcon priority={Number(group.value)} title="" />,
  },
} satisfies TaskProperty<"priority">;
