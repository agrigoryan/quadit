import { Bookmark, PanelLeft } from "lucide-react";
import { Dialog as RDialog, VisuallyHidden } from "radix-ui";
import { SidebarDocs } from "@/docs/tree/sidebar-docs";
import { isOnePane } from "@/hooks/breakpoints";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { useProjects, useSlug, useUnreadCounts, useViews } from "@/data/selectors";
import { ui, useUi } from "@/lib/ui-state";
import { useTasksPath } from "@/nav/tasks-path";
import { type DestinationGroup, destinationPath, goKeys, placesIn } from "@/shell/destinations";
import { NavItem, NavSection } from "@/ui/nav-item";
import { WorkspaceSwitcher } from "@/shell/workspace-switcher";
import { IconButton } from "@/ui/button";
import { SidebarProject } from "@/shell/sidebar-project";
import { ChatNavItem } from "@/chats/chat-nav-item";
import { PlanUsage } from "@/insights/agents/plan-usage";
import { SidebarAgents } from "@/insights/agents/sidebar-agents";

// What the sidebar lists is the table in shell/destinations.tsx; this file only lays it out.

/** "[" and the palette's command: shows or hides the sidebar; on a phone, where it is a drawer, opens or shuts that. */
export function showOrHideSidebar() {
  if (isOnePane()) ui.setDrawer(!useUi.getState().drawerOpen);
  else ui.toggleSidebar();
}

/** The places of one part of the sidebar. Folded to icons, each says its keys in its tooltip. */
function Places({ group, slug, collapsed }: { group: DestinationGroup; slug: string; collapsed: boolean }) {
  // The number is what needs me; updates I only follow, unread, are a dot.
  const unread = useUnreadCounts();
  const tasksPath = useTasksPath();
  return (
    <>
      {placesIn(group).map((place) => {
        const to = destinationPath(place, { slug, project: undefined, installAdmin: false, tasksPath });
        if (!to) return null;
        const row = { to, label: t(place.label), icon: place.icon, hint: goKeys(place), collapsed };
        if (place.chat) return <ChatNavItem key={place.id} {...row} />;
        return (
          <NavItem
            key={place.id}
            {...row}
            count={place.count === "unread" ? unread.needs : undefined}
            mark={
              place.count === "unread" && unread.updates > 0
                ? { kind: "new", label: t("nav.unreadUpdates", { n: unread.updates }) }
                : undefined
            }
            loud={!!place.count}
          />
        );
      })}
    </>
  );
}

/** Folds the sidebar to icons, or opens it out again. */
export function SidebarToggle({ collapsed, className }: { collapsed: boolean; className?: string }) {
  return (
    <IconButton
      label={collapsed ? t("nav.expand") : t("nav.collapse")}
      hint="["
      onClick={ui.toggleSidebar}
      className={className}
    >
      <PanelLeft className="size-4" />
    </IconButton>
  );
}

function SidebarBody({ collapsed }: { collapsed: boolean }) {
  const slug = useSlug();
  const projects = useProjects();
  const views = useViews();

  return (
    <nav aria-label={t("nav.main")} className="flex h-full flex-col">
      {/* In a window without a title bar (lib/window-inset.ts): the strip the window is dragged by, the window's
          buttons on its left and the toggle after them. Folded, the toggle moves to the top bar, past the buttons. */}
      <div
        data-window-bar
        className={cx(
          "hidden h-(--window-inset-height) shrink-0 items-center window-inset:flex",
          !collapsed && "pl-(--window-inset-left)",
        )}
      >
        {!collapsed && <SidebarToggle collapsed={false} className="max-md:hidden" />}
      </div>
      <div
        className={cx(
          "flex h-11 shrink-0 items-center gap-1",
          collapsed ? "justify-center window-inset:hidden" : "pr-1.5 pl-2",
        )}
      >
        {!collapsed && <WorkspaceSwitcher />}
        <SidebarToggle collapsed={collapsed} className="max-md:hidden window-inset:hidden" />
      </div>

      <div className={"min-h-0 flex-1 overflow-y-auto px-2 pb-3"}>
        <div className={cx("flex flex-col gap-px", collapsed && "items-center")}>
          <Places group="top" slug={slug} collapsed={collapsed} />
        </div>

        <SidebarAgents slug={slug} collapsed={collapsed} />

        <NavSection title={t("nav.projects")} collapsed={collapsed}>
          {projects.map((p) => (
            <SidebarProject key={p.id} project={p} slug={slug} collapsed={collapsed} />
          ))}
        </NavSection>

        {views.length > 0 && (
          <NavSection title={t("nav.views")} collapsed={collapsed}>
            {views.map((v) => (
              <NavItem
                key={v.id}
                to={`/${slug}/view/${v.slug}`}
                label={v.name}
                icon={<Bookmark />}
                collapsed={collapsed}
              />
            ))}
          </NavSection>
        )}

        <SidebarDocs collapsed={collapsed} />

        <NavSection title={t("common.more")} collapsed={collapsed}>
          <Places group="more" slug={slug} collapsed={collapsed} />
        </NavSection>
      </div>

      <div className={cx("flex shrink-0 flex-col gap-px border-t border-line p-2", collapsed && "items-center")}>
        <PlanUsage collapsed={collapsed} />
        <Places group="foot" slug={slug} collapsed={collapsed} />
      </div>
    </nav>
  );
}

/** The left rail on a desktop; a drawer that slides in on a phone. */
export function Sidebar() {
  const collapsed = useUi((s) => s.sidebarCollapsed);
  const drawerOpen = useUi((s) => s.drawerOpen);
  return (
    <>
      <aside
        className={cx(
          "shrink-0 border-r transition-[width,background-color,border-color] duration-150 max-md:hidden",
          // Folded, the rail is part of the page: its colour, and no line between them.
          collapsed ? "w-12 border-transparent bg-surface" : "w-58 border-line bg-sunken",
        )}
      >
        <SidebarBody collapsed={collapsed} />
      </aside>

      <RDialog.Root open={drawerOpen} onOpenChange={ui.setDrawer}>
        <RDialog.Portal>
          <RDialog.Overlay className="fixed inset-0 z-50 bg-overlay animate-fade md:hidden" />
          <RDialog.Content
            aria-describedby={undefined}
            className="fixed inset-y-0 left-0 z-50 w-[min(18rem,86vw)] bg-sunken shadow-pop outline-none animate-drawer md:hidden"
          >
            <VisuallyHidden.Root>
              <RDialog.Title>{t("nav.main")}</RDialog.Title>
            </VisuallyHidden.Root>
            <SidebarBody collapsed={false} />
          </RDialog.Content>
        </RDialog.Portal>
      </RDialog.Root>
    </>
  );
}
