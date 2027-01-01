/**
 * The paths the insights part of the app answers, under /:ws/. They live
 * here, apart from the pages, so the shell can route to them without
 * loading the pages.
 */
export const insightPaths = [
  "dashboard",
  "p/:key",
  "agents",
  "agents/:handle",
  "decisions",
  "p/:key/timeline",
  "p/:key/epics/:id",
  "p/:key/cycles/:id",
];

/** The address of an epic's own page. */
export const epicPath = (slug: string, projectKey: string, epicId: string) =>
  `/${slug}/p/${projectKey}/epics/${epicId}`;

/** The address of an improvement's own page: it goes by its task's key. */
export const improvementPath = (slug: string, projectKey: string, taskKey: string) =>
  `/${slug}/p/${projectKey}/improvements/${taskKey}`;

/** The address of a project's own page, its overview; every other page of the project is under it. */
export const projectPath = (slug: string, project: { key: string }) => `/${slug}/p/${project.key}`;
