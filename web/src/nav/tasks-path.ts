// Where a project's tasks are. They have one place in the menus and two
// addresses, /:ws/p/KEY/tasks for the list and /:ws/p/KEY/board for the
// board: an address always opens the layout it names (Back, a reload, a link
// sent to someone), and a link the app makes to a project's tasks leads to
// the layout they were last shown in, which this browser keeps for each
// project.

import { useCallback, useEffect } from "react";
import { matchPath } from "react-router";
import { create } from "zustand";
import { useSlug } from "@/data/selectors";
import { keep, readKept } from "@/lib/kept";
import type { Project } from "@/types/core";

export type TasksLayout = "list" | "board";

const KEY = "quadit.tasks.layout";

/** The layout each project's tasks were last shown in, by the project's id; a project with none has its list. */
const useLayouts = create<Record<string, TasksLayout>>(() => readKept<Record<string, TasksLayout>>(KEY, {}));

/** The address of one layout of a project's tasks. */
export const layoutPath = (slug: string, project: Pick<Project, "key">, layout: TasksLayout) =>
  `/${slug}/p/${project.key}/${layout === "board" ? "board" : "tasks"}`;

/** Whether an address is a project's tasks, in either layout. */
export const isTasksPath = (slug: string, project: Pick<Project, "key">, pathname: string) =>
  (["list", "board"] as const).some((layout) => matchPath(layoutPath(slug, project, layout), pathname) !== null);

/** Gives the address of a project's tasks in the layout they were last shown in: where every link to them leads. */
export function useTasksPath() {
  const slug = useSlug();
  const layouts = useLayouts();
  return useCallback(
    (project: Pick<Project, "id" | "key">) => layoutPath(slug, project, layouts[project.id] ?? "list"),
    [slug, layouts],
  );
}

/** Remembers the layout a project's tasks are shown in, for the links to them. Called by the page that shows them. */
export function useKeepTasksLayout(projectId: string | undefined, layout: TasksLayout) {
  useEffect(() => {
    if (!projectId || (useLayouts.getState()[projectId] ?? "list") === layout) return;
    useLayouts.setState({ [projectId]: layout });
    keep(KEY, useLayouts.getState());
  }, [projectId, layout]);
}
