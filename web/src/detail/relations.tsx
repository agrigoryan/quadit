// How this task stands to others: what it blocks, what blocks it, what it
// relates to or repeats. The server keeps one row per pair, so each row is
// read from this task's side. A row whose other end is blank is a relation
// to a task of a project this person may not read: it is drawn as a task
// they can't see. A relation is added from a form the section opens, with
// a button or with M then a letter (detail/relation-keys.ts).

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { EyeOff, Plus, X } from "lucide-react";
import { Link } from "react-router";
import { useCan } from "@/data/access";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { newId } from "@/lib/ids";
import { mutate } from "@/data/mutate";
import { forget, remember } from "@/data/undo";
import { getRows, useLookupEvenIfGone, useRow } from "@/data/selectors";
import { getState } from "@/data/store";
import { toast } from "@/lib/toast";
import type { Relation, Task } from "@/types/core";
import { useEnsureTasks } from "@/data/find-task";
import { type Side, sideOf } from "@/detail/data";
import { rowAction } from "@/detail/row-action";
import { Section } from "@/detail/section";
import { TaskPicker } from "@/detail/task-picker";
import { useTaskLink } from "@/nav/task-link";
import { Button, IconButton } from "@/ui/button";
import { StatusIcon } from "@/ui/icons";
import { Select } from "@/ui/picker";

const SIDES: Side[] = ["blocks", "blockedBy", "relates", "duplicates", "duplicatedBy"];

/** A relation as it is added, from this task's side. */
export type AddType = "blocks" | "blocked_by" | "relates" | "duplicates";
const ADD_TYPES: { id: AddType; side: Side }[] = [
  { id: "blocks", side: "blocks" },
  { id: "blocked_by", side: "blockedBy" },
  { id: "relates", side: "relates" },
  { id: "duplicates", side: "duplicates" },
];

/** The row the server will store, so the optimistic copy matches it. */
function storedRow(taskId: string, type: AddType, otherId: string) {
  if (type === "blocked_by") return { task_id: otherId, related_task_id: taskId, type: "blocks" as const };
  if (type === "relates") {
    const [a, b] = otherId < taskId ? [otherId, taskId] : [taskId, otherId];
    return { task_id: a, related_task_id: b, type: "relates" as const };
  }
  return { task_id: taskId, related_task_id: otherId, type };
}

/**
 * Adds a relation and remembers its removal, or removes an existing one and
 * remembers adding it back. Putting a removed relation back allocates a fresh
 * id so undo/redo never reuses a permanently reserved entity id.
 */
function relationStep(name: string, taskId: string, type: AddType, otherId: string, existing?: Relation) {
  const { me } = getState();
  const row = existing
    ? { task_id: existing.task_id, related_task_id: existing.related_task_id, type: existing.type }
    : storedRow(taskId, type, otherId);
  let at = existing?.id ?? "";
  const put = () => {
    at = newId();
    const made = at;
    return mutate({ type: "relation.add", args: { id: made, task: taskId, type, other: otherId } }, (tx) =>
      tx.insert("relations", { id: made, ...row, created_by: me?.user_id, created_at: Date.now() }),
    );
  };
  const takeOff = () => {
    const gone = at;
    return mutate({ type: "relation.remove", args: { id: gone } }, (tx) => tx.remove("relations", gone));
  };
  const [first, back] = existing ? [takeOff, put] : [put, takeOff];
  const done = remember(name, back, first);
  first().catch(() => forget(done));
}

function addRelation(task: Task, type: AddType, otherId: string) {
  const row = storedRow(task.id, type, otherId);
  const exists = getRows("relations").some(
    (r) => r.task_id === row.task_id && r.related_task_id === row.related_task_id && r.type === row.type,
  );
  if (exists) {
    toast.info(t("detail.relations.exists"));
    return;
  }
  const other = getRows("tasks").find((o) => o.id === otherId)?.key ?? "";
  relationStep(t("undo.relate", { what: task.key, other }), task.id, type, otherId);
}

/** Takes away the relation with `other`; undone, a new relation row is created with a fresh id. */
export function removeRelation(relation: Relation, other: Task) {
  relationStep(
    t("undo.unrelate", { what: other.key }),
    relation.task_id,
    relation.type,
    relation.related_task_id,
    relation,
  );
}

function RelationRow({ relation, other, readOnly }: { relation: Relation; other: Task; readOnly: boolean }) {
  const status = useRow("statuses", other.status_id);
  const link = useTaskLink(other);
  return (
    <li className="group relative -mx-1.5 flex h-8 items-center gap-1.5 rounded-md px-1.5 text-sm hover:bg-hover max-md:h-10">
      <span className="flex size-6 shrink-0 items-center justify-center">
        {status && <StatusIcon category={status.category} title={status.name} />}
      </span>
      <span className="shrink-0 text-xs text-ink-3 tnum">{other.key}</span>
      <Link
        {...link}
        className="min-w-0 flex-1 truncate py-1.5 outline-none after:absolute after:inset-0 after:content-['']"
      >
        {other.title}
      </Link>
      {!readOnly && (
        <IconButton
          label={t("detail.relations.remove", { key: other.key })}
          size="sm"
          className={cx("relative z-[1]", rowAction)}
          onClick={() => removeRelation(relation, other)}
        >
          <X className="size-3.5" />
        </IconButton>
      )}
    </li>
  );
}

function HiddenRelationRow() {
  return (
    <li className="-mx-1.5 flex h-8 items-center gap-1.5 px-1.5 text-sm text-ink-3 max-md:h-10">
      <span className="flex size-6 shrink-0 items-center justify-center">
        <EyeOff className="size-3.5" aria-hidden />
      </span>
      <span className="min-w-0 flex-1 truncate">{t("detail.relations.hidden")}</span>
    </li>
  );
}

/**
 * The form that adds a relation, while it is open: the kind it starts with,
 * and whether its list of tasks opens at once, as when a key asked for that
 * kind. `n` tells one asking from the next: asked again, the form starts over.
 */
export interface Adding {
  type: AddType;
  pick: boolean;
  n: number;
}

function AddRelation({ task, start, onDone }: { task: Task; start: Adding; onDone: () => void }) {
  const [type, setType] = useState(start.type);
  const [picking, setPicking] = useState(start.pick);
  const filter = useCallback((tk: Task) => tk.id !== task.id, [task.id]);
  // Opened by a key, the form may be below the fold of the panel, and its list opens beside it.
  const form = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (start.pick) form.current?.scrollIntoView({ block: "nearest" });
  }, [start.pick]);
  return (
    <div ref={form} className="mt-1 flex flex-wrap items-center gap-2">
      <Select
        label={t("detail.relations.type")}
        value={type}
        items={ADD_TYPES.map((a) => ({ id: a.id, label: t(`detail.relations.${a.side}`) }))}
        onPick={(id) => setType(id as AddType)}
        buttonProps={{ className: "max-md:h-9" }}
      />
      <TaskPicker
        filter={filter}
        label={t("detail.relations.pick")}
        open={picking}
        onOpenChange={setPicking}
        onPick={(otherId) => {
          addRelation(task, type, otherId);
          onDone();
        }}
      >
        <Button className="max-md:h-9">{t("detail.relations.pick")}</Button>
      </TaskPicker>
      <Button variant="ghost" className="max-md:h-9" onClick={onDone}>
        {t("common.cancel")}
      </Button>
    </div>
  );
}

interface Props {
  task: Task;
  relations: Relation[];
  /** The add form, while it is open. */
  adding: Adding | null;
  /** Asks for the add form, as its button does. */
  onAdd: () => void;
  /** The add form closed: a relation was added, or it was put away. */
  onAddDone: () => void;
}

export function Relations({ task, relations, adding, onAdd, onAddDone }: Props) {
  // An archived task still stands in a relation; one in the trash does not.
  const tasks = useLookupEvenIfGone("tasks");
  const can = useCan();
  const readOnly = !can.editTask(task);
  // The task at the other end may not be in the local copy yet; the relation is shown once it is.
  useEnsureTasks(
    useMemo(() => relations.map((r) => sideOf(r, task.id).otherId).filter((id) => id !== ""), [relations, task.id]),
  );

  const groups = SIDES.map((side) => ({
    side,
    rows: relations.flatMap((relation): { relation: Relation; other?: Task }[] => {
      const seen = sideOf(relation, task.id);
      if (seen.side !== side) return [];
      // No other end: a task this person may not see.
      if (!seen.otherId) return [{ relation }];
      const other = tasks[seen.otherId];
      return other && !other.deleted_at ? [{ relation, other }] : [];
    }),
  })).filter((g) => g.rows.length > 0);

  return (
    <Section
      title={t("detail.relations")}
      action={
        !readOnly &&
        !adding && (
          <IconButton label={t("detail.relations.add")} size="sm" className="max-md:size-9" onClick={onAdd}>
            <Plus className="size-3.5" />
          </IconButton>
        )
      }
    >
      {groups.map((group) => (
        <div key={group.side} className="mt-0.5 sm:flex sm:gap-2">
          <p className="w-[5.5rem] shrink-0 py-1.5 text-xs text-ink-3 max-sm:pt-1 max-sm:pb-0">
            {t(`detail.relations.${group.side}`)}
          </p>
          <ul aria-label={t(`detail.relations.${group.side}`)} className="min-w-0 flex-1">
            {group.rows.map(({ relation, other }) =>
              other ? (
                <RelationRow key={relation.id} relation={relation} other={other} readOnly={readOnly} />
              ) : (
                <HiddenRelationRow key={relation.id} />
              ),
            )}
          </ul>
        </div>
      ))}
      {adding && <AddRelation key={adding.n} task={task} start={adding} onDone={onAddDone} />}
    </Section>
  );
}
