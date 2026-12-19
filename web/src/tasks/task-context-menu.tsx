// Right-click menu for a task (list row or board card): opens lazily so
// closed rows add no extra store subscriptions.

import { type ReactElement, useState } from "react";
import { ArrowUpRight, CircleDashed, Copy, Link2, SignalHigh, Trash2, UserRound } from "lucide-react";
import { useNavigate } from "react-router";
import { mayBeGivenWork, useCan } from "@/data/access";
import { copyAndSay } from "@/data/files";
import { useMembers, useSlug } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { taskPath, useTaskLink } from "@/nav/task-link";
import { setAssignee, setPriority, setStatus, trashTasks } from "@/tasks/actions";
import { projectStatuses } from "@/tasks/data";
import type { Task } from "@/types/core";
import { Avatar } from "@/ui/avatar";
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuItem,
  ContextMenuRadioGroup,
  ContextMenuRadioItem,
  ContextMenuSeparator,
  ContextMenuSub,
  ContextMenuSubContent,
  ContextMenuSubTrigger,
  ContextMenuTrigger,
} from "@/ui/context-menu";
import { PriorityIcon, StatusIcon } from "@/ui/icons";

const PRIORITIES = [1, 2, 3, 4, 0] as const;
const UNASSIGNED = "__unassigned__";

function TaskContextMenuBody({ task }: { task: Task }) {
  const navigate = useNavigate();
  const slug = useSlug();
  const can = useCan();
  const link = useTaskLink(task);
  const editable = can.editTask(task);
  const statuses = projectStatuses(task.project_id);
  const members = useMembers().filter((m) => mayBeGivenWork(m, task.project_id));

  return (
    <ContextMenuContent>
      <ContextMenuItem icon={<ArrowUpRight />} onSelect={() => void navigate(link.to, { state: link.state })}>
        {t("detail.openPage")}
      </ContextMenuItem>
      {editable && (
        <>
          <ContextMenuSeparator />
          {statuses.length > 0 && (
            <ContextMenuSub>
              <ContextMenuSubTrigger icon={<CircleDashed />}>{t("prop.status")}</ContextMenuSubTrigger>
              <ContextMenuSubContent>
                <ContextMenuRadioGroup value={task.status_id} onValueChange={(id) => setStatus([task], id)}>
                  {statuses.map((s) => (
                    <ContextMenuRadioItem key={s.id} value={s.id} icon={<StatusIcon category={s.category} />}>
                      {s.name}
                    </ContextMenuRadioItem>
                  ))}
                </ContextMenuRadioGroup>
              </ContextMenuSubContent>
            </ContextMenuSub>
          )}
          <ContextMenuSub>
            <ContextMenuSubTrigger icon={<SignalHigh />}>{t("prop.priority")}</ContextMenuSubTrigger>
            <ContextMenuSubContent>
              <ContextMenuRadioGroup
                value={String(task.priority)}
                onValueChange={(v) => setPriority([task], Number(v))}
              >
                {PRIORITIES.map((p) => (
                  <ContextMenuRadioItem key={p} value={String(p)} icon={<PriorityIcon priority={p} title="" />}>
                    {t(`priority.${p}`)}
                  </ContextMenuRadioItem>
                ))}
              </ContextMenuRadioGroup>
            </ContextMenuSubContent>
          </ContextMenuSub>
          <ContextMenuSub>
            <ContextMenuSubTrigger icon={<UserRound />}>{t("prop.assignee")}</ContextMenuSubTrigger>
            <ContextMenuSubContent>
              <ContextMenuRadioGroup
                value={task.assignee_id ?? UNASSIGNED}
                onValueChange={(v) => setAssignee([task], v === UNASSIGNED ? null : v)}
              >
                <ContextMenuRadioItem value={UNASSIGNED} icon={<UserRound className="size-4 text-ink-3" />}>
                  {t("prop.nobody")}
                </ContextMenuRadioItem>
                {members.map((m) => (
                  <ContextMenuRadioItem key={m.user_id} value={m.user_id} icon={<Avatar member={m} size="xs" />}>
                    {m.name}
                  </ContextMenuRadioItem>
                ))}
              </ContextMenuRadioGroup>
            </ContextMenuSubContent>
          </ContextMenuSub>
        </>
      )}
      <ContextMenuSeparator />
      <ContextMenuItem
        icon={<Link2 />}
        onSelect={() => void copyAndSay(window.location.origin + taskPath(slug, task.key))}
      >
        {t("detail.copyLink")}
      </ContextMenuItem>
      <ContextMenuItem icon={<Copy />} onSelect={() => void copyAndSay(task.key)}>
        {t("palette.copyKey")}
      </ContextMenuItem>
      {editable && !task.deleted_at && (
        <>
          <ContextMenuSeparator />
          <ContextMenuItem icon={<Trash2 />} danger onSelect={() => trashTasks([task])}>
            {t("detail.moveToTrash")}
          </ContextMenuItem>
        </>
      )}
    </ContextMenuContent>
  );
}

/** Wraps a task row or board card with its custom right-click menu. */
export function TaskContextMenu({
  task,
  disabled = false,
  children,
}: {
  task: Task;
  disabled?: boolean;
  children: ReactElement;
}) {
  const [open, setOpen] = useState(false);
  if (disabled) return children;
  return (
    <ContextMenu onOpenChange={setOpen}>
      <ContextMenuTrigger asChild>{children}</ContextMenuTrigger>
      {open && <TaskContextMenuBody task={task} />}
    </ContextMenu>
  );
}
