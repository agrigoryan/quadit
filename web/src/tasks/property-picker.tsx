import { type ReactNode, type RefObject, useState } from "react";
import { CircleSlash } from "lucide-react";
import { t } from "@/lib/i18n";
import type { Member, Project, Task } from "@/types/core";
import { ProjectGlyph } from "@/ui/project-glyph";
import { useManageLinks } from "@/tasks/manage";
import {
  type Choice,
  ME,
  NONE,
  type PickerListProps,
  type PickerPart,
  type PickerProperty,
  type RowsPicker,
} from "@/tasks/properties/property";
import { Avatar } from "@/ui/avatar";
import { type PickerItem, PickerList } from "@/ui/picker";
import { Popover, PopoverAnchor, PopoverContent, PopoverTrigger } from "@/ui/popover";

/** The row that stands for "nothing set" at the top of a list. */
export const noneItem = (label: string): PickerItem => ({
  id: NONE,
  label,
  icon: <CircleSlash className="size-3.5 text-ink-3" aria-hidden />,
});

/** The choice of "nothing set" at the top of a page of the palette. */
export const noneChoice = (label: string, checked: boolean, apply: () => void): Choice => ({
  id: NONE,
  label,
  icon: <CircleSlash className="text-ink-3" />,
  checked,
  apply,
});

/** People and agents as picker rows, "me" first. */
export function memberItems(members: Member[], meId: string | undefined): PickerItem[] {
  return [...members]
    .sort((a, b) => Number(b.user_id === meId) - Number(a.user_id === meId))
    .map((m) => ({
      id: m.user_id,
      label: m.name,
      icon: <Avatar member={m} size="xs" />,
      hint: m.kind === "agent" ? t("common.agent") : undefined,
      keywords: `@${m.handle}`,
    }));
}

/**
 * People and agents as a filter's rows, with me first as "Me": picked, the
 * filter holds ME, so the page's address and a saved view say "me" and a
 * shared view shows each person their own. A view that names me by handle,
 * as views saved before did, keeps a row of my own name while it does.
 */
export function memberFilterItems(members: Member[], meId: string, picked: string[]): PickerItem[] {
  const items = memberItems(members, meId);
  const mine = items.find((item) => item.id === meId);
  const others = items.filter((item) => item.id !== meId || picked.includes(meId));
  if (!mine) return others;
  return [{ ...mine, id: ME, label: t("filter.me"), keywords: `${mine.label} ${mine.keywords ?? ""}` }, ...others];
}

/** Projects as picker rows: the mark, the name, the key. */
export const projectItems = (projects: Project[]): PickerItem[] =>
  projects.map((p) => ({ id: p.id, label: p.name, icon: <ProjectGlyph project={p} />, hint: p.key, keywords: p.key }));

/** The list inside the popover. It reads the store only while the picker is open. */
function Choices({
  property,
  picker,
  tasks,
  close,
}: { property: PickerProperty; picker: PickerPart & RowsPicker } & PickerListProps) {
  const { make, manage } = property;
  const { items, value } = picker.useItems(tasks);
  const projectId = tasks[0]?.project_id;
  const links = useManageLinks(projectId);
  const link = manage && links[manage];
  return (
    <PickerList
      items={items}
      value={value}
      label={picker.title()}
      placeholder={picker.title()}
      onPick={(id) => {
        picker.pick(tasks, id);
        if (!Array.isArray(value)) close();
      }}
      onCreate={make && ((name) => picker.pick(tasks, make.run(projectId, name)))}
      createLabel={make?.label}
      manage={
        link
          ? {
              label: link.label,
              onSelect: () => {
                close();
                link.onSelect();
              },
            }
          : undefined
      }
    />
  );
}

interface Props {
  property: PickerProperty;
  /** The tasks to change: one, or a whole selection. */
  tasks: Task[];
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  /** The element that opens the picker. */
  children?: ReactNode;
  /** Open next to this element instead (for keyboard shortcuts). */
  anchor?: RefObject<Element | null>;
  align?: "start" | "center" | "end";
  side?: "top" | "right" | "bottom" | "left";
  /** Where the focus goes when the picker closes, in place of its trigger: for one that has none, or loses it. */
  onCloseAutoFocus?: (e: Event) => void;
}

/**
 * Changes one property of one or many tasks, by picking from the list its
 * description gives (tasks/properties). Used by rows, the bulk bar and the
 * task panel. A list draws three of these on every row, so nothing but the
 * trigger exists until one is opened.
 */
export function TaskPropertyPicker({
  property,
  tasks,
  open,
  onOpenChange,
  children,
  anchor,
  align,
  side,
  onCloseAutoFocus,
}: Props) {
  const [own, setOwn] = useState(false);
  const isOpen = open ?? own;
  const setOpen = onOpenChange ?? setOwn;
  const { picker } = property;
  return (
    <Popover open={isOpen} onOpenChange={setOpen}>
      {children && <PopoverTrigger asChild>{children}</PopoverTrigger>}
      {anchor && <PopoverAnchor virtualRef={anchor} />}
      {isOpen && (
        <PopoverContent
          align={align}
          side={side}
          aria-label={property.picker.title()}
          onCloseAutoFocus={onCloseAutoFocus}
          className="p-0"
        >
          {/* Keyed by the property: each kind's list reads different tables. */}
          {picker.List ? (
            <picker.List key={property.name} tasks={tasks} close={() => setOpen(false)} />
          ) : (
            <Choices
              key={property.name}
              property={property}
              picker={picker}
              tasks={tasks}
              close={() => setOpen(false)}
            />
          )}
        </PopoverContent>
      )}
    </Popover>
  );
}
