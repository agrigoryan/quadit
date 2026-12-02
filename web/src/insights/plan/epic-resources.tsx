// An epic's resources: the web addresses and pages that go with it (a spec,
// a design, a board elsewhere), each a chip that opens it, with a cross to
// take it off; a link or a page is added from the two buttons after them.

import { useMemo, useState } from "react";
import { FileText, Link2, X } from "lucide-react";
import { Link } from "react-router";
import { t } from "@/lib/i18n";
import { useLookup, useSlug } from "@/data/selectors";
import type { Epic, TaskLink } from "@/types/core";
import { AddLink, LinkChip } from "@/detail/links";
import { AddPage } from "@/detail/pages";
import { linkToEpic } from "@/insights/plan/actions";
import { useEpicContents, useEpicLinks } from "@/insights/plan/epic-data";
import { docPath } from "@/nav/page-link";
import { removeLink } from "@/tasks/actions";
import { Button, IconButton } from "@/ui/button";
import { docTitle, PageIcon } from "@/ui/page-name";

function PageChip({ link, readOnly }: { link: TaskLink; readOnly: boolean }) {
  const slug = useSlug();
  const doc = useLookup("docs")[link.ref ?? ""];
  // A page the reader may not see, or that is in the trash, is not in the copy.
  if (!doc) return null;
  const title = docTitle(doc);
  return (
    <li className="flex max-w-full min-w-0 items-center rounded-md border border-line">
      <Link
        to={docPath(slug, doc.id)}
        className="flex h-7 min-w-0 items-center gap-1.5 rounded-l-md pr-1 pl-2 text-sm hover:bg-hover max-md:h-9"
      >
        <PageIcon doc={doc} />
        <span className="truncate">{title}</span>
      </Link>
      {!readOnly && (
        <IconButton
          label={t("detail.pages.remove", { title })}
          size="sm"
          className="mr-0.5 text-ink-3 max-md:size-8"
          onClick={() => removeLink(link.id)}
        >
          <X className="size-3" />
        </IconButton>
      )}
    </li>
  );
}

/** readOnly: shown, not changed (the member may not change this project). */
export function EpicResources({ epic, readOnly }: { epic: Epic; readOnly: boolean }) {
  // The links come with the epic's contents, read once for the whole page.
  useEpicContents(epic.id);
  const links = useEpicLinks(epic.id);
  const [adding, setAdding] = useState(false);
  const listed = useMemo(() => new Set(links.flatMap((l) => (l.kind === "doc" && l.ref ? [l.ref] : []))), [links]);
  if (readOnly && links.length === 0) return null;
  return (
    <section aria-label={t("epic.resources")} className="mt-4">
      <h2 className="mb-1.5 text-xs font-medium text-ink-3">{t("epic.resources")}</h2>
      <ul className="flex flex-wrap items-center gap-1.5">
        {links.map((link) =>
          link.kind === "doc" ? (
            <PageChip key={link.id} link={link} readOnly={readOnly} />
          ) : (
            <LinkChip key={link.id} link={link} onRemove={readOnly ? undefined : () => removeLink(link.id)} />
          ),
        )}
        {!readOnly && !adding && (
          <li className="flex items-center gap-1">
            <Button variant="ghost" size="sm" className="max-md:h-9" onClick={() => setAdding(true)}>
              <Link2 className="size-3.5" aria-hidden />
              {t("epic.addLink")}
            </Button>
            <AddPage onPick={(ref) => linkToEpic(epic, { kind: "doc", ref })} listed={listed}>
              <Button variant="ghost" size="sm" className="max-md:h-9">
                <FileText className="size-3.5" aria-hidden />
                {t("epic.addPage")}
              </Button>
            </AddPage>
          </li>
        )}
      </ul>
      {adding && (
        <AddLink
          onAdd={(url, title) => linkToEpic(epic, title ? { kind: "url", url, title } : { kind: "url", url })}
          onDone={() => setAdding(false)}
        />
      )}
    </section>
  );
}
