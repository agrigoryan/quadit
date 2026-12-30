// The tabs at the start of a task page's toolbar that switch between the
// list and the board. Cmd+B switches too, as in Linear; in a field it is
// the field's (bold).

import { ListTodo, SquareKanban } from "lucide-react";
import { useLocation, useNavigate } from "react-router";
import { useHotkeys } from "@/hooks/hotkeys";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { useSlug } from "@/data/selectors";
import { layoutPath, type TasksLayout } from "@/nav/tasks-path";
import type { Project } from "@/types/core";

const layouts = [
  { id: "list", icon: ListTodo, label: () => t("list.layout.list") },
  { id: "board", icon: SquareKanban, label: () => t("list.layout.board") },
] as const;

interface Props {
  layout: TasksLayout;
  /** Set on a project's page, which takes its layout from the address; a view keeps it in its state. */
  routeProject: Project | undefined;
  onChange: (layout: TasksLayout) => void;
}

export function LayoutTabs({ layout, routeProject, onChange }: Props) {
  const slug = useSlug();
  const navigate = useNavigate();
  const location = useLocation();

  function choose(next: TasksLayout) {
    if (routeProject) void navigate(layoutPath(slug, routeProject, next) + location.search);
    else onChange(next);
  }
  useHotkeys(
    {
      "mod+b": (e) => {
        e.preventDefault();
        choose(layout === "list" ? "board" : "list");
      },
    },
    { guardChords: true },
  );

  return (
    <div role="tablist" aria-label={t("list.layout")} className="flex shrink-0 items-center rounded-md bg-sunken p-0.5">
      {layouts.map(({ id, icon: Icon, label }) => (
        <button
          key={id}
          type="button"
          role="tab"
          aria-selected={layout === id}
          onClick={() => choose(id)}
          className={cx(
            "flex h-6 items-center gap-1.5 rounded-sm px-2 text-xs font-medium",
            layout === id ? "bg-surface text-ink shadow-card" : "text-ink-2 hover:text-ink",
          )}
        >
          <Icon className="size-3.5" aria-hidden />
          <span className="max-sm:sr-only">{label()}</span>
        </button>
      ))}
    </div>
  );
}
