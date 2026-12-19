// One project in the sidebar: its name, which leads to its own page, and
// under it the pages every project has, which a chevron folds away. Beside
// the name, "+" starts a chat in the project, and a menu holds what is done
// with the project as a whole.

import { type ReactNode, useId } from "react";
import { ChevronDown, Ellipsis, Link2, Plus, Settings } from "lucide-react";
import { Link, matchPath, useLocation, useNavigate } from "react-router";
import { useMayStartChat } from "@/chats/data";
import { useProjectChatsMark } from "@/chats/list-state";
import { useCan } from "@/data/access";
import { copyAndSay } from "@/data/files";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { ui, useUi } from "@/lib/ui-state";
import { projectPath } from "@/insights/paths";
import { pageUnder } from "@/nav/project-in-view";
import { destinationPath, placesIn } from "@/shell/destinations";
import type { Project } from "@/types/core";
import { ContextMenu, ContextMenuContent, ContextMenuItem, ContextMenuTrigger } from "@/ui/context-menu";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/ui/menu";
import { NavItem } from "@/ui/nav-item";
import { ProjectGlyph } from "@/ui/project-glyph";

// The small controls at the right of the name: shown on hover or focus, and always where there is no hover.
const control =
  "flex size-5 shrink-0 items-center justify-center rounded-sm text-ink-3 hover:bg-press hover:text-ink data-[state=open]:bg-press";

/**
 * A project's name and pages. Folded to icons, the project is one mark that
 * leads to its own page and is marked on any of its pages.
 */
export function SidebarProject({ project, slug, collapsed }: { project: Project; slug: string; collapsed: boolean }) {
  const nameId = useId();
  const listId = useId();
  const home = projectPath(slug, project);
  // A task open in a panel lies over the page it was opened from: that page is still the one in view.
  const location = useLocation();
  const { pathname } = pageUnder(location) ?? location;
  const folded = useUi((s) => !!s.foldedProjects[project.id]);
  const navigate = useNavigate();
  const can = useCan();
  const mayStart = useMayStartChat();
  const canNewChat = mayStart && can.edit(project.id);
  const projectContextMenu = (
    <ContextMenuContent>
      {canNewChat && (
        <ContextMenuItem
          icon={<Plus />}
          onSelect={() => {
            ui.setDrawer(false);
            void navigate(`/${slug}/chats/new?project=${project.key}`);
          }}
        >
          {t("chats.newIn", { project: project.name })}
        </ContextMenuItem>
      )}
      {can.administer && (
        <ContextMenuItem
          icon={<Settings />}
          onSelect={() => {
            ui.setDrawer(false);
            void navigate(`${home}/settings`);
          }}
        >
          {t("nav.projectSettings")}
        </ContextMenuItem>
      )}
      <ContextMenuItem icon={<Link2 />} onSelect={() => void copyAndSay(window.location.origin + home)}>
        {t("palette.copyLink")}
      </ContextMenuItem>
    </ContextMenuContent>
  );
  if (collapsed) {
    return (
      <ContextMenu>
        <ContextMenuTrigger asChild>
          <div>
            <NavItem to={home} label={project.name} collapsed icon={<ProjectGlyph project={project} />} />
          </div>
        </ContextMenuTrigger>
        {projectContextMenu}
      </ContextMenu>
    );
  }

  const pages = placesIn("project").flatMap((place) => {
    const to = destinationPath(place, { slug, project, installAdmin: false });
    return to ? [{ place, to }] : [];
  });
  const atHome = matchPath(home, pathname) !== null;
  // The project's settings have no row of their own (the "…" menu and the project's page lead there): the project's row is marked.
  const atSettings = matchPath(`${home}/settings/*`, pathname) !== null;
  const inProject = matchPath(`${home}/*`, pathname) !== null;
  // The row carries the full mark when its own page is open, or when the open page is folded away under it;
  // otherwise the page under it has the mark and the name only says whose it is.
  const marked = atHome || atSettings || (folded && inProject);
  return (
    <div className="mb-1.5">
      <ContextMenu>
        <ContextMenuTrigger asChild>
          <div
            className={cx(
              "group flex h-7 items-center gap-0.5 rounded-md pr-1 text-sm font-medium transition-colors",
              marked
                ? "bg-press text-ink"
                : inProject
                  ? "text-ink hover:bg-press/60"
                  : "text-ink-2 hover:bg-press/60 hover:text-ink",
            )}
          >
            <Link
              id={nameId}
              to={home}
              onClick={() => ui.setDrawer(false)}
              aria-current={atHome || atSettings ? "page" : inProject ? "true" : undefined}
              className="flex h-full min-w-0 flex-1 items-center gap-2 rounded-md pl-2"
            >
              <ProjectGlyph project={project} />
              <span className="min-w-0 truncate">{project.name}</span>
            </Link>
            <NewChatIn project={project} slug={slug} />
            <ProjectMenu project={project} home={home} />
            <button
              type="button"
              aria-expanded={!folded}
              aria-controls={folded ? undefined : listId}
              aria-label={t(folded ? "nav.unfoldProject" : "nav.foldProject", { project: project.name })}
              onClick={() => ui.foldProject(project.id, !folded)}
              className={control}
            >
              <ChevronDown className={cx("size-3.5 transition-transform", folded && "-rotate-90")} aria-hidden />
            </button>
          </div>
        </ContextMenuTrigger>
        {projectContextMenu}
      </ContextMenu>
      {!folded && (
        // Every project has a "Tasks" and a "Board": the list's name says whose they are.
        <ul id={listId} aria-labelledby={nameId} className="flex flex-col gap-px">
          {pages.map(({ place, to }) => (
            <li key={place.id}>
              {place.id === "project-chats" ? (
                <ProjectChatsItem project={project} to={to} label={t(place.label)} icon={place.icon} />
              ) : (
                <NavItem nested to={to} label={t(place.label)} icon={place.icon} />
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

/** The project's Chats: a dot when one of its chats needs the reader, else when one is at work. */
function ProjectChatsItem({
  project,
  to,
  label,
  icon,
}: {
  project: Project;
  to: string;
  label: string;
  icon: ReactNode;
}) {
  const mark = useProjectChatsMark(project.id);
  return (
    <NavItem
      nested
      to={to}
      label={label}
      icon={icon}
      dot={mark ? t(mark === "needs" ? "chats.projectMark.needs" : "chats.projectMark.working") : undefined}
      dotTone={mark === "needs" ? "loud" : "working"}
    />
  );
}

/** "+": a new chat with the project picked, for one who may start one there; shown on hover, as the menu is. */
function NewChatIn({ project, slug }: { project: Project; slug: string }) {
  const can = useCan();
  const mayStart = useMayStartChat();
  if (!mayStart || !can.edit(project.id)) return null;
  return (
    <Link
      to={`/${slug}/chats/new?project=${project.key}`}
      onClick={() => ui.setDrawer(false)}
      aria-label={t("chats.newIn", { project: project.name })}
      title={t("chats.newIn", { project: project.name })}
      className={cx(
        control,
        "opacity-0 group-hover:opacity-100 focus-visible:opacity-100 [@media(hover:none)]:opacity-100",
      )}
    >
      <Plus className="size-3.5" aria-hidden />
    </Link>
  );
}

/** The project's link, and its settings for those who may change it; the "…" is shown on hover and when it has the keyboard. */
function ProjectMenu({ project, home }: { project: Project; home: string }) {
  const navigate = useNavigate();
  const can = useCan();
  return (
    <Menu>
      <MenuTrigger asChild>
        <button
          type="button"
          aria-label={t("nav.projectActions", { project: project.name })}
          className={cx(
            control,
            "opacity-0 group-hover:opacity-100 focus-visible:opacity-100 data-[state=open]:opacity-100 [@media(hover:none)]:opacity-100",
          )}
        >
          <Ellipsis className="size-3.5" aria-hidden />
        </button>
      </MenuTrigger>
      <MenuContent align="start">
        {can.administer && (
          <MenuItem
            icon={<Settings />}
            onSelect={() => {
              ui.setDrawer(false);
              void navigate(`${home}/settings`);
            }}
          >
            {t("nav.projectSettings")}
          </MenuItem>
        )}
        <MenuItem
          icon={<Link2 />}
          // copyAndSay says itself, in a toast, whether the copy worked.
          onSelect={() => void copyAndSay(window.location.origin + home)}
        >
          {t("palette.copyLink")}
        </MenuItem>
      </MenuContent>
    </Menu>
  );
}
