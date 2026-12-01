// A project's pages, the latest changed first, a few of them: each opens in
// the project's Docs, where the rest are.

import { useMemo } from "react";
import { Link } from "react-router";
import { useSlug } from "@/data/selectors";
import { type Section, useDocTree } from "@/docs/data";
import { t } from "@/lib/i18n";
import { Panel, PanelEmpty } from "@/insights/ui/panel";
import { docPath, projectDocs } from "@/nav/page-link";
import type { Project } from "@/types/core";
import type { Doc } from "@/types/docs";
import { Ago } from "@/ui/ago";
import { docTitle, PageIcon } from "@/ui/page-name";

const SHOWN = 6;
/** The pages people write: the team's and the person's own, not an agent's memory or what the server makes. */
const WRITTEN: Section[] = ["team", "private"];

export function DocsPanel({ project, className }: { project: Project; className?: string }) {
  const slug = useSlug();
  const tree = useDocTree(project.id);
  const pages = useMemo(() => {
    const out: Doc[] = [];
    const walk = (list: Doc[]) => {
      for (const doc of list) {
        if (doc.project_id === project.id) out.push(doc);
        walk(tree.children[doc.id] ?? []);
      }
    };
    for (const section of WRITTEN) walk(tree.roots[section]);
    return out.sort((a, b) => b.updated_at - a.updated_at);
  }, [tree, project.id]);

  return (
    <Panel
      title={t("nav.docs")}
      action={
        <Link
          to={projectDocs(slug, project)}
          className="text-xs font-medium text-accent-text underline-offset-2 hover:underline"
        >
          {pages.length > SHOWN ? t("docs.tree.all", { n: pages.length }) : t("project.home.openDocs")}
        </Link>
      }
      className={className}
      flush
    >
      {pages.length === 0 ? (
        <PanelEmpty>{t("project.home.docsEmpty")}</PanelEmpty>
      ) : (
        <ul className="border-t border-line/70">
          {pages.slice(0, SHOWN).map((doc) => (
            <li
              key={doc.id}
              className="relative flex h-9 items-center gap-2 border-b border-line/70 px-4 text-sm hover:bg-hover"
            >
              <PageIcon doc={doc} className="text-ink-3" />
              <Link
                to={docPath(slug, doc.id, project)}
                className="min-w-0 flex-1 truncate outline-none after:absolute after:inset-0 after:content-['']"
              >
                {docTitle(doc)}
              </Link>
              <span className="shrink-0 text-xs text-ink-3 tnum">
                <Ago ms={doc.updated_at} />
              </span>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}
