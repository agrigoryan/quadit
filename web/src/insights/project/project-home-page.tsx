// A project's own page, where its name in the sidebar leads: what it is and
// who leads it, a box that makes a task for an agent from a prompt
// (tasks/prompt-task.tsx), then where it stands, from the dashboard's panels kept to
// this project. On a wide window the work (epics, the cycle, what moved)
// is the main column and the people, what waits and the pages are beside
// it; on a phone they are one column.

import { useState } from "react";
import { Settings } from "lucide-react";
import { Link, useParams } from "react-router";
import { mayBeGivenWork, useCan } from "@/data/access";
import { useLive } from "@/data/live";
import { send } from "@/data/mutate";
import { useMember, useMembers, useProjectByKey, useSlug } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { usePageTitle } from "@/lib/ui-state";
import { EpicsPanel } from "@/insights/dashboard/epics-panel";
import { WaitsPanel } from "@/insights/dashboard/flow-panels";
import { WaitingPanel } from "@/insights/dashboard/waiting-panel";
import { Description } from "@/insights/plan/description";
import { projectPath } from "@/insights/paths";
import { ActivityPanel } from "@/insights/project/activity-panel";
import { CyclePanel } from "@/insights/project/cycle-panel";
import { DocsPanel } from "@/insights/project/docs-panel";
import { PeoplePanel, useWorkers } from "@/insights/project/people-panel";
import { PageBar } from "@/insights/ui/panel";
import { PromptTaskBox } from "@/tasks/prompt-task";
import type { Project } from "@/types/core";
import type { Changes } from "@/types/changes.gen";
import type { Dashboard } from "@/types/dashboard";
import { Avatar } from "@/ui/avatar";
import { buttonLook } from "@/ui/button";
import { NotFoundPage } from "@/ui/not-found";
import { Select } from "@/ui/picker";
import { ProjectGlyph } from "@/ui/project-glyph";
import { Loading } from "@/ui/spinner";

export function ProjectHomePage() {
  const project = useProjectByKey(useParams().key);
  return project ? <ProjectHome project={project} /> : <NotFoundPage />;
}

// The panels of a column sit one under another on the page's line colour; the last fills what is left.
const column = "flex min-w-0 flex-col gap-px [&>*:last-child]:flex-1";

function ProjectHome({ project }: { project: Project }) {
  usePageTitle(project.name);
  const slug = useSlug();
  const { data, error, loading } = useLive<Dashboard>(`/dashboard?project=${encodeURIComponent(project.key)}`);
  const workers = useWorkers(project, data?.agents);

  return (
    <div className="flex h-full flex-col">
      <PageBar>
        <span className="text-sm text-ink-2">{t("nav.overview")}</span>
        <span className="flex-1" />
        {error && (
          <p role="alert" className="text-xs text-danger">
            {t("ins.loadFailed", { why: error })}
          </p>
        )}
        <Link to={`${projectPath(slug, project)}/settings`} className={buttonLook("ghost")}>
          <Settings className="size-4" aria-hidden />
          <span className="max-sm:sr-only">{t("nav.settings")}</span>
        </Link>
      </PageBar>

      <div className="min-h-0 flex-1 overflow-y-auto bg-canvas">
        {/* Keyed: a description begun on one project's page is dropped when another's opens in its place. */}
        <Header key={project.id} project={project} />
        <div className="bg-surface px-4 pb-4 empty:hidden md:px-6">
          <PromptTaskBox key={project.id} project={project} />
        </div>
        <div className="grid grid-cols-1 gap-px border-y border-line bg-line lg:grid-cols-12">
          <div className={`${column} lg:col-span-7`}>
            {loading && !data ? (
              <div className="bg-surface">
                <Loading />
              </div>
            ) : (
              <EpicsPanel epics={data?.epics ?? []} showProject={false} />
            )}
            <CyclePanel project={project} />
            <ActivityPanel project={project} />
          </div>
          <div className={`${column} lg:col-span-5`}>
            <WaitingPanel projectId={project.id} />
            {data && <WaitsPanel rows={data.flow.waiting} />}
            <PeoplePanel workers={workers} />
            <DocsPanel project={project} />
          </div>
        </div>
      </div>
    </div>
  );
}

const NOBODY = "none";

/** The project's mark and name, and what it is for and who leads it, changed in place by whoever may change projects. */
function Header({ project }: { project: Project }) {
  const [editing, setEditing] = useState(false);
  const members = useMembers();
  const lead = useMember(project.lead_id);
  const admin = useCan().administer;
  // The lead is picked from those active here; one who is no longer is still named until another is picked.
  const choices = members.filter((m) => !m.suspended_at && mayBeGivenWork(m, project.id));
  if (lead && !choices.includes(lead)) choices.push(lead);
  /** A change to the project, shown at once; `shown` is the same change as the row has it (null clears a field). */
  const update = (
    args: Omit<Changes["project.update"], "id">,
    shown: { description?: string; lead_id?: string | null },
  ) =>
    send({ type: "project.update", args: { id: project.id, ...args } }, (tx) =>
      tx.patch("projects", project.id, shown),
    );
  return (
    <div className="bg-surface px-4 pt-5 pb-4 md:px-6">
      <div className="flex items-center gap-2.5">
        <ProjectGlyph project={project} large />
        <h1 className="min-w-0 truncate text-lg font-semibold">{project.name}</h1>
        <span className="shrink-0 font-mono text-xs text-ink-3">{project.key}</span>
      </div>
      <Description
        text={project.description ?? ""}
        projectId={project.id}
        onSave={(description) => update({ description }, { description })}
        readOnly={!admin}
        editing={editing}
        onEditingChange={setEditing}
        words={{
          label: t("project.home.description"),
          placeholder: t("project.home.descriptionPlaceholder"),
          edit: t("project.home.editDescription"),
          add: t("project.home.addDescription"),
        }}
        className={editing || project.description ? "mt-2" : "mt-1"}
      />
      <label className="mt-3 flex items-center gap-2 text-xs font-medium text-ink-3">
        {t("project.home.lead")}
        <Select
          items={[
            { id: NOBODY, label: t("project.home.noLead"), icon: <Avatar member={undefined} size="xs" /> },
            ...choices.map((m) => ({
              id: m.user_id,
              label: m.name,
              icon: <Avatar member={m} size="xs" />,
              keywords: m.handle,
            })),
          ]}
          value={project.lead_id ?? NOBODY}
          onPick={(id) => update({ lead: id === NOBODY ? null : id }, { lead_id: id === NOBODY ? null : id })}
          label={t("project.home.lead")}
          buttonProps={{ className: "h-7 min-w-36", disabled: !admin }}
        />
      </label>
    </div>
  );
}
