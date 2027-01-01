// Every place in a workspace that has a name. One table: the sidebar, the
// "G then a letter" key sequences, the palette's "Go to" rows and the
// shortcuts sheet all read it, so a place added here shows up in all four.

import type { ReactNode } from "react";
import {
  Bot,
  ChartGantt,
  FolderKanban,
  FileText,
  Inbox,
  Layers,
  LayoutDashboard,
  ListTodo,
  MessageCircleQuestion,
  MessageSquare,
  RefreshCw,
  Settings,
  Trash2,
  TrendingUp,
  UserRound,
  Wrench,
} from "lucide-react";
import type { Key } from "@/lib/i18n";
import { projectPath } from "@/insights/paths";
import type { Project } from "@/types/core";

/** Where the sidebar puts a place: at the top, under each project, under "More", or at the foot. */
export type DestinationGroup = "top" | "project" | "more" | "foot";

export interface Destination {
  id: string;
  /** Its part of the sidebar; a place with none is reached from the palette only. */
  group?: DestinationGroup;
  /** The letter that follows G. A place too rarely visited to earn one has none. */
  key?: string;
  label: Key;
  icon: ReactNode;
  /** Under /:ws/; for a page each project has, under /:ws/p/KEY/ ("" is /:ws/p/KEY itself). An address from the root starts with "/". */
  path: string;
  /** A page each project has. The palette lists it once per project, under this name. */
  perProject?: Key;
  /** Its name where places of every kind are listed together (the card after G, the shortcuts sheet) and its own would be taken for another's. */
  listedAs?: Key;
  /** More words the palette's search should match. */
  words?: string;
  /** A main chat: its row in the sidebar says where it stands (chats/chat-nav-item.tsx). */
  chat?: true;
  /** A project's tasks: it leads to the layout they were last shown in, and its row is marked on each (nav/tasks-path.ts). */
  layouts?: true;
  /** Its row is marked on this very page only: the other pages of its project are under its address. */
  end?: true;
  /** A number the sidebar shows beside it, in the highlighter: what waits unread and needs the person; updates are a dot. */
  count?: "unread";
  /** Left out where it does not apply: a project without cycles, a person who does not run the install. */
  needs?: "cycles" | "installAdmin";
}

// The letter is the place's initial where that is free (Inbox, My work as
// in Linear and Gmail), else the first letter of its name that is; Decisions
// are the questions (Q), and the trash is X as Linear's archive is. A
// project's docs take O: D is the workspace's Docs, which hold them too. A
// project's chat, where its name in the sidebar leads, is P; its overview is
// V, and the workspace chat W.
export const DESTINATIONS: Destination[] = [
  {
    id: "inbox",
    group: "top",
    key: "i",
    label: "nav.inbox",
    icon: <Inbox />,
    path: "inbox",
    words: "notifications",
    count: "unread",
  },
  {
    id: "my-work",
    group: "top",
    key: "m",
    label: "nav.myWork",
    icon: <UserRound />,
    path: "my-work",
    words: "home assigned",
  },
  {
    id: "workspace-chat",
    group: "top",
    key: "w",
    label: "nav.chat",
    listedAs: "nav.workspaceChat",
    icon: <MessageSquare />,
    path: "chat",
    words: "talk conversation agent",
    chat: true,
  },
  {
    id: "project-chat",
    group: "project",
    key: "p",
    label: "nav.chat",
    listedAs: "nav.projectChat",
    icon: <MessageSquare />,
    path: "chat",
    perProject: "palette.projectChat",
    words: "talk conversation agent",
    chat: true,
  },
  {
    id: "project-home",
    group: "project",
    key: "v",
    label: "nav.overview",
    listedAs: "nav.projectOverview",
    icon: <FolderKanban />,
    path: "",
    perProject: "palette.projectHome",
    words: "project home summary",
    end: true,
  },
  {
    id: "tasks",
    group: "project",
    key: "t",
    label: "nav.tasks",
    icon: <ListTodo />,
    path: "tasks",
    perProject: "palette.projectTasks",
    words: "list board kanban",
    layouts: true,
  },
  {
    id: "timeline",
    group: "project",
    key: "l",
    label: "nav.timeline",
    icon: <ChartGantt />,
    path: "timeline",
    perProject: "palette.projectTimeline",
    words: "gantt roadmap",
  },
  {
    id: "epics",
    group: "project",
    key: "e",
    label: "nav.epics",
    icon: <Layers />,
    path: "epics",
    perProject: "palette.projectEpics",
  },
  {
    id: "cycles",
    group: "project",
    key: "c",
    label: "nav.cycles",
    icon: <RefreshCw />,
    path: "cycles",
    perProject: "palette.projectCycles",
    words: "sprints",
    needs: "cycles",
  },
  {
    id: "improvements",
    group: "project",
    key: "r",
    label: "nav.improvements",
    icon: <TrendingUp />,
    path: "improvements",
    perProject: "palette.projectImprovements",
    words: "optimize faster experiments measure autoresearch",
  },
  {
    id: "project-docs",
    group: "project",
    key: "o",
    label: "nav.docs",
    listedAs: "nav.projectDocs",
    icon: <FileText />,
    path: "docs",
    perProject: "palette.projectDocs",
    words: "pages documents wiki",
  },
  {
    id: "docs",
    group: "more",
    key: "d",
    label: "nav.docs",
    icon: <FileText />,
    path: "docs",
    words: "pages documents wiki",
  },
  {
    id: "dashboard",
    group: "more",
    key: "h",
    label: "nav.dashboard",
    icon: <LayoutDashboard />,
    path: "dashboard",
    words: "overview charts home",
  },
  // In no group: the sidebar's Agents section (insights/agents/sidebar-agents.tsx) has the way there in its heading.
  { id: "agents", key: "a", label: "nav.agents", icon: <Bot />, path: "agents", words: "runs" },
  {
    id: "decisions",
    group: "more",
    key: "q",
    label: "nav.decisions",
    icon: <MessageCircleQuestion />,
    path: "decisions",
    words: "questions log",
  },
  { id: "trash", group: "foot", key: "x", label: "nav.trash", icon: <Trash2 />, path: "trash", words: "deleted" },
  {
    id: "settings",
    group: "foot",
    key: "s",
    label: "nav.settings",
    icon: <Settings />,
    path: "settings",
    words: "preferences",
  },
  {
    id: "admin",
    label: "palette.admin",
    icon: <Wrench />,
    path: "/admin",
    words: "install server instance",
    needs: "installAdmin",
  },
];

/** The places of one part of the sidebar, in the order they are listed. */
export const placesIn = (group: DestinationGroup) => DESTINATIONS.filter((place) => place.group === group);

/** What decides whether a place is there to go to, and where exactly it is. */
export interface Where {
  slug: string;
  /** The project whose pages the per-project places stand for. */
  project: Project | undefined;
  installAdmin: boolean;
  /** Where a project's tasks are now (nav/tasks-path.ts useTasksPath). */
  tasksPath: (project: Project) => string;
}

/** The address of a place, or undefined where it does not apply (no project, cycles off, not the install's admin). */
export function destinationPath(
  place: Destination,
  { slug, project, installAdmin, tasksPath }: Where,
): string | undefined {
  if (place.needs === "installAdmin" && !installAdmin) return undefined;
  if (place.path.startsWith("/")) return place.path;
  if (!place.perProject) return `/${slug}/${place.path}`;
  if (!project || (place.needs === "cycles" && !project.settings?.cycles)) return undefined;
  if (place.layouts) return tasksPath(project);
  return place.path ? `${projectPath(slug, project)}/${place.path}` : projectPath(slug, project);
}

/** What a place is called in a list of places of every kind. */
export const listedName = (place: Destination): Key => place.listedAs ?? place.label;

/** How a place's sequence is written in a hint: "G I". */
export const goKeys = (place: Destination) => (place.key ? `G ${place.key.toUpperCase()}` : undefined);
