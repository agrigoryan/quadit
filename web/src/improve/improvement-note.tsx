// On the page of a task that is an improvement: what it is, and the way to
// its own page.

import { TrendingUp } from "lucide-react";
import { Link } from "react-router";
import { useMember, useRow, useSlug } from "@/data/selectors";
import { nameOf } from "@/decisions/data";
import { useImprovementOf } from "@/improve/data";
import { improvementPath } from "@/insights/paths";
import { t } from "@/lib/i18n";
import type { Task } from "@/types/core";

export function ImprovementNote({ task }: { task: Task }) {
  const imp = useImprovementOf(task.id);
  const slug = useSlug();
  const project = useRow("projects", task.project_id);
  const agent = useMember(task.assignee_id);
  if (!imp || !project) return null;
  return (
    <p className="mt-2 flex flex-wrap items-center gap-x-2 gap-y-1 rounded-md bg-sunken px-2.5 py-2 text-sm text-ink-2">
      <TrendingUp className="size-4 shrink-0 text-ink-3" aria-hidden />
      {t("improve.ofTask", { agent: nameOf(agent, t("common.someone")) })}
      <Link
        to={improvementPath(slug, project.key, task.key)}
        className="font-medium text-accent-text underline-offset-2 hover:underline"
      >
        {t("improve.open")}
      </Link>
    </p>
  );
}
