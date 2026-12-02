// Where the work for this task lives outside Quadit: branches, commits,
// pull requests and plain web addresses, each as a chip that opens it.

import { type FormEvent, useState } from "react";
import { CircleDot, FileText, GitBranch, GitCommitHorizontal, GitPullRequest, Link2, Plus, X } from "lucide-react";
import { useCan } from "@/data/access";
import { t } from "@/lib/i18n";
import type { Task, TaskLink } from "@/types/core";
import { linkName } from "@/detail/data";
import { Section } from "@/detail/section";
import { linkUrl, removeLink } from "@/tasks/actions";
import { Button, IconButton } from "@/ui/button";
import { Input } from "@/ui/input";

const icons = {
  branch: GitBranch,
  commit: GitCommitHorizontal,
  pr: GitPullRequest,
  issue: CircleDot,
  url: Link2,
  doc: FileText,
};

/** Only web addresses are ever made into something to click. */
const isWeb = (url: string) => /^https?:\/\//i.test(url);

/** A web address as typed in the link form: one typed without https:// gets it. */
export function webAddress(typed: string): string {
  const address = typed.trim();
  return isWeb(address) ? address : `https://${address}`;
}

/** What a link chip shows of a link: a task's or an epic's, or one a new task is to be made with. */
type ShownLink = Pick<TaskLink, "kind" | "url" | "title" | "repo" | "ref" | "state" | "checks">;

/** A link as a chip that opens it, and takes it off with its cross when it can be: `onRemove`. */
export function LinkChip({ link, onRemove }: { link: ShownLink; onRemove?: () => void }) {
  const Icon = icons[link.kind] ?? Link2;
  const name = linkName(link);
  const body = (
    <>
      <Icon className="size-3.5 shrink-0 text-ink-2" aria-hidden />
      {link.kind !== "url" && <span className="sr-only">{t(`detail.links.${link.kind}`)}</span>}
      <span className="truncate">{name}</span>
      {link.state && <span className="shrink-0 text-xs text-ink-3">{link.state}</span>}
      {link.checks && <span className="shrink-0 text-xs text-ink-3">{link.checks}</span>}
    </>
  );
  const box = "flex h-7 min-w-0 items-center gap-1.5 pr-1 pl-2 text-sm max-md:h-9";
  return (
    <li className="flex max-w-full min-w-0 items-center rounded-md border border-line">
      {link.url && isWeb(link.url) ? (
        <a
          href={link.url}
          target="_blank"
          rel="noreferrer noopener"
          title={link.url}
          className={`${box} rounded-l-md hover:bg-hover`}
        >
          {body}
        </a>
      ) : (
        <span className={box}>{body}</span>
      )}
      {onRemove && (
        <IconButton
          label={t("detail.links.remove", { name })}
          size="sm"
          className="mr-0.5 text-ink-3 max-md:size-8"
          onClick={onRemove}
        >
          <X className="size-3" />
        </IconButton>
      )}
    </li>
  );
}

interface AddLinkProps {
  onAdd: (url: string, title?: string) => void;
  onDone: () => void;
  /** Told what is typed, as it is typed: for a form around this one that sends what was not added yet. */
  onTyped?: (typed: { url: string; title: string }) => void;
}

/** The form that adds a web address, under a title of its own if one is given; one typed without https:// gets it. */
export function AddLink({ onAdd, onDone, onTyped }: AddLinkProps) {
  const [url, setUrl] = useState("");
  const [title, setTitle] = useState("");

  function submit(e: FormEvent) {
    e.preventDefault();
    if (!url.trim()) return;
    onAdd(webAddress(url), title.trim() || undefined);
    onDone();
  }

  return (
    // oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions -- keys typed in the form's fields bubble up to here; the form itself is not a control
    <form
      onSubmit={submit}
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          e.stopPropagation();
          onDone();
        }
      }}
      className="mt-2 flex flex-wrap items-center gap-2"
    >
      <Input
        autoFocus
        type="text"
        inputMode="url"
        value={url}
        onChange={(e) => {
          setUrl(e.target.value);
          onTyped?.({ url: e.target.value, title });
        }}
        aria-label={t("detail.links.url")}
        placeholder={t("detail.links.urlPlaceholder")}
        className="h-7 min-w-40 flex-[2] max-md:h-9"
      />
      <Input
        value={title}
        onChange={(e) => {
          setTitle(e.target.value);
          onTyped?.({ url, title: e.target.value });
        }}
        aria-label={t("detail.links.title")}
        placeholder={t("detail.links.titlePlaceholder")}
        className="h-7 min-w-32 flex-1 max-md:h-9"
      />
      <Button type="submit" variant="primary" className="max-md:h-9" disabled={!url.trim()}>
        {t("common.add")}
      </Button>
      <Button variant="ghost" className="max-md:h-9" onClick={onDone}>
        {t("common.cancel")}
      </Button>
    </form>
  );
}

interface Props {
  task: Task;
  links: TaskLink[];
  /** Start with the add form open (the section was opened to add the first one). */
  startAdding?: boolean;
  /** Called when the add form closes with nothing in the section. */
  onEmptyClose?: () => void;
}

export function Links({ task, links, startAdding, onEmptyClose }: Props) {
  const [adding, setAdding] = useState(!!startAdding);
  const can = useCan();
  const readOnly = !can.editTask(task);

  function closeForm() {
    setAdding(false);
    if (links.length === 0) onEmptyClose?.();
  }

  return (
    <Section
      title={t("detail.links")}
      action={
        !readOnly &&
        !adding && (
          <IconButton label={t("detail.links.add")} size="sm" className="max-md:size-9" onClick={() => setAdding(true)}>
            <Plus className="size-3.5" />
          </IconButton>
        )
      }
    >
      {links.length > 0 && (
        <ul className="mt-1 flex flex-wrap gap-1.5">
          {links.map((link) => (
            <LinkChip key={link.id} link={link} onRemove={readOnly ? undefined : () => removeLink(link.id)} />
          ))}
        </ul>
      )}
      {adding && <AddLink onAdd={(url, title) => linkUrl(task, url, title)} onDone={closeForm} />}
    </Section>
  );
}
