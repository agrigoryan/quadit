import { Link, Navigate, NavLink, Route, Routes, useParams } from "react-router";
import { cx } from "@/lib/cx";
import { useCan } from "@/data/access";
import { t } from "@/lib/i18n";
import { useArchived, useProjects, useSlug } from "@/data/selectors";
import { usePageTitle } from "@/lib/ui-state";
import { projectPath } from "@/insights/paths";
import type { Project } from "@/types/core";
import { NotFoundPage } from "@/ui/not-found";
import { useSettingsBase } from "@/settings/base";
import { ProjectGeneral } from "@/settings/projects/general";
import { ProjectLabels } from "@/settings/projects/labels";
import { ProjectPreferences } from "@/settings/projects/preferences";
import { ProjectSource } from "@/settings/projects/source";
import { ProjectStatuses } from "@/settings/projects/statuses";
import { ProjectTemplates } from "@/settings/projects/templates";
import { Page } from "@/ui/page-layout";
import { ProjectGlyph } from "@/ui/project-glyph";
import { Badge } from "@/ui/badge";
import { EmptyState } from "@/ui/empty";

const TABS = ["general", "source", "statuses", "labels", "templates", "preferences"] as const;

/** A project by its key in the address, an archived one too: its settings still open; a trashed one's do not. */
function useProjectInAddress(): Project | undefined {
  const { key = "" } = useParams();
  const live = useProjects();
  const archived = useArchived("projects");
  const low = key.toLowerCase();
  return live.find((p) => p.key.toLowerCase() === low) ?? archived.find((p) => p.key.toLowerCase() === low);
}

/** One project's settings in Settings → Projects (/:ws/settings/projects/KEY). */
export function ProjectPage() {
  const base = useSettingsBase();
  const project = useProjectInAddress();
  if (!project) {
    return (
      <EmptyState
        title={t("project.notFound")}
        action={
          <Link to={`${base}/projects`} className="text-sm font-medium text-accent-text hover:underline">
            {t("project.back")}
          </Link>
        }
      />
    );
  }
  return (
    <ProjectSettings
      project={project}
      rootOf={(key) => `${base}/projects/${key}`}
      back={`${base}/projects`}
      backLabel={t("project.back")}
    />
  );
}

/**
 * The same settings among the project's own pages (/:ws/p/KEY/settings),
 * where the sidebar stays on the project. Loaded on demand.
 */
export function ProjectSettingsInProject() {
  const slug = useSlug();
  const project = useProjectInAddress();
  usePageTitle(t("project.settingsTitle", { project: project?.name ?? "" }));
  if (!project) return <NotFoundPage />;
  return (
    <div className="h-full overflow-y-auto">
      <ProjectSettings
        project={project}
        rootOf={(key) => `${projectPath(slug, { key })}/settings`}
        back={projectPath(slug, project)}
      />
    </div>
  );
}

interface SettingsProps {
  project: Project;
  /** The address of the settings of the project with this key: a renamed key moves the page with it. */
  rootOf: (key: string) => string;
  /** Where the back link leads; with no label it shows on a phone only. */
  back: string;
  backLabel?: string;
}

/** One project's settings, a tab for each part. */
function ProjectSettings({ project, rootOf, back, backLabel }: SettingsProps) {
  const admin = useCan().administer;
  const root = rootOf(project.key);
  return (
    <Page
      title={project.name}
      back={back}
      backLabel={backLabel}
      lead={
        <span className="flex items-center gap-2">
          <ProjectGlyph project={project} />
          <span className="font-mono text-xs">{project.key}</span>
          {project.archived_at && <Badge>{t("projects.archivedBadge")}</Badge>}
          {!admin && <span className="text-ink-3">· {t("s.adminOnly")}</span>}
        </span>
      }
    >
      <div className="-mt-2 flex flex-col gap-6">
        <nav className="no-scrollbar -mx-4 flex gap-0.5 overflow-x-auto border-b border-line px-4 md:mx-0 md:px-0">
          {TABS.map((tab) => (
            <NavLink
              key={tab}
              to={`${root}/${tab}`}
              replace
              className={({ isActive }) =>
                cx(
                  "-mb-px flex h-8 shrink-0 items-center border-b-2 px-2.5 text-sm font-medium transition-colors",
                  isActive ? "border-accent text-ink" : "border-transparent text-ink-2 hover:text-ink",
                )
              }
            >
              {t(`project.tab.${tab}`)}
            </NavLink>
          ))}
        </nav>
        <Routes>
          <Route index element={<Navigate to="general" replace />} />
          <Route
            path="general"
            element={<ProjectGeneral key={project.id} project={project} admin={admin} rootOf={rootOf} />}
          />
          <Route path="source" element={<ProjectSource key={project.id} project={project} />} />
          <Route path="statuses" element={<ProjectStatuses project={project} admin={admin} />} />
          <Route path="labels" element={<ProjectLabels project={project} />} />
          <Route path="templates" element={<ProjectTemplates project={project} />} />
          <Route path="preferences" element={<ProjectPreferences project={project} admin={admin} />} />
          <Route path="*" element={<Navigate to={`${root}/general`} replace />} />
        </Routes>
      </div>
    </Page>
  );
}
