// What moved last in a project: its tasks, the latest changed first, each
// with where it stands, who has it and when it changed. Read from the
// store, so a change shows the moment it is made.

import { useMemo } from "react";
import { Link } from "react-router";
import { useLiveTasks, useLookup, useMember } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { exact } from "@/lib/time";
import { Panel, PanelEmpty } from "@/insights/ui/panel";
import { useTaskLink } from "@/nav/task-link";
import { useTasksPath } from "@/nav/tasks-path";
import { keyCell } from "@/tasks/task-row";
import type { Project, Task } from "@/types/core";
import { Ago } from "@/ui/ago";
import { Avatar } from "@/ui/avatar";
import { StatusIcon } from "@/ui/icons";

const SHOWN = 8;

function Row({ task }: { task: Task }) {
  const link = useTaskLink(task);
  const status = useLookup("statuses")[task.status_id];
  const assignee = useMember(task.assignee_id);
  return (
    <li className="relative flex min-h-9 items-center gap-2 border-b border-line/70 py-1.5 pr-4 pl-4 text-sm hover:bg-hover">
      {status && <StatusIcon category={status.category} title={status.name} className="shrink-0" />}
      <span className={keyCell}>{task.key}</span>
      <Link {...link} className="min-w-0 flex-1 truncate outline-none after:absolute after:inset-0 after:content-['']">
        {task.title}
      </Link>
      <span className="shrink-0 text-xs text-ink-3 tnum" title={exact(task.updated_at)}>
        <Ago ms={task.updated_at} />
      </span>
      <Avatar member={assignee} size="sm" />
    </li>
  );
}

export function ActivityPanel({ project, className }: { project: Project; className?: string }) {
  const tasksPath = useTasksPath();
  const tasks = useLiveTasks();
  const latest = useMemo(
    () =>
      tasks
        .filter((task) => task.project_id === project.id)
        .sort((a, b) => b.updated_at - a.updated_at)
        .slice(0, SHOWN),
    [tasks, project.id],
  );
  return (
    <Panel
      title={t("project.home.activity")}
      action={
        <Link
          to={tasksPath(project)}
          className="text-xs font-medium text-accent-text underline-offset-2 hover:underline"
        >
          {t("project.home.allTasks")}
        </Link>
      }
      className={className}
      flush
    >
      {latest.length === 0 ? (
        <PanelEmpty>{t("project.home.activityEmpty")}</PanelEmpty>
      ) : (
        <ul className="border-t border-line/70">
          {latest.map((task) => (
            <Row key={task.id} task={task} />
          ))}
        </ul>
      )}
    </Panel>
  );
}
